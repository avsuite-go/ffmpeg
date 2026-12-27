// Copyright 2025-2026 Rainbaby
//
// This file is part of ffmpeg-go.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package emdf

import (
	"reflect"
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// frame makes a frame.
//
// Parameters:
//   - fields: the size and the value of each number.
func frame(fields ...[2]uint32) []byte {
	w := bitio.NewWriter(nil)
	for _, f := range fields {
		w.Bits(int(f[0]), f[1])
	}
	w.Bits(4, 0b0100) // The size of the protection.
	w.Bits(8, 0)
	return w.Bytes()
}

// TestParse examines frames with different configurations of the payloads.
func TestParse(t *testing.T) {
	for _, test := range []struct {
		name string
		data []byte
		want []Payload
	}{
		{"empty", frame([2]uint32{5, 0}, [2]uint32{5, 0}), nil},
		{"two payloads", frame(
			[2]uint32{5, 0},
			// The first payload has a time, a duration, a group, data for the codec and a priority.
			[2]uint32{5, ObjectMetadata}, [2]uint32{1, 1}, [2]uint32{12, 100 << 1}, [2]uint32{1, 1}, [2]uint32{12, 0}, [2]uint32{1, 1},
			[2]uint32{3, 0}, [2]uint32{1, 1}, [2]uint32{8, 0}, [2]uint32{1, 0}, [2]uint32{7, 0}, [2]uint32{9, 2 << 1}, [2]uint32{16, 0x1234},
			[2]uint32{5, JointCoding}, [2]uint32{4, 0}, [2]uint32{1, 1}, [2]uint32{9, 1 << 1}, [2]uint32{8, 0x56},
			[2]uint32{5, 0},
		), []Payload{{ObjectMetadata, 100, []byte{0x12, 0x34}, true}, {JointCoding, 0, []byte{0x56}, false}}},
	} {
		got, err := Parse(test.data)
		if err != nil || !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s gives %v and the error %v, want %v", test.name, got, err, test.want)
		}
	}
}

// TestSize makes sure that a payload cannot be larger than the frame. All numbers in this frame have more than one group of bits.
func TestSize(t *testing.T) {
	data := frame(
		[2]uint32{2, 3}, [2]uint32{3, 1 << 1}, [2]uint32{3, 7}, [2]uint32{4, 2 << 1}, // The version and the key.
		[2]uint32{5, 31}, [2]uint32{6, 4 << 1}, [2]uint32{4, 0}, [2]uint32{1, 1}, // The type and the configuration of the payload.
		[2]uint32{9, 0<<1 | 1}, [2]uint32{9, 0 << 1}, [2]uint32{32, 0}, // The size is (0 + 1) * 256 bytes.
	)
	if payloads, err := Parse(data); err == nil {
		t.Errorf("the result is %v, want an error", payloads)
	}
}

// FuzzParse gives incorrect frames to the parser. It must not stop the program or use too much memory.
func FuzzParse(f *testing.F) {
	f.Add([]byte{0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		payloads, err := Parse(data)
		size := 0
		for _, p := range payloads {
			size += len(p.Data)
		}
		if err == nil && size > len(data) {
			t.Errorf("the payloads have %d bytes, but the frame has %d", size, len(data))
		}
	})
}
