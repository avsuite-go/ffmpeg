// FITS pictures (Flexible Image Transport System)
// Copyright (c) 2017 Paras Chadha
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

// Ported to Go from libavcodec/fitsdec.c in FFmpeg 9.1.

package still

import (
	"encoding/binary"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/fits"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

func init() {
	picture.Register(avcodec.Descriptor{Name: "fits", LongName: "Flexible Image Transport System", Options: []string{"blank_value"}},
		func(stream *avcodec.Parameters, options *avutil.Options) (picture.Reader, error) {
			blank := options.Int("blank_value", 0, 0, math.MaxUint16)
			return &fitsReader{Base: picture.NewBase(stream), blank: uint16(blank)}, options.Err()
		})
}

// fitsReader decodes the pictures of telescopes.
type fitsReader struct {
	picture.Base
	blank uint16 // The value for the points without data.
}

// fitsValue reads one value. If it is an integer, the function also returns it in this form.
type fitsValue func(p []byte) (value float64, integer int64)

// fitsValues gives the functions for the numbers of bits. A negative number is that of a floating-point value.
var fitsValues = map[int]fitsValue{
	8: func(p []byte) (float64, int64) { return float64(p[0]), int64(p[0]) },
	16: func(p []byte) (float64, int64) {
		v := int16(binary.BigEndian.Uint16(p))
		return float64(v), int64(v)
	},
	32: func(p []byte) (float64, int64) {
		v := int32(binary.BigEndian.Uint32(p))
		return float64(v), int64(v)
	},
	64: func(p []byte) (float64, int64) {
		v := int64(binary.BigEndian.Uint64(p))
		return float64(v), v
	},
	-32: func(p []byte) (float64, int64) { return float64(math.Float32frombits(binary.BigEndian.Uint32(p))), 0 },
	-64: func(p []byte) (float64, int64) { return math.Float64frombits(binary.BigEndian.Uint64(p)), 0 },
}

// readHeader reads the header and moves r to the first value.
//
// Parameters:
//   - r: the packet.
//   - metadata: receives the keywords and the values.
func (d *fitsReader) readHeader(r *bitio.Bytes, metadata *avutil.Dict) (*fits.Header, error) {
	h := fits.NewPacketHeader()
	for isLast := false; !isLast; {
		line := r.Next(fits.LineSize)
		if len(line) < fits.LineSize {
			return nil, picture.Invalid("size of the header")
		}
		var err error
		if isLast, err = h.ParseLine(line, metadata, func(string) {}); err != nil {
			return nil, err
		}
	}
	// The packet does not have the first line, but the header uses full blocks with this line.
	padding := (fits.BlockSize - (r.Position()+fits.LineSize)%fits.BlockSize) % fits.BlockSize
	if r.Left() < padding {
		return nil, picture.Invalid("size of the header")
	}
	r.Skip(padding)

	if h.IsRGB && (len(h.Axes) != 3 || h.Axes[2] != 3 && h.Axes[2] != 4) || !h.IsRGB && len(h.Axes) != 2 {
		return nil, picture.Invalid("number of dimensions")
	}
	if h.BitsPerValue < 0 {
		h.Blank = nil
	}
	size := uint64(max(h.BitsPerValue, -h.BitsPerValue) / 8)
	for _, axis := range h.Axes {
		if size == 0 || uint64(axis) > math.MaxUint64/size {
			return nil, picture.Invalid("size of the picture")
		}
		size *= uint64(axis)
	}
	if uint64(r.Left()) < size {
		return nil, picture.Invalid("size of the image")
	}
	return h, nil
}

// fitsLimits returns the smallest value and the range of the values.
//
// Parameters:
//   - h: the header of a picture with one color.
//   - data: the values.
//   - value: the function that reads a value.
func fitsLimits(h *fits.Header, data []byte, value fitsValue) (low, scale float64, err error) {
	var high float64
	if h.Min != nil && h.Max != nil {
		low, high = (*h.Min-h.Zero)/h.Scale, (*h.Max-h.Zero)/h.Scale
	} else {
		low, high = math.MaxFloat64, -math.MaxFloat64
		size := max(h.BitsPerValue, -h.BitsPerValue) / 8
		for range h.Axes[0] * h.Axes[1] {
			if v, integer := value(data); h.Blank == nil || integer != *h.Blank {
				if v > high {
					high = v
				}
				if v < low {
					low = v
				}
			}
			data = data[size:]
		}
	}
	if low > high {
		return 0, 0, picture.Invalid("limits of the values")
	}
	if low == high {
		high++
	}
	scale = high - low
	if scale <= 0 || math.IsInf(scale, 0) || math.IsNaN(scale) {
		scale = 1
	}
	return low, 1 / scale, nil
}

// fitsBits returns the low bits of the integer part of a number. As in FFmpeg on x86, it is zero if the number does not have 64 bits.
//
// Parameters:
//   - v: the number.
func fitsBits(v float64) uint16 {
	const limit = 1 << 63
	if v >= -limit && v < limit {
		return uint16(int64(v))
	}
	return 0
}

// ReadPicture implements [picture.Reader].
func (d *fitsReader) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	r := bitio.NewBytes(packet.Data)
	var metadata avutil.Dict
	h, err := d.readHeader(&r, &metadata)
	if err != nil {
		return nil, err
	}
	value, isWide := fitsValues[h.BitsPerValue], h.BitsPerValue != 8
	var convert func(v float64) uint16
	planes := []int{0}
	if h.IsRGB {
		if h.BitsPerValue != 8 && h.BitsPerValue != 16 {
			return nil, picture.Invalid("number of bits")
		}
		hasAlpha := h.Axes[2] == 4
		d.Stream.PixelFormat = picture.PlanarRGBFormat(h.BitsPerValue, hasAlpha)
		planes = []int{2, 0, 1, 3}[:h.Axes[2]]
		if isWide {
			// The values of a color picture have no sign.
			value = func(p []byte) (float64, int64) {
				v := binary.BigEndian.Uint16(p)
				return float64(v), int64(v)
			}
		}
		convert = func(v float64) uint16 {
			const half = 1 << 63 // The conversion of FFmpeg has an unsigned result.
			if v = float64(v*h.Scale) + h.Zero; v >= half {
				v -= half
			}
			return fitsBits(v)
		}
	} else {
		low, scale, err := fitsLimits(h, r.Rest(), value)
		if err != nil {
			return nil, err
		}
		most := 255.0
		d.Stream.PixelFormat = avutil.PixelFormatGRAY8
		if isWide {
			most, d.Stream.PixelFormat = 65535, avutil.PixelFormatGRAY16LE
		}
		convert = func(v float64) uint16 { return fitsBits(math.RoundToEven((v - low) * most * scale)) }
	}
	if err := d.SetSize(h.Axes[0], h.Axes[1]); err != nil {
		return nil, err
	}
	f, err := d.NewFrame()
	if err != nil {
		return nil, err
	}
	f.Metadata = metadata
	size := max(h.BitsPerValue, -h.BitsPerValue) / 8
	for _, plane := range planes {
		for y := f.Height - 1; y >= 0; y-- { // The file starts with the lowest row.
			src, row := r.Next(size*f.Width), picture.Row(f, plane, y)
			for x := range f.Width {
				result := d.blank
				if v, integer := value(src[x*size:]); h.Blank == nil || integer != *h.Blank {
					result = convert(v)
				}
				if isWide {
					binary.LittleEndian.PutUint16(row[2*x:], result)
				} else {
					row[x] = byte(result)
				}
			}
		}
	}
	return f, nil
}
