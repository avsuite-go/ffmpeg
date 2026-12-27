// Buffer of VVC pictures
// Copyright (C) 2023 Nuo Mi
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

// Ported to Go from libavcodec/vvc/refs.c in FFmpeg 9.1.

package vvc

import "math"

// buffer has the pictures that the decoder keeps for the output or as references.
type buffer struct {
	pictures []*picture // All pictures. The decoder uses the memory of the others again.
	last     uint8      // The number of the last coded sequence in the data.
	shown    uint8      // The number of the coded sequence from which the user gets pictures.
}

// find returns the picture of the last sequence at a position in the output sequence, or nil.
//
// Parameters:
//   - order: the position.
//   - mask: the bits of the position that are known.
//   - current: a picture that the function ignores, or nil.
func (b *buffer) find(order, mask int32, current *picture) *picture {
	for _, p := range b.pictures {
		if p.keep != 0 && p != current && p.sequence == b.last && p.order&mask == order {
			return p
		}
	}
	return nil
}

// remove removes reasons to keep a picture.
//
// Parameters:
//   - reasons: the reasons.
func (p *picture) remove(reasons uint8) {
	if p.keep &^= reasons; p.keep&^damaged == 0 {
		p.keep = 0
	}
}

// each calls a function for the pictures in the buffer.
//
// Parameters:
//   - do: the function.
func (b *buffer) each(do func(p *picture)) {
	for _, p := range b.pictures {
		if p.keep != 0 {
			do(p)
		}
	}
}

// hurry marks the pictures that the user must get first, if the buffer is full.
//
// Parameters:
//   - order: the position of the current picture in the output sequence.
//   - most: the largest number of pictures in the buffer.
func (b *buffer) hurry(order int32, most int) {
	count, first := 0, int32(math.MaxInt32)
	b.each(func(p *picture) {
		if p.sequence != b.shown || p.order == order {
			return
		}
		count++
		if p.keep == keepForOutput {
			first = min(first, p.order)
		}
	})
	if count < most {
		return
	}
	b.each(func(p *picture) {
		if p.keep&keepForOutput != 0 && p.sequence == b.shown && p.order <= first {
			p.keep |= keepFirst
		}
	})
}

// next returns the picture that the user gets now, or nil. The caller must use the picture before a new picture gets its memory.
//
// Parameters:
//   - current: the current picture, or nil at the end of the stream.
//   - mostWaiting: the largest number of pictures that can wait for the output.
//   - dropsOld: true if the user does not get the pictures of the previous sequence.
func (b *buffer) next(current *picture, mostWaiting int, dropsOld bool) *picture {
	for {
		waiting := 0
		var first *picture
		b.each(func(p *picture) {
			if dropsOld && p.keep&keepFirst == 0 && p.order != current.order && p.sequence == b.shown {
				p.remove(keepForOutput)
			}
			if p.keep&keepForOutput != 0 && p.sequence == b.shown {
				waiting++
				if first == nil || p.order < first.order {
					first = p
				}
			}
		})
		switch {
		case current != nil && b.shown == b.last && waiting <= mostWaiting:
			return nil
		case first != nil:
			first.remove(keepForOutput | keepFirst)
			return first
		case b.shown == b.last:
			return nil
		}
		b.shown++
	}
}

// findReferences makes the lists of references of a slice.
//
// Parameters:
//   - s: the slice.
//   - isFirst: true for the first slice of the picture.
func (d *decoder) findReferences(s *slice, isFirst bool) error {
	b, current, l := &d.buffer, d.current, d.current.layout
	if isFirst {
		b.each(func(p *picture) {
			if p != current {
				p.keep = p.keep&^(keepNear|keepFar) | keepSearch
			}
		})
		defer func() {
			for _, p := range b.pictures {
				p.remove(keepSearch)
			}
		}()
	}
	from := &s.RefPicLists
	if l.pps.RPLInfoInPHFlag {
		from = &s.picture.RefPicLists
	}
	lists := new(referenceLists)
	for i := range from {
		if err := d.fillList(lists, i, from, s.picture.order); err != nil {
			return err
		}
		if s.refsActive[i] > lists.counts[i] {
			return invalid("number of references")
		}
		if s.picture.TemporalMVPEnabledFlag && s.CollocatedFromL0Flag == (i == 0) && s.CollocatedRefIdx < lists.counts[i] {
			r := &lists.lists[i][s.CollocatedRefIdx]
			if r.isScaled || r.picture.layout.blockBits != l.blockBits {
				return invalid("size of the picture for the prediction of the motion")
			}
			current.collocated = r.picture
		}
	}
	s.references = lists
	return nil
}

// fillList makes a list of references.
//
// Parameters:
//   - lists: the lists of the slice.
//   - index: the number of the list.
//   - all: the elements of the stream.
//   - order: the position of the current picture in the output sequence.
func (d *decoder) fillList(lists *referenceLists, index int, all *RawRefPicLists, order int32) error {
	l, from := d.current.layout, &all[index]
	size := int32(1) << uint(l.pocBits())
	near, cycles := order, int32(0)
	far := 0 // The number of long-term references.
	for i := range from.List.Entries {
		e := &from.List.Entries[i]
		if e.InterLayerFlag {
			return unsupported("references to other layers")
		}
		if e.STFlag {
			delta := int32(e.AbsDeltaPOC)
			if i == 0 || !l.WeightedPredFlag && !l.WeightedBipredFlag {
				delta++
			}
			if e.STRPEntrySignFlag {
				delta = -delta
			}
			near += delta
			if err := d.addReference(lists, index, reference{order: near}, -1); err != nil {
				return err
			}
			continue
		}
		position, mask := int32(e.POCLsb), size-1
		if from.List.LTRPInHeaderFlag {
			position = int32(from.LongTerm[far].POCLsb)
		}
		if t := &from.LongTerm[far]; t.DeltaPOCMsbCyclePresentFlag {
			cycles += int32(t.DeltaPOCMsbCycle)
			position += order - cycles*size - order&(size-1)
			mask = -1
		}
		far++
		if err := d.addReference(lists, index, reference{order: position, far: true}, mask); err != nil {
			return err
		}
	}
	return nil
}

// addReference adds a picture to a list. It makes the picture if it is absent.
//
// Parameters:
//   - lists: the lists of the slice.
//   - index: the number of the list.
//   - r: the reference without its picture.
//   - mask: the bits of the position that are known.
func (d *decoder) addReference(lists *referenceLists, index int, r reference, mask int32) error {
	current, count := d.current, &lists.counts[index]
	if mask == -1 && r.order == current.order || *count >= mostListed {
		return invalid("position of a reference")
	}
	p := d.buffer.find(r.order, mask, current)
	if !isRandomAccess(d.kind) && (p == nil || p.keep&damaged != 0) && !d.isRecovering() {
		if !d.settings.showDamaged {
			return invalid("position of a reference")
		}
		current.keep |= damaged
	}
	if p == nil {
		p = d.newPicture(current.layout)
		p.fill(current.layout.depth)
		p.order, p.sequence, p.keep = r.order, d.buffer.last, damaged
		p.complete()
	}
	r.picture = p
	if err := r.setScale(current); err != nil {
		return err
	}
	lists.lists[index][*count] = r
	*count++
	p.keep &^= keepNear | keepFar
	if r.far {
		p.keep |= keepFar
	} else {
		p.keep |= keepNear
	}
	return nil
}

// setScale compares the size of the reference with that of the current picture.
//
// Parameters:
//   - current: the current picture.
func (r *reference) setScale(current *picture) error {
	l, other := current.layout, r.picture.layout
	from, to := &r.picture.window, &current.window
	isSameSize := l.width == other.width && l.height == other.height
	r.isScaled = len(l.subpictures) != len(other.subpictures) || !isSameSize || *from != *to
	if !r.isScaled {
		return nil
	}
	least := max(8, l.cellSize)
	if to.width*2 < from.width || to.height*2 < from.height || to.width > from.width*8 || to.height > from.height*8 ||
		to.width*l.PicWidthMaxInLumaSamples < from.width*(l.width-least) ||
		to.height*l.PicHeightMaxInLumaSamples < from.height*(l.height-least) {
		return invalid("size of a reference")
	}
	r.scaleX = (from.width<<14 + to.width>>1) / to.width
	r.scaleY = (from.height<<14 + to.height>>1) / to.height
	return nil
}

// findSymmetric finds the references for the blocks with opposite differences of the motion vectors. One reference is before the
// current picture in the output sequence, and the other one is after it.
//
// Parameters:
//   - order: the position of the current picture in the output sequence.
func (s *slice) findSymmetric(order int32) {
	nearest := func(list int, sign int32) int {
		found, least := -1, int32(0)
		for i := range s.refsActive[list] {
			r := &s.references.lists[list][i]
			if distance := (order - r.order) * sign; !r.far && distance > 0 && (found < 0 || distance < least) {
				found, least = i, distance
			}
		}
		return found
	}
	if s.symmetric = [2]int{nearest(0, 1), nearest(1, -1)}; s.symmetric[0] < 0 || s.symmetric[1] < 0 {
		s.symmetric = [2]int{nearest(0, -1), nearest(1, 1)}
	}
}
