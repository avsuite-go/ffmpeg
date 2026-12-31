// VVC decoder
// Copyright (C) 2021 Nuo Mi
// Copyright (C) 2022 Xu Mu
// Copyright (C) 2023 Nuo Mi
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or
// modify it under the terms of the GNU Lesser General Public
// License as published by the Free Software Foundation; either
// version 2.1 of the License, or (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the GNU
// Lesser General Public License for more details.

// Ported to Go from libavcodec/vvc/dec.c and libavcodec/vvc/refs.c and libavcodec/vvc/ps.c in FFmpeg 9.1.

package vvc

import (
	"bytes"
	"errors"
	"math"
	"reflect"
	"runtime"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/cbs"
	"github.com/avsuite-go/ffmpeg/avcodec/nal"
	"github.com/avsuite-go/ffmpeg/avcodec/sei"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

func init() {
	avcodec.RegisterDecoder(&avcodec.DecoderDescriptor{
		Descriptor: avcodec.Descriptor{
			Name: "vvc", LongName: "VVC (Versatile Video Coding)", ID: avcodec.VVC, Type: avcodec.Video,
			Options: []string{"threads", "flags", "apply_cropping"},
		},
		New: newDecoder,
	})
}

// settings has the options of the decoder.
type settings struct {
	threads     int  // The number of pictures that the decoder decodes at the same time.
	showDamaged bool // Also show the pictures that depend on absent pictures.
	crop        bool // Remove the invisible parts of the pictures. If not, the frames tell their size.
	lowDelay    bool // Each packet immediately supplies its picture.
	unaligned   bool // Remove all invisible columns, although this moves the rows to addresses that are slow.
}

// readSettings reads the options.
//
// Parameters:
//   - o: the options.
func readSettings(o *avutil.Options) settings {
	flags := avcodec.ReadFlags(o)
	s := settings{
		threads:     o.NamedInt("threads", 0, 0, 1<<16, map[string]int{"auto": 0}),
		showDamaged: flags&avcodec.FlagOutputCorrupt != 0,
		crop:        o.Bool("apply_cropping", true),
		unaligned:   flags&avcodec.FlagUnaligned != 0,
	}
	if s.threads == 0 {
		s.threads = min(runtime.GOMAXPROCS(0), 16)
	}
	if s.lowDelay = flags&avcodec.FlagLowDelay != 0; s.lowDelay {
		s.threads = 1
	}
	return s
}

// output is the result of a packet that waits for the user.
type output struct {
	picture *picture // The picture that the packet selected for the user, or nil.
	job     *job     // The decoding of the picture in the packet, or nil at the end of the stream.
	time    int64    // The decoding time of that packet.
	packet  int      // The number of that packet.
}

// recoveryEnd is the value of [decoder.recovery] if all pictures are correct.
const recoveryEnd = math.MinInt32

// decoder makes pictures from the packets of a VVC stream.
type decoder struct {
	parameters avcodec.Parameters
	settings   settings
	headers    parser // Has the properties from the parameter sets for the user.
	stream     cbs.Stream
	syntax     *syntax
	layouts    map[*RawPPS]*layout
	sequences  map[*RawSPS]*sequence
	messages   sei.Messages
	structure  avcodec.PictureStructure // From the last message about the fields.
	times      avcodec.TimeGuesser

	// These are the adaptation parameter sets.
	filters [8]*adaptiveFilters
	curves  [4]*RawLMCSData
	scaling [8]*scalingFactors

	buffer    buffer
	usedSets  [16]*RawSPS // The parameter sets of the current coded sequence.
	starts    bool        // The current picture starts a sequence after the end of a different one. FFmpeg names it last_eos.
	afterEnd  bool        // The subsequent picture starts such a sequence.
	isStart   bool        // The pictures before the last point of random access are not available.
	recovery  int32       // The position of the first correct picture in the output sequence, or recoveryEnd.
	reference int32       // The position of the last picture that sets the high bits of the position.

	// These fields are for the current packet.
	picture *RawPictureHeader // The last header of a picture.
	current *picture
	header  *header
	kind    int // The type of the units of the current picture.
	slices  []*slice
	shown   *picture // The picture that the packet selects for the user.

	hasPicture bool      // The decoder started the decoding of a picture.
	packets    int       // The number of packets.
	outputs    []output  // In the sequence for the user.
	jobs       []*job    // The pictures that other goroutines decode. The oldest one is first.
	idle       []*worker // The workers without a job.
}

// newDecoder makes a decoder.
//
// Parameters:
//   - stream: the format of the stream.
//   - options: refer to [settings].
func newDecoder(stream *avcodec.Parameters, options *avutil.Options) (avcodec.Decoder, error) {
	d := &decoder{
		parameters: *stream, settings: readSettings(options), syntax: newSyntax(), afterEnd: true, recovery: recoveryEnd,
		layouts: map[*RawPPS]*layout{}, sequences: map[*RawSPS]*sequence{},
	}
	d.stream.Codec = d.syntax
	if len(stream.Extradata) > 0 {
		if _, err := d.stream.Read(stream.Extradata, true); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// Parameters implements [avcodec.Decoder].
func (d *decoder) Parameters() *avcodec.Parameters { return &d.parameters }

// CodedSize implements [avcodec.SizeFinder].
func (d *decoder) CodedSize() (width, height int) {
	if d.headers.pps == nil {
		return 0, 0
	}
	return d.headers.pps.PicWidthInLumaSamples, d.headers.pps.PicHeightInLumaSamples
}

// Decode implements [avcodec.Decoder].
func (d *decoder) Decode(packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	if packet == nil || len(packet.Data) == 0 {
		for p := d.buffer.next(nil, 0, false); p != nil; p = d.buffer.next(nil, 0, false) {
			p.jobs++
			d.outputs = append(d.outputs, output{p, nil, avutil.NoTimestamp, d.packets})
		}
		return d.emit(0, emit)
	}
	d.packets++
	d.current, d.header, d.slices, d.shown = nil, nil, nil, nil
	// As in FFmpeg, a damaged packet does not change the buffer after the first good picture, if the decoder can decode more than
	// one picture at the same time.
	saved := make([]uint8, len(d.buffer.pictures))
	for i, p := range d.buffer.pictures {
		saved[i] = p.keep
	}
	err := d.readPacket(packet)
	if err != nil {
		if d.current != nil {
			d.current.complete()
		}
		for i, p := range d.buffer.pictures {
			switch {
			case (d.settings.lowDelay || !d.hasPicture) && (p != d.current || len(d.slices) > 0):
			case i < len(saved):
				p.keep = saved[i]
			default:
				p.keep = 0
			}
		}
		if d.shown != nil {
			d.shown.jobs--
		}
	} else if d.current != nil {
		d.hasPicture = true
		d.startJob()
		d.outputs = append(d.outputs, output{d.shown, d.jobs[len(d.jobs)-1], packet.DTS, d.packets})
	}
	return errors.Join(err, d.emit(d.settings.threads-1, emit))
}

// readPacket reads the units of a packet.
//
// Parameters:
//   - packet: the packet.
func (d *decoder) readPacket(packet *avcodec.Packet) error {
	d.starts, d.afterEnd = d.afterEnd, false
	data := packet.Data
	if d.settings.threads > 1 {
		data = bytes.Clone(data) // The goroutines read the slices after the end of Decode. The packet is not available then.
	}
	units, err := d.stream.Read(data, false)
	if err != nil {
		return err
	}
	for i := range units {
		u := &units[i]
		if u.Type == unitEndOfSequence || u.Type == unitEndOfBitstream {
			d.starts = true
			continue
		}
		if len(u.Data) > 0 && u.Data[0]&0x3F != 0 {
			return unsupported("more than one layer")
		}
		switch h := u.Content.(type) {
		case *RawPH:
			d.picture = &h.RawPictureHeader
		case *RawAPS:
			err = d.addSet(h)
		case *RawSEI:
			if u.Type == unitMessagesAfter {
				d.readMessages(u.Data)
			}
		case *RawSlice:
			err = d.addSlice(h, units, packet)
		}
		if err != nil {
			return err
		}
	}
	if d.current == nil {
		return nil
	}
	count := 0
	for _, s := range d.slices {
		count += len(s.addresses)
	}
	if l := d.current.layout; count < l.columns*l.rows {
		return invalid("number of the blocks in a picture")
	}
	return nil
}

// addSet keeps an adaptation parameter set.
//
// Parameters:
//   - h: the set.
func (d *decoder) addSet(h *RawAPS) error {
	id := h.AdaptationParameterSetID
	switch h.ParamsType {
	case typeALF:
		d.filters[id&7] = newAdaptiveFilters(h.ALF)
	case typeLMCS:
		d.curves[id&3] = h.LMCS
	case typeScaling:
		d.scaling[id&7] = newScalingFactors(h.ScalingList)
	}
	return nil
}

// messageFields is the type of the message that tells if a picture is a field.
const messageFields = 168

// readMessages reads the messages of a unit.
//
// Parameters:
//   - unit: the unit.
func (d *decoder) readMessages(unit []byte) {
	for kind, data := range nal.Messages(unit[2:]) {
		switch kind {
		case messageFields:
			r := bitio.NewReader(data)
			d.structure = avcodec.StructureFrame
			if r.Flag() {
				d.structure = avcodec.StructureTopField
				if r.Flag() {
					d.structure = avcodec.StructureBottomField
				}
			}
		default:
			d.messages.Add(kind, data)
		}
	}
}

// addSlice reads the header of a slice. The first slice also starts a picture.
//
// Parameters:
//   - h: the slice.
//   - units: the units of the packet.
//   - packet: the packet.
func (d *decoder) addSlice(h *RawSlice, units []cbs.Unit, packet *avcodec.Packet) error {
	if h.PictureHeaderInSliceHeaderFlag {
		d.picture = &h.PictureHeader
	}
	d.kind = h.NALUnitType
	isFirst := d.current == nil
	if isFirst {
		if err := d.startPicture(h); err != nil {
			return err
		}
	} else if d.header.RawPictureHeader != d.picture {
		return invalid("header of a picture")
	}
	s, err := newSlice(h, d.current.layout, d.header, &d.filters)
	if err != nil {
		return err
	}
	if isFirst {
		d.setProperties(units, packet)
		d.selectOutput(h)
	}
	if s.index = len(d.slices); isFirst || h.SliceType != sliceI {
		if err = d.findReferences(s, isFirst); err != nil {
			return err
		}
	} else {
		s.references = new(referenceLists)
	}
	if h.SliceType == sliceB {
		s.findSymmetric(d.header.order)
	}
	d.current.lists = append(d.current.lists, *s.references)
	for _, address := range s.addresses {
		d.current.owners[address] = uint16(s.index)
	}
	d.slices = append(d.slices, s)
	return nil
}

// isRandomAccess tells if decoding can start at the pictures with a type.
//
// Parameters:
//   - kind: the type of the unit.
func isRandomAccess(kind int) bool { return kind >= unitRefreshLeading && kind <= unitGradual }

// isRecovering tells if the decoder started at a point of random access, and the current picture can depend on pictures before it.
func (d *decoder) isRecovering() bool {
	return d.isStart && (d.kind == unitSkippedLead || d.recovery != recoveryEnd)
}

// findLayout returns the tables for the parameter sets of a picture.
//
// Parameters:
//   - startsSequence: true if the picture starts a coded sequence.
func (d *decoder) findLayout(startsSequence bool) (*layout, error) {
	pps := d.syntax.sets.pps[d.picture.PicParameterSetID]
	sps := d.syntax.sets.sps[pps.SeqParameterSetID]
	if startsSequence {
		d.usedSets = [len(d.usedSets)]*RawSPS{}
		d.buffer.last++
	}
	id := sps.SeqParameterSetID
	s := d.sequences[sps]
	if used := d.usedSets[id]; used != nil && used != sps {
		if !reflect.DeepEqual(used, sps) {
			return nil, invalid("change of a sequence parameter set")
		}
		s = d.sequences[used]
	} else {
		d.usedSets[id] = sps
	}
	if s == nil {
		var err error
		if s, err = newSequence(sps); err != nil {
			return nil, err
		}
		if len(d.sequences) > 2*len(d.usedSets) {
			clear(d.sequences)
		}
		d.sequences[sps] = s
	}
	if l := d.layouts[pps]; l != nil && l.sequence == s {
		return l, nil
	}
	l, err := newLayout(s, pps)
	if err != nil {
		return nil, err
	}
	if len(d.layouts) > 2*len(d.syntax.sets.pps) {
		clear(d.layouts)
	}
	d.layouts[pps] = l
	return l, nil
}

// startPicture prepares for the first slice of a picture.
//
// Parameters:
//   - h: the slice.
func (d *decoder) startPicture(h *RawSlice) error {
	if d.picture == nil {
		return invalid("header of a picture")
	}
	if isRefresh(d.kind) {
		d.isStart = true
	} else if isRandomAccess(d.kind) {
		d.isStart = d.starts
	}
	l, err := d.findLayout(isRandomAccess(d.kind) && d.isStart)
	if err != nil {
		return err
	}
	order := pictureOrder(d.picture, l.RawSPS, d.reference, isRandomAccess(d.kind) && d.isStart)
	if d.header, err = newHeader(d.picture, l, order); err != nil {
		return err
	}
	if d.picture.ExplicitScalingListEnabledFlag {
		d.header.scaling = d.scaling[d.picture.ScalingListAPSID&7]
	}
	if d.picture.LMCSEnabledFlag {
		if d.header.curves, err = newCurves(d.curves[d.picture.LMCSAPSID&3], l.depth); err != nil {
			return err
		}
	}
	if d.kind == unitGradual {
		first := int64(order) + int64(d.picture.RecoveryPOCCnt)
		if first > math.MaxInt32 {
			return invalid("position of the first correct picture")
		}
		if d.isStart {
			d.recovery = int32(first)
		}
	}
	if d.isStart && d.recovery <= order {
		d.recovery = recoveryEnd
	}
	if isRefresh(d.kind) {
		for _, p := range d.buffer.pictures {
			p.remove(keepNear | keepFar)
		}
	}
	isLeading := d.kind == unitDecodableLead || d.kind == unitSkippedLead
	if h.NuhTemporalIDPlus1 == 1 && !d.picture.NonRefPicFlag && !isLeading {
		d.reference = order
	}
	if d.buffer.find(order, -1, nil) != nil {
		return invalid("position of a picture")
	}
	p := d.newPicture(l)
	p.order, p.sequence, p.keep = order, d.buffer.last, keepNear
	if !d.isRecovering() && d.picture.PicOutputFlag {
		p.keep |= keepForOutput
	}
	d.current = p
	return nil
}

// pictureOrder calculates the position of a picture in the output sequence.
//
// Parameters:
//   - h: the header of the picture.
//   - sps: the sequence.
//   - reference: the position of the last picture that sets the high bits.
//   - startsSequence: true if the picture starts a coded sequence.
func pictureOrder(h *RawPictureHeader, sps *RawSPS, reference int32, startsSequence bool) int32 {
	size := int32(1) << uint(sps.pocBits())
	low := int32(h.PicOrderCntLsb)
	switch {
	case h.POCMsbCyclePresentFlag:
		return int32(h.POCMsbCycleVal)*size + low
	case startsSequence:
		return low
	}
	last := reference % size
	high := reference - last
	switch {
	case low < last && last-low >= size/2:
		high += size
	case low > last && low-last > size/2:
		high -= size
	}
	return high + low
}

// setProperties sets the information about the current picture for the user.
//
// Parameters:
//   - units: the units of the packet.
//   - packet: the packet of the picture.
func (d *decoder) setProperties(units []cbs.Unit, packet *avcodec.Packet) {
	for _, u := range units {
		if u.Type == unitMessages {
			d.readMessages(u.Data)
		}
	}
	l := d.current.layout
	d.headers.pps, d.headers.sps = l.pps, l.RawSPS
	d.headers.Describe(&d.parameters)
	d.parameters.Color.Transfer = d.messages.Transfer(d.parameters.Color.Transfer)
	d.parameters.BitsPerRawSample = l.depth
	f := &d.current.frame
	d.current.discard = packet.Discard
	f.PTS, f.Duration, f.Source = packet.PTS, packet.Duration, packet.Source()
	f.SampleAspect, f.Color, f.Crop = d.parameters.SampleAspect, d.parameters.Color, l.visible
	f.Key = d.kind >= unitRefreshLeading && d.kind <= unitCleanRandom
	f.Picture = avutil.PictureI
	if !f.Key && d.picture.InterSliceAllowedFlag {
		f.Picture = pictureType(units)
	}
	f.TopFieldFirst = d.structure == avcodec.StructureTopField
	f.Interlaced = f.TopFieldFirst || d.structure == avcodec.StructureBottomField
	d.messages.Attach(f)
}

// selectOutput finds the picture that the user gets with the current packet.
//
// Parameters:
//   - h: the first slice.
func (d *decoder) selectOutput(h *RawSlice) {
	l := d.current.layout
	limits := &l.DPBParams[l.MaxSublayersMinus1]
	if !isRefresh(d.kind) {
		d.buffer.hurry(d.header.order, limits.MaxDecPicBufferingMinus1+1)
	}
	d.shown = d.buffer.next(d.current, limits.MaxNumReorderPics, h.NoOutputOfPriorPicsFlag)
	if d.shown != nil {
		d.shown.jobs++ // This keeps the memory of the picture.
	}
}

// newPicture returns a picture with memory for the samples.
//
// Parameters:
//   - l: the format.
func (d *decoder) newPicture(l *layout) *picture {
	for _, p := range d.buffer.pictures {
		if p.keep == 0 && p.jobs == 0 {
			p.release()
			p.allocate(l)
			return p
		}
	}
	p := new(picture)
	d.buffer.pictures = append(d.buffer.pictures, p)
	p.allocate(l)
	return p
}

// startJob decodes the current picture. If the decoder has more than one thread, a different goroutine decodes it.
func (d *decoder) startJob() {
	j := &job{picture: d.current, header: d.header, slices: d.slices, uses: []*picture{d.current}, done: make(chan struct{})}
	for _, s := range d.slices {
		for i, list := range s.references.lists {
			for _, r := range list[:s.references.counts[i]] {
				j.uses = append(j.uses, r.picture)
			}
		}
	}
	for _, p := range j.uses {
		p.jobs++
	}
	for len(d.jobs) >= d.settings.threads {
		d.finishJob()
	}
	d.jobs = append(d.jobs, j)
	w := &worker{}
	if last := len(d.idle) - 1; last >= 0 {
		w, d.idle = d.idle[last], d.idle[:last]
	}
	j.worker = w
	if d.settings.threads > 1 {
		go w.run(j)
	} else {
		w.run(j)
	}
}

// finishJob waits for the oldest picture that a goroutine decodes.
func (d *decoder) finishJob() {
	j := d.jobs[0]
	d.jobs = d.jobs[1:]
	<-j.done
	d.idle = append(d.idle, j.worker)
	for _, p := range j.uses {
		p.jobs--
	}
}

// emit gives the selected pictures to the user.
//
// Parameters:
//   - lag: the number of the last packets for which the user does not get the pictures yet. Thus the goroutines can continue to
//     decode them.
//   - emit: refer to [avcodec.Decoder].
func (d *decoder) emit(lag int, emit func(*avutil.Frame) error) (err error) {
	for len(d.outputs) > 0 && d.outputs[0].packet+lag <= d.packets {
		o := d.outputs[0]
		d.outputs = d.outputs[1:]
		for len(d.jobs) > 0 && (o.job == nil || !o.job.isDone()) {
			d.finishJob()
		}
		if o.picture != nil {
			o.picture.jobs--
		}
		if o.job != nil && o.job.err != nil {
			err = errors.Join(err, o.job.err) // FFmpeg does not show the picture if the current one is damaged.
			continue
		}
		if o.picture == nil || o.picture.discard {
			continue
		}
		f := o.picture.frame
		f.PTS = d.times.Guess(f.PTS, o.time)
		f.SetBuffer(o.picture.buffer)
		if d.settings.crop {
			f.ApplyCrop(d.settings.unaligned)
		}
		if failed := emit(&f); failed != nil {
			f.Release()
			return failed
		}
		f.Release()
	}
	return err
}
