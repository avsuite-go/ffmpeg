// Metadata for the coded pictures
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

package nvenc

import (
	"runtime"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/sei"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/driver"
)

// These are the types of the messages of H.264 and HEVC, and of the metadata units of AV1.
const (
	registeredMessage   = 4
	unregisteredMessage = 5
	timeCodeMessage     = 136
	timeCodeUnit        = 5
)

// metadata has the additional information about one picture. The driver reads it through addresses in the description of the
// picture. The garbage collector does not see these addresses, thus the memory stays pinned until the encoder has the picture.
type metadata struct {
	pinner    runtime.Pinner
	list      []driver.Message
	mastering *avcodec.MasteringDisplay // The display for all frames, or nil if the stream does not contain this information.
	light     *avcodec.ContentLight     // The light level for all frames, or nil.
}

// newMetadata collects the messages for a frame.
//
// Parameters:
//   - frame: the frame.
func (e *encoder) newMetadata(frame *avutil.Frame) *metadata {
	m := &metadata{
		mastering: sideValue[avcodec.MasteringDisplay](&e.parameters, avcodec.SideMasteringDisplay),
		light:     sideValue[avcodec.ContentLight](&e.parameters, avcodec.SideContentLightLevel),
	}
	o := &e.options
	if !o.messages {
		return m
	}
	id := e.format().id
	if captions, found := avutil.FindFrameData[avcodec.FrameCaptions](frame.SideData); found && o.captions {
		m.add(registeredMessage, sei.CaptionMessage(captions.Data)) // AV1 uses the same number.
	}
	if codes, found := avutil.FindFrameData[avcodec.FrameTimecodes](frame.SideData); found && o.timeCodes {
		switch id {
		case avcodec.HEVC:
			m.add(timeCodeMessage, sei.TimeCodeMessage(codes, e.parameters.FrameRate))
		case avcodec.AV1:
			m.add(timeCodeUnit, sei.TimeCodeMetadata(codes, e.parameters.FrameRate))
		}
	}
	if o.userData {
		for _, d := range frame.SideData {
			if message, isUserData := d.(avcodec.FrameUserData); isUserData {
				m.add(unregisteredMessage, []byte(message.Data))
			}
		}
	}
	return m
}

// sideValue reads information about the stream. The result is nil if the stream does not have it.
//
// Parameters:
//   - p: the properties of the stream.
//   - kind: the type of the information.
func sideValue[T any](p *avcodec.Parameters, kind avcodec.SideDataType) *T {
	value, correct := avcodec.UnpackSideData[T](p.SideData.Get(kind))
	if !correct {
		return nil
	}
	return &value
}

// add adds a message. It ignores a message without data.
//
// Parameters:
//   - kind: the type of the message.
//   - data: the contents.
func (m *metadata) add(kind uint32, data []byte) {
	if len(data) == 0 {
		return
	}
	m.pinner.Pin(&data[0])
	m.list = append(m.list, driver.Message{Size: uint32(len(data)), Type: kind, Data: unsafe.Pointer(&data[0])})
}

// messages returns the address of the messages and their number.
func (m *metadata) messages() (address uintptr, count uint32) {
	if len(m.list) == 0 {
		return 0, 0
	}
	return pin(m, &m.list[0]), uint32(len(m.list))
}

// pin keeps a value at its address until the release of the metadata, and returns the address.
//
// Parameters:
//   - m: the metadata.
//   - value: the value.
func pin[T any](m *metadata, value *T) uintptr {
	m.pinner.Pin(value)
	return uintptr(unsafe.Pointer(value))
}

// release lets the garbage collector release the memory. The encoder must have the picture.
func (m *metadata) release() { m.pinner.Unpin() }

// displayFlags returns the flags that write the properties of the display and of the light in the stream.
//
// Parameters:
//   - mastering, light: the flags.
func (e *encoder) displayFlags(mastering, light uint32) uint32 {
	s := e.parameters.SideData
	return flag(s.Has(avcodec.SideMasteringDisplay), mastering) | flag(s.Has(avcodec.SideContentLightLevel), light)
}

// displayScale has the values for one in the integers of a codec.
type displayScale struct{ chroma, most, least int64 }

// display returns the addresses of the properties of the display and of the light for a frame. An address is zero if the
// property is not known.
//
// Parameters:
//   - frame: the frame. If it does not have the information, the function uses the information of the stream.
//   - scale: the scale of the integers.
func (m *metadata) display(frame *avutil.Frame, scale displayScale) (mastering, light uintptr) {
	if m.mastering == nil && m.light == nil {
		return 0, 0
	}
	if d, found := avutil.FindFrameData[avcodec.FrameMasteringDisplay](frame.SideData); found {
		m.mastering = &d.MasteringDisplay
	}
	if d, found := avutil.FindFrameData[avcodec.FrameContentLight](frame.SideData); found {
		m.light = &d.ContentLight
	}
	if d := m.mastering; d != nil {
		point := func(p [2]avcodec.SideRational) driver.Chromaticity {
			return driver.Chromaticity{X: uint16(scaled(p[0], scale.chroma)), Y: uint16(scaled(p[1], scale.chroma))}
		}
		mastering = pin(m, &driver.Mastering{
			Red: point(d.Primaries[0]), Green: point(d.Primaries[1]), Blue: point(d.Primaries[2]), White: point(d.WhitePoint),
			MaxLuminance: scaled(d.MaxLuminance, scale.most), MinLuminance: scaled(d.MinLuminance, scale.least),
		})
	}
	if l := m.light; l != nil {
		light = pin(m, &driver.LightLevel{Content: uint16(l.Max), Average: uint16(l.MaxAverage)})
	}
	return mastering, light
}

// scaled changes a ratio to an integer.
//
// Parameters:
//   - r: the ratio.
//   - one: the integer for the ratio 1.
func scaled(r avcodec.SideRational, one int64) uint32 {
	return uint32(avutil.Rescale(int64(r.Num), one, int64(r.Den), avutil.RoundNearest))
}
