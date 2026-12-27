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

package oamd

import (
	"fmt"
	"math"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// Position is a point in the room. The values are for the axes X (from left to right), Y and Z (from bottom to top).
//
// A [Block] has the values of the stream: X and Y are from 0 to 1, and Y is 0 at the front. [Metadata.Positions] and
// [Speaker.Position] use values from -1 to 1, and Y is 1 at the front.
type Position [3]float64

// toRoom converts a position of the stream to the values from -1 to 1.
func (p Position) toRoom() Position {
	limit := func(v, low float64) float64 { return min(max(v, low), 1) }
	return Position{(limit(p[0], 0) - 0.5) * 2, (0.5 - limit(p[1], 0)) * 2, limit(p[2], -1)}
}

// MinusInfinity is the value of [Block.Gain] for an object without sound.
const MinusInfinity = -128

// Objects is the element that has the state of all objects.
type Objects struct {
	Offset  int       // The number of samples from the start of the payload to the first update.
	Updates []Update  // The times of the updates.
	Blocks  [][]Block // The state for each object and for each update.
}

// Update is the time of a change of the objects.
type Update struct {
	Offset int // The number of samples after [Objects.Offset].
	Ramp   int // The number of samples from the old state to the new state.
}

// Block is the state of an object after an update.
type Block struct {
	Active   bool
	Anchored bool // The object is a channel of a bed or of the intermediate spatial format, and has no place.
	Level
	Place
}

// Level is the part of a [Block] that all objects have.
type Level struct {
	Gain     int     // The gain in decibels, or MinusInfinity.
	Priority float64 // From 0 to 1. A renderer can ignore objects with a low priority if there are too many objects.
}

// Place is the part of a [Block] that only dynamic objects have.
type Place struct {
	Position  Position
	Distance  float64    // The distance of the object. 1 is the boundary of the room, and 0 is not specified.
	Zone      int        // The loudspeakers that a renderer must not use, from 0 to 5. Zero permits all loudspeakers.
	Elevation bool       // A renderer can use the loudspeakers for heights.
	Size      [3]float64 // The width, the depth and the height, from 0 to 1.
	Snap      bool       // A renderer must use only the nearest loudspeaker.

	UsesScreen   bool    // The position is on a screen, not in a room.
	ScreenFactor float64 // The effect of the size of the screen.
	DepthFactor  float64 // The exponent for the effect of the distance from the screen.
}

var (
	// inactiveBlock is the state of an object that is not active, and the state before the first update.
	inactiveBlock = Block{
		Level: Level{Gain: MinusInfinity}, Place: Place{Position: Position{0.5, 0.5, 0}, Elevation: true, DepthFactor: 0.25},
	}

	rampDurations   = [16]int{32, 64, 128, 256, 320, 480, 1000, 1001, 1024, 1600, 1601, 1602, 1920, 2000, 2002, 2048}
	distanceFactors = [16]float64{1.1, 1.3, 1.6, 2, 2.5, 3.2, 4, 5, 6.3, 7.9, 10, 12.6, 15.8, 20, 25.1, 50.1}
	depthFactors    = [4]float64{0.25, 0.5, 1, 2}
)

// readObjects reads the element with the state of all objects.
//
// Parameters:
//   - r: the element.
//   - m: the payload. It must have the program.
func readObjects(r *reader, m *Metadata) (*Objects, error) {
	o := new(Objects)
	switch code := r.number(2); code {
	case 1:
		o.Offset = [4]int{8, 16, 18, 24}[r.number(2)]
	case 2:
		o.Offset = r.number(5)
	case 3:
		return nil, fmt.Errorf("reserved code for the time of object audio metadata: %w", avutil.ErrInvalidData)
	}
	o.Updates = make([]Update, r.number(3)+1)
	for i := range o.Updates {
		o.Updates[i] = readUpdate(r)
	}
	if !r.flag() {
		r.skip(5)
	}

	gains := make([]int, len(o.Updates)) // The gains of the object before the present object.
	anchored := m.Program.Anchored()
	o.Blocks = make([][]Block, m.ObjectCount)
	for i := range o.Blocks {
		blocks := make([]Block, len(o.Updates))
		last := inactiveBlock
		for j := range blocks {
			blocks[j] = readBlock(r, last, i < anchored, j == 0, gains[j])
			last, gains[j] = blocks[j], blocks[j].Gain
		}
		o.Blocks[i] = blocks
		if r.failed {
			return nil, errIncomplete
		}
	}
	return o, nil
}

// readUpdate reads the time of an update.
//
// Parameters:
//   - r: the element.
func readUpdate(r *reader) Update {
	const unit = 32 // The number of samples for a step of the offset.
	u := Update{Offset: r.number(6) * unit}
	switch r.number(2) {
	case 1:
		u.Ramp = 512
	case 2:
		u.Ramp = 1536
	case 3:
		if r.flag() {
			u.Ramp = rampDurations[r.number(4)]
		} else {
			u.Ramp = r.number(11)
		}
	}
	return u
}

// These tell how an update changes a part of the state.
const (
	partDefault = iota
	partFull
	partSame
	partSome
)

// readBlock reads the state of an object after an update.
//
// Parameters:
//   - r: the element.
//   - last: the state of the object before the update.
//   - isAnchored: the object is not a dynamic object.
//   - isFirst: this is the first update of the payload.
//   - gain: the gain of the object before this one, for the same update.
func readBlock(r *reader, last Block, isAnchored, isFirst bool, gain int) Block {
	// status reads how the update changes a part.
	status := func(canExist bool) int {
		switch {
		case !canExist:
			return partDefault
		case isFirst:
			return partFull
		}
		return r.number(2)
	}
	b := inactiveBlock
	b.Active, b.Anchored = !r.flag(), isAnchored

	if s := status(b.Active); s != partDefault {
		if b.Level = last.Level; s != partSame {
			b.Level.read(r, s == partFull, gain)
		}
	}
	if s := status(b.Active && !isAnchored); s != partDefault {
		if b.Place = last.Place; s != partSame {
			b.Place.read(r, s == partFull, isFirst)
		}
	}
	if r.flag() { // There is more data, with an unknown syntax.
		r.skip((r.number(4) + 1) * 8)
	}
	return b
}

// read reads the gain and the priority.
//
// Parameters:
//   - r: the element.
//   - isFull: the stream has all fields.
//   - previous: the gain of the object before this one.
func (l *Level) read(r *reader, isFull bool, previous int) {
	parts := 3
	if !isFull {
		parts = r.number(2)
	}
	if parts&1 != 0 {
		switch r.number(2) {
		case 0:
			l.Gain = 0
		case 1:
			l.Gain = MinusInfinity
		case 2:
			// The code for 0 decibels does not exist here.
			if l.Gain = 15 - r.number(6); l.Gain <= 0 {
				l.Gain--
			}
		case 3:
			l.Gain = previous
		}
	}
	if parts&2 != 0 {
		if r.flag() {
			l.Priority = 1
		} else {
			l.Priority = float64(r.number(5)) / 32
		}
	}
}

// read reads the position and the fields for the renderer.
//
// Parameters:
//   - r: the element.
//   - isFull: the stream has all fields.
//   - isFirst: this is the first update of the payload.
func (p *Place) read(r *reader, isFull, isFirst bool) {
	parts := 15
	if !isFull {
		parts = r.number(4)
	}
	if parts&1 != 0 {
		p.readPosition(r, isFirst)
	}
	if parts&2 != 0 {
		if p.Zone = r.number(3); p.Zone == 7 {
			p.Zone = 0
		}
		p.Elevation = r.flag()
	}
	if parts&4 != 0 {
		size := func() float64 { return float64(r.number(5)) / 31 }
		p.Size = [3]float64{}
		switch r.number(2) {
		case 1:
			v := size()
			p.Size = [3]float64{v, v, v}
		case 2:
			p.Size = [3]float64{size(), size(), size()}
		}
	}
	if parts&8 != 0 {
		p.UsesScreen, p.ScreenFactor = r.flag(), 0
		if p.UsesScreen {
			p.ScreenFactor = float64(r.number(3)+1) / 8
			p.DepthFactor = depthFactors[r.number(2)]
		}
	}
	p.Snap = r.flag()
}

// readPosition reads the position and the distance.
//
// Parameters:
//   - r: the element.
//   - isFirst: this is the first update of the payload, thus the position is not a difference.
func (p *Place) readPosition(r *reader, isFirst bool) {
	const planeSteps, heightSteps = 62, 15
	v := &p.Position
	if !isFirst && r.flag() {
		v[0] += float64(r.signed(3)) / planeSteps
		v[1] += float64(r.signed(3)) / planeSteps
		v[2] += float64(r.signed(3)) / heightSteps
	} else {
		v[0], v[1] = float64(r.number(6))/planeSteps, float64(r.number(6))/planeSteps
		isUp := r.flag()
		if v[2] = float64(r.number(4)) / heightSteps; !isUp {
			v[2] = -v[2]
		}
	}
	v[0], v[1], v[2] = min(max(v[0], 0), 1), min(max(v[1], 0), 1), min(max(v[2], -1), 1)

	p.Distance = 0
	if r.flag() {
		if r.flag() {
			p.Distance = math.Inf(1)
		} else {
			p.Distance = distanceFactors[r.number(4)]
		}
	}
}
