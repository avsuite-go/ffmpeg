// Decoding with an NVIDIA graphics card
// Copyright (c) 2016 Timo Rothenpieler <timo@rothenpieler.org>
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

// Ported to Go from libavcodec/cuviddec.c in FFmpeg 9.1.

// Package cuvid adds decoders that use the video engine of an NVIDIA graphics card. The parser of the driver reads the
// streams.
//
// Each decoder is available with its name, such as "h264_cuvid", and as an accelerator for the devices of the type "cuda".
// The frames stay in the memory of the card.
package cuvid

import (
	"errors"
	"fmt"
	"strings"

	"github.com/avsuite-go/ffmpeg/avcodec"
	_ "github.com/avsuite-go/ffmpeg/avcodec/bsf" // The filters that make start codes.
	_ "github.com/avsuite-go/ffmpeg/avcodec/vpx" // The filter that divides superframes.
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/cuda"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/driver"
)

// format is a codec that the card can decode.
type format struct {
	name   string // The name for the decoder without its suffix.
	id     avcodec.ID
	codec  driver.Codec
	filter string // The bitstream filter for the packets, or empty.
}

func init() {
	for _, f := range []format{
		{"av1", avcodec.AV1, driver.AV1, ""},
		{"h264", avcodec.H264, driver.H264, "h264_mp4toannexb"},
		{"hevc", avcodec.HEVC, driver.HEVC, "hevc_mp4toannexb"},
		{"mjpeg", avcodec.MJPEG, driver.JPEG, ""},
		{"mpeg1", avcodec.MPEG1Video, driver.MPEG1, ""},
		{"mpeg2", avcodec.MPEG2Video, driver.MPEG2, ""},
		{"mpeg4", avcodec.MPEG4, driver.MPEG4, ""},
		{"vc1", avcodec.VC1, driver.VC1, ""},
		{"vp8", avcodec.VP8, driver.VP8, ""},
		{"vp9", avcodec.VP9, driver.VP9, "vp9_superframe_split"},
	} {
		d := avcodec.Descriptor{
			Name: f.name + "_cuvid", LongName: "Nvidia CUVID " + strings.ToUpper(f.name) + " decoder", ID: f.id, Type: avcodec.Video,
			Devices: []avcodec.DeviceSupport{{Type: cuda.TypeName, Format: avutil.PixelFormatCUDA}},
			Options: []string{"deint", "gpu", "surfaces", "drop_second_field", "crop", "resize", "flags"},
		}
		avcodec.RegisterDecoder(&avcodec.DecoderDescriptor{Descriptor: d, New: f.open})
		d.Name = f.name + "_nvdec"
		avcodec.RegisterAccelerator(&avcodec.DecoderDescriptor{Descriptor: d, New: f.open})
	}
}

// displayDelay is the number of pictures that the parser keeps, so that the card can decode several pictures at the same
// time. NVIDIA recommends 2 to 4.
const displayDelay = 4

// padding is the number of zeros after each packet, the same as in FFmpeg.
const padding = 64

// clock is the time base of the parser.
var clock = avutil.Rational{Num: 1, Den: 10_000_000}

// settings contains the options of the user.
type settings struct {
	deinterlace     driver.Deinterlace
	card            string
	surfaces        int
	dropSecondField bool
	crop            avutil.Crop
	width, height   int // The size of the output, or zero to keep the size.
	lowDelay        bool
}

// readSettings reads the options.
//
// Parameters:
//   - o: the options.
func readSettings(o *avutil.Options) settings {
	s := settings{
		deinterlace: driver.Deinterlace(o.NamedInt("deint", int(driver.Weave), int(driver.Weave), int(driver.Adaptive),
			map[string]int{"weave": int(driver.Weave), "bob": int(driver.Bob), "adaptive": int(driver.Adaptive)})),
		card:            o.String("gpu", ""),
		surfaces:        o.Int("surfaces", -1, -1, 1<<16),
		dropSecondField: o.Bool("drop_second_field", false),
		lowDelay:        avcodec.ReadFlags(o).Has(avcodec.FlagLowDelay),
	}
	if s.surfaces < 0 {
		s.surfaces = displayDelay + 1
	}
	s.crop = avutil.Option(o, "crop", avutil.Crop{}, func(text string) (c avutil.Crop, err error) {
		if _, err = fmt.Sscanf(text, "%dx%dx%dx%d", &c.Top, &c.Bottom, &c.Left, &c.Right); err != nil || min(c.Top, c.Bottom, c.Left, c.Right) < 0 {
			return c, fmt.Errorf("%q does not have the form (top)x(bottom)x(left)x(right)", text)
		}
		return c, nil
	})
	size := avutil.Option(o, "resize", [2]int{}, func(text string) (size [2]int, err error) {
		if _, err = fmt.Sscanf(text, "%dx%d", &size[0], &size[1]); err != nil || min(size[0], size[1]) <= 0 {
			return size, fmt.Errorf("%q does not have the form (width)x(height)", text)
		}
		return size, nil
	})
	s.width, s.height = size[0], size[1]
	return s
}

// decoder is a decoder on the card. The driver calls its methods Start, Decode and Show while the method parse operates.
type decoder struct {
	*events
	filter avcodec.BitstreamFilter // It is nil if the packets need no change.
	buffer []byte                  // The packet with zeros after it.
}

// events receives the pictures from the parser of the driver, and makes frames. It implements [driver.ParserEvents].
type events struct {
	settings
	output avcodec.Parameters // The format of the frames.
	base   avutil.Rational    // The time base of the packets.
	timed  bool               // The packets have times.
	hidden map[int64]bool     // The times of the packets whose pictures must not be shown.

	repeats *repeats // It is nil if the codec is not VP9.

	device *avutil.Device
	card   *cuda.Device
	video  driver.Video
	parser driver.Parser

	stream  driver.VideoFormat // The format for which the decoder was made.
	session driver.Decoder     // It is zero before the first picture.
	target  [2]int             // The size of the pictures from the driver, which is even.
	method  driver.Deinterlace // The method for the stream.
	pool    *avutil.SurfacePool
	isIntra []bool // For each surface.

	lastField int64 // The time of the last second field.
	ready     []*avutil.Frame
	err       error // The error of a callback. The driver does not return it.
}

// open makes a decoder.
//
// Parameters:
//   - stream: the format of the stream.
//   - options: the options of the user.
func (f format) open(stream *avcodec.Parameters, options *avutil.Options) (created avcodec.Decoder, err error) {
	e := &events{settings: readSettings(options), output: *stream, base: stream.TimeBase, lastField: avutil.NoTimestamp, hidden: map[int64]bool{}}
	if err := options.Err(); err != nil {
		return nil, err
	}
	if f.id == avcodec.VP9 {
		e.repeats = &repeats{}
		e.repeats.reset()
	}
	d := &decoder{events: e}
	header := stream.Extradata
	if f.filter != "" {
		packets := avcodec.BitstreamFormat{Parameters: *stream, TimeBase: stream.TimeBase}
		if d.filter, err = avcodec.NewBitstreamFilter(f.filter, &packets, nil); err != nil {
			return nil, err
		}
		header = packets.Extradata
	}
	if f.id == avcodec.AV1 && len(header) >= 4 && header[0]&0x80 != 0 {
		header = header[4:] // The parser needs the units after the configuration record.
	}
	if e.device = stream.Device.Retain(); e.device == nil {
		kind, err := avutil.DeviceTypeByName(cuda.TypeName)
		if err != nil {
			return nil, err
		}
		if e.device, err = kind.OpenDevice(e.settings.card, nil); err != nil {
			return nil, err
		}
	}
	defer func() {
		if err != nil {
			d.Close()
		}
	}()
	card, ok := e.device.Driver.(*cuda.Device)
	if !ok {
		return nil, fmt.Errorf("a device of type %s: %w", e.device.Type.Name, avutil.ErrUnsupported)
	}
	e.card, e.video = card, card.Video
	e.output.PixelFormat, e.output.Device = avutil.PixelFormatCUDA, nil

	return d, card.Do(func() error {
		if err := e.checkStream(f.codec, stream); err != nil {
			return err
		}
		delay := displayDelay
		if e.lowDelay {
			delay = 0
		}
		var err error
		if e.parser, err = e.video.NewParser(f.codec, delay, header, e); err != nil {
			return err
		}
		if len(header) == 0 {
			return nil
		}
		return e.parse(header, 0, 0)
	})
}

// checkStream finds out if the card can decode a stream before its first packet.
//
// Parameters:
//   - codec: the codec.
//   - stream: the format from the file.
func (e *events) checkStream(codec driver.Codec, stream *avcodec.Parameters) error {
	chroma, depth := driver.Chroma420, 8
	if info := stream.PixelFormat.Descriptor(); info.Components > 0 {
		depth = info.Component[0].Depth
		switch {
		case info.Components > 1 && info.ChromaShiftX == 0 && info.ChromaShiftY == 0:
			chroma = driver.Chroma444
		case info.ChromaShiftX > 0 && info.ChromaShiftY == 0:
			chroma = driver.Chroma422
		}
	}
	width, height := stream.Width, stream.Height
	if width == 0 || height == 0 {
		width, height = 1280, 720
	}
	return e.check(codec, chroma, depth, width, height)
}

// check returns [avutil.ErrUnsupported] if the card cannot decode a format.
//
// Parameters:
//   - codec, chroma: the format.
//   - depth: the number of bits of a value.
//   - width, height: the size.
func (e *events) check(codec driver.Codec, chroma driver.Chroma, depth, width, height int) error {
	limits := &driver.Capabilities{Codec: codec, Chroma: chroma, Depth: uint32(depth - 8)}
	if chroma == driver.Monochrome {
		limits.Chroma = driver.Chroma420
	}
	if err := e.video.Query(limits); err != nil {
		return err
	}
	if limits.Supported == 0 {
		return fmt.Errorf("this graphics card and the codec with %d bits and this chroma format: %w", depth, avutil.ErrUnsupported)
	}
	if width < int(limits.MinWidth) || width > int(limits.MaxWidth) || height < int(limits.MinHeight) ||
		height > int(limits.MaxHeight) || width*height/256 > int(limits.MaxBlocks) {
		return fmt.Errorf("this graphics card and a picture of %dx%d (the limits are %dx%d and %dx%d): %w", width, height,
			limits.MinWidth, limits.MinHeight, limits.MaxWidth, limits.MaxHeight, avutil.ErrUnsupported)
	}
	return nil
}

// layouts gives the format of the pixels for each chroma format and depth.
var layouts = map[driver.Chroma]map[uint8]struct {
	pixels avutil.PixelFormat
	layout driver.Layout
}{
	driver.Chroma420: {
		0: {avutil.PixelFormatNV12, driver.Layout420With8},
		2: {avutil.PixelFormatP010LE, driver.Layout420With16},
		4: {avutil.PixelFormatP012LE, driver.Layout420With16},
	},
	driver.Chroma422: {
		0: {avutil.PixelFormatNV16, driver.Layout422With8},
		2: {avutil.PixelFormatP210LE, driver.Layout422With16},
		4: {avutil.PixelFormatP212LE, driver.Layout422With16},
	},
	driver.Chroma444: {
		0: {avutil.PixelFormatYUV444P, driver.Layout444With8},
		2: {avutil.PixelFormatYUV444P10MSBLE, driver.Layout444With16},
		4: {avutil.PixelFormatYUV444P12MSBLE, driver.Layout444With16},
	},
}

// Start implements [driver.ParserEvents].
func (e *events) Start(f *driver.VideoFormat) int {
	if e.err = e.start(f); e.err != nil {
		return 0
	}
	return len(e.isIntra)
}

// start makes a decoder on the card for a format, if the present one has a different format.
//
// Parameters:
//   - f: the format.
func (e *events) start(f *driver.VideoFormat) error {
	e.setProperties(f)
	if e.session != 0 && isSameSession(&e.stream, f) {
		return nil
	}
	if err := e.check(f.Codec, f.Chroma, int(f.LumaDepth)+8, int(f.CodedWidth), int(f.CodedHeight)); err != nil {
		return err
	}
	chroma := f.Chroma
	if chroma == driver.Monochrome {
		chroma = driver.Chroma420 // The second plane contains gray.
	}
	pixels, found := layouts[chroma][f.LumaDepth]
	if !found {
		return fmt.Errorf("video with %d bits: %w", f.LumaDepth+8, avutil.ErrUnsupported)
	}
	area := driver.Rectangle[int16]{
		Left: int16(int(f.Display.Left) + e.crop.Left), Top: int16(int(f.Display.Top) + e.crop.Top),
		Right: int16(int(f.Display.Right) - e.crop.Right), Bottom: int16(int(f.Display.Bottom) - e.crop.Bottom),
	}
	width, height := int(area.Right)-int(area.Left), int(area.Bottom)-int(area.Top)
	if width <= 0 || height <= 0 {
		return errors.New("the option crop removes the full picture")
	}
	if e.width > 0 {
		width, height = e.width, e.height
	}
	e.target = [2]int{(width + 1) &^ 1, (height + 1) &^ 1}
	if f.Chroma == driver.Chroma420 || f.Chroma == driver.Chroma422 {
		width, height = e.target[0], e.target[1]
	}

	e.method = e.deinterlace
	if f.Progressive != 0 {
		e.method = driver.Weave
	}
	if err := e.stop(); err != nil {
		return err
	}
	surfaces := max(e.surfaces, int(f.MinSurfaces)+3)
	var err error
	if e.session, err = e.video.NewDecoder(&driver.DecoderSettings{
		Width: f.CodedWidth, Height: f.CodedHeight, Codec: f.Codec, Chroma: f.Chroma, Depth: uint32(f.LumaDepth),
		Surfaces: uint32(surfaces), Outputs: 1, Flags: driver.UseVideoEngine, Display: area, Layout: pixels.layout,
		Deinterlace: e.method, TargetWidth: uint32(e.target[0]), TargetHeight: uint32(e.target[1]),
		Target: driver.Rectangle[int16]{Right: int16(e.target[0]), Bottom: int16(e.target[1])},
	}); err != nil {
		return err
	}
	e.stream, e.isIntra = *f, make([]bool, surfaces)
	e.output.Width, e.output.Height = width, height
	if r, _ := avutil.Reduce(int64(f.AspectX)*int64(height), int64(f.AspectY)*int64(width), 1<<30); r.Num > 0 && r.Den > 0 &&
		(r.Num != r.Den || e.output.SampleAspect.Num > 0) { // The parser also gives square pixels if the shape is not known.
		e.output.SampleAspect = r
	}
	e.pool, err = e.device.NewPool(avutil.SurfaceFormat{
		Format: avutil.PixelFormatCUDA, Contents: pixels.pixels, Width: width, Height: height,
	}, 0)
	return err
}

// isSameSession tells if a decoder on the card can continue with a new format.
//
// Parameters:
//   - a, b: the formats.
func isSameSession(a, b *driver.VideoFormat) bool {
	return a.Codec == b.Codec && a.Chroma == b.Chroma && a.LumaDepth == b.LumaDepth && a.CodedWidth == b.CodedWidth &&
		a.CodedHeight == b.CodedHeight && a.Display == b.Display && a.Progressive == b.Progressive && b.MinSurfaces <= a.MinSurfaces
}

// setProperties sets the properties of the frames that do not change the decoder on the card.
//
// Parameters:
//   - f: the format of the stream.
func (e *events) setProperties(f *driver.VideoFormat) {
	color := &e.output.Color
	if f.FullRange() {
		color.Range = avutil.RangeFull
	} else if color.Range == avutil.RangeUnknown {
		color.Range = avutil.RangeLimited
	}
	color.Override(avutil.Color{
		Primaries: avutil.KnownColor[avutil.ColorPrimaries](codeOrUnknown(f.Primaries)),
		Transfer:  avutil.KnownColor[avutil.ColorTransfer](codeOrUnknown(f.Transfer)),
		Space:     avutil.KnownColor[avutil.ColorSpace](codeOrUnknown(f.Matrix)),
	})
	if f.BitRate > 0 {
		e.output.BitRate = int64(f.BitRate)
	}
	if f.RateNumerator > 0 && f.RateDenominator > 0 {
		e.output.FrameRate = avutil.Rational{Num: int(f.RateNumerator), Den: int(f.RateDenominator)}
		if e.deinterlace != driver.Weave && f.Progressive == 0 && !e.dropSecondField {
			e.output.FrameRate.Num *= 2
		}
	}
}

// codeOrUnknown replaces the code 0 of the driver, which means that the stream has no information, with the code of ITU-T
// H.273 for this case.
//
// Parameters:
//   - code: the code.
func codeOrUnknown(code uint8) int {
	if code == 0 {
		return 2
	}
	return int(code)
}

// stop closes the decoder on the card.
func (e *events) stop() (err error) {
	if e.session != 0 {
		err = e.video.DeleteDecoder(e.session)
		e.session = 0
	}
	if e.repeats != nil {
		e.repeats.reset()
	}
	e.pool.Release()
	e.pool = nil
	return err
}

// Decode implements [driver.ParserEvents].
func (e *events) Decode(p *driver.Picture) bool {
	if e.err != nil || e.session == 0 || int(p.Index) < 0 || int(p.Index) >= len(e.isIntra) {
		return false
	}
	if p.Intra != 0 {
		e.isIntra[p.Index] = true
	}
	if e.err = e.video.Decode(e.session, p); e.err != nil {
		return false
	}
	if e.repeats != nil {
		e.repeats.last = int(p.Index)
	}
	return true
}

// Show implements [driver.ParserEvents]. It copies the picture immediately, because the parser can use the surface again after
// this method returns.
func (e *events) Show(s *driver.Shown) bool {
	if e.err != nil || e.session == 0 || int(s.Index) < 0 || int(s.Index) >= len(e.isIntra) {
		return false
	}
	if e.repeats != nil {
		defer func() { e.ready = append(e.ready, e.repeats.shown()...) }()
	}
	if e.timed && e.hidden[s.Time] {
		delete(e.hidden, s.Time)
		return true
	}
	fields := 1
	if e.method != driver.Weave && !e.dropSecondField {
		fields = 2
	}
	for field := range fields {
		var frame *avutil.Frame
		if frame, e.err = e.copyPicture(s, field); e.err != nil {
			return false
		}
		e.setTime(frame, s.Time, field == 1)
		frame.Key = field == 0 && e.isIntra[s.Index]
		e.ready = append(e.ready, frame)
	}
	e.isIntra[s.Index] = false
	return true
}

// copyPicture copies a decoded picture to a new frame on the card.
//
// Parameters:
//   - s: the picture.
//   - field: 1 to make the picture from the second field.
func (e *events) copyPicture(s *driver.Shown, field int) (frame *avutil.Frame, err error) {
	// The field Progressive of s is sometimes wrong, thus FFmpeg uses the value for the stream.
	how := &driver.Processing{Progressive: int32(e.stream.Progressive), SecondField: int32(field), TopFieldFirst: s.TopFieldFirst}
	address, pitch, err := e.video.Map(e.session, int(s.Index), how)
	if err != nil {
		return nil, err
	}
	defer func() {
		if unmapErr := e.video.Unmap(e.session, address); err == nil {
			err = unmapErr
		}
		if err != nil && frame != nil {
			frame.Release()
			frame = nil
		}
	}()
	if frame, err = e.pool.NewFrame(); err != nil {
		return nil, err
	}
	image, _ := cuda.ImageOf(frame)
	contents := e.pool.Contents
	widths, err := avutil.ImageLinesizes(contents, frame.Width)
	if err != nil {
		return frame, err
	}
	info := contents.Descriptor()
	row := 0
	for i := range info.Planes() {
		if err := e.card.CUDA.StartCopy(&driver.Copy{
			Source:      driver.Plane{Type: driver.DeviceMemory, Device: address, Y: uint64(row), Pitch: uint64(pitch)},
			Destination: driver.Plane{Type: driver.DeviceMemory, Device: image.Planes[i], Pitch: uint64(image.Linesize[i])},
			Width:       uint64(widths[i]), Height: uint64(info.PlaneHeight(i, frame.Height)),
		}); err != nil {
			return frame, err
		}
		row += info.PlaneHeight(i, e.target[1])
	}
	frame.SampleAspect, frame.Color = e.output.SampleAspect, e.output.Color
	frame.Interlaced = e.method == driver.Weave && e.stream.Progressive == 0
	frame.TopFieldFirst = frame.Interlaced && s.TopFieldFirst != 0
	if e.method == driver.Weave {
		frame.ExtraFields = int(max(s.RepeatFirstField, 0))
	}
	return frame, nil
}

// setTime sets the time of a frame.
//
// Parameters:
//   - frame: the frame.
//   - time: the time from the parser.
//   - isSecondField: true if the frame is the second one from the same picture.
func (e *events) setTime(frame *avutil.Frame, time int64, isSecondField bool) {
	if e.timed {
		frame.PTS = time
		if e.base.Num > 0 && e.base.Den > 0 {
			frame.PTS = avutil.RescaleTime(time, clock, e.base)
		}
		if isSecondField {
			first := frame.PTS
			if e.lastField != avutil.NoTimestamp {
				frame.PTS += (first - e.lastField) / 2
			} else if rate := e.output.FrameRate; rate.Num > 0 && rate.Den > 0 && e.base.Num > 0 {
				frame.PTS = avutil.AddTime(first, e.base, rate.Inverse())
			}
			e.lastField = first
		}
	}
	frame.Source = &avutil.FrameSource{PTS: frame.PTS, Position: -1}
}

// Parameters implements [avcodec.Decoder].
func (e *events) Parameters() *avcodec.Parameters { return &e.output }

// parse gives data to the parser and returns the error of the callbacks. The context of the device must be active.
//
// Parameters:
//   - data: the packet.
//   - flags: the properties of the packet.
//   - time: the time of the packet for the clock of the parser.
func (e *events) parse(data []byte, flags driver.PacketFlags, time int64) error {
	e.err = nil
	err := e.video.Parse(e.parser, data, flags, time)
	if e.err != nil {
		return e.err
	}
	return err
}

// Decode implements [avcodec.Decoder].
func (d *decoder) Decode(packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	if packet == nil {
		return d.send(nil, driver.EndOfStream, 0, emit)
	}
	send := func(p *avcodec.Packet) error {
		if len(p.Data) == 0 {
			return nil
		}
		if p.PTS == avutil.NoTimestamp {
			return d.send(p.Data, 0, 0, emit)
		}
		d.timed = true
		time := p.PTS
		if d.base.Num > 0 && d.base.Den > 0 {
			time = avutil.RescaleTime(time, d.base, clock)
		}
		if p.Discard {
			d.hidden[time] = true
		}
		return d.send(p.Data, driver.HasTime, time, emit)
	}
	if d.filter == nil {
		return send(packet)
	}
	own := packet.Share() // The filter changes its packet.
	defer own.Release()
	return d.filter.Filter(own, send)
}

// send gives data to the parser, and then gives the complete frames to a function.
//
// Parameters:
//   - data, flags, time: refer to parse.
//   - emit: gets the frames.
func (d *decoder) send(data []byte, flags driver.PacketFlags, time int64, emit func(*avutil.Frame) error) error {
	if len(data) > 0 {
		// The parser reads after the end of a packet.
		d.buffer = append(append(d.buffer[:0], data...), make([]byte, padding)...)
		data = d.buffer[:len(data)]
	}
	parse := d.parse
	if d.repeats != nil {
		parse = d.parseVP9
	}
	err := d.card.Do(func() error { return parse(data, flags, time) })
	frames := d.ready
	d.ready = nil
	var emitErr error
	for _, frame := range frames {
		if emitErr == nil {
			emitErr = emit(frame)
		}
		frame.Release()
	}
	if emitErr != nil {
		return emitErr
	}
	return err
}

// Close implements [avcodec.Closer].
func (d *decoder) Close() {
	if d.card != nil {
		d.card.Do(func() error {
			if d.parser != 0 {
				d.video.DeleteParser(d.parser)
				d.parser = 0
			}
			return d.stop()
		})
	}
	if d.repeats != nil {
		d.ready = append(d.ready, d.repeats.flush()...)
	}
	for _, frame := range d.ready {
		frame.Release()
	}
	d.ready = nil
	d.device.Release()
	d.device = nil
}
