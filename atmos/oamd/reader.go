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

// Ported to Go from src/bitstream.rs in oamd 0.1.3.

package oamd

import "github.com/avsuite-go/ffmpeg/internal/bitio"

// reader reads fields and does not go past a limit. If a field is not complete, the reader fails. After that, all fields are
// zero. Thus a function can examine the result after a group of fields.
type reader struct {
	bits   bitio.Reader
	end    int  // The position of the first bit that the reader must not read.
	failed bool // A field was not complete.
}

// newReader returns a reader for data.
//
// Parameters:
//   - data: the data.
func newReader(data []byte) *reader { return &reader{bits: bitio.NewReader(data), end: len(data) * 8} }

// has tells if there are more bits, and sets failed if not.
//
// Parameters:
//   - n: the number of bits.
func (r *reader) has(n int) bool {
	if r.failed || n > r.end-r.bits.Position() {
		r.failed = true
	}
	return !r.failed
}

// number reads an unsigned number.
//
// Parameters:
//   - n: the number of bits.
func (r *reader) number(n int) int {
	if !r.has(n) {
		return 0
	}
	return int(r.bits.Bits(n))
}

// signed reads a signed number.
//
// Parameters:
//   - n: the number of bits.
func (r *reader) signed(n int) int {
	if !r.has(n) {
		return 0
	}
	return int(r.bits.Signed(n))
}

// flag reads one bit.
func (r *reader) flag() bool { return r.number(1) != 0 }

// extended reads a number that has more bits if the first part has the largest value.
//
// Parameters:
//   - n: the number of bits of the first part.
//   - more: the number of bits of the second part.
func (r *reader) extended(n, more int) int {
	v := r.number(n)
	if v == 1<<n-1 {
		v += r.number(more)
	}
	return v
}

// groups reads a number that has a variable number of groups. A flag after each group tells if one more group follows.
//
// Parameters:
//   - n: the number of bits in a group.
//   - most: the largest number of groups.
func (r *reader) groups(n, most int) int {
	value := 0
	for range most {
		value += r.number(n)
		if !r.flag() {
			break
		}
		value = (value + 1) << n
	}
	return value
}

// skip ignores bits.
//
// Parameters:
//   - n: the number of bits.
func (r *reader) skip(n int) {
	if r.has(n) {
		r.bits.Skip(n)
	}
}
