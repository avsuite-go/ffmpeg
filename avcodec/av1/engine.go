// An AV1 decoder that uses a device for the pictures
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

// Ported to Go from libavcodec/av1dec.c in FFmpeg 9.1.

package av1

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/cbs"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/engine"
)

// Engine makes the pixels of the pictures, for example on a graphics card.
type Engine = engine.Engine[EngineFormat, *EnginePicture]

// EngineFormat contains the properties of a picture that can need a new pool. The pointer changes only if the header changes.
type EngineFormat struct {
	Sequence      *RawSequenceHeader
	Width, Height int
	Grain         bool // The engine must add the film grain.
}

// EngineFrame is a picture that an [Engine] makes or uses as a reference. The lists have an element for each type of reference.
// Their first element is not used.
type EngineFrame struct {
	Frame      *avutil.Frame
	Header     *RawFrameHeader
	OrderHints [totalRefsPerFrame]int
	Backward   [totalRefsPerFrame]bool // The reference is after the picture in the display order.
	Motion     [totalRefsPerFrame]GlobalMotion
	Grain      *RawFilmGrainParams // The film grain, or nil.

	spatial int
	owners  int
}

// EnginePicture is the work for an [Engine].
type EnginePicture struct {
	*EngineFrame
	Format         EngineFormat
	References     [numRefFrames]*EngineFrame // The pictures that stay available. An element is nil if there is no picture.
	SkipReferences [2]int                     // The types of the references for the mode without other elements, or zeros.
	Tiles          [][]byte
}

// The errors of the decoder.
var (
	errNoSequence   = errors.New("there is no AV1 sequence header before the frame")
	errNoFrame      = errors.New("there is no AV1 frame header before the tiles")
	errNoReference  = errors.New("a reference of an AV1 frame does not exist")
	errIncomplete   = errors.New("an AV1 frame does not have all tiles")
	errLargeTiles   = fmt.Errorf("lists of AV1 tiles: %w", avutil.ErrUnsupported)
	usualFrameTypes = [...]avutil.PictureType{
		frameKey: avutil.PictureI, frameInter: avutil.PictureP, frameIntraOnly: avutil.PictureI, frameSwitch: avutil.PictureSP,
	}
)

// engineDecoder reads the headers of an AV1 stream and controls the references.
type engineDecoder struct {
	parameters avcodec.Parameters
	engine     engine.State[EngineFormat, *EnginePicture]
	syntax     syntax
	metadata   Information
	times      avcodec.TimeGuesser

	grain     bool // Add the film grain.
	allLayers bool // Show all spatial layers.
	point     int  // The operating point.
	skip      avcodec.Discard

	sequence *RawSequenceHeader
	layers   int // The layers in the operating point. The value is 0 if the stream has no layers.
	header   *RawFrameHeader
	current  *EnginePicture // The picture until it has all tiles. It is nil if the decoder ignores the frame.
	stored   [numRefFrames]*EngineFrame
}

// NewEngineDecoder makes a decoder that uses an engine for the pixels. The decoder closes the engine.
//
// Parameters:
//   - stream: the format of the stream.
//   - options: the options of the usual decoder.
//   - e: the engine.
func NewEngineDecoder(stream *avcodec.Parameters, options *avutil.Options, e Engine) (avcodec.Decoder, error) {
	d := &engineDecoder{
		parameters: *stream, metadata: NewInformation(stream), grain: options.AutoBool("filmgrain") != 0,
		allLayers: options.Bool("alllayers", false), point: max(options.Int("oppoint", -1, -1, maxOperatingPoints-1), 0),
		skip: avcodec.ReadDiscard(options, "skip_frame"),
	}
	d.engine.Engine, d.engine.Name = e, "AV1"
	data := stream.Extradata
	if len(data) > 0 && data[0]&0x80 != 0 {
		data = data[min(len(data), 4):] // These bytes are the start of the record in an MP4 file.
	}
	for u, err := range Units(data) {
		if err != nil || u.Type == SequenceHeader && d.readUnit(&u, nil, nil) != nil {
			break
		}
	}
	return d, nil
}

// Parameters implements [avcodec.Decoder].
func (d *engineDecoder) Parameters() *avcodec.Parameters { return &d.parameters }

// Close implements [avcodec.Closer].
func (d *engineDecoder) Close() {
	d.drop()
	for i := range d.stored {
		d.store(i, nil)
	}
	d.engine.Close()
}

// Decode implements [avcodec.Decoder].
func (d *engineDecoder) Decode(packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	if packet == nil {
		return nil
	}
	for u, err := range Units(packet.Data) {
		if err == nil {
			err = d.readUnit(&u, packet, emit)
		}
		if failed := d.engine.TakeError(); failed != nil {
			err = failed
		}
		if err != nil {
			d.drop()
			return err
		}
	}
	if d.current != nil { // The packet is not available after this function.
		for i, tile := range d.current.Tiles {
			d.current.Tiles[i] = bytes.Clone(tile)
		}
	}
	return nil
}

// drop removes the current picture.
func (d *engineDecoder) drop() {
	if d.current != nil {
		d.current.release()
	}
	d.header, d.current = nil, nil
}

// retain adds an owner. The result is the same picture. The picture can be nil.
func (f *EngineFrame) retain() *EngineFrame {
	if f != nil {
		f.owners++
	}
	return f
}

// release removes an owner. The last one also releases the frame. The picture can be nil.
func (f *EngineFrame) release() {
	if f == nil {
		return
	}
	if f.owners--; f.owners == 0 {
		f.Frame.Release()
	}
}

// store replaces a stored picture.
//
// Parameters:
//   - i: the index.
//   - f: the new picture, or nil.
func (d *engineDecoder) store(i int, f *EngineFrame) {
	f.retain()
	d.stored[i].release()
	d.stored[i] = f
}

// damaged returns an error for data that are not correct.
//
// Parameters:
//   - err: the cause.
func damaged(err error) error { return fmt.Errorf("%w: %w", avutil.ErrInvalidData, err) }

// readUnit reads a unit of the stream.
//
// Parameters:
//   - u: the unit.
//   - packet: the packet that contains the unit.
//   - emit: refer to [avcodec.Decoder].
func (d *engineDecoder) readUnit(u *Unit, packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	const hasLayers = 4 // A bit in the first byte.
	if u.Type != SequenceHeader && u.Type != TemporalDelimiter && u.Data[0]&hasLayers != 0 && d.layers != 0 &&
		(d.layers>>uint(u.Temporal)&1 == 0 || d.layers>>uint(8+u.Spatial)&1 == 0) {
		return nil
	}
	if u.Type == Metadata {
		return d.metadata.Read(u.Payload)
	}
	raw := cbs.Unit{Type: int(u.Type), Data: u.Data}
	if err := cbs.Try(func() { d.syntax.Read(cbs.NewReader(u.Data), &raw) }); err == cbs.ErrSkip {
		return nil
	} else if err != nil {
		return err
	}
	o := raw.Content.(*OBU)
	switch u.Type {
	case SequenceHeader:
		d.readSequence(o.SequenceHeader)
	case TemporalDelimiter:
		d.drop()
	case RedundantFrameHeader, FrameHeader, Frame:
		if u.Type == RedundantFrameHeader && d.header != nil {
			return nil
		}
		if err := d.startFrame(o.FrameHeader, u.Spatial, packet, emit); err != nil || u.Type != Frame {
			return err
		}
		return d.addTiles(o.TileGroup, packet, emit)
	case TileGroup:
		return d.addTiles(o.TileGroup, packet, emit)
	case TileList:
		return errLargeTiles
	}
	return nil
}

// readSequence uses a new sequence header.
//
// Parameters:
//   - s: the sequence header.
func (d *engineDecoder) readSequence(s *RawSequenceHeader) {
	d.drop()
	if d.sequence != nil && *d.sequence == *s {
		return
	}
	if d.sequence != nil {
		d.metadata.Forget()
	}
	d.sequence = s
	point := d.point
	if point > s.OperatingPointsCntMinus1 {
		point = 0
	}
	d.layers = s.OperatingPointIDC[point]
	format := s.sequence()
	format.Describe(&d.parameters)
	d.parameters.Width, d.parameters.Height = s.MaxFrameWidthMinus1+1, s.MaxFrameHeightMinus1+1
}

// isSkipped tells if the user does not want a frame.
//
// Parameters:
//   - h: the frame header.
func (d *engineDecoder) isSkipped(h *RawFrameHeader) bool {
	switch {
	case d.skip >= avcodec.DiscardNonKey:
		return h.FrameType != frameKey
	case d.skip >= avcodec.DiscardNonIntra:
		return !h.isIntra()
	}
	return d.skip >= avcodec.DiscardUnreferenced && h.RefreshFrameFlags == 0
}

// startFrame uses a frame header.
//
// Parameters:
//   - h: the header.
//   - spatial: the spatial layer of the frame.
//   - packet, emit: refer to readUnit.
func (d *engineDecoder) startFrame(h *RawFrameHeader, spatial int, packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	if d.header != nil {
		return damaged(errIncomplete)
	}
	if d.sequence == nil {
		return damaged(errNoSequence)
	}
	if h.ShowExistingFrame {
		return d.showStored(h, packet, emit)
	}
	d.header = h
	if d.isSkipped(h) {
		return nil
	}
	p := &EnginePicture{EngineFrame: &EngineFrame{Header: h, spatial: spatial, owners: 1}, References: d.stored}
	if err := d.describe(p); err != nil {
		return err
	}
	s := &d.parameters
	s.Width, s.Height = h.FrameWidthMinus1+1, h.FrameHeightMinus1+1
	if err := avutil.CheckImageSize(s.Width, s.Height); err != nil {
		return err
	}
	s.SampleAspect, _ = avutil.Reduce(
		int64(s.Height)*int64(h.RenderWidthMinus1+1), int64(s.Width)*int64(h.RenderHeightMinus1+1), math.MaxInt32)
	p.Format = EngineFormat{Sequence: d.sequence, Width: s.Width, Height: s.Height, Grain: d.grain && d.sequence.FilmGrainParamsPresent}
	format := d.sequence.sequence()
	if err := d.engine.Prepare(p.Format, s, format.PixelFormat(s.Color.Space == avutil.SpaceRGB)); err != nil {
		return err
	}
	p.Frame = d.engine.NewFrame()
	f := p.Frame
	f.Width, f.Height = s.Width, s.Height // The pool can have larger frames.
	f.Key, f.Picture, f.SampleAspect, f.Color = h.FrameType == frameKey, usualFrameTypes[h.FrameType], s.SampleAspect, s.Color
	d.current = p
	return nil
}

// describe calculates the values that are not in the header.
//
// Parameters:
//   - p: the picture.
func (d *engineDecoder) describe(p *EnginePicture) error {
	h := p.Header
	var before *[totalRefsPerFrame]GlobalMotion
	if !h.isIntra() {
		for i, index := range h.RefFrameIdx {
			r := d.stored[index]
			if r == nil {
				return damaged(errNoReference)
			}
			p.OrderHints[refFrameLast+i] = r.Header.OrderHint
			p.Backward[refFrameLast+i] = d.sequence.distance(r.Header.OrderHint, h.OrderHint) > 0
		}
		if h.PrimaryRefFrame != primaryRefNone {
			before = &d.stored[h.RefFrameIdx[h.PrimaryRefFrame]].Motion
		}
	}
	p.Motion = h.globalMotion(before)
	p.SkipReferences = h.skipReferences(d.sequence, &p.OrderHints)

	if grain := &h.FilmGrain; grain.ApplyGrain {
		p.Grain = grain
		if !grain.UpdateGrain { // The parameters are the same as those of a reference, but not the start of the random numbers.
			source := d.stored[grain.FilmGrainParamsRefIdx]
			if source == nil || source.Grain == nil {
				return damaged(errNoReference)
			}
			copied := *source.Grain
			copied.GrainSeed = grain.GrainSeed
			p.Grain = &copied
		}
	}
	return nil
}

// addTiles adds tiles to the current picture. If the picture is complete, the engine makes it.
//
// Parameters:
//   - g: the tiles.
//   - packet, emit: refer to readUnit.
func (d *engineDecoder) addTiles(g *RawTileGroup, packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	h, p := d.header, d.current
	if h == nil {
		return damaged(errNoFrame)
	}
	if p != nil {
		if len(p.Tiles) != g.TgStart {
			return damaged(errIncomplete)
		}
		finder := TileFinder{header: h}
		if err := finder.findTiles(g.Tiles, g, func(_, tile []byte) { p.Tiles = append(p.Tiles, tile) }); err != nil {
			return err
		}
	}
	if g.TgEnd < h.TileCols*h.TileRows-1 {
		return nil
	}
	defer d.drop()
	var frame *EngineFrame // It stays nil if the user does not want the frame.
	if p != nil {
		d.engine.Run(p)
		if err := d.engine.TakeError(); err != nil {
			return err
		}
		frame = p.EngineFrame
	}
	for i := range d.stored {
		if h.RefreshFrameFlags>>i&1 != 0 {
			d.store(i, frame)
		}
	}
	if !h.ShowFrame || frame == nil {
		return nil
	}
	return d.show(frame, packet, emit)
}

// showStored shows a stored picture. A key frame then also replaces all other stored pictures.
//
// Parameters:
//   - h: the header.
//   - packet, emit: refer to readUnit.
func (d *engineDecoder) showStored(h *RawFrameHeader, packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	f := d.stored[h.FrameToShowMapIdx]
	if f == nil {
		if d.skip > avcodec.DiscardDefault {
			return nil
		}
		return damaged(errNoReference)
	}
	if h.FrameType == frameKey {
		for i := range d.stored {
			d.store(i, f)
		}
	}
	return d.show(f, packet, emit)
}

// show gives a picture to the user.
//
// Parameters:
//   - p: the picture.
//   - packet, emit: refer to readUnit.
func (d *engineDecoder) show(p *EngineFrame, packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	metadata := d.metadata.Take()
	if last := bits.Len(uint(d.layers>>8)) - 1; packet.Discard || p.spatial < last && !d.allLayers {
		return nil
	}
	f := p.Frame.Share()
	defer f.Release()
	f.PTS, f.Duration = d.times.Guess(packet.PTS, packet.PTS), packet.Duration
	metadata.Attach(f)
	return emit(f)
}
