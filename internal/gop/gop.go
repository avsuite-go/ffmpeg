// The sequence of the pictures for encoders that get each picture with its references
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

// Package gop selects the types, the order and the references of the pictures for an encoder. Encoders of graphics cards that do
// not make these selections use it. It is a port of libavcodec/hw_base_encode.c of FFmpeg 9.1.
package gop

import (
	"math"
	"math/bits"
	"slices"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// Type is the type of a picture.
type Type int

// These are the types.
const (
	Key           Type = iota // A decoder can start here. All earlier references become invalid.
	Intra                     // The picture has no references.
	Predicted                 // The references are earlier pictures.
	Bidirectional             // The references are earlier and later pictures.
)

// maxReferences is the largest number of references in one direction.
const maxReferences = 7

// Limits tells what an encoder can do.
type Limits struct {
	Backward      int  // The number of earlier references of a picture. Zero permits only intra pictures.
	Forward       int  // The number of later references. Zero permits no bidirectional pictures.
	KeepsB        bool // Bidirectional pictures can be references.
	IntraNotKey   bool // Intra pictures can keep the earlier references.
	ManyBackwards bool // A predicted picture uses all available earlier references, and not only the last one.
}

// Choice contains the selections of the user.
type Choice struct {
	Size        int  // The number of pictures from one intra picture to the next.
	B           int  // The number of bidirectional pictures between two other pictures.
	Depth       int  // The largest number of levels of bidirectional pictures.
	KeyInterval int  // The number of intra pictures between two key pictures.
	References  int  // The largest number of references in one direction, or 0.
	Closed      bool // No picture refers to a picture of the next group.
}

// Structure is the structure of the groups of pictures.
type Structure struct {
	Size          int // The number of pictures from one intra picture to the next.
	B             int // The number of bidirectional pictures between two other pictures.
	Depth         int // The number of levels of bidirectional pictures.
	KeyPeriod     int // The number of groups from one key picture to the next.
	Closed        bool
	Backward      int  // The largest number of earlier references.
	ManyBackwards bool // Refer to [Limits].
}

// NewStructure selects the structure of the groups.
//
// Parameters:
//   - l: the limits of the encoder.
//   - c: the selections of the user.
func NewStructure(l Limits, c Choice) Structure {
	s := Structure{Size: max(c.Size, 1), KeyPeriod: 1, Closed: true, Backward: min(l.Backward, maxReferences)}
	if c.References > 0 {
		s.Backward = min(s.Backward, c.References)
	}
	if s.Backward == 0 {
		s.Size = 1
	}
	if s.Size > 1 && l.Forward > 0 && c.B > 0 {
		s.B, s.Depth = c.B, 1
		if l.KeepsB {
			s.Depth = min(max(c.Depth, 1), bits.Len(uint(c.B)))
		}
	}
	if l.IntraNotKey {
		s.Closed, s.KeyPeriod = c.Closed, c.KeyInterval+1
	}
	s.ManyBackwards = l.ManyBackwards
	return s
}

// Kept returns the largest number of pictures that stay available as references.
// The result is 0 if no picture has references.
func (s Structure) Kept() int {
	switch {
	case s.Size <= 1:
		return 0
	case !s.ManyBackwards || s.Backward == 1:
		return 1 + s.Depth
	case s.Depth > 1:
		return s.Backward + s.Depth // The last reference before the current pictures can be a bidirectional picture.
	}
	return max(1+s.Depth, s.Backward)
}

// Picture is a picture with its position in the stream. The type parameter is the data of the encoder.
type Picture[T any] struct {
	Frame       *avutil.Frame
	PTS         int64
	Duration    int64
	Display     int64 // The number of the picture in the order of the input.
	Order       int64 // The number of the picture in the order of the output.
	Type        Type
	Level       int  // The level of a bidirectional picture, from 1.
	Forced      bool // The user wants a key picture here.
	IsReference bool
	Data        T

	Kept     []*Picture[T] // The references that stay available after this picture. It contains this picture if it is a reference.
	Backward []*Picture[T] // The earlier references.
	Forward  []*Picture[T] // The later references.
	Previous *Picture[T]   // The last reference before this picture in the order of the output.

	issued, complete bool

	// These members count the pictures that use this one. The first counter has only the pictures that are not complete.
	users   [2]int
	removed [2]bool
}

// uses calls a function for each picture that this one uses. It calls the function again if the use has two reasons.
//
// Parameters:
//   - do: the function.
func (p *Picture[T]) uses(do func(*Picture[T])) {
	for _, list := range [][]*Picture[T]{p.Backward, p.Forward, p.Kept} {
		for _, other := range list {
			do(other)
		}
	}
	if p.Previous != nil {
		do(p.Previous)
	}
}

// hold increases the counters of a picture that another picture uses.
func (p *Picture[T]) hold() {
	p.users[0]++
	p.users[1]++
}

// refer adds a reference.
//
// Parameters:
//   - target: the reference.
func (p *Picture[T]) refer(target *Picture[T]) {
	if target.Display < p.Display {
		p.Backward = append(p.Backward, target)
	} else {
		p.Forward = append(p.Forward, target)
	}
	target.hold()
}

// keep tells that a picture stays available as a reference after this one. It ignores a picture that it already has.
//
// Parameters:
//   - target: the picture.
func (p *Picture[T]) keep(target *Picture[T]) {
	if slices.Contains(p.Kept, target) {
		return
	}
	p.Kept = append(p.Kept, target)
	target.hold()
}

// follow sets the last reference before this picture.
//
// Parameters:
//   - target: the reference.
func (p *Picture[T]) follow(target *Picture[T]) {
	p.Previous = target
	target.hold()
}

// remove decreases one counter of all pictures that this one uses. It does this only one time.
//
// Parameters:
//   - counter: the number of the counter.
func (p *Picture[T]) remove(counter int) {
	if !p.removed[counter] {
		p.uses(func(other *Picture[T]) { other.users[counter]-- })
		p.removed[counter] = true
	}
}

// Queue holds the pictures from the input until no other picture uses them.
type Queue[T any] struct {
	Structure
	pictures []*Picture[T] // The pictures in the order of the input.
	recent   []*Picture[T] // The last references on the top level. The oldest is the first one.
	ended    bool

	input, output int64
	groups        int // The number of groups since the last key picture.
	members       int // The number of pictures in the current group.
	times         []int64
	firstTime     int64 // The number of the first time in the list.
}

// NewQueue makes a queue without pictures.
//
// Parameters:
//   - s: the structure of the groups.
func NewQueue[T any](s Structure) *Queue[T] { return &Queue[T]{Structure: s} }

// Add puts a frame into the queue.
//
// Parameters:
//   - frame: the frame. The queue becomes an owner.
func (q *Queue[T]) Add(frame *avutil.Frame) *Picture[T] {
	p := &Picture[T]{
		Frame: frame, PTS: frame.PTS, Duration: frame.Duration, Display: q.input,
		Forced: q.input == 0 || frame.Picture == avutil.PictureI,
	}
	q.input++
	q.times = append(q.times, p.PTS)
	q.pictures = append(q.pictures, p)
	return p
}

// End tells that there are no more frames.
func (q *Queue[T]) End() { q.ended = true }

// Next returns the next picture for the encoder. The result is nil if the queue needs more frames, or if it is empty after [End].
func (q *Queue[T]) Next() *Picture[T] {
	p := q.nextB()
	if p == nil {
		p = q.nextTop()
	}
	if p != nil {
		p.issued, p.Order = true, q.output
		q.output++
	}
	return p
}

// nextB returns the first bidirectional picture that has all its references, or nil.
func (q *Queue[T]) nextB() *Picture[T] {
	isReady := func(references []*Picture[T]) bool {
		for _, r := range references {
			if !r.issued {
				return false
			}
		}
		return true
	}
	for _, p := range q.pictures {
		if !p.issued && p.Type == Bidirectional && isReady(p.Backward) && isReady(p.Forward) {
			return p
		}
	}
	return nil
}

// nextTop selects the next picture that is not bidirectional, or nil. It also selects the types of the pictures before it.
func (q *Queue[T]) nextTop() *Picture[T] {
	between, start, found := 0, -1, -1 // The number of pictures between the last picture and the new one, and their positions.
	closed := 0
	if q.Closed || q.groups == q.KeyPeriod {
		closed = 1
	}
	for i, p := range q.pictures {
		if p.issued {
			start = i
			continue
		}
		beforeForced := i+1 < len(q.pictures) && q.pictures[i+1].Forced
		if p.Forced || between == q.B || q.members+between+closed >= q.Size || beforeForced {
			found = i
			break
		}
		between++
	}
	if found < 0 && q.ended && between > 0 {
		found = len(q.pictures) - 1 // The last picture cannot be bidirectional.
		between--
	}
	if found < 0 || q.input <= int64(q.Depth) && !q.ended {
		return nil // The timestamps of the output need more pictures.
	}
	p := q.pictures[found]
	switch {
	case p.Forced:
		p.Type, q.groups, q.members = Key, 1, 1
	case q.members+between < q.Size:
		p.Type = Predicted
		q.members += 1 + between
	case q.groups == q.KeyPeriod:
		p.Type, q.groups, q.members = Key, 1, 1
	default:
		p.Type, q.members = Intra, 1
		q.groups++
	}
	p.IsReference = true
	p.keep(p)
	last := p // The last reference of this part of the stream in the order of the output.
	if p.Type != Key {
		if p.Type == Predicted {
			references := q.pictures[start : start+1]
			if q.ManyBackwards {
				references = q.recent
			}
			for _, r := range references {
				p.refer(r)
			}
		}
		if between > 0 {
			p.keep(q.pictures[start])
		}
		q.keepRecent(p)
		p.follow(q.recent[len(q.recent)-1])
	}
	if between > 0 {
		last = q.arrange(q.pictures[start:found+1], p, 1)
	}
	q.remember(last, p.Type == Key)
	return p
}

// keepRecent tells that the last references stay available, if the structure uses them after the next top picture.
//
// Parameters:
//   - p: the picture after which they stay available.
func (q *Queue[T]) keepRecent(p *Picture[T]) {
	if q.ManyBackwards {
		for _, r := range q.recent[q.oldest():] {
			p.keep(r)
		}
	}
}

// oldest returns the number of references that the list of the last references loses for a new one.
func (q *Queue[T]) oldest() int { return max(len(q.recent)-q.Backward+1, 0) }

// arrange selects the references of bidirectional pictures. The picture in the middle is a reference for the others, if the
// structure has more levels. The result is the last reference in the order of the output.
//
// Parameters:
//   - group: the pictures. The first one and the last one are references that already have their types.
//   - previous: the last reference before these pictures in the order of the output.
//   - level: the level of the pictures.
func (q *Queue[T]) arrange(group []*Picture[T], previous *Picture[T], level int) *Picture[T] {
	first, last := group[0], group[len(group)-1]
	inner := group[1 : len(group)-1]
	add := func(p *Picture[T]) {
		p.Type, p.Level = Bidirectional, level
		for _, r := range []*Picture[T]{first, last} {
			p.refer(r)
			p.keep(r)
		}
		q.keepRecent(p)
		p.follow(previous)
		for r := last; len(r.Forward) > 0; {
			r = r.Forward[0]
			p.keep(r)
		}
	}
	if level == q.Depth || len(inner) == 1 {
		for _, p := range inner {
			add(p)
		}
		return previous
	}
	middle := (len(inner) + 1) / 2
	p := group[middle]
	p.IsReference = true
	p.keep(p)
	add(p)
	previous = p
	if middle > 1 {
		previous = q.arrange(group[:middle+1], previous, level+1)
	}
	return q.arrange(group[middle:], previous, level+1)
}

// remember adds a reference to the list of the last references.
//
// Parameters:
//   - p: the reference.
//   - isFirst: remove all others.
func (q *Queue[T]) remember(p *Picture[T], isFirst bool) {
	removed := q.oldest()
	if isFirst {
		removed = len(q.recent)
	}
	for _, old := range q.recent[:removed] {
		old.users[0]--
	}
	q.recent = append(q.recent[removed:], p)
	p.users[0]++
}

// Complete tells that the encoder has the data of a picture. It returns the pictures that no other picture uses, and removes them
// from the queue.
//
// Parameters:
//   - p: the picture.
func (q *Queue[T]) Complete(p *Picture[T]) (unused []*Picture[T]) {
	p.complete = true
	for i, p := range q.pictures {
		if p.complete && i < len(q.pictures)-1 {
			p.remove(0)
		}
	}
	for _, p := range q.pictures {
		if p.complete && p.users[0] == 0 {
			p.remove(1)
		}
	}
	remaining := q.pictures[:0]
	for _, p := range q.pictures {
		if p.complete && p.users[1] == 0 {
			unused = append(unused, p)
		} else {
			remaining = append(remaining, p)
		}
	}
	clear(q.pictures[len(remaining):])
	q.pictures = remaining
	return unused
}

// Pictures returns the pictures that are in the queue.
func (q *Queue[T]) Pictures() []*Picture[T] { return q.pictures }

// DecodingTime returns the decoding time of a picture. Call it for each picture in the order of the output.
//
// Parameters:
//   - p: the picture.
func (q *Queue[T]) DecodingTime(p *Picture[T]) int64 {
	if q.B == 0 {
		return p.PTS
	}
	depth := int64(q.Depth)
	if p.Order >= depth {
		q.times = q.times[p.Order-depth-q.firstTime:]
		q.firstTime = p.Order - depth
		return q.times[0]
	}
	delay := q.times[min(depth, int64(len(q.times)-1))] - q.times[0]
	if q.times[p.Order] < math.MinInt64+delay {
		return avutil.NoTimestamp
	}
	return q.times[p.Order] - delay
}
