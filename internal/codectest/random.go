// Random packets for the tests of video decoders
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

package codectest

import (
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
)

// Maker makes the packets with random pictures of one codec.
type Maker struct {
	*rand.Rand
	Data          []byte
	Width, Height int
	// Clip is the stream. A function that makes a packet can change its parameters and options.
	Clip *Clip
	// Arguments are more arguments for the C version.
	Arguments []string
}

// Big adds numbers with 16 bits, big-endian.
//
// Parameters:
//   - values: the numbers.
func (m *Maker) Big(values ...int) {
	for _, v := range values {
		m.Data = binary.BigEndian.AppendUint16(m.Data, uint16(v))
	}
}

// Big32 adds numbers with 32 bits, big-endian.
//
// Parameters:
//   - values: the numbers.
func (m *Maker) Big32(values ...int) {
	for _, v := range values {
		m.Data = binary.BigEndian.AppendUint32(m.Data, uint32(v))
	}
}

// Little adds numbers with 16 bits, little-endian.
//
// Parameters:
//   - values: the numbers.
func (m *Maker) Little(values ...int) {
	for _, v := range values {
		m.Data = binary.LittleEndian.AppendUint16(m.Data, uint16(v))
	}
}

// Little32 adds numbers with 32 bits, little-endian.
//
// Parameters:
//   - values: the numbers.
func (m *Maker) Little32(values ...int) {
	for _, v := range values {
		m.Data = binary.LittleEndian.AppendUint32(m.Data, uint32(v))
	}
}

// Noise adds random bytes.
//
// Parameters:
//   - count: the number of bytes.
func (m *Maker) Noise(count int) {
	for range count {
		m.Data = append(m.Data, byte(m.Uint32()))
	}
}

// One returns one of the values.
//
// Parameters:
//   - values: the values.
func (m *Maker) One(values ...int) int { return values[m.IntN(len(values))] }

// PackBits adds random bytes with the PackBits compression.
//
// Parameters:
//   - size: the number of bytes after the decompression.
//   - unit: the number of bytes that a run repeats.
func (m *Maker) PackBits(size, unit int) {
	for size > 0 {
		count := 1 + m.IntN(min(size/unit, 60))
		if size -= count * unit; count > 1 && m.IntN(2) == 0 {
			m.Data = append(m.Data, byte(257-count))
			m.Noise(unit)
		} else {
			m.Data = append(m.Data, byte(count-1))
			m.Noise(count * unit)
		}
	}
}

// newMaker makes a clip with random packets.
//
// Parameters:
//   - id: the codec.
//   - seed: selects the random numbers.
//   - packets: the number of packets.
//   - fill: makes a packet.
func newMaker(id avcodec.ID, seed uint64, packets int, fill func(m *Maker)) *Maker {
	r := rand.New(rand.NewPCG(seed, 1))
	m := &Maker{Rand: r, Width: 1 + r.IntN(60), Height: 1 + r.IntN(30), Clip: NewClip(id, "TEST", 0, 0)}
	for range packets {
		m.Data = nil
		fill(m)
		m.Clip.Packets = append(m.Clip.Packets, m.Data)
	}
	m.Clip.Width, m.Clip.Height = m.Width, m.Height
	return m
}

// RandomClip makes a clip with random packets.
//
// Parameters: refer to newMaker.
func RandomClip(id avcodec.ID, seed uint64, packets int, fill func(m *Maker)) *Clip {
	return newMaker(id, seed, packets, fill).Clip
}

// CompareRandom compares the pictures from random packets with those of the C version. At least half of the packets must be correct.
//
// Parameters:
//   - t: the test.
//   - name: the name of the decoder.
//   - id: the codec.
//   - count: the number of clips.
//   - packets: the number of packets in each clip.
//   - fill: makes a packet.
func CompareRandom(t *testing.T, name string, id avcodec.ID, count, packets int, fill func(m *Maker)) {
	t.Helper()
	good := 0
	for seed := range count {
		m := newMaker(id, uint64(seed), packets, fill)
		if strings.HasSuffix(m.Clip.Summary(t), " 0 00000000") {
			continue // The C version does not start without a picture.
		}
		good++
		t.Run(fmt.Sprint(name, seed), func(t *testing.T) {
			t.Parallel()
			arguments := append(m.Arguments, "-c:v", name)
			for option, value := range m.Clip.Options {
				arguments = append(arguments, "-"+option, value)
			}
			m.Clip.Compare(t, arguments...)
		})
	}
	if good < count/2 {
		t.Errorf("%s: only %d correct pictures", name, good)
	}
}

// FuzzRandom sends damaged packets to decoders. The decoders must not stop the program.
//
// Parameters:
//   - f: the fuzz test.
//   - makers: gives the function that makes a correct packet for each codec.
func FuzzRandom(f *testing.F, makers map[avcodec.ID]func(m *Maker)) {
	for id := range makers {
		for seed := range uint64(4) {
			f.Add(string(id), seed, newMaker(id, seed, 1, makers[id]).Data)
		}
	}
	f.Fuzz(func(t *testing.T, name string, seed uint64, data []byte) {
		fill := makers[avcodec.ID(name)]
		if fill == nil {
			t.Skip()
		}
		m := newMaker(avcodec.ID(name), seed, 1, fill)
		m.Clip.Packets = [][]byte{data, m.Data, data}
		m.Clip.Summary(t)
	})
}
