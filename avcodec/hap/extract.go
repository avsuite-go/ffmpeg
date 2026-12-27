// Bitstream filter hapqa_extract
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

// Ported to Go from libavcodec/bsf/hapqa_extract.c and libavcodec/hap.c in FFmpeg 9.1.

// Package hap contains the decoder for the video codec Hap and a filter for its packets. Hap keeps the textures of graphics cards.
package hap

import (
	"errors"
	"fmt"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

func init() {
	avcodec.RegisterBitstreamFilter(&avcodec.BitstreamFilterDescriptor{
		Name: "hapqa_extract", New: newExtractor, Codecs: []avcodec.ID{"hap"}, Options: []string{"texture"},
	})
}

// These are the lowest 4 bits in the types of the sections.
const (
	sectionAlpha    = 0x1
	sectionMultiple = 0xD // The section contains other sections.
	sectionColor    = 0xF
	formatMask      = 0xF
)

var errSection = fmt.Errorf("a section of the Hap packet is not correct: %w", avutil.ErrInvalidData)

// readSection reads the header of a section.
//
// Parameters:
//   - r: the packet at the start of the section. The function moves it to the contents.
func readSection(r *bitio.Bytes) (kind byte, size int, err error) {
	if r.Left() < 4 {
		return 0, 0, errSection
	}
	size, kind = int(r.Little24()), r.Byte()
	if size == 0 {
		// The size is too large for 3 bytes.
		if r.Left() < 4 {
			return 0, 0, errSection
		}
		size = int(r.Little32())
	}
	if size > r.Left() {
		return 0, 0, errSection
	}
	return kind, size, nil
}

// newExtractor makes the filter hapqa_extract. A packet of Hap Q Alpha has one texture for the colors and one for the
// transparency. The filter keeps one of them.
//
// Parameters:
//   - options: refer to [avcodec.BitstreamFilterDescriptor].
func newExtractor(_ *avcodec.BitstreamFormat, options *avutil.Options) (avcodec.BitstreamFilter, error) {
	const (
		header   = 4 // As in FFmpeg, the sections must have the short header.
		textures = 2
	)
	names := map[string]int{"color": 0, "alpha": 1}
	kept := [...]byte{sectionColor, sectionAlpha}[avutil.Choice(options, "texture", 0, names)]
	return avcodec.PacketFilter(func(p *avcodec.Packet) error {
		r := bitio.NewBytes(p.Data)
		kind, _, err := readSection(&r)
		if err != nil {
			return err
		}
		if kind&formatMask != sectionMultiple {
			return fmt.Errorf("the packet does not have the format Hap Q Alpha: %w", avutil.ErrInvalidData)
		}
		rest := p.Data[header:]
		for range textures {
			r := bitio.NewBytes(rest)
			kind, size, err := readSection(&r)
			if err != nil {
				return err
			}
			if size = min(header+size, len(rest)); kind&formatMask == kept {
				p.Data = rest[:size]
				return nil
			}
			rest = rest[size:]
		}
		return errors.New("the packet does not have this texture")
	}), nil
}
