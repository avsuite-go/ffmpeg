// Tests of the decoders for raw video with an unusual order of the samples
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

package packed_test

import (
	"bytes"
	"encoding/binary"
	"strconv"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// setTag selects one of the stream tags.
//
// Parameters:
//   - m: the packet.
//   - tags: the tags.
func setTag(m *codectest.Maker, tags ...string) {
	m.Clip.Tag = binary.LittleEndian.Uint32([]byte(tags[m.IntN(len(tags))]))
}

// makers gives the function that makes a packet for each decoder.
var makers = map[avcodec.ID]func(m *codectest.Maker){
	"r210": func(m *codectest.Maker) { m.Noise((m.Width + 63) / 64 * 256 * m.Height) },
	"avrp": func(m *codectest.Maker) { m.Noise((m.Width + 63) / 64 * 256 * m.Height) },
	"r10k": func(m *codectest.Maker) {
		if setTag(m, "R10k", "R10g", "r10\x00"); m.IntN(2) == 0 {
			m.Clip.Extradata = append([]byte("\x00\x00\x00\x0CDpxE\x00\x00\x00"), byte(m.IntN(2)))
		}
		m.Noise(4 * m.Width * m.Height)
	},
	"y41p":       func(m *codectest.Maker) { m.Noise((m.Width + 7) / 8 * 12 * m.Height) },
	"yuv4":       func(m *codectest.Maker) { m.Noise((m.Width + 1) / 2 * ((m.Height + 1) / 2) * 6) },
	"targa_y216": func(m *codectest.Maker) { m.Noise((m.Width + 3) &^ 3 * 4 * m.Height) },
	"v210": func(m *codectest.Maker) {
		m.Height += 3 // The C version does not decode a picture with less than 4 rows.
		setTag(m, "v210", "bxy2", "C210", "bxy2")
		units := []int{48, 24, 12, 6}
		if size := (m.Width + 47) / 48 * 128; m.IntN(4) == 0 {
			size = size/2 + 4*m.IntN(size/2)
			m.Clip.Options = map[string]string{"custom_stride": strconv.Itoa(size)}
			m.Noise(size * m.Height)
			return
		}
		if m.Clip.Tag == binary.LittleEndian.Uint32([]byte("C210")) && m.IntN(2) == 0 {
			m.Data = append(m.Data, "INFO"...)
			m.Noise(60)
		}
		if m.IntN(4) == 0 {
			m.Width = m.Width&^1 + 2
			m.Noise((m.Width*m.Height + 5) / 6 * 16)
			m.Arguments = []string{"-cpuflags", "0"} // The assembly code of the C version writes after the end of a plane.
			return
		}
		unit := units[m.IntN(4)]
		m.Noise((m.Width + unit - 1) / unit * unit * 8 / 3 * m.Height)
	},
	"v210x": func(m *codectest.Maker) {
		m.Width = m.Width&^1 + 2
		m.Noise((m.Width*m.Height + 5) / 6 * 16)
	},
	"012v": func(m *codectest.Maker) {
		setTag(m, "012v", "a12v")
		m.Width++
		m.Noise((m.Width*8/3 + m.IntN(40)) * m.Height)
	},
	"avui": func(m *codectest.Maker) {
		m.Width, m.Height = m.Width&^1+2, m.Height&^1+2
		if m.IntN(4) == 0 {
			m.Height = 486
		}
		if m.IntN(2) == 0 {
			m.Clip.Extradata = append([]byte("\x00\x00\x00\x08free\x00\x00\x00\x18APRGAPRG0001\x00\x00\x00"), byte(m.IntN(2)), 0, 0, 0, 0)
		}
		size := 2*m.Width*(m.Height+16) + 4
		if m.IntN(2) == 0 {
			m.Clip.BitsPerCodedSample = 32
			size *= 2
		}
		m.Noise(size + 8)
	},
	"avrn": func(m *codectest.Maker) {
		if m.Width = m.Width&^1 + 2; m.IntN(2) == 0 {
			m.Height = m.Height&^1 + 2
			m.Clip.Extradata = make([]byte, 40)
			copy(m.Clip.Extradata[4:], "\x011:1(")
			m.Clip.Extradata[29] = byte(m.IntN(2))
		}
		m.Noise(2*m.Width*(m.Height+2*m.IntN(4)) + 8)
	},
	"frwu": func(m *codectest.Maker) {
		m.Width = m.Width&^1 + 2
		if m.IntN(2) == 0 {
			m.Clip.Options = map[string]string{"change_field_order": "1"}
		}
		m.Data = append(m.Data, "FRW1"...)
		for field := range 2 {
			size := 2*m.Width*((m.Height+1-field)/2) + m.IntN(9)
			m.Little32(0, size)
			m.Noise(size)
		}
	},
}

// TestRandom compares random pictures with those of the C version.
func TestRandom(t *testing.T) {
	for id, fill := range makers {
		codectest.CompareRandom(t, string(id), id, 200, 1, fill)
	}
}

// FuzzDecoders sends damaged packets to the decoders.
func FuzzDecoders(f *testing.F) { codectest.FuzzRandom(f, makers) }

// TestBitpacked reads the two formats of the "bitpacked" decoder. No container of the C version that the test can write has them.
func TestBitpacked(t *testing.T) {
	for _, test := range []struct {
		format avutil.PixelFormat
		bits   int
		data   string
		want   []uint16
	}{
		{avutil.PixelFormatUYVY422, 16, "\x01\x02\x03\x04", []uint16{0x201, 0x403}},
		// The samples are 1, 2, 3 and 4, with 10 bits for each one.
		{avutil.PixelFormatYUV422P10LE, 20, "\x00\x40\x20\x0C\x04", []uint16{2, 4, 1, 3}},
	} {
		clip := codectest.NewClip("bitpacked", "UYVY", 2, 1)
		clip.PixelFormat, clip.BitsPerCodedSample = test.format, test.bits
		clip.Packets = [][]byte{[]byte(test.data)}
		var got []byte
		if failed := clip.Decode(t, func(f *avutil.Frame) error {
			got = codectest.AppendImage(got, f)
			return nil
		}); failed != 0 {
			t.Error("the decoder does not accept the packet")
		}
		if want := avutil.Bytes(test.want); !bytes.Equal(got, want) {
			t.Errorf("%s: got %x, want %x", test.format, got, want)
		}
	}
}
