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
	"fmt"
	"syscall/js"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// deviceType is the name of the type of device.
const deviceType = "webcodecs"

// frameFormats connects the formats of a VideoFrame with those of the port. The first name has priority.
var frameFormats = []struct {
	name   string
	format avutil.PixelFormat
}{
	{"I420", avutil.PixelFormatYUV420P}, {"NV12", avutil.PixelFormatNV12}, {"I420P10", avutil.PixelFormatYUV420P10LE},
	{"I420P12", avutil.PixelFormatYUV420P12LE}, {"I420A", avutil.PixelFormatYUVA420P}, {"I420AP10", avutil.PixelFormatYUVA420P10LE},
	{"I422", avutil.PixelFormatYUV422P}, {"I422P10", avutil.PixelFormatYUV422P10LE}, {"I422P12", avutil.PixelFormatYUV422P12LE},
	{"I422A", avutil.PixelFormatYUVA422P}, {"I422AP10", avutil.PixelFormatYUVA422P10LE},
	{"I444", avutil.PixelFormatYUV444P}, {"I444P10", avutil.PixelFormatYUV444P10LE}, {"I444P12", avutil.PixelFormatYUV444P12LE},
	{"I444A", avutil.PixelFormatYUVA444P}, {"I444AP10", avutil.PixelFormatYUVA444P10LE},
	{"RGBA", avutil.PixelFormatRGBA}, {"RGBX", avutil.PixelFormatRGB0}, {"BGRA", avutil.PixelFormatBGRA}, {"BGRX", avutil.PixelFormatBGR0},
}

// formatOf returns the format of the pixels in a VideoFrame. The result is PixelNone if the browser does not tell it. Then a program
// cannot read the pixels.
//
// Parameters:
//   - frame: the VideoFrame.
func formatOf(frame js.Value) avutil.PixelFormat {
	name := frame.Get("format")
	if name.Type() == js.TypeString {
		for _, f := range frameFormats {
			if f.name == name.String() {
				return f.format
			}
		}
	}
	return avutil.PixelNone
}

func init() {
	avutil.RegisterDeviceType(&avutil.DeviceType{
		Name: deviceType,
		Open: func(_ string, options map[string]string) (avutil.DeviceDriver, error) {
			if _, err := constructor("VideoFrame"); err != nil {
				return nil, err
			}
			d := &device{acceleration: defaultAcceleration}
			for name, value := range options {
				if name != accelerationOption {
					return nil, fmt.Errorf("a device of type %s has no option %s", deviceType, name)
				}
				if err := checkAcceleration(value); err != nil {
					return nil, err
				}
				d.acceleration = value
			}
			return d, nil
		},
	})
}

// device is the driver for the browser.
type device struct {
	acceleration string // The value of hardwareAcceleration for the decoders.
}

// Constraints implements [avutil.DeviceDriver].
func (d *device) Constraints() avutil.DeviceConstraints {
	c := avutil.DeviceConstraints{Formats: []avutil.PixelFormat{avutil.PixelFormatWEBCODECS}}
	for _, f := range frameFormats {
		c.Contents = append(c.Contents, f.format)
	}
	return c
}

// NewPool implements [avutil.DeviceDriver].
func (d *device) NewPool(p *avutil.SurfacePool) (avutil.PoolDriver, error) {
	if p.Source != nil {
		return nil, avutil.ErrUnsupported
	}
	return &pool{contents: p.Contents}, nil
}

// Close implements [avutil.DeviceDriver].
func (d *device) Close() {}

// surface is the handle of a frame. The browser cannot change a VideoFrame, thus each use of the surface has a new one.
type surface struct{ frame js.Value }

// set replaces the VideoFrame.
//
// Parameters:
//   - frame: the new VideoFrame, or an undefined value.
func (s *surface) set(frame js.Value) {
	if s.frame.Truthy() {
		s.frame.Call("close")
	}
	s.frame = frame
}

// videoFrame returns the VideoFrame of a frame in the device. The result is not true if the frame has no pixels, or if it is not in the
// device.
//
// Parameters:
//   - f: the frame.
func videoFrame(f *avutil.Frame) js.Value {
	if s := f.Surface(); s != nil {
		if h, ok := s.Handle.(*surface); ok {
			return h.frame
		}
	}
	return js.Undefined()
}

// pool is the driver for the frames.
type pool struct{ contents avutil.PixelFormat }

// NewSurface implements [avutil.PoolDriver].
func (p *pool) NewSurface() (any, error) { return &surface{}, nil }

// FreeSurface implements [avutil.PoolDriver].
func (p *pool) FreeSurface(handle any) { p.RecycleSurface(handle) }

// RecycleSurface implements [avutil.SurfaceRecycler]. A decoder stops if the program keeps too many of its frames.
func (p *pool) RecycleSurface(handle any) { handle.(*surface).set(js.Undefined()) }

// TransferFormats implements [avutil.PoolDriver].
func (p *pool) TransferFormats(bool) []avutil.PixelFormat { return []avutil.PixelFormat{p.contents} }

// Close implements [avutil.PoolDriver].
func (p *pool) Close() {}

// Transfer implements [avutil.PoolDriver].
func (p *pool) Transfer(dst, src *avutil.Frame) error {
	if s := dst.Surface(); s != nil {
		if src.Surface() != nil {
			return avutil.ErrUnsupported
		}
		frame, err := newVideoFrame(src, 0)
		if err == nil {
			s.Handle.(*surface).set(frame)
		}
		return err
	}
	return download(dst, videoFrame(src))
}

// planeLayout describes the planes of a frame in one block of memory, as the browser needs it.
//
// Parameters:
//   - f: the frame.
//
// The results are the size of the block, the layout, and the position of each plane.
func planeLayout(f *avutil.Frame) (size int, layout []any, offsets []int) {
	d := f.PixelFormat.Descriptor()
	for i := range d.Planes() {
		offsets = append(offsets, size)
		layout = append(layout, map[string]any{"offset": size, "stride": f.Linesize[i]})
		size += f.Linesize[i] * d.PlaneHeight(i, f.Height)
	}
	return size, layout, offsets
}

// download copies the visible pixels of a VideoFrame.
//
// Parameters:
//   - dst: the destination. It has memory and the format of the VideoFrame.
//   - frame: the VideoFrame.
func download(dst *avutil.Frame, frame js.Value) error {
	if !frame.Truthy() {
		return fmt.Errorf("the frame has no pixels: %w", avutil.ErrInvalidData)
	}
	if formatOf(frame) != dst.PixelFormat {
		return avutil.ErrUnsupported
	}
	size, layout, offsets := planeLayout(dst)
	memory := js.Global().Get("Uint8Array").New(size)
	if _, err := await(func() js.Value { return frame.Call("copyTo", memory, map[string]any{"layout": layout}) }); err != nil {
		return err
	}
	for i, offset := range offsets {
		length := min(dst.Linesize[i]*dst.PixelFormat.Descriptor().PlaneHeight(i, dst.Height), len(dst.Data[i]))
		js.CopyBytesToGo(dst.Data[i][:length], memory.Call("subarray", offset, offset+length))
	}
	return nil
}

// newVideoFrame copies the pixels of a frame to a new VideoFrame. The caller must close it.
//
// Parameters:
//   - f: the frame. It is not in a device.
//   - timestamp: the time of the VideoFrame in microseconds.
func newVideoFrame(f *avutil.Frame, timestamp int64) (frame js.Value, err error) {
	properties, err := frameProperties(f, timestamp)
	if err != nil {
		return js.Undefined(), err
	}
	size, layout, offsets := planeLayout(f)
	memory := js.Global().Get("Uint8Array").New(size)
	for i, offset := range offsets {
		js.CopyBytesToJS(memory.Call("subarray", offset), f.Data[i][:min(len(f.Data[i]), size-offset)])
	}
	properties["layout"] = layout
	properties["transfer"] = []any{memory.Get("buffer")} // The browser can then use the memory without a copy.
	err = guard(func() { frame = js.Global().Get("VideoFrame").New(memory, properties) })
	return frame, err
}

// frameProperties returns the description of a new VideoFrame, without the positions of its planes. The error is [avutil.ErrUnsupported] if
// a VideoFrame cannot have the format.
//
// Parameters:
//   - f: the frame with the format, the size and the colors.
//   - timestamp: the time of the VideoFrame in microseconds.
func frameProperties(f *avutil.Frame, timestamp int64) (map[string]any, error) {
	for _, candidate := range frameFormats {
		if candidate.format == f.PixelFormat {
			properties := map[string]any{"format": candidate.name, "codedWidth": f.Width, "codedHeight": f.Height, "timestamp": timestamp}
			if color := colorSpace(f.Color); len(color) > 0 {
				properties["colorSpace"] = color
			}
			return properties, nil
		}
	}
	return nil, avutil.ErrUnsupported
}

// These maps have the names in a browser for the properties of the colors.
var (
	primariesNames = map[avutil.ColorPrimaries]string{
		avutil.PrimariesBT709: "bt709", avutil.PrimariesBT470BG: "bt470bg", avutil.PrimariesSMPTE170M: "smpte170m",
		avutil.PrimariesBT2020: "bt2020", avutil.PrimariesSMPTE432: "smpte432",
	}
	transferNames = map[avutil.ColorTransfer]string{
		avutil.TransferBT709: "bt709", avutil.TransferSMPTE170M: "smpte170m", avutil.TransferIEC6196621: "iec61966-2-1",
		avutil.TransferLinear: "linear", avutil.TransferSMPTE2084: "pq", avutil.TransferAribStdB67: "hlg",
	}
	spaceNames = map[avutil.ColorSpace]string{
		avutil.SpaceRGB: "rgb", avutil.SpaceBT709: "bt709", avutil.SpaceBT470BG: "bt470bg", avutil.SpaceSMPTE170M: "smpte170m",
		avutil.SpaceBT2020NCL: "bt2020-ncl",
	}
)

// colorSpace returns the description of colors for a browser. It has only the properties that are known.
//
// Parameters:
//   - c: the colors.
func colorSpace(c avutil.Color) map[string]any {
	result := map[string]any{}
	if name, found := primariesNames[c.Primaries]; found {
		result["primaries"] = name
	}
	if name, found := transferNames[c.Transfer]; found {
		result["transfer"] = name
	}
	if name, found := spaceNames[c.Space]; found {
		result["matrix"] = name
	}
	if c.Range != avutil.RangeUnknown {
		result["fullRange"] = c.Range == avutil.RangeFull
	}
	return result
}

// These are the option for the use of hardware, its name in a browser, and its usual value.
const (
	accelerationOption   = "hardware_acceleration"
	accelerationProperty = "hardwareAcceleration"
	defaultAcceleration  = "no-preference"
	softwareAcceleration = "prefer-software"
)

// checkAcceleration returns an error if a text is not a value of the option for the use of hardware.
//
// Parameters:
//   - value: the text.
func checkAcceleration(value string) error {
	switch value {
	case defaultAcceleration, "prefer-hardware", softwareAcceleration:
		return nil
	}
	return fmt.Errorf("the option %s is %q, but it must be no-preference, prefer-hardware or prefer-software", accelerationOption, value)
}
