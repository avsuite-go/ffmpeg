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
	"slices"
	"syscall/js"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	for id := range formatReaders {
		avcodec.RegisterAccelerator(&avcodec.DecoderDescriptor{
			Descriptor: avcodec.Descriptor{
				Name: string(id) + "_webcodecs", LongName: "WebCodecs decoder for " + string(id), ID: id, Type: avcodec.Video,
				Devices: []avcodec.DeviceSupport{{Type: deviceType, Format: avutil.PixelFormatWEBCODECS}},
			},
			New: newDecoder,
		})
	}
}

// decoder decodes video with the browser. It implements [avcodec.Decoder] and [avcodec.Closer].
//
// The browser can stop at any packet, and it reports this only after some more packets. The decoder in Go then decodes the packets
// again from the last key frame, and continues to the end of the stream. If the browser only hides the pixels in the video hardware, its
// decoder without hardware continues.
type decoder struct {
	stream  avcodec.Parameters
	options *avutil.Options
	history history
	session *session
	plain   bool                // The browser must decode without video hardware, because it hides the pixels of the hardware.
	pool    *avutil.SurfacePool // The pool for the last frame. It is nil before the first frame.
	usual   avcodec.Decoder     // The decoder in Go. It is nil if the browser decodes the stream.
}

// newDecoder makes a decoder. It starts the codec of the browser at the first packet, because the packet can have the headers.
//
// Parameters:
//   - stream: the format of the stream.
//   - options: the options of the user.
func newDecoder(stream *avcodec.Parameters, options *avutil.Options) (avcodec.Decoder, error) {
	if stream.Device == nil {
		return nil, fmt.Errorf("the decoder needs a device of type %s", deviceType)
	}
	switch {
	case stream.FieldOrder != avcodec.FieldUnknown && stream.FieldOrder != avcodec.FieldProgressive:
		return nil, fmt.Errorf("a browser does not tell which frames have two fields: %w", avutil.ErrUnsupported)
	case stream.Color.Space == avutil.SpaceRGB:
		return nil, fmt.Errorf("a browser does not give the planes of RGB video: %w", avutil.ErrUnsupported)
	}
	d := &decoder{stream: *stream, options: options}
	d.stream.Device.Retain()
	return d, nil
}

// Parameters implements [avcodec.Decoder].
func (d *decoder) Parameters() *avcodec.Parameters { return &d.stream }

// Decode implements [avcodec.Decoder].
func (d *decoder) Decode(packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	if packet == nil {
		return d.finish(emit)
	}
	if extradata := packet.SideData.Get(avcodec.SideNewExtradata); d.usual == nil && len(extradata) > 0 {
		if err := d.restart(extradata, emit); err != nil {
			return err
		}
	}
	if d.usual != nil {
		return d.decodeUsual(d.history.add(packet, d.stream.TimeBase), packet, emit)
	}
	first := d.session == nil
	var header []byte
	if first {
		var err error
		if header, err = d.start(packet); err != nil {
			return err
		}
	}
	e := d.history.add(packet, d.stream.TimeBase)
	chunk, err := newChunk(e, first, header, packet.Data)
	if err != nil {
		return d.replace(err, emit)
	}
	return d.check(d.session.send("decode", []any{chunk}, d.receiver(emit)), emit)
}

// finish gives the last frames to the program.
//
// Parameters:
//   - emit: gets the frames.
func (d *decoder) finish(emit func(*avutil.Frame) error) error {
	if err := d.flush(emit); err != nil || d.usual == nil {
		return err
	}
	return d.usual.Decode(nil, d.usualReceiver(emit))
}

// flush gets all frames from the browser. If a different decoder of the browser continues, the function also gets the frames of that one.
//
// Parameters:
//   - emit: gets the frames.
func (d *decoder) flush(emit func(*avutil.Frame) error) error {
	for last := (*session)(nil); d.session != nil && d.session != last; {
		last = d.session
		if err := d.check(last.flush(d.receiver(emit)), emit); err != nil {
			return err
		}
	}
	return nil
}

// restart prepares for packets with different headers.
//
// Parameters:
//   - extradata: the new headers.
//   - emit: gets the frames of the packets before.
func (d *decoder) restart(extradata []byte, emit func(*avutil.Frame) error) error {
	if err := d.flush(emit); err != nil || d.usual != nil {
		return err
	}
	if d.session != nil {
		d.session.close()
		d.session = nil
	}
	d.stream.Extradata = slices.Clone(extradata)
	return nil
}

// start makes the codec of the browser. The error is [avutil.ErrUnsupported] if the browser cannot decode the stream.
//
// Parameters:
//   - packet: the first packet.
//
// The result is the data that must be before the packet.
func (d *decoder) start(packet *avcodec.Packet) (header []byte, err error) {
	if packet.PTS == avutil.NoTimestamp && d.stream.VideoDelay > 0 {
		// Some browsers put the frames in the order of their times.
		return nil, fmt.Errorf("the packets have no times: %w", avutil.ErrUnsupported)
	}
	format, err := findFormat(&d.stream, packet.Data)
	if err != nil {
		return nil, err
	}
	config := map[string]any{"codec": format.codec, accelerationProperty: defaultAcceleration}
	if driver, ok := d.stream.Device.Driver.(*device); ok {
		config[accelerationProperty] = driver.acceleration
	}
	if d.plain {
		config[accelerationProperty] = softwareAcceleration
	}
	if d.stream.Width > 0 && d.stream.Height > 0 {
		config["codedWidth"], config["codedHeight"] = d.stream.Width, d.stream.Height
	}
	if format.description != nil {
		config["description"] = toBytes(format.description)
	}
	d.session, err = newSession("VideoDecoder", "decodeQueueSize", config)
	return format.header, err
}

// newChunk makes an EncodedVideoChunk.
//
// Parameters:
//   - e: the entry of the packet.
//   - first: true for the first packet, with which a decoder must be able to start.
//   - header, data: the two parts of the contents.
func newChunk(e *entry, first bool, header, data []byte) (chunk js.Value, err error) {
	kind := "delta"
	if e.key || first {
		kind = "key"
	}
	memory := js.Global().Get("Uint8Array").New(len(header) + len(data))
	js.CopyBytesToJS(memory, header)
	js.CopyBytesToJS(memory.Call("subarray", len(header)), data)
	err = guard(func() {
		chunk = js.Global().Get("EncodedVideoChunk").New(map[string]any{
			"type": kind, "timestamp": e.timestamp, "data": memory, "transfer": []any{memory.Get("buffer")},
		})
	})
	return chunk, err
}

// receiver returns a function that gives the frames of the browser to the program.
//
// Parameters:
//   - emit: gets the frames.
func (d *decoder) receiver(emit func(*avutil.Frame) error) func(output) error {
	return func(o output) error {
		e := d.history.find(int64(o.value.Get("timestamp").Float()))
		if e != nil && e.done { // The program has the frame from the decoder before this one.
			o.close()
			return nil
		}
		frame, err := d.wrap(o.value)
		if err != nil {
			return err
		}
		defer frame.Release()
		if e != nil {
			e.done = true
		}
		return d.emit(frame, e, emit)
	}
}

// errHidden occurs with some video hardware, usually for colors of 10 bits.
var errHidden = errors.New("the browser does not give the pixels of the frame")

// wrap makes a frame from a VideoFrame.
//
// Parameters:
//   - v: the VideoFrame. It then belongs to the frame.
func (d *decoder) wrap(v js.Value) (*avutil.Frame, error) {
	visible := v.Get("visibleRect")
	format := avutil.SurfaceFormat{
		Format: avutil.PixelFormatWEBCODECS, Contents: formatOf(v),
		Width: visible.Get("width").Int(), Height: visible.Get("height").Int(),
	}
	if format.Contents == avutil.PixelNone {
		o := output{value: v}
		o.close()
		return nil, codecError{errHidden}
	}
	frame, err := d.newFrame(format)
	if err != nil {
		v.Call("close")
		return nil, err
	}
	frame.Surface().Handle.(*surface).set(v)
	return frame, nil
}

// newFrame returns a frame in the device. It makes a new pool if the format is different from that of the last frame.
//
// Parameters:
//   - format: the format.
func (d *decoder) newFrame(format avutil.SurfaceFormat) (*avutil.Frame, error) {
	if d.pool == nil || d.pool.SurfaceFormat != format {
		d.pool.Release()
		var err error
		if d.pool, err = d.stream.Device.NewPool(format, 0); err != nil {
			return nil, err
		}
	}
	return d.pool.NewFrame()
}

// emit adds the properties of the packet to a frame and gives it to the program.
//
// Parameters:
//   - frame: the frame.
//   - e: the entry of the packet, or nil if it is not known.
//   - emit: gets the frame.
func (d *decoder) emit(frame *avutil.Frame, e *entry, emit func(*avutil.Frame) error) error {
	frame.Color.Override(d.stream.Color)
	if frame.SampleAspect.Num == 0 {
		frame.SampleAspect = d.stream.SampleAspect
	}
	frame.PTS = avutil.NoTimestamp
	if e != nil {
		if e.discard {
			return nil
		}
		frame.PTS, frame.Duration, frame.Source, frame.Key = e.pts, e.duration, e.source, e.key
	}
	return emit(frame)
}

// check examines the result of the session. After an error from the browser, a different decoder continues.
//
// Parameters:
//   - err: the result.
//   - emit: gets the frames.
func (d *decoder) check(err error, emit func(*avutil.Frame) error) error {
	failure, ok := errors.AsType[codecError](err)
	switch {
	case !ok:
		return err
	case failure.error == errHidden && !d.plain:
		return d.decodePlain(emit)
	}
	return d.replace(failure.error, emit)
}

// decodePlain starts the decoder of the browser again without video hardware. It decodes the packets of the history again. If the browser
// has no such decoder, the decoder in Go continues.
//
// Parameters:
//   - emit: gets the frames.
func (d *decoder) decodePlain(emit func(*avutil.Frame) error) error {
	d.plain = true
	d.session.close()
	d.session = nil
	var header []byte
	for i, e := range slices.Clone(d.history.entries) {
		if e.packet == nil {
			return d.replace(errHidden, emit)
		}
		if i == 0 {
			var err error
			if header, err = d.start(e.packet); err != nil {
				return d.replace(err, emit)
			}
		}
		chunk, err := newChunk(e, i == 0, header, e.packet.Data)
		if err != nil {
			return d.replace(err, emit)
		}
		if err := d.check(d.session.send("decode", []any{chunk}, d.receiver(emit)), emit); err != nil || d.usual != nil {
			return err // The decoder in Go already has all packets.
		}
		header = nil
	}
	return nil
}

// replace starts the decoder in Go. It decodes the packets of the history again, but the program gets only the frames that it does not
// have.
//
// Parameters:
//   - reason: the error from the browser.
//   - emit: gets the frames.
func (d *decoder) replace(reason error, emit func(*avutil.Frame) error) error {
	js.Global().Get("console").Call("warn", "The browser cannot decode the video. The decoder in Go continues.", reason.Error())
	if d.session != nil {
		d.session.close()
		d.session = nil
	}
	descriptor, err := avcodec.FindDecoder(d.stream.ID)
	if err != nil {
		return err
	}
	stream := d.stream
	stream.Device = nil
	if d.usual, err = descriptor.New(&stream, d.options); err != nil {
		return err
	}
	var failures []error
	for _, e := range slices.Clone(d.history.entries) {
		if e.packet != nil {
			failures = append(failures, d.decodeUsual(e, e.packet, emit))
		}
	}
	return errors.Join(failures...)
}

// decodeUsual decodes a packet with the decoder in Go.
//
// Parameters:
//   - e: the entry of the packet.
//   - packet: the packet.
//   - emit: gets the frames.
func (d *decoder) decodeUsual(e *entry, packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	timed := *packet
	timed.PTS = e.timestamp // The frame then has the time that finds the entry.
	return d.usual.Decode(&timed, d.usualReceiver(emit))
}

// usualReceiver returns a function that gives the frames of the decoder in Go to the program. The frames are also in the device, because
// the program can have filters that need this.
//
// Parameters:
//   - emit: gets the frames.
func (d *decoder) usualReceiver(emit func(*avutil.Frame) error) func(*avutil.Frame) error {
	return func(frame *avutil.Frame) error {
		e := d.history.find(frame.PTS)
		if e != nil {
			if e.done {
				return nil
			}
			e.done = true
		}
		frame.ApplyCrop(true)
		copied, err := d.newFrame(avutil.SurfaceFormat{
			Format: avutil.PixelFormatWEBCODECS, Contents: frame.PixelFormat, Width: frame.Width, Height: frame.Height,
		})
		if err != nil {
			return d.emit(frame, e, emit) // The device cannot hold the format.
		}
		defer copied.Release()
		if err := avutil.Transfer(copied, frame); err != nil {
			return err
		}
		copied.CopyProperties(frame)
		copied.Crop = avutil.Crop{}
		return d.emit(copied, e, emit)
	}
}

// Close implements [avcodec.Closer].
func (d *decoder) Close() {
	if d.session != nil {
		d.session.close()
		d.session = nil
	}
	avcodec.Close(d.usual)
	d.history.clear()
	d.pool.Release()
	d.pool = nil
	d.stream.Device.Release()
}
