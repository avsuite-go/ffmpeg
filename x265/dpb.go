// The reference pictures of the x265 encoder
// Copyright (C) 2013-2020 MulticoreWare, Inc
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from encoder/dpb.h, encoder/dpb.cpp and common/slice.cpp in x265 4.2, commit e444744c.

package x265

// filterAcrossPattern selects the pictures where the loop filters change the edges between slices.
const filterAcrossPattern = 0x5f4e4a53

// codedPicture has the results of the encoder for one picture. The encoder uses the memory again for later pictures.
type codedPicture[P sample] struct {
	data  *frameData
	recon *picture[P]
}

// pictureBuffer has the pictures that the encoder uses for predictions.
type pictureBuffer[P sample] struct {
	params         *Parameters
	pictures       []*frame[P] // The last frame that the encoder started is the first element.
	free           []*frame[P]
	freeCoded      []codedPicture[P]
	lastIDR        int
	lastCRA        int
	refreshPending bool // A CRA picture removes the older references when the next picture after it starts.
}

// takeFrame returns a frame for a new source picture.
func (b *pictureBuffer[P]) takeFrame() *frame[P] {
	n := len(b.free) - 1
	if n < 0 {
		return newFrame[P](b.params)
	}
	f := b.free[n]
	b.free = b.free[:n]
	return f
}

// recycle moves the frames that the encoder does not use to the list of the free frames.
func (b *pictureBuffer[P]) recycle() {
	kept := b.pictures[:0]
	for _, f := range b.pictures {
		if f.data.hasReferences || f.users.Load() != 0 {
			kept = append(kept, f)
			continue
		}
		b.freeCoded = append(b.freeCoded, codedPicture[P]{f.data, f.recon})
		f.data, f.recon, f.chromaExtended = nil, nil, false
		b.free = append(b.free, f)
	}
	clear(b.pictures[len(kept):])
	b.pictures = kept
}

// giveCoded gives a frame the memory for the results of the encoder.
//
// Parameters:
//   - f: The frame.
//   - sps, pps: The parameter sets.
func (b *pictureBuffer[P]) giveCoded(f *frame[P], sps *sequenceParameterSet, pps *pictureParameterSet) {
	if n := len(b.freeCoded) - 1; n >= 0 {
		f.data, f.recon = b.freeCoded[n].data, b.freeCoded[n].recon
		b.freeCoded = b.freeCoded[:n]
		f.data.reset()
	} else {
		f.data, f.recon = newFrameData(b.params, sps), newPicture[P](b.params)
		s := f.data.slice
		s.sps, s.pps, s.mergeLimit = sps, pps, b.params.MergeCandidates
		s.endAddress = s.realEndAddress(sps.cusInFrame * b.params.partitions)
	}
	f.data.frame = &f.frameInfo
}

// at returns the picture with a position in the display order, or nil.
//
// Parameters:
//   - order: The position.
func (b *pictureBuffer[P]) at(order int) *frame[P] {
	for _, f := range b.pictures {
		if f.order == order {
			return f
		}
	}
	return nil
}

// sliceKind returns the type of the slices for a type of a frame.
//
// Parameters:
//   - t: The type of the frame.
func sliceKind(t int) int {
	switch {
	case isTypeB(t):
		return sliceB
	case t == typeP:
		return sliceP
	}
	return sliceI
}

// prepare selects the references of a frame before the encoder starts.
//
// Parameters:
//   - f: The frame.
func (b *pictureBuffer[P]) prepare(f *frame[P]) {
	s, p := f.data.slice, b.params
	s.order, s.fieldNumber = f.order, f.fieldNumber
	s.nalType = b.unitKind(f.order, f.low.keyframe)
	if s.isIDR() {
		b.lastIDR = f.order
	}
	s.lastIDR, s.kind = b.lastIDR, sliceKind(f.low.kind)
	f.data.hasReferences = f.low.kind != typeB
	if f.low.kind == typeB {
		if p.TemporalLayers > 0 {
			f.temporal = 1
		}
		switch s.nalType {
		case nalTrailR:
			s.nalType = nalTrailN
			if p.TemporalLayers > 0 {
				s.nalType = nalTSAN
			}
		case nalRADLR, nalRASLR:
			s.nalType-- // The type for pictures without references to them.
		}
	}
	b.pictures = append(b.pictures, nil)
	copy(b.pictures[1:], b.pictures)
	b.pictures[0] = f

	b.refresh(f.order, s)
	b.selectSet(f.order, s, s.sps.maxBuffering[f.temporal])
	b.applySet(f.order, &s.set)

	s.count[0] = min(p.References, s.set.negative)
	if s.kind != sliceI {
		s.count[0] = clip3(1, p.References, s.set.negative)
	}
	s.count[1] = min(1+toInt(p.BPyramid), s.set.positive)
	b.makeLists(f)

	s.lowDelay = true
	if s.kind == sliceB {
		for list := range 2 {
			for _, order := range s.orders[list][:s.count[list]] {
				s.lowDelay = s.lowDelay && order <= s.order
			}
		}
	}
	s.fromList0, s.collocated = s.lowDelay, 0
	s.temporal = s.sps.temporalPrediction
	s.filterAcross = p.Slices <= 1 && filterAcrossPattern>>(f.order%31)&1 != 0
	for list := range 2 {
		for _, r := range f.references[list][:s.count[list]] {
			r.users.Add(1)
		}
	}
}

// makeLists puts the reference pictures into the lists of a slice.
//
// Parameters:
//   - f: The frame.
func (b *pictureBuffer[P]) makeLists(f *frame[P]) {
	s := f.data.slice
	f.references, s.references = [2][maxReferences + 1]*frame[P]{}, [2][maxReferences + 1]*frameData{}
	s.orders = [2][maxReferences + 1]int{}
	if s.kind == sliceI {
		s.count = [2]int{}
		return
	}
	var before, after []*frame[P]
	for i := range s.set.negative + s.set.positive {
		if !s.set.used[i] || s.originalKind == sliceI {
			continue
		}
		r := b.at(s.order + s.set.delta[i])
		if i < s.set.negative {
			before = append(before, r)
		} else {
			after = append(after, r)
		}
	}
	lists := [2][]*frame[P]{append(before[:len(before):len(before)], after...), append(after[:len(after):len(after)], before...)}
	if s.kind != sliceB {
		s.count[1] = 0
	}
	for list, pictures := range lists {
		for i := range s.count[list] {
			r := pictures[i%len(pictures)]
			f.references[list][i], s.references[list][i], s.orders[list][i] = r, r.data, r.order
		}
	}
}

// unitKind returns the type of the units for a picture.
//
// Parameters:
//   - order: The position of the picture in the display order.
//   - keyframe: True if a decoder can start at the picture.
func (b *pictureBuffer[P]) unitKind(order int, keyframe bool) int {
	switch p := b.params; {
	case order == 0:
		return nalIDRNLP
	case keyframe && (p.OpenGOP || p.CRA):
		return nalCRA
	case keyframe && p.RADL != 0:
		return nalIDRWRADL
	case keyframe:
		return nalIDRNLP
	case b.lastCRA != 0 && order < b.lastCRA:
		return nalRASLR
	case b.lastIDR != 0 && order < b.lastIDR:
		return nalRADLR
	}
	return nalTrailR
}

// refresh removes the references that a picture for random access makes unusable.
//
// Parameters:
//   - order: The position of the current picture in the display order.
//   - s: The slice of the current picture.
func (b *pictureBuffer[P]) refresh(order int, s *slice) {
	if s.isIDR() {
		b.release(func(f *frame[P]) bool { return f.order != order })
		return
	}
	if b.refreshPending && order > b.lastCRA {
		b.release(func(f *frame[P]) bool { return f.order != order && f.order != b.lastCRA })
		b.refreshPending = false
	}
	if s.nalType == nalCRA {
		b.refreshPending, b.lastCRA = true, order
	}
}

// release marks pictures as not necessary for later predictions.
//
// Parameters:
//   - unused: The function that returns true for these pictures.
func (b *pictureBuffer[P]) release(unused func(f *frame[P]) bool) {
	for _, f := range b.pictures {
		if unused(f) {
			f.data.hasReferences = false
		}
	}
}

// selectSet makes the set of the pictures that a decoder must keep.
//
// Parameters:
//   - order: The position of the current picture in the display order.
//   - s: The slice of the current picture, which gets the set.
//   - limit: The largest number of pictures in the buffer, with the current picture.
func (b *pictureBuffer[P]) selectSet(order int, s *slice, limit int) {
	set := &s.set
	set.pictures, set.negative, set.positive = 0, 0, 0
	for _, f := range b.pictures {
		if set.pictures >= limit-1 {
			break
		}
		if f.order == order || !f.data.hasReferences || b.lastIDR < order && b.lastIDR > f.order {
			continue
		}
		i := set.pictures
		set.order[i], set.delta[i], set.used[i] = f.order, f.order-order, !s.isIRAP()
		if set.delta[i] < 0 {
			set.negative++
		} else {
			set.positive++
		}
		set.pictures++
	}
	set.sort()
}

// applySet marks the pictures that are not in a set as not necessary.
//
// Parameters:
//   - order: The position of the current picture in the display order.
//   - set: The set.
func (b *pictureBuffer[P]) applySet(order int, set *referenceSet) {
	b.release(func(f *frame[P]) bool {
		if f.order == order {
			return false
		}
		for _, delta := range set.delta[:set.pictures] {
			if f.order == order+delta {
				return false
			}
		}
		return true
	})
}
