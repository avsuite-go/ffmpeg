// Video encoding with an NVIDIA graphics card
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

// Ported to Go from libavcodec/nvenc.c in FFmpeg 9.1.

// Package nvenc adds the encoders h264_nvenc, hevc_nvenc and av1_nvenc, which use the video engine of an NVIDIA graphics card.
// The frames can be in the memory of the card or in the memory of the program.
package nvenc

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/cuda"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/driver"
)

// mostRegistrations is the largest number of pictures in the memory of the card that an encoder knows at the same time.
const mostRegistrations = 64

// lambdaScale is the Lagrange factor for the quantizer 1.
const lambdaScale = 118

// surfaces has the format in the driver for each pixel format. The driver ignores the lowest bits of formats with more than
// 10 bits.
var surfaces = map[avutil.PixelFormat]driver.SurfaceFormat{
	avutil.PixelFormatYUV420P: driver.SurfaceYV12, avutil.PixelFormatNV12: driver.SurfaceNV12,
	avutil.PixelFormatP010LE: driver.SurfaceP010, avutil.PixelFormatP012LE: driver.SurfaceP010, avutil.PixelFormatP016LE: driver.SurfaceP010,
	avutil.PixelFormatNV16: driver.SurfaceNV16, avutil.PixelFormatP210LE: driver.SurfaceP210,
	avutil.PixelFormatP212LE: driver.SurfaceP210, avutil.PixelFormatP216LE: driver.SurfaceP210,
	avutil.PixelFormatYUV444P: driver.Surface444, avutil.PixelFormatGBRP: driver.Surface444,
	avutil.PixelFormatYUV444P10MSBLE: driver.Surface444P10, avutil.PixelFormatYUV444P12MSBLE: driver.Surface444P10,
	avutil.PixelFormatYUV444P16LE: driver.Surface444P10, avutil.PixelFormatGBRP10MSBLE: driver.Surface444P10,
	avutil.PixelFormatGBRP16LE: driver.Surface444P10,
	avutil.PixelFormatBGR0:     driver.SurfaceARGB, avutil.PixelFormatBGRA: driver.SurfaceARGB,
	avutil.PixelFormatRGB0: driver.SurfaceABGR, avutil.PixelFormatRGBA: driver.SurfaceABGR,
	avutil.PixelFormatX2RGB10LE: driver.SurfaceARGB10, avutil.PixelFormatX2BGR10LE: driver.SurfaceABGR10,
}

// support lists the formats of the frames in the order of FFmpeg.
var support = avcodec.VideoSupport{
	PixelFormats: []avutil.PixelFormat{
		avutil.PixelFormatYUV420P, avutil.PixelFormatNV12, avutil.PixelFormatP010LE, avutil.PixelFormatYUV444P, avutil.PixelFormatP012LE,
		avutil.PixelFormatP016LE, avutil.PixelFormatNV16, avutil.PixelFormatP210LE, avutil.PixelFormatP212LE, avutil.PixelFormatP216LE,
		avutil.PixelFormatYUV444P10MSBLE, avutil.PixelFormatYUV444P12MSBLE, avutil.PixelFormatYUV444P16LE,
		avutil.PixelFormatBGR0, avutil.PixelFormatBGRA, avutil.PixelFormatRGB0, avutil.PixelFormatRGBA,
		avutil.PixelFormatX2RGB10LE, avutil.PixelFormatX2BGR10LE,
		avutil.PixelFormatGBRP, avutil.PixelFormatGBRP10MSBLE, avutil.PixelFormatGBRP16LE, avutil.PixelFormatCUDA,
	},
	Ranges: []avutil.ColorRange{avutil.RangeLimited, avutil.RangeFull},
}

func init() {
	for _, c := range []codec{h264{}, hevc{}, av1{}} {
		f := c.format()
		avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
			Descriptor: avcodec.Descriptor{
				Name: f.name + "_nvenc", LongName: "NVIDIA NVENC " + f.longName + " encoder", Type: avcodec.Video, ID: f.id,
				Devices: []avcodec.DeviceSupport{{Type: cuda.TypeName, Format: avutil.PixelFormatCUDA}},
				Options: slices.Concat(commonOptions, f.options),
			},
			VideoSupport: support,
			New: func(frames *avcodec.Parameters, o *avutil.Options) (avcodec.Encoder, error) {
				return newEncoder(c, frames, o)
			},
		})
	}
}

// pictureFormat describes the pixels that the encoder gets.
type pictureFormat struct {
	pixels    avutil.PixelFormat
	depth     int  // The number of bits of a sample for the encoder: 8 or 10.
	packedRGB bool // The encoder converts the pixels to YUV.
	chroma    int  // The number of the chroma format in the standards: 1 for 4:2:0, 2 for 4:2:2 and 3 for 4:4:4.
}

// newPictureFormat examines a pixel format.
//
// Parameters:
//   - f: the pixel format.
//   - rgb: the option "rgb_mode".
func newPictureFormat(f avutil.PixelFormat, rgb int) (p pictureFormat, err error) {
	if surfaces[f] == 0 {
		return p, fmt.Errorf("the pixel format %s: %w", f, avutil.ErrUnsupported)
	}
	d := f.Descriptor()
	p = pictureFormat{pixels: f, depth: 8, packedRGB: d.Flags&avutil.PixelRGB != 0 && d.Planes() == 1, chroma: 3}
	if d.Component[0].Depth > 8 {
		p.depth = 10
	}
	switch {
	case p.packedRGB && rgb == rgbDisabled:
		return p, errors.New("Packed RGB input, but RGB support is disabled.")
	case p.packedRGB && rgb != rgbAs444, d.ChromaShiftY == 1:
		p.chroma = 1
	case d.ChromaShiftX == 1:
		p.chroma = 2
	}
	return p, nil
}

// surface is the memory for one picture: its pixels and its coded data.
type surface struct {
	input  driver.Input // It is zero if the pictures come from the memory of the card.
	output driver.Output

	frame  *avutil.Frame // The frame in the memory of the card that the encoder reads now, or nil.
	origin *registration // The registration of the frame.
}

// registration is a picture in the memory of the card that the encoder knows.
type registration struct {
	key    registrationKey
	id     driver.Registration
	users  int          // The number of surfaces that use the picture.
	input  driver.Input // It is valid while there are users.
	format driver.SurfaceFormat
}

// registrationKey identifies a picture in the memory of the card.
type registrationKey struct {
	address              driver.Pointer
	pitch, width, height int
}

// encoder is an encoder on the card. It implements [avcodec.Encoder] and [avcodec.Closer].
type encoder struct {
	codec
	limits     *limits
	options    options
	warnings   func(string)
	parameters avcodec.Parameters
	picture    pictureFormat

	device  *avutil.Device
	pool    *avutil.SurfacePool // The origin of the frames, or nil if they are in the memory of the program.
	card    *cuda.Device
	session driver.Session

	config   *driver.EncodeConfig
	settings *driver.EncodeSettings

	// Each surface is in one of these queues, or in none while a function uses it.
	unused, pending, ready []*surface
	registrations          []*registration

	durations    []int64 // The duration of each frame in the encoder. The tag of a picture is the index.
	nextDuration int
	number       uint32  // The number of frames that the encoder got.
	times        []int64 // The presentation times of the frames that have no decoding time yet.
	packets      int     // The number of packets.
	firstDelay   int64   // The difference between the first presentation time and the first decoding time.
}

// newEncoder makes an encoder.
//
// Parameters:
//   - c: the codec.
//   - frames: the format of the frames.
//   - o: the options of the user.
func newEncoder(c codec, frames *avcodec.Parameters, o *avutil.Options) (created avcodec.Encoder, err error) {
	e := &encoder{codec: c, limits: c.format().limits, parameters: *frames}
	e.warnings = func(text string) { o.Warnings = append(o.Warnings, text) }
	if e.options, err = readOptions(o, e.limits); err != nil {
		return nil, err
	}
	pixels := frames.PixelFormat
	if pixels == avutil.PixelFormatCUDA {
		if frames.Pool == nil {
			return nil, errors.New("the frames are in the memory of a card, but they have no pool")
		}
		pixels = frames.Pool.Contents
	}
	if e.picture, err = newPictureFormat(pixels, e.options.rgb); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			e.Close()
		}
	}()
	if frames.PixelFormat == avutil.PixelFormatCUDA {
		e.pool = frames.Pool.Retain()
	}
	if err := e.connect(frames.Device); err != nil {
		return nil, err
	}
	return e, e.card.Do(e.start)
}

// connect finds a card that can encode the stream, and opens a session.
//
// Parameters:
//   - device: the device of the program, or nil. If it is nil, the option "gpu" selects the card.
func (e *encoder) connect(device *avutil.Device) error {
	if device != nil {
		return e.useDevice(device.Retain())
	}
	kind, err := avutil.DeviceTypeByName(cuda.TypeName)
	if err != nil {
		return err
	}
	var failure error // The error of the last card.
	for i := max(e.options.card, 0); ; i++ {
		device, err := kind.OpenDevice(strconv.Itoa(i), nil)
		if err != nil {
			return cmp.Or(failure, err) // There are no more cards.
		}
		if failure = e.useDevice(device); failure == nil || e.options.card != anyCard {
			return failure
		}
	}
}

// useDevice opens a session on a device, and examines the abilities of the card.
//
// Parameters:
//   - device: the device. The encoder becomes an owner. After an error, the function releases the device.
func (e *encoder) useDevice(device *avutil.Device) (err error) {
	card, isCard := device.Driver.(*cuda.Device)
	if !isCard {
		device.Release()
		return fmt.Errorf("a device of type %s: %w", device.Type.Name, avutil.ErrUnsupported)
	}
	e.device, e.card = device, card
	defer func() {
		if err != nil {
			e.disconnect()
		}
	}()
	encoding, err := card.Encoding()
	if err != nil {
		return err
	}
	return card.Do(func() (err error) {
		if e.session, err = encoding.OpenSession(card.Context); err != nil {
			return err
		}
		return e.checkCard()
	})
}

// disconnect closes the session and the device.
func (e *encoder) disconnect() {
	if e.session != nil {
		e.card.Do(e.session.Close)
		e.session = nil
	}
	if e.device != nil {
		e.device.Release()
		e.device, e.card = nil, nil
	}
}

// start configures the encoder and allocates its memory. The context of the card is active.
func (e *encoder) start() error {
	if err := e.configure(); err != nil {
		return err
	}
	if err := e.session.Start(e.settings); err != nil {
		return err
	}
	for range e.options.surfaces {
		s := &surface{}
		e.unused = append(e.unused, s) // Before the calls, so that Close releases a part of the memory after an error.
		var err error
		if e.pool == nil {
			s.input, err = e.session.NewInput(e.parameters.Width, e.parameters.Height, surfaces[e.picture.pixels])
			if err != nil {
				return err
			}
		}
		if s.output, err = e.session.NewOutput(); err != nil {
			return err
		}
	}

	p, r := &e.parameters, &e.config.Rate
	p.ID, p.Tag, p.Device, p.Pool, p.PixelFormat = e.format().id, 0, nil, nil, e.picture.pixels
	p.BitRate, p.VideoDelay = 0, 0
	if e.config.Interval > 1 {
		p.VideoDelay = 2
	}
	if r.Average > 0 {
		p.BitRate = int64(r.Average)
	}
	p.SideData.Set(avcodec.SideCPBProperties, avcodec.PackSideData(avcodec.CodedPicture{
		MaxRate: int64(r.Maximum), AverageRate: p.BitRate, BufferSize: int64(r.BufferSize), Delay: math.MaxUint64,
	}))
	if e.options.flags.Has(avcodec.FlagGlobalHeader) {
		header, err := e.session.Header()
		if err != nil {
			return err
		}
		p.Extradata = header
	}
	return nil
}

// Parameters implements [avcodec.Encoder].
func (e *encoder) Parameters() *avcodec.Parameters { return &e.parameters }

// Close implements [avcodec.Closer].
func (e *encoder) Close() {
	if e.session != nil {
		e.card.Do(func() error {
			e.release()
			return nil
		})
	}
	e.disconnect()
	if e.pool != nil {
		e.pool.Release()
		e.pool = nil
	}
}

// release stops the encoder and releases its memory. It ignores errors, because the session closes after it.
func (e *encoder) release() {
	all := slices.Concat(e.unused, e.pending, e.ready)
	if e.number > 0 {
		e.session.Encode(&driver.Source{Flags: driver.SourceEnd})
	}
	for _, r := range e.registrations {
		if r.users > 0 {
			e.session.UnmapInput(r.input)
		}
		e.session.Unregister(r.id)
	}
	for _, s := range all {
		if s.input != 0 {
			e.session.FreeInput(s.input)
		}
		if s.output != 0 {
			e.session.FreeOutput(s.output)
		}
		if s.frame != nil {
			s.frame.Release()
		}
	}
	e.unused, e.pending, e.ready, e.registrations = nil, nil, nil, nil
}

// Encode implements [avcodec.Encoder].
func (e *encoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	if frame == nil {
		if err := e.send(&driver.Source{Flags: driver.SourceEnd}); err != nil {
			return err
		}
		return e.receive(0, emit)
	}
	if len(e.unused) == 0 {
		return errors.New("the encoder has no memory for a picture. Increase the option surfaces")
	}
	if err := e.encodeFrame(frame); err != nil {
		return err
	}
	return e.receive(e.options.delay-1, emit)
}

// send gives a picture to the encoder.
//
// Parameters:
//   - source: the picture.
func (e *encoder) send(source *driver.Source) error {
	return e.card.Do(func() error {
		complete, err := e.session.Encode(source)
		if complete {
			e.ready, e.pending = append(e.ready, e.pending...), nil
		}
		return err
	})
}

// receive gives the coded pictures to the receiver. It waits for the encoder if necessary.
//
// Parameters:
//   - keep: the number of pictures that can stay in the encoder, so that it operates at the same time as the program.
//   - emit: the receiver.
func (e *encoder) receive(keep int, emit func(*avcodec.Packet) error) error {
	for len(e.ready) > 0 && len(e.ready)+len(e.pending) > keep {
		s := e.ready[0]
		p := &avcodec.Packet{}
		err := e.card.Do(func() error {
			if err := e.session.Read(s.output, func(c *driver.Coded, data []byte) error { return e.fillPacket(p, c, data) }); err != nil {
				return err
			}
			return e.releaseFrame(s)
		})
		if err != nil {
			p.Release()
			return err
		}
		e.ready, e.unused = e.ready[1:], append(e.unused, s)
		err = emit(p)
		p.Release()
		if err != nil {
			return err
		}
	}
	return nil
}

// fillPacket makes a packet from a coded picture.
//
// Parameters:
//   - p: the packet.
//   - c: describes the picture.
//   - data: the picture. It is in the memory of the driver.
func (e *encoder) fillPacket(p *avcodec.Packet, c *driver.Coded, data []byte) error {
	p.Allocate(len(data))
	copy(p.Data, data)
	stats := avcodec.QualityStats{Lambda: (int(c.Quantizer) - 1) * lambdaScale}
	switch c.Type {
	case driver.CodedKey, driver.CodedI:
		p.Key, stats.Picture = c.Type == driver.CodedKey, avutil.PictureI
	case driver.CodedP:
		stats.Picture = avutil.PictureP
	case driver.CodedB:
		stats.Picture = avutil.PictureB
	case driver.CodedBI:
		stats.Picture = avutil.PictureBI
	default:
		return fmt.Errorf("the encoder made a picture of the type %d, which is not known", c.Type)
	}
	p.SideData.Set(avcodec.SideQualityStats, stats.Pack())
	p.PTS, p.DTS = c.Time, e.decodingTime(c.Time)
	if c.Tag < uint64(len(e.durations)) {
		p.Duration = e.durations[c.Tag]
	}
	return nil
}

// decodingTime returns the decoding time of the next packet.
//
// Parameters:
//   - time: the presentation time of the packet.
func (e *encoder) decodingTime(time int64) int64 {
	if e.format().inOrder {
		return time
	}
	// This can be more than necessary, because the driver does not tell the real delay.
	delay := max(int(e.config.Interval)-1, 0)
	number := e.packets
	e.packets++
	if number >= delay {
		if len(e.times) == 0 {
			return avutil.NoTimestamp
		}
		first := e.times[0]
		e.times = e.times[1:]
		return first
	}
	if e.firstDelay == 0 {
		rate := e.parameters.FrameRate
		switch {
		case len(e.times) > delay:
			e.firstDelay = e.times[delay] - e.times[0]
		case rate.Num > 0 && rate.Den > 0:
			e.firstDelay = avutil.RescaleTime(int64(delay), rate.Inverse(), e.parameters.TimeBase)
		case len(e.times) > 1:
			e.firstDelay = int64(delay) * (e.times[1] - e.times[0])
		default:
			e.firstDelay = int64(delay)
		}
	}
	return e.times[0] - e.firstDelay*int64(delay-number)/int64(delay)
}

// releaseFrame ends the use of a frame in the memory of the card.
//
// Parameters:
//   - s: the surface that uses the frame.
func (e *encoder) releaseFrame(s *surface) error {
	if s.frame == nil {
		return nil
	}
	s.frame.Release()
	s.frame = nil
	if s.origin.users--; s.origin.users > 0 {
		return nil
	}
	return e.session.UnmapInput(s.origin.input)
}

// encodeFrame sends a frame to the encoder.
//
// Parameters:
//   - frame: the frame.
func (e *encoder) encodeFrame(frame *avutil.Frame) error {
	s := e.unused[0]
	source := &driver.Source{Output: s.output, Number: e.number, Time: frame.PTS, Tag: uint64(e.nextDuration), Structure: driver.SourceFrame}
	err := e.card.Do(func() error {
		if e.pool != nil {
			return e.useFrame(frame, s, source)
		}
		return e.copyFrame(frame, s, source)
	})
	if err != nil {
		return err
	}
	e.unused, e.pending = e.unused[1:], append(e.pending, s)
	e.number++
	e.durations[e.nextDuration] = frame.Duration
	e.nextDuration = (e.nextDuration + 1) % len(e.durations)

	if e.options.flags.Has(avcodec.FlagFieldTransform) {
		source.Structure = driver.SourceBottomFirst
		if frame.TopFieldFirst {
			source.Structure = driver.SourceTopFirst
		}
	}
	if frame.Picture == avutil.PictureI && e.options.forcedKey >= 0 {
		source.Flags = driver.SourceForceIntra
		if e.options.forcedKey > 0 {
			source.Flags = driver.SourceForceKey
		}
	}
	m := e.newMetadata(frame)
	defer m.release()
	e.describe(e, frame, source, m)
	if err := e.send(source); err != nil {
		return err
	}
	if !e.format().inOrder {
		e.times = append(e.times, frame.PTS)
	}
	return nil
}

// useFrame gives the encoder access to a frame in the memory of the card.
//
// Parameters:
//   - frame: the frame.
//   - s: the surface for the coded picture.
//   - source: the description of the picture to complete.
func (e *encoder) useFrame(frame *avutil.Frame, s *surface, source *driver.Source) error {
	image, inDevice := cuda.ImageOf(frame)
	if !inDevice || frame.Pool().Device.Driver != avutil.DeviceDriver(e.card) || frame.Pool().Contents != e.picture.pixels {
		return errors.New("the frame is not in the memory of the card of the encoder")
	}
	r, err := e.register(registrationKey{image.Planes[0], image.Linesize[0], frame.Pool().Width, frame.Pool().Height})
	if err != nil {
		return err
	}
	if r.users == 0 {
		if r.input, r.format, err = e.session.MapInput(r.id); err != nil {
			return err
		}
	}
	r.users++
	s.frame, s.origin = frame.Share(), r
	source.Input, source.Format, source.Pitch = r.input, r.format, uint32(image.Linesize[0])
	return nil
}

// register finds the registration of a picture, or makes it.
//
// Parameters:
//   - key: the picture.
func (e *encoder) register(key registrationKey) (*registration, error) {
	if i := slices.IndexFunc(e.registrations, func(r *registration) bool { return r.key == key }); i >= 0 {
		return e.registrations[i], nil
	}
	if len(e.registrations) >= mostRegistrations {
		oldest := slices.IndexFunc(e.registrations, func(r *registration) bool { return r.users == 0 })
		if oldest < 0 {
			return nil, errors.New("Too many registered CUDA frames")
		}
		if err := e.session.Unregister(e.registrations[oldest].id); err != nil {
			return nil, err
		}
		e.registrations = slices.Delete(e.registrations, oldest, oldest+1)
	}
	id, err := e.session.Register(key.address, key.width, key.height, key.pitch, surfaces[e.picture.pixels])
	if err != nil {
		return nil, err
	}
	r := &registration{key: key, id: id}
	e.registrations = append(e.registrations, r)
	return r, nil
}

// copyFrame copies a frame from the memory of the program to the encoder.
//
// Parameters:
//   - frame: the frame.
//   - s: the surface.
//   - source: the description of the picture to complete.
func (e *encoder) copyFrame(frame *avutil.Frame, s *surface, source *driver.Source) error {
	p := &e.parameters
	if frame.PixelFormat != e.picture.pixels || frame.Width != p.Width || frame.Height != p.Height {
		return fmt.Errorf("change of the frame format: %w", avutil.ErrUnsupported)
	}
	source.Input, source.Format = s.input, surfaces[e.picture.pixels]
	source.Width, source.Height = uint32(p.Width), uint32(p.Height)
	return e.session.Write(s.input, func(data unsafe.Pointer, pitch int) error {
		source.Pitch = uint32(pitch)
		return copyPlanes(data, pitch, frame)
	})
}

// copyPlanes copies the planes of a frame to one block of memory.
//
// Parameters:
//   - data: the block.
//   - pitch: the number of bytes from one row of the first plane to the next.
//   - frame: the frame.
func copyPlanes(data unsafe.Pointer, pitch int, frame *avutil.Frame) error {
	format, info := frame.PixelFormat, frame.PixelFormat.Descriptor()
	widths, err := avutil.ImageLinesizes(format, frame.Width)
	if err != nil {
		return err
	}
	strides := [4]int{pitch, pitch, pitch, pitch}
	if format == avutil.PixelFormatYUV420P {
		strides[1], strides[2] = pitch/2, pitch/2
	}
	offsets, size := cuda.PlacePlanes(format, frame.Height, strides)
	block := unsafe.Slice((*byte)(data), size)
	for i := range info.Planes() {
		avutil.CopyRows(block[offsets[i]:], frame.Data[i], strides[i], frame.Linesize[i], widths[i], info.PlaneHeight(i, frame.Height))
	}
	return nil
}
