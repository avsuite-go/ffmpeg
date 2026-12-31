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

package lzw_test

import (
	"bytes"
	stdlib "compress/lzw"
	"math/rand/v2"
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/lzw"
)

// blocks divides data into the blocks of a GIF file. The last block is empty.
//
// Parameters:
//   - data: the data.
func blocks(data []byte) (out []byte) {
	const largest = 255
	for len(data) > 0 {
		n := min(largest, len(data))
		out = append(append(out, byte(n)), data[:n]...)
		data = data[n:]
	}
	return append(out, 0)
}

// TestRead decompresses data from the standard library, and reads it in parts.
func TestRead(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for _, size := range []int{2, 5, 8} {
		want := make([]byte, 50000)
		for i := range want {
			want[i] = byte(min(random.IntN(1<<size), random.IntN(1<<size))) // The small values occur more frequently.
		}
		var packed bytes.Buffer
		w := stdlib.NewWriter(&packed, stdlib.LSB, size)
		w.Write(want)
		w.Close()
		file := append(blocks(packed.Bytes()), "end"...)
		var d lzw.Decoder
		if err := d.Reset(size, file, false); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(want)+10)
		n := d.Read(got[:1234])
		n += d.Read(got[n:])
		if !bytes.Equal(got[:n], want) {
			t.Errorf("%d bits: the decoder gives %d different bytes", size, n)
		}
		// As in FFmpeg, the empty block stays if all bytes of the block before it are necessary.
		if left := len(file) - d.Finish() - len("end"); left < 0 || left > 1 {
			t.Errorf("%d bits: %d bytes stay", size, left)
		}
	}
}

// FuzzRead makes sure that damaged data does not stop the program.
func FuzzRead(f *testing.F) {
	f.Add([]byte{4, 0x84, 0x8F, 0xA9, 0xCB, 0}, 2, false)
	f.Add([]byte{0x80, 0x0B, 0x60, 0x50, 0x22, 0x0C, 0x0C, 0x85, 0x01}, 8, true)
	f.Fuzz(func(t *testing.T, data []byte, size int, tiff bool) {
		var d lzw.Decoder
		if d.Reset(size, data, tiff) == nil {
			d.Read(make([]byte, 10000))
			d.Finish()
		}
	})
}

// testData returns bytes in which the small values occur more frequently, and with some bytes that repeat.
//
// Parameters:
//   - size: the number of bytes.
func testData(size int) []byte {
	random := rand.New(rand.NewPCG(3, uint64(size)))
	data := make([]byte, size)
	for i := range data {
		if data[i] = byte(min(random.IntN(256), random.IntN(256))); i >= 300 && random.IntN(9) != 0 {
			data[i] = data[i-300]
		}
	}
	return data
}

// TestEncoder compresses data in parts, and gives it to the decoder.
func TestEncoder(t *testing.T) {
	var e lzw.Encoder
	for _, size := range []int{0, 1, 2, 255, 3838, 3839, 3840, 100000} {
		for _, tiff := range []bool{false, true} {
			want := testData(size)
			e.Reset(tiff, nil)
			e.Write(want[:size/3])
			e.Write(want[size/3:])
			packed := e.Finish()
			if !tiff {
				packed = blocks(packed)
			}
			var d lzw.Decoder
			if err := d.Reset(8, packed, tiff); err != nil {
				t.Fatal(err)
			}
			got := make([]byte, size+1)
			if n := d.Read(got); !bytes.Equal(got[:n], want) {
				t.Errorf("%d bytes, TIFF %v: the decoder gives %d different bytes", size, tiff, n)
			}
		}
	}
}

// BenchmarkEncoder measures the speed of the encoder.
func BenchmarkEncoder(b *testing.B) {
	data := testData(1 << 20)
	b.SetBytes(int64(len(data)))
	var e lzw.Encoder
	var buffer []byte
	for b.Loop() {
		e.Reset(false, buffer)
		e.Write(data)
		buffer = e.Finish()
	}
}
