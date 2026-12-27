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

package browser

import (
	"errors"
	"fmt"
	"math"
	"syscall/js"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/av1"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// encoderCodec has the properties of a codec that are different for each encoder.
type encoderCodec struct {
	id               avcodec.ID
	name             func(stream *avcodec.Parameters, profile string) (string, error) // Returns the name for the browser.
	property         string                                                           // The name of the object with the options of the codec.
	hasStartCodes    bool                                                             // The packets can have start codes.
	largestQuantizer int                                                              // The largest quantizer.
}

func init() {
	for _, c := range []encoderCodec{
		{avcodec.H264, h264Name, "avc", true, 51},
		{avcodec.HEVC, onlyMain(hevcName), "hevc", true, 51},
		{avcodec.VP9, onlyMain(vp9Name), "vp9", false, 63},
		{avcodec.AV1, onlyMain(av1Name), "av1", false, 63},
	} {
		avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
			Descriptor: avcodec.Descriptor{
				Name: string(c.id) + "_webcodecs", LongName: "WebCodecs encoder for " + string(c.id), ID: c.id, Type: avcodec.Video,
				Devices: []avcodec.DeviceSupport{{Type: deviceType, Format: avutil.PixelFormatWEBCODECS}},
				Options: []string{"flags", "b", "g", "qp", "rc", "profile", "realtime", accelerationOption},
			},
			VideoSupport: avcodec.VideoSupport{PixelFormats: []avutil.PixelFormat{
				avutil.PixelFormatYUV420P, avutil.PixelFormatNV12, avutil.PixelFormatWEBCODECS, avutil.PixelFormatRGBA, avutil.PixelFormatRGB0,
				avutil.PixelFormatBGRA, avutil.PixelFormatBGR0,
			}},
			New: func(frames *avcodec.Parameters, o *avutil.Options) (avcodec.Encoder, error) {
				return newEncoder(c, frames, o)
			},
		})
	}
}

// encoder encodes video with the browser. It implements [avcodec.Encoder] and [avcodec.Closer].
type encoder struct {
	encoderCodec
	parameters avcodec.Parameters
	config     map[string]any
	quantizer  int // The quantizer of all frames, or a negative value to use the bit rate.
	group      int // The largest distance between two key frames.
	session    *session
	history    history
	frames     int   // The number of frames since the last key frame.
	lastTime   int64 // The time of the last packet for the browser.
}

// newEncoder makes an encoder.
//
// Parameters:
//   - c: the codec.
//   - frames: the format of the frames.
//   - o: the options of the user.
func newEncoder(c encoderCodec, frames *avcodec.Parameters, o *avutil.Options) (avcodec.Encoder, error) {
	const usualBitRate, usualGroup = 2_000_000, 250
	e := &encoder{encoderCodec: c, parameters: *frames, lastTime: math.MinInt64}
	p := &e.parameters
	p.ID, p.Tag, p.Extradata, p.VideoDelay = c.id, 0, nil, 0
	flags := avcodec.ReadFlags(o)
	p.BitRate = int64(o.Int("b", usualBitRate, 1, math.MaxInt32))
	e.group = o.Int("g", usualGroup, 0, math.MaxInt32)
	e.quantizer = o.Int("qp", -1, -1, c.largestQuantizer)
	control := o.String("rc", "vbr")
	profile := o.String("profile", "")
	latency := "quality"
	if o.Bool("realtime", false) {
		latency = "realtime"
	}
	acceleration := o.String(accelerationOption, defaultAcceleration)
	if err := errors.Join(o.Err(), checkAcceleration(acceleration)); err != nil {
		return nil, err
	}
	mode, found := map[string]string{"vbr": "variable", "cbr": "constant"}[control]
	if !found {
		return nil, fmt.Errorf("the option rc is %q, but it must be vbr or cbr", control)
	}
	name, err := c.name(p, profile)
	if err != nil {
		return nil, err
	}
	e.config = map[string]any{
		"codec": name, "width": p.Width, "height": p.Height, "framerate": framesPerSecond(p),
		"latencyMode": latency, accelerationProperty: acceleration,
	}
	if e.quantizer >= 0 {
		e.config["bitrateMode"], p.BitRate = "quantizer", 0
	} else {
		e.config["bitrateMode"], e.config["bitrate"] = mode, p.BitRate
	}
	hasHeader := flags.Has(avcodec.FlagGlobalHeader)
	if c.hasStartCodes && !hasHeader {
		e.config[c.property] = map[string]any{"format": "annexb"}
	}
	if hasHeader {
		if p.Extradata, err = e.findHeader(); err != nil {
			return nil, err
		}
	}
	e.session, err = newSession("VideoEncoder", "encodeQueueSize", e.config)
	return e, err
}

// Parameters implements [avcodec.Encoder].
func (e *encoder) Parameters() *avcodec.Parameters { return &e.parameters }

// findHeader returns the extradata. A browser gives it only after the first frame, but a file needs it before. Thus the function encodes
// a black frame with a different session.
func (e *encoder) findHeader() (header []byte, err error) {
	s, err := newSession("VideoEncoder", "encodeQueueSize", e.config)
	if err != nil {
		return nil, err
	}
	defer s.close()
	black := &avutil.Frame{PixelFormat: avutil.PixelFormatRGB0, Width: e.parameters.Width, Height: e.parameters.Height, Color: e.parameters.Color}
	if err := black.AllocateImage(); err != nil {
		return nil, err
	}
	defer black.Release()
	black.Color.Space = avutil.SpaceRGB
	for _, plane := range black.Data {
		clear(plane)
	}
	frame, err := newVideoFrame(black, 0)
	if err != nil {
		return nil, err
	}
	defer frame.Call("close")
	emit := func(o output) error {
		if header != nil {
			return nil
		}
		if config := o.metadata.Get("decoderConfig"); config.Truthy() {
			header = fromBytes(config.Get("description"))
		}
		if header != nil || e.id != avcodec.AV1 {
			return nil
		}
		data, err := chunkData(o.value)
		if err != nil {
			return err
		}
		for u, err := range av1.Units(data) {
			if err == nil && u.Type == av1.SequenceHeader {
				header = u.Data
			}
		}
		return nil
	}
	if err := s.send("encode", []any{frame, e.frameOptions(true)}, emit); err != nil {
		return nil, err
	}
	return header, s.flush(emit)
}

// frameOptions returns the options of the browser for one frame.
//
// Parameters:
//   - key: true for a key frame.
func (e *encoder) frameOptions(key bool) map[string]any {
	options := map[string]any{"keyFrame": key}
	if e.quantizer >= 0 {
		options[e.property] = map[string]any{"quantizer": e.quantizer}
	}
	return options
}

// Encode implements [avcodec.Encoder].
func (e *encoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	receive := func(o output) error { return e.emit(o.value, emit) }
	if frame == nil {
		return e.session.flush(receive)
	}
	// The history does not need the pixels, thus its packet has only the times.
	entry := e.history.add(&avcodec.Packet{PTS: frame.PTS, Duration: frame.Duration, Key: true}, e.parameters.TimeBase)
	input, err := e.input(frame, entry.timestamp)
	if err != nil {
		return err
	}
	defer input.Call("close")
	key := e.frames == 0 || e.frames >= e.group || frame.Picture == avutil.PictureI
	if key {
		e.frames = 0
	}
	e.frames++
	return e.session.send("encode", []any{input, e.frameOptions(key)}, receive)
}

// input returns a VideoFrame for the encoder. The caller must close it.
//
// Parameters:
//   - frame: the frame. It can be in the device.
//   - timestamp: the time for the browser.
func (e *encoder) input(frame *avutil.Frame, timestamp int64) (input js.Value, err error) {
	if frame.Surface() == nil {
		return newVideoFrame(frame, timestamp)
	}
	source := videoFrame(frame)
	if !source.Truthy() {
		return source, fmt.Errorf("the frame has no pixels: %w", avutil.ErrInvalidData)
	}
	properties := map[string]any{"timestamp": timestamp}
	if c := frame.Crop; c != (avutil.Crop{}) {
		visible := source.Get("visibleRect")
		properties["visibleRect"] = map[string]any{
			"x": visible.Get("x").Int() + c.Left, "y": visible.Get("y").Int() + c.Top,
			"width": frame.Width - c.Left - c.Right, "height": frame.Height - c.Top - c.Bottom,
		}
		properties["displayWidth"], properties["displayHeight"] = frame.Width-c.Left-c.Right, frame.Height-c.Top-c.Bottom
	}
	err = guard(func() { input = js.Global().Get("VideoFrame").New(source, properties) }) // This does not copy the pixels.
	return input, err
}

// chunkData returns the contents of an EncodedVideoChunk.
//
// Parameters:
//   - chunk: the EncodedVideoChunk.
func chunkData(chunk js.Value) (data []byte, err error) {
	memory := js.Global().Get("Uint8Array").New(chunk.Get("byteLength"))
	err = guard(func() { chunk.Call("copyTo", memory) })
	return fromBytes(memory), err
}

// emit gives a packet to the program.
//
// Parameters:
//   - chunk: the EncodedVideoChunk.
//   - emit: gets the packet.
func (e *encoder) emit(chunk js.Value, emit func(*avcodec.Packet) error) error {
	timestamp := int64(chunk.Get("timestamp").Float())
	if timestamp < e.lastTime {
		return errors.New("the browser changed the order of the frames, which this encoder does not support")
	}
	e.lastTime = timestamp
	data, err := chunkData(chunk)
	if err != nil {
		return err
	}
	packet := &avcodec.Packet{Data: data, PTS: avutil.NoTimestamp, DTS: avutil.NoTimestamp, Key: chunk.Get("type").String() == "key"}
	if entry := e.history.find(timestamp); entry != nil {
		packet.PTS, packet.DTS, packet.Duration = entry.pts, entry.pts, entry.duration
		entry.done = true
	}
	return emit(packet)
}

// Close implements [avcodec.Closer].
func (e *encoder) Close() {
	if e.session != nil {
		e.session.close()
		e.session = nil
	}
}
