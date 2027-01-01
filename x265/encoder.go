// The interface of the x265 encoder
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

// Ported to Go from api.cpp in x265 4.2, commit e444744c.

package x265

import "fmt"

// These are the types of the frames.
const (
	TypeAuto = typeAuto // The encoder selects the type.
	TypeIDR  = typeIDR  // A decoder can start here. Later frames do not use the frames before it.
	TypeI    = typeI
	TypeP    = typeP
	TypeBRef = typeBRef // A B frame that other frames can refer to.
	TypeB    = typeB
)

// Unit is a unit of the stream with its start code or its size.
type Unit struct {
	Type int // The number of the type in the specification of H.265.
	Data []byte
}

// IsKeyframe returns true if the unit has a picture where a decoder can start.
func (u *Unit) IsKeyframe() bool { return u.Type >= nalBLAWLP && u.Type <= nalCRA }

// Picture is an input picture, or the properties of an encoded picture.
type Picture struct {
	Type   int // Refer to TypeAuto.
	PTS    int64
	Opaque any // Data of the program. The encoder returns it with the encoded picture.

	// These fields are for an input picture.
	BitDepth         int       // The number of bits of a pixel.
	Planes           [3][]byte // The pixels. Pixels with more than 8 bits have two bytes, and the low byte is first.
	Strides          [3]int    // The distance between two rows in bytes.
	QuantizerPlus    int       // The quantizer plus 1, or 0 if the encoder selects it.
	QuantizerOffsets []float32 // Changes of the quantizer for each block of 16x16 or 8x8 pixels, or nil.
	Messages         []Message // Supplemental data for the stream.
	DolbyVision      []byte    // The data of Dolby Vision for the picture, or nil.
	Structure        int       // The structure of the fields.
	FieldNumber      int       // 1 for the first field of a frame.
	BufferEnd        int       // Not zero if the rate buffer must have the final fullness at this picture.

	// These fields are only for an encoded picture.
	DTS       int64
	Order     int     // The position in the display order.
	Quantizer float64 // The mean quantizer.
	Quality   Quality

	units []Unit
}

// check returns an error if the picture does not agree with the settings.
//
// Parameters:
//   - p: The settings.
func (in *Picture) check(p *Parameters) error {
	if in.BitDepth < 8 || in.BitDepth > 16 {
		return fmt.Errorf("x265: Input bit depth (%d) must be between 8 and 16", in.BitDepth)
	}
	if in.Type < TypeAuto || in.Type > TypeB {
		return fmt.Errorf("x265: the type %d of the picture is not known", in.Type)
	}
	width, height := p.Width-p.conformance.right, p.Height-p.conformance.bottom
	bytes := 1 + toInt(in.BitDepth > 8)
	for i := range in.Planes {
		if i == 1 {
			if p.ColorSpace == chroma400 {
				break
			}
			width, height = width>>chromaShiftX(p.ColorSpace), height>>chromaShiftY(p.ColorSpace)
		}
		if in.Strides[i] < width*bytes || len(in.Planes[i]) < in.Strides[i]*(height-1)+width*bytes {
			return fmt.Errorf("x265: the plane %d of the picture is too small", i)
		}
	}
	blocks := ((p.Width + 15) / 16) * ((p.Height + 15) / 16)
	if p.Rate.QuantGroupSize == 8 {
		blocks = ((p.Width + 7) / 8) * ((p.Height + 7) / 8)
	}
	if in.QuantizerOffsets != nil && len(in.QuantizerOffsets) < blocks {
		return fmt.Errorf("x265: the picture needs %d changes of the quantizer", blocks)
	}
	return nil
}

// codingEngine is the part of [engine] that does not depend on the type of a pixel.
type codingEngine interface {
	encode(in *Picture) ([]Unit, *Picture, error)
	writeHeaders() []Unit
	decoded(plane int) []byte
	settings() *Parameters
	count() int
	close() error
}

// Encoder encodes a video in the format H.265. Only one goroutine can use it at the same time.
type Encoder struct{ engine codingEngine }

// NewEncoder starts an encoder.
//
// Parameters:
//   - p: The settings. The encoder uses a copy.
func NewEncoder(p *Parameters) (*Encoder, error) {
	settings := *p
	settings.Rate.Zones = append([]Zone(nil), p.Rate.Zones...)
	e, err := &Encoder{}, error(nil)
	switch p.BitDepth {
	case 8:
		e.engine, err = openEngine[uint8](&settings)
	case 10, 12:
		e.engine, err = openEngine[uint16](&settings)
	default:
		err = fmt.Errorf("x265: internal bit depth %d is not supported", p.BitDepth)
	}
	if err != nil {
		return nil, err
	}
	return e, nil
}

// Encode adds a picture to the video.
//
// Parameters:
//   - in: The picture, or nil to get the pictures that wait in the encoder. The encoder makes a copy of the pixels.
//
// The function returns the units of the oldest complete picture, and the properties of that picture. It returns nil if
// there is no complete picture. After the last picture, call the function with nil until it returns no picture. The last
// call can return units without a picture.
func (e *Encoder) Encode(in *Picture) ([]Unit, *Picture, error) { return e.engine.encode(in) }

// Headers returns the units that a decoder needs before the first picture. Call it before the first picture.
func (e *Encoder) Headers() []Unit { return e.engine.writeHeaders() }

// Decoded returns the pixels of the last picture from Encode, as a decoder shows them. There are no bytes between the
// rows. The result is nil if there is no picture.
//
// Parameters:
//   - plane: The number of the plane.
func (e *Encoder) Decoded(plane int) []byte { return e.engine.decoded(plane) }

// Delayed returns the number of pictures that wait in the encoder.
func (e *Encoder) Delayed() int { return e.engine.count() }

// Parameters returns a copy of the settings, with the changes that the encoder made.
func (e *Encoder) Parameters() *Parameters { return new(*e.engine.settings()) }

// Close stops the encoder. It reports the results and completes the files.
func (e *Encoder) Close() error { return e.engine.close() }
