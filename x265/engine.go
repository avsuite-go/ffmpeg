// The encoder for frames in sequence
// Copyright (C) 2013-2020 MulticoreWare, Inc
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from encoder.cpp, api.cpp in x265 4.2, commit e444744c.

package x265

import (
	"errors"
	"slices"
	"time"
)

// engine controls the lookahead, the rate control and the frame encoders for one type of pixel.
type engine[P sample] struct {
	*encoderTools[P]
	look     *lookahead[P]
	buffer   pictureBuffer[P]
	encoders []*frameEncoder[P]
	next     int       // The number of the frame encoder for the next frame.
	exported *frame[P] // The frame that the caller has, or nil.
	results  summary
	err      error // The first error. The encoder cannot continue after it.

	lastOrder   int // The position of the last input frame in the display order.
	started     int // The number of frames that the encoder started.
	delayed     int // The number of frames in the encoder.
	zeroLatency bool
	lastPeriod  int // The number of the last frame with a message about the buffer of the decoder.

	// These values are for the decoder times.
	frameDelay   int // The number of frames between the decoder time and the time in the display order.
	firstPTS     int64
	delayTime    int64
	reorderedPTS [2]int64 // The times of the last frames, in the sequence of the encoder.
}

// openEngine starts an encoder.
//
// Parameters:
//   - p: The settings. The function changes them.
func openEngine[P sample](p *Parameters) (*engine[P], error) {
	p.log(LogInfo, "HEVC encoder version %s", versionText)
	p.log(LogInfo, "build info %s", p.buildInfo())
	if err := p.validate(); err != nil {
		return nil, err
	}
	if !p.Rate.SlowFirstPass {
		p.ApplyFastFirstPass()
	}
	if err := p.configure(); err != nil {
		return nil, err
	}
	progressive := p.Interlace == 0
	video := videoParameterSet{profile: profileTierLevel{
		progressiveSource: progressive, frameOnly: progressive, interlacedSource: !progressive,
	}}
	if err := video.enforceLevel(p); err != nil {
		return nil, err
	}
	video.selectLevel(p)
	if !p.AllowNonConformance && video.profile.profile == profileNone {
		return nil, errors.New("x265: non-conformant bitstreams not allowed (--allow-non-conformance)")
	}
	p.selectSizes()
	if err := p.loadFactors(); err != nil {
		return nil, err
	}
	e, err := newEngine[P](p, &video)
	if err != nil {
		return nil, err
	}
	p.showSettings()
	return e, nil
}

// newEngine makes the parts of an encoder.
//
// Parameters:
//   - p: The settings, which are complete.
//   - video: The set of parameters for the full stream.
func newEngine[P sample](p *Parameters, video *videoParameterSet) (*engine[P], error) {
	plan := p.planThreads()
	lists, err := newScalingList(p)
	if err != nil {
		return nil, err
	}
	tools := &encoderTools[P]{params: p}
	e := &engine[P]{
		encoderTools: tools, buffer: pictureBuffer[P]{params: p}, lastOrder: -1,
		look: newLookahead[P](p, plan.lookahead), results: summary{startTime: time.Now()},
	}
	tools.headers = newStreamHeaders(p, video)
	tools.rate = newRateControl(p, &tools.headers.video.profile)
	tools.headers.lists, tools.headers.rate = lists, tools.rate
	lists.prepare(p.ColorSpace)
	if p.Rate.VBVBufferSize != 0 && (p.NoiseIntra != 0 || p.NoiseInter != 0) {
		if tools.emergency, err = newEmergencyOffsets(p, lists); err != nil {
			return nil, err
		}
	}
	tools.geometries = newGeometries(p, &tools.headers.seq)
	tools.analyzers = make(chan *analyzer[P], plan.rows)
	for range plan.rows {
		tools.analyzers <- newAnalyzer[P](p, lists)
	}
	for range p.FrameThreads {
		f := newFrameEncoder(tools)
		e.encoders = append(e.encoders, f)
		tools.rate.entries = append(tools.rate.entries, &f.entry)
	}
	if p.HRD {
		tools.rate.describeBuffer(&tools.headers.seq)
	}
	if err = tools.rate.open(&tools.headers.seq); err != nil {
		return nil, errors.Join(err, tools.rate.close())
	}
	if p.BFrames != 0 {
		e.frameDelay = 1 + toInt(p.BPyramid)
	}
	e.zeroLatency = p.BFrames == 0 && p.Lookahead == 0 && p.FrameThreads == 1 && p.Slices == 1
	return e, nil
}

// newGeometries returns the positions of the coding units for each coding tree unit of the picture. Coding tree units of
// the same size use the same list.
//
// Parameters:
//   - p: The settings.
//   - sps: The parameters of the sequence.
func newGeometries(p *Parameters, sps *sequenceParameterSet) []*geometryList {
	lists, known := make([]*geometryList, sps.cusInFrame), map[[2]int]*geometryList{}
	for i := range lists {
		size := [2]int{
			min(p.MaxCUSize, p.Width-i%sps.cusInWidth*p.MaxCUSize), min(p.MaxCUSize, p.Height-i/sps.cusInWidth*p.MaxCUSize),
		}
		if known[size] == nil {
			known[size] = newGeometryList(size[0], size[1], p.MaxCUSize, p.MinCUSize)
		}
		lists[i] = known[size]
	}
	return lists
}

// encode adds a picture and returns the units of a complete picture. Refer to [Encoder.Encode].
//
// Parameters:
//   - in: The picture, or nil.
func (e *engine[P]) encode(in *Picture) (units []Unit, out *Picture, err error) {
	for {
		if out, err = e.step(in); err != nil {
			e.err = err
			return nil, nil, err
		}
		// At the end, do not return without a picture until the encoder is empty.
		if out != nil || in != nil || e.delayed == 0 || e.params.ForceFlush != 0 {
			break
		}
	}
	if out != nil {
		return out.units, out, nil
	}
	if e.delayed == 0 && (e.params.EndOfSequence || e.params.EndOfBitstream) {
		list := unitList{annexB: e.params.AnnexB}
		if e.params.EndOfSequence {
			list.add(nalEOS, nil, 1)
		}
		if e.params.EndOfBitstream {
			list.add(nalEOB, nil, 1)
		}
		units = list.take()
	}
	return units, nil, nil
}

// step adds a picture and starts the next frame. It returns the picture that is complete, or nil.
//
// Parameters:
//   - in: The picture, or nil at the end of the video.
func (e *engine[P]) step(in *Picture) (out *Picture, err error) {
	if e.err != nil {
		return nil, e.err
	}
	if e.exported != nil {
		e.exported.users.Add(-1)
		e.exported = nil
		e.buffer.recycle()
	}
	switch {
	case in != nil:
		if err = e.addPicture(in); err != nil {
			return nil, err
		}
	case e.params.ForceFlush == 2:
		e.look.fill()
	default:
		e.look.flush()
	}
	encoder := e.encoders[e.next]
	e.next = (e.next + 1) % len(e.encoders)
	if !e.zeroLatency {
		if out, err = e.finishFrame(encoder); err != nil {
			return nil, err
		}
	}
	if f := e.look.take(); f != nil {
		e.startFrame(encoder, f)
	} else if e.started != 0 {
		e.rate.finish(e.started)
	}
	if e.zeroLatency {
		// The caller gets the picture that it gave to this call.
		out, err = e.finishFrame(encoder)
	}
	return out, err
}

// addPicture copies a picture and gives it to the lookahead.
//
// Parameters:
//   - in: The picture.
func (e *engine[P]) addPicture(in *Picture) error {
	p := e.params
	if err := in.check(p); err != nil {
		return err
	}
	f := e.buffer.takeFrame()
	e.lastOrder++
	f.light = f.source.load(in.Planes, in.Strides, in.BitDepth, p)
	f.order, f.pts, f.userData, f.bufferEnd = e.lastOrder, in.PTS, in.Opaque, in.BufferEnd
	f.forcedQP, f.pictureStruct, f.temporal, f.sameLayer = in.QuantizerPlus, in.Structure, 0, false
	if p.Field && p.Interlace != 0 {
		f.fieldNumber = in.FieldNumber
	}
	f.messages, f.dolbyVision = slices.Clone(in.Messages), slices.Clone(in.DolbyVision)
	f.quantOffsets = slices.Clone(in.QuantizerOffsets)
	low := &f.low
	low.sceneCut, low.keyframe, low.cost, low.requested, f.lowReady = false, false, -1, in.Type, false
	clear(low.intraCosts)
	f.users.Add(1)
	switch {
	case f.order == 0:
		e.firstPTS = f.pts
	case f.order == e.frameDelay:
		e.delayTime = f.pts - e.firstPTS
	}
	if (p.Rate.AQMode != aqNone || p.WeightedP || p.WeightedB) && p.Rate.CUTree && p.Rate.StatRead {
		if err := e.rate.readTree(&f.frameInfo); err != nil {
			return err
		}
	}
	e.look.add(f, e.rate.savedType(f.order))
	e.delayed++
	return nil
}

// startFrame gives a frame to a frame encoder.
//
// Parameters:
//   - encoder: The frame encoder, which has no frame.
//   - f: The frame.
func (e *engine[P]) startFrame(encoder *frameEncoder[P], f *frame[P]) {
	p, h := e.params, e.headers
	e.buffer.giveCoded(f, &h.seq, &h.pic)
	s := f.data.slice
	s.originalKind = sliceKind(f.low.kind)
	if p.OptimizeQP && f.low.keyframe && p.RepeatHeaders {
		h.selectBaseQP()
	}
	h.mutex.Lock()
	s.baseQP, s.defaultCount, s.setsInSequence = h.baseQP, h.pic.defaultReferences, len(h.seq.referenceSets)
	h.mutex.Unlock()
	f.encodeOrder = e.started
	e.started++
	f.dts = f.reorderedPTS
	if delay := e.frameDelay; delay != 0 {
		if f.dts -= e.delayTime; e.started > delay {
			f.dts = e.reorderedPTS[(e.started-delay)%delay]
		}
		e.reorderedPTS[e.started%delay] = f.reorderedPTS
	}
	e.buffer.prepare(f)
	switch p.SelectiveSAO {
	case 0:
		s.sao = false
	case 1:
		s.sao = s.kind == sliceI
	case 2:
		s.sao = p.BFrames == 0 || s.kind != sliceB
	case 3:
		s.sao = f.low.kind != typeB
	default:
		s.sao = true
	}
	if p.Rate.Method != rateCQP {
		e.look.estimateCost(f)
	}
	if p.IntraRefresh {
		e.moveRefresh(f)
	}
	encoder.entry.encodeOrder = f.encodeOrder
	encoder.previousPeriod = 0
	if f.encodeOrder != 0 {
		encoder.previousPeriod = e.lastPeriod
	}
	if f.low.keyframe && p.HRD {
		e.lastPeriod = f.encodeOrder
	}
	encoder.start(f)
}

// moveRefresh selects the columns that a frame encodes without other pictures. After some frames, a decoder that starts
// in the middle of the stream has a correct picture.
//
// Parameters:
//   - f: The frame.
func (e *engine[P]) moveRefresh(f *frame[P]) {
	s, d, columns, period := f.data.slice, f.data, e.headers.seq.cusInWidth, e.params.KeyframeMax
	switch s.kind {
	case sliceI:
		d.sinceRefresh, d.refreshEnd = 0, columns
	case sliceP:
		before := s.references[0][0]
		distance := f.order - s.orders[0][0]
		frames := period / distance
		d.refreshStart, d.sinceRefresh = before.refreshEnd, before.sinceRefresh+distance
		if d.sinceRefresh >= period {
			d.refreshStart, d.sinceRefresh, f.low.keyframe = 0, 0, true
		}
		d.refreshEnd = min(d.refreshStart+(columns+frames-1)/frames, columns)
	}
}

// finishFrame waits for the frame of a frame encoder. It returns the picture, or nil if the frame encoder has no frame.
//
// Parameters:
//   - encoder: The frame encoder.
func (e *engine[P]) finishFrame(encoder *frameEncoder[P]) (*Picture, error) {
	f := encoder.wait()
	if f == nil {
		return nil, nil
	}
	quality := encoder.filter.quality.signalQuality(e.params)
	e.results.add(f.data, encoder.bits, &quality)
	if e.params.Rate.StatWrite {
		if err := e.rate.writeFrame(&f.frameInfo, &encoder.entry); err != nil {
			return nil, err
		}
	}
	e.exported = f
	e.delayed--
	return &Picture{
		Type: f.low.kind, Order: f.order, PTS: f.pts, DTS: f.dts, Opaque: f.userData, Quantizer: f.data.meanQP,
		Quality: quality, BitDepth: e.params.BitDepth, units: encoder.out.list.take(),
	}, nil
}

// decoded returns a plane of the last picture that the encoder returned. Refer to [Encoder.Decoded].
//
// Parameters:
//   - plane: The number of the plane.
func (e *engine[P]) decoded(plane int) []byte {
	if e.exported == nil || plane >= e.exported.recon.planeCount() {
		return nil
	}
	from, p := &e.exported.recon.planes[plane], e.params
	width, height := p.Width-p.conformance.right, p.Height-p.conformance.bottom
	if plane != 0 {
		width, height = width>>e.exported.recon.shiftX, height>>e.exported.recon.shiftY
	}
	var out []byte
	for y := range height {
		for _, v := range from.row(y)[:width] {
			out = append(out, byte(v))
			if p.BitDepth > 8 {
				out = append(out, byte(uint16(v)>>8))
			}
		}
	}
	return out
}

// writeHeaders returns the units that a decoder needs before the first picture.
func (e *engine[P]) writeHeaders() []Unit {
	if e.params.Rate.StatRead && e.params.MultiPassReferenceSet {
		e.headers.selectReferenceSets()
	}
	w := streamWriter{single: e.params.SingleSEI}
	w.list.annexB = e.params.AnnexB
	e.headers.write(&w)
	return w.list.take()
}

// settings returns the settings.
func (e *engine[P]) settings() *Parameters { return e.params }

// count returns the number of pictures in the encoder.
func (e *engine[P]) count() int { return e.delayed }

// close stops the encoder.
func (e *engine[P]) close() error {
	e.rate.stop()
	e.look.stop()
	for _, encoder := range e.encoders {
		encoder.wait()
	}
	e.results.show(e.params, len(e.rate.saved), e.headers.framesInSets)
	return errors.Join(e.err, e.rate.close())
}
