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

// Ported to Go from truehd/src/structs/evolution.rs in truehd 0.9.0.

// Package emdf reads the Extensible Metadata Delivery Format. Its frames contain payloads for different programs. For
// example, TrueHD and E-AC-3 streams have the object audio metadata of Dolby Atmos in such payloads. Refer to ETSI TS 102 366,
// annex H. For TrueHD, the name of a frame is Evolution frame.
package emdf

import (
	"fmt"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// These are the types of a payload that are for Dolby Atmos.
const (
	ObjectMetadata = 11 // The positions of the objects.
	JointCoding    = 14 // The data to calculate the objects from the channels of an E-AC-3 stream.
)

// Payload is one payload of a frame.
type Payload struct {
	ID     int
	Offset int // The number of samples from the start of the frame. It is zero if the frame does not tell it.
	Data   []byte
	// HasCodecData is a flag that the ETSI standard makes necessary for the payloads of Dolby Atmos in E-AC-3. The usual encoders
	// do not set it.
	HasCodecData bool
}

// errFrame is the error for an incorrect frame.
var errFrame = fmt.Errorf("incorrect frame with metadata: %w", avutil.ErrInvalidData)

// Parse reads the payloads of a frame. The data does not include the synchronization word and the size that a frame has in an
// E-AC-3 stream.
//
// Parameters:
//   - data: the frame. There can be data after it.
func Parse(data []byte) (payloads []Payload, err error) {
	r := bitio.NewReader(data)
	extended(&r, 2, 2) // The version.
	extended(&r, 3, 3) // The number of the key for the protection.
	for {
		id := extended(&r, 5, 5)
		if r.Left() < 0 {
			return nil, errFrame
		}
		if id == 0 {
			return payloads, nil // The protection follows.
		}
		p := Payload{ID: int(id)}
		p.readConfiguration(&r)
		size := int(variable(&r, 8))
		if size*8 > r.Left() {
			return nil, errFrame
		}
		p.Data = make([]byte, size)
		for i := range p.Data {
			p.Data[i] = byte(r.Bits(8))
		}
		payloads = append(payloads, p)
	}
}

// readConfiguration reads the time of a payload and the rules for other programs.
//
// Parameters:
//   - r: the frame.
func (p *Payload) readConfiguration(r *bitio.Reader) {
	hasOffset := r.Flag()
	if hasOffset {
		p.Offset = int(variable(r, 11))
	}
	if r.Flag() {
		variable(r, 11) // The duration.
	}
	if r.Flag() {
		variable(r, 2) // The number of the group.
	}
	if p.HasCodecData = r.Flag(); p.HasCodecData {
		r.Skip(8)
	}
	if r.Flag() { // Programs that do not know the payload must remove it.
		return
	}
	isAligned := !hasOffset && r.Flag()
	if isAligned {
		r.Skip(2) // These tell what to do if a frame occurs two times, or if a program removes a frame.
	}
	if hasOffset || isAligned {
		r.Skip(5 + 2) // The priority, and the permission to process the audio.
	}
}

// extended reads a number that continues if it has the largest value.
//
// Parameters:
//   - r: the frame.
//   - n: the number of bits.
//   - more: the number of bits in each of the next groups.
func extended(r *bitio.Reader, n, more int) uint32 {
	v := r.Bits(n)
	if v == 1<<n-1 {
		v += variable(r, more)
	}
	return v
}

// variable reads a number that has groups of bits. A flag after each group tells if one more group follows.
//
// Parameters:
//   - r: the frame.
//   - n: the number of bits in a group.
func variable(r *bitio.Reader, n int) uint32 {
	const most = 32 / 2 // More groups cannot change a number with 32 bits.
	value := uint32(0)
	for range most {
		value += r.Bits(n)
		if !r.Flag() {
			break
		}
		value = (value + 1) << n
	}
	return value
}
