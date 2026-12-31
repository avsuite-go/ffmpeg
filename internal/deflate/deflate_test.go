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

package deflate_test

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"hash/crc32"
	"io"
	"math/rand/v2"
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/deflate"
)

// kinds is the number of different contents from [testData].
const kinds = 4

// testData returns bytes for a test.
//
// Parameters:
//   - kind: 0 for noise, 1 for long runs, 2 for copies of earlier bytes, 3 for small numbers.
//   - size: the number of bytes.
func testData(kind, size int) []byte {
	random := rand.New(rand.NewPCG(uint64(kind), uint64(size)))
	data := make([]byte, 0, size+1000)
	for len(data) < size {
		switch {
		case kind == 1:
			data = append(data, bytes.Repeat([]byte{byte(random.IntN(20))}, random.IntN(600))...)
		case kind == 2 && len(data) > 100 && random.IntN(3) > 0:
			distance := random.IntN(min(len(data), 40000)) + 1
			data = append(data, data[len(data)-distance:][:min(distance, random.IntN(300))]...)
		case kind == 3:
			data = append(data, byte(min(random.IntN(256), random.IntN(256), random.IntN(256))))
		default:
			data = append(data, byte(random.Uint32()))
		}
	}
	return data[:size]
}

// checksums has the checksum of the compressed data for each level and each kind of contents. The library zlib 1.3 gives the same
// data.
var checksums = [10][kinds]uint32{
	{0x283ff48b, 0x6c297e40, 0xf0686cd1, 0xdfacce7e},
	{0x5bc8cf68, 0xe986c869, 0xcf9d2e76, 0x85a84054},
	{0x3f350706, 0x3b3fd1f2, 0xca0b87f6, 0x609a0fc3},
	{0x3f350706, 0xdf3c666e, 0xa7a81235, 0x609a0fc3},
	{0x07b6a79c, 0xe1dba60d, 0x12c56820, 0x6cd33f34},
	{0x07b6a79c, 0xf9a35b5c, 0x568f6d0b, 0x6cd33f34},
	{0x764f140c, 0x219aa359, 0xfef4487a, 0x388a0828},
	{0x6f652f53, 0xca02871b, 0xe6183772, 0x2f535a46},
	{0x6f652f53, 0x6e8375ad, 0x0a0cb82e, 0x2f535a46},
	{0x6f652f53, 0xaa35ff6d, 0x72e524fa, 0x2f535a46},
}

// TestWriter compresses data in rows, compares the checksum and decompresses the data.
func TestWriter(t *testing.T) {
	const size, row, block = 150000, 1000, 4096
	for level := range checksums {
		for kind := range kinds {
			data := testData(kind, size)
			var got []byte
			w := deflate.NewWriter(level, block, func(part []byte) {
				if len(part) > block {
					t.Errorf("a part has %d bytes", len(part))
				}
				got = append(got, part...)
			})
			w.Write(data[:777]) // The second stream does not depend on the first one.
			w.Finish()
			got = got[:0]
			for start := 0; start < size; start += row {
				w.Write(data[start:][:row])
			}
			w.Finish()
			if checksum := crc32.ChecksumIEEE(got); checksum != checksums[level][kind] {
				t.Errorf("level %d, contents %d: the checksum is %#08x, want %#08x", level, kind, checksum, checksums[level][kind])
			}
			check(t, got, data)
		}
	}
}

// check decompresses data and compares it.
//
// Parameters:
//   - t: the test.
//   - packed: the compressed data.
//   - want: the original data.
func check(t *testing.T, packed, want []byte) {
	t.Helper()
	r, err := zlib.NewReader(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("got %d bytes, want %d; %v", len(got), len(want), err)
	}
}

// FuzzCompress compresses data in one step and decompresses it.
func FuzzCompress(f *testing.F) {
	for _, size := range []int{0, 1, 2, 3, 300, 70000} {
		f.Add(testData(2, size), 6)
	}
	f.Fuzz(func(t *testing.T, data []byte, level int) {
		level = int(uint(level) % 10)
		packed := deflate.Compress(data, level, deflate.Bound(len(data)))
		if len(packed) > deflate.Bound(len(data)) {
			t.Errorf("%d bytes become %d bytes", len(data), len(packed))
		}
		check(t, packed, data)
	})
}

// BenchmarkWriter measures the speed of each level.
func BenchmarkWriter(b *testing.B) {
	data := testData(2, 1<<20)
	for _, level := range []int{0, 1, 3, 4, 6, 9} {
		b.Run(fmt.Sprint(level), func(b *testing.B) {
			w := deflate.NewWriter(level, 4096, func([]byte) {})
			b.SetBytes(int64(len(data)))
			for b.Loop() {
				w.Write(data)
				w.Finish()
			}
		})
	}
}

// TestSync writes data in parts. A decoder must get each part before the subsequent part.
func TestSync(t *testing.T) {
	const size, parts = 60000, 6
	for level := range checksums {
		for kind := range kinds {
			data := testData(kind, size)
			p := deflate.NewPacker(level, 4096)
			for range 2 { // The second stream does not depend on the first one.
				p.Out = p.Out[:0]
				p.Reset()
				for i := range parts {
					p.Sync(data[i*size/parts : (i+1)*size/parts])
					r, err := zlib.NewReader(bytes.NewReader(p.Out))
					if err != nil {
						t.Fatal(err)
					}
					want := data[:(i+1)*size/parts]
					got := make([]byte, len(want))
					if _, err := io.ReadFull(r, got); err != nil || !bytes.Equal(got, want) {
						t.Fatalf("level %d, contents %d, part %d: the data are different; %v", level, kind, i, err)
					}
				}
			}
		}
	}
}

// TestPacker compares the output of a packer that compresses more than one time with that of new ones.
func TestPacker(t *testing.T) {
	p := deflate.NewPacker(6, 4096)
	for kind := range kinds {
		data := testData(kind, 5000)
		got := p.Append([]byte("start"), data)
		if want := deflate.Compress(data, 6, 4096); !bytes.Equal(got[5:], want) || string(got[:5]) != "start" {
			t.Errorf("contents %d: the output is different", kind)
		}
	}
}
