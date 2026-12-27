// Parser for Chinese AVS video
// Copyright (c) 2006  Stefan Gehrer <stefan.gehrer@gmx.de>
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

// Ported to Go from libavcodec/cavs_parser.c in FFmpeg 9.1.

package cavs

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

func init() {
	avcodec.RegisterParser(&avcodec.ParserDescriptor{
		Name: "cavsvideo", Codecs: []avcodec.ID{"cavs"}, New: func() avcodec.FrameParser { return &parser{} },
	})
}

// parser finds the pictures in a stream.
type parser struct{ combiner avcodec.Combiner }

// Parse implements [avcodec.FrameParser].
func (m *parser) Parse(p *avcodec.Parser, stream *avcodec.Parameters, data []byte) ([]byte, int) {
	frame, used := m.combiner.Split(p, data, m.findEnd)
	if len(frame) == 0 {
		return nil, used
	}
	p.Key, p.Picture = avcodec.KeyNo, avutil.PictureUnknown
	state := uint32(1<<32 - 1)
	for at := 0; ; {
		var size int
		size, state = avcodec.NextCode(frame[at:], state)
		if at += size; state&0xFFFFFE00 != 0 || at == len(frame) {
			return frame, used
		}
		switch state {
		case codeIntra:
			p.Key, p.Picture = avcodec.KeyYes, avutil.PictureI
		case codeSequence:
			var s sequence
			r := bitio.NewReader(frame[at:])
			if s.read(&r); s.width == 0 || s.height == 0 {
				continue
			}
			p.Width, p.Height = s.width, s.height
			p.CodedWidth, p.CodedHeight = (s.width+macroblockSize-1)&^(macroblockSize-1), (s.height+macroblockSize-1)&^(macroblockSize-1)
			stream.FrameRate = s.rate
		}
	}
}

// findEnd returns the position of the end of the picture, or [avcodec.NotFound].
//
// Parameters:
//   - data: the bytes after those of the last call. They are empty at the end of the stream.
func (m *parser) findEnd(data []byte) int {
	c := &m.combiner
	if len(data) == 0 && c.Started {
		return 0
	}
	for i, b := range data {
		c.State = c.State<<8 | uint32(b)
		isPicture := c.State == codeIntra || c.State == codeInter
		switch {
		case !c.Started:
			c.Started = isPicture
		case isPicture || c.State == codeSequence:
			c.Started, c.State = false, 1<<32-1
			return i - 3
		}
	}
	return avcodec.NotFound
}
