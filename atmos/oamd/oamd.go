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

// Ported to Go from src/payload.rs in oamd 0.1.3.

// Package oamd reads object audio metadata. In a Dolby Atmos stream, this metadata gives the position, the size and the gain
// of each object. TrueHD and E-AC-3 streams have the same syntax.
//
// A payload has a [Program], which gives the meaning of each channel, and a list of elements. The [Objects] element has the
// positions. The other elements help a renderer with other loudspeakers or with headphones.
package oamd

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/avsuite-go/ffmpeg/atmos/emdf"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// errMetadata is the error for incorrect metadata.
var errMetadata = fmt.Errorf("incorrect object audio metadata: %w", avutil.ErrInvalidData)

// errIncomplete is the error for metadata that ends too early.
var errIncomplete = fmt.Errorf("the object audio metadata is not complete: %w", avutil.ErrInvalidData)

// These are the types of an element.
const (
	elementObjects = 1 + iota
	elementTrim
	elementHeadphones
	elementDialog
	elementExtended
	elementBed
)

// Metadata is the contents of one payload. An element is nil if the payload does not have it.
type Metadata struct {
	// Offset is the number of samples from the start of the frame to the start of the payload. It comes from the container
	// of the payload, not from the payload.
	Offset int

	ObjectCount int // The number of objects, which includes the channels of the beds.
	Program     Program

	Objects    *Objects
	Trim       *Trim
	Extended   *Extended
	Headphones *Headphones
	Dialog     *Dialog
	BedDownmix *BedDownmix
}

// List contains the metadata of a frame, with the earliest payload first. It implements [avutil.FrameData].
type List struct{ Payloads []*Metadata }

// FrameDataName implements [avutil.FrameData].
func (*List) FrameDataName() string { return "Object audio metadata" }

// DependsOnChannels implements [avutil.FrameData].
func (*List) DependsOnChannels() bool { return true }

// FromPayloads reads the metadata in the payloads of a frame. It ignores an incorrect payload, because the audio does not depend
// on it. The result is nil if there is no metadata.
//
// Parameters:
//   - payloads: the payloads. They can also have different types.
func FromPayloads(payloads []emdf.Payload) *List {
	var list List
	for _, p := range payloads {
		if p.ID != emdf.ObjectMetadata {
			continue
		}
		if m, err := Parse(p.Data); err == nil {
			m.Offset = p.Offset
			list.Payloads = append(list.Payloads, m)
		}
	}
	if list.Payloads == nil {
		return nil
	}
	slices.SortStableFunc(list.Payloads, func(a, b *Metadata) int { return cmp.Compare(a.Offset, b.Offset) })
	return &list
}

// Parse reads a payload.
//
// Parameters:
//   - data: the payload.
func Parse(data []byte) (*Metadata, error) {
	r := newReader(data)
	if version := r.extended(2, 3); version != 0 {
		return nil, fmt.Errorf("version %d of the object audio metadata: %w", version, avutil.ErrUnsupported)
	}
	m := &Metadata{ObjectCount: r.extended(5, 7) + 1}
	m.Program = readProgram(r, m.ObjectCount)
	hasAlternate := r.flag()
	for range r.extended(4, 5) {
		if err := m.readElement(r, hasAlternate); err != nil {
			return nil, err
		}
	}
	switch {
	case r.failed:
		return nil, errIncomplete
	case m.Objects != nil && m.Program.Anchored() > m.ObjectCount, !m.isConsistent():
		return nil, errMetadata
	}
	return m, nil
}

// isConsistent tells if the element with the extended data has the same number of blocks as the element with the objects.
func (m *Metadata) isConsistent() bool {
	if m.Objects == nil || m.Extended == nil {
		return true
	}
	count := len(m.Objects.Updates)
	for _, blocks := range m.Extended.Divergence {
		if len(blocks) != count {
			return false
		}
	}
	for _, blocks := range m.Extended.Offsets {
		if len(blocks) != count {
			return false
		}
	}
	return true
}

// readElement reads one element.
//
// Parameters:
//   - r: the payload.
//   - hasAlternate: each element has the number of an alternative program.
func (m *Metadata) readElement(r *reader, hasAlternate bool) (err error) {
	kind := r.number(4)
	size := (r.groups(4, 4) + 1) * 8
	start, limit := r.bits.Position(), r.end
	isComplete := size <= limit-start
	end := min(start+size, limit)
	r.end = end
	if hasAlternate {
		r.skip(4)
	}
	r.skip(1) // A flag tells programs that do not know the element to remove it.

	switch kind {
	case elementObjects:
		r.end = limit // Some encoders give a size that is too small after a change of the stream.
		m.Objects, err = readObjects(r, m)
	case elementTrim:
		m.Trim = readTrim(r, m.ObjectCount)
	case elementHeadphones:
		m.Headphones = readHeadphones(r, m)
	case elementDialog:
		m.Dialog = readDialog(r, m.ObjectCount)
	case elementExtended:
		m.Extended = readExtended(r, m.Objects)
	case elementBed:
		m.readBedDownmix(r, isComplete)
	}
	if err == nil && r.failed {
		err = errIncomplete
	}
	if position := r.bits.Position(); position < end {
		r.skip(end - position)
	}
	r.end = limit
	return err
}

// readBedDownmix reads the element for the downmix of a bed. The other elements are useful without it, thus an error does not
// stop the function that reads the payload.
//
// Parameters:
//   - r: the payload.
//   - isComplete: the payload contains the full element.
func (m *Metadata) readBedDownmix(r *reader, isComplete bool) {
	if !isComplete || m.BedDownmix != nil || r.failed {
		return
	}
	if bed := readBedDownmix(r, &m.Program); !r.failed {
		m.BedDownmix = bed
	}
	r.failed = false
}

// Positions returns the positions of an object for each update.
//
// Parameters:
//   - object: the index of the object.
func (m *Metadata) Positions(object int) []Position {
	if m.Objects == nil {
		return nil
	}
	blocks := m.Objects.Blocks[object]
	positions := make([]Position, len(blocks))
	for i := range blocks {
		p := blocks[i].Position
		if m.Extended != nil && object < len(m.Extended.Offsets) {
			offset := m.Extended.Offsets[object][i]
			for axis := range p {
				p[axis] += offset[axis]
			}
		}
		positions[i] = p.toRoom()
	}
	return positions
}
