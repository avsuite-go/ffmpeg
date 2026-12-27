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

// TrimCount is the number of groups of loudspeaker layouts in a [Trim]. The group is the number of surround loudspeakers
// (0, 1 to 2, or more) and 3 times the number of height loudspeakers (0, 1 to 2, or more).
const TrimCount = 9

// Trim is the element that tells a renderer how to change the levels if there are fewer loudspeakers.
type Trim struct {
	// Warp tells how to move objects to the front if there are no rear loudspeakers: 0 for no movement, 1 for a movement, 2 for
	// Dolby Pro Logic IIx and 3 for Lo/Ro.
	Warp int
	Mode int // 0 selects the usual levels, 1 selects no change, and 2 selects the levels in Levels.
	List [TrimCount]Levels
	// Disabled tells for each object if a renderer must not change its level. It is nil if Mode has the answer.
	Disabled []bool
}

// Levels are the changes of the levels for a group of loudspeaker layouts. A field is nil if it does not have a value.
type Levels struct {
	IsCustom   bool // If false, a renderer must use the usual levels.
	IsDisabled bool // The levels do not change.

	Center, Surround, Height *float64 // The changes in decibels.

	// These are the balance between the front and the back, from -1 to 1. The first is for objects above the listener.
	OverheadBalance, ListenerBalance *float64
}

// trimLevels has the levels in decibels for each code.
var trimLevels = [16]float64{6, 3, 1.5, 0.75, -0.75, -1.5, -3, -4.5, -6, -7.5, -9, -10.5, -12, -13.5, -15, -36}

// readTrim reads the element for the levels.
//
// Parameters:
//   - r: the element.
//   - objects: the number of objects.
func readTrim(r *reader, objects int) *Trim {
	const modeCustom = 2
	t := &Trim{Warp: r.number(2)}
	r.skip(2)
	if t.Mode = r.number(2); t.Mode == modeCustom {
		for i := range t.List {
			t.List[i] = readLevels(r)
		}
	}
	if r.flag() {
		t.Disabled = make([]bool, objects)
		for i := range t.Disabled {
			t.Disabled[i] = r.flag()
		}
	}
	return t
}

// readLevels reads the levels for a group of layouts.
//
// Parameters:
//   - r: the element.
func readLevels(r *reader) (l Levels) {
	if r.flag() {
		return l
	}
	l.IsCustom = true
	if l.IsDisabled = r.flag(); l.IsDisabled {
		return l
	}
	level := func() *float64 { return new(trimLevels[r.number(4)]) }
	balance := func() *float64 {
		isPositive := r.flag()
		v := float64(r.number(4)+1) / 16
		if !isPositive {
			v = -v
		}
		return &v
	}
	parts := r.number(5)
	for i, field := range []struct {
		value **float64
		read  func() *float64
	}{{&l.Center, level}, {&l.Surround, level}, {&l.Height, level}, {&l.OverheadBalance, balance}, {&l.ListenerBalance, balance}} {
		if parts>>i&1 != 0 {
			*field.value = field.read()
		}
	}
	return l
}

// IsTrimDisabled tells if a renderer must not change the level of an object.
//
// Parameters:
//   - object: the index of the object.
func (t *Trim) IsTrimDisabled(object int) bool {
	const modeNoChange = 1
	switch {
	case t == nil:
		return false
	case t.Disabled != nil:
		return t.Disabled[object]
	}
	return t.Mode == modeNoChange
}

// Extended is the element with more accurate positions. A list is nil if the element does not have it.
type Extended struct {
	// Divergence is the part of the sound of an object that moves to the left and right of the object. It is from 0 to 1, for
	// each object and each update.
	Divergence [][]float64
	// Offsets are the values to add to the position of a [Block], for each object and each update.
	Offsets [][]Position
}

// These are the codes of the divergence.
const (
	divergenceShort = iota
	divergenceSame
	divergenceLong
	divergenceReserved
)

var (
	// shortDivergence gives the index in longDivergence for a code with 2 bits.
	shortDivergence = [4]int{26, 29, 32, 63}

	longDivergence = [64]float64{
		0, 0, 0.004026, 0.00716, 0.012731, 0.020173, 0.028485, 0.04021, 0.050582, 0.063601, 0.079914, 0.100299, 0.125666, 0.140532,
		0.157027, 0.175282, 0.195417, 0.217536, 0.241718, 0.268002, 0.296377, 0.326766, 0.359017, 0.392895, 0.428081, 0.464184,
		0.500755, 0.537316, 0.573389, 0.608529, 0.642346, 0.674524, 0.704833, 0.733123, 0.75932, 0.783416, 0.805451, 0.825506,
		0.843686, 0.860112, 0.874914, 0.888222, 0.900168, 0.910875, 0.920461, 0.929035, 0.936698, 0.943544, 0.949656, 0.955112,
		0.95998, 0.964322, 0.968195, 0.974729, 0.979923, 0.98405, 0.98733, 0.989935, 0.992874, 0.994955, 0.996817, 0.99821, 0.998993, 1,
	}

	fineSteps = [4]float64{1, 2, -1, -2}
)

// readExtended reads the element with more accurate positions.
//
// Parameters:
//   - r: the element.
//   - objects: the element with the positions, or nil if it is not before this element.
func readExtended(r *reader, objects *Objects) *Extended {
	e := new(Extended)
	hasDivergence := r.flag()
	if objects == nil {
		return e
	}
	if hasDivergence {
		e.Divergence = perBlock(objects, func(b *Block, last float64) float64 { return readDivergence(r, last) })
	}
	if r.flag() {
		e.Offsets = perBlock(objects, func(*Block, Position) (p Position) {
			if !r.flag() {
				return p
			}
			parts := r.number(3)
			for axis, unit := range [3]float64{310, 310, 75} {
				if parts>>axis&1 != 0 {
					p[axis] = fineSteps[r.number(2)] / unit
				}
			}
			return p
		})
	}
	return e
}

// perBlock calls a function for each block of an active dynamic object. The other blocks get the zero value.
//
// Parameters:
//   - objects: the blocks.
//   - read: the function. It gets the block and the last result for the object.
func perBlock[T any](objects *Objects, read func(b *Block, last T) T) [][]T {
	result := make([][]T, len(objects.Blocks))
	for i, blocks := range objects.Blocks {
		result[i] = make([]T, len(blocks))
		var last T
		for j := range blocks {
			if b := &blocks[j]; b.Active && !b.Anchored {
				last = read(b, last)
				result[i][j] = last
			} else {
				last = result[i][j]
			}
		}
	}
	return result
}

// readDivergence reads the divergence for one update of an object.
//
// Parameters:
//   - r: the element.
//   - last: the value for the last update.
func readDivergence(r *reader, last float64) float64 {
	if !r.flag() {
		return 0
	}
	switch r.number(2) {
	case divergenceShort:
		return longDivergence[shortDivergence[r.number(2)]]
	case divergenceSame:
		return last
	case divergenceLong:
		return longDivergence[r.number(6)]
	default: // divergenceReserved
		r.skip(6)
		return 0
	}
}

// Headphones is the element that has the rendering mode for headphones.
type Headphones struct {
	// List has the state for each object and each update. It is nil if the stream has an unknown mode.
	List [][]HeadphoneState
}

// HeadphoneState is the rendering mode of an object for headphones.
type HeadphoneState struct {
	Mode    int  // 0, 1 or 2.
	IsFixed bool // The object must not move when the listener turns the head.
}

// readHeadphones reads the element for headphones.
//
// Parameters:
//   - r: the element.
//   - m: the payload. It must have the program.
func readHeadphones(r *reader, m *Metadata) *Headphones {
	const modePerObject = 3
	mode, count := r.number(3), r.number(3)+1
	common := HeadphoneState{Mode: mode, IsFixed: true}
	switch mode {
	case 0, modePerObject:
	case 1, 2:
		common.IsFixed = r.flag()
	default:
		return new(Headphones)
	}
	h := &Headphones{List: make([][]HeadphoneState, m.ObjectCount)}
	// The stream has only one state for all channels of the intermediate spatial format.
	first := m.Program.BedChannels()
	end := first + m.Program.Spatial
	for i := range h.List {
		if mode == modePerObject && i > first && i < end {
			h.List[i] = h.List[first]
			continue
		}
		h.List[i] = make([]HeadphoneState, count)
		for j := range h.List[i] {
			state := common
			if mode == modePerObject {
				state = HeadphoneState{Mode: min(r.number(2), 2), IsFixed: r.flag()}
			}
			h.List[i][j] = state
		}
	}
	return h
}

// Dialog is the element that tells which objects contain speech.
type Dialog struct {
	List [][]int // A code for each object and each update. It is nil if the element does not tell it.
}

// readDialog reads the element about speech.
//
// Parameters:
//   - r: the element.
//   - objects: the number of objects.
func readDialog(r *reader, objects int) *Dialog {
	d, count := new(Dialog), r.number(3)+1
	if !r.flag() {
		return d
	}
	read := func() int { return 0 }
	switch r.number(2) {
	case 0:
		read = func() int { return 2 - r.number(1) }
	case 1:
		const codeWithData = 2
		hasData := r.flag()
		read = func() int {
			code := r.number(2)
			if code == codeWithData && hasData {
				r.skip(5)
			}
			return [4]int{2, 1, 3, 0}[code]
		}
	default: // These modes are reserved.
		size := r.number(5) + 1
		if r.flag() {
			size += r.groups(2, 3)
		}
		r.skip(size * 8)
	}
	d.List = make([][]int, objects)
	for i := range d.List {
		d.List[i] = make([]int, count)
		for j := range d.List[i] {
			d.List[i][j] = read()
		}
	}
	return d
}

// BedDownmix is the element that tells how to calculate the channels of a smaller layout from a bed. The gains are codes. A
// field is nil if the element does not have it.
type BedDownmix struct {
	IsChannels bool // The program is a mix for loudspeakers. If false, the element has no other fields.

	LoRo, LtRt *[2]int // The gains of the center and surround channels for stereo.
	Preferred  *int    // The stereo downmix to use.
	LFE        *int

	IsCustom     bool // The element has the next fields.
	WideToFront  *int
	Back4ToBack2 *int
	To7, To5     [3]*Route // The routes to 7.1 and 5.1 for the top middle, the top back and the top front channels.
	Top4ToTop2   *int
}

// Route tells where to add two channels.
type Route struct {
	Destination int // 0 is for the front, 1 for the side and 2 for the rear loudspeakers.
	Gain        int
}

// readBedDownmix reads the element for the downmix.
//
// Parameters:
//   - r: the element.
//   - p: the program.
func readBedDownmix(r *reader, p *Program) *BedDownmix {
	const (
		topFront = Bed(0b11 << SpeakerLfh)
		topSide  = Bed(0b11 << SpeakerLts)
		topBack  = Bed(0b11 << SpeakerLrh)
	)
	var all Bed
	for _, b := range p.Beds {
		all |= b
	}
	// optional reads a code if the flag before it is set.
	optional := func(n int) *int {
		if !r.flag() {
			return nil
		}
		return new(r.number(n))
	}
	gains := func() *[2]int {
		if !r.flag() {
			return nil
		}
		return &[2]int{r.number(3), r.number(3)}
	}

	d := &BedDownmix{IsChannels: r.flag()}
	if !d.IsChannels {
		return d
	}
	d.LoRo, d.LtRt = gains(), gains()
	if d.LoRo != nil || d.LtRt != nil {
		d.Preferred = new(r.number(2))
	}
	if all&(1<<SpeakerLFE|1<<SpeakerLFE2) != 0 {
		d.LFE = optional(5)
	}
	if d.IsCustom = r.flag(); !d.IsCustom {
		return d
	}
	if all&(0b11<<SpeakerLw) != 0 {
		d.WideToFront = optional(3)
	}
	if all&(0b11<<SpeakerLrs) != 0 {
		d.Back4ToBack2 = optional(3)
	}
	for i, pair := range [...]Bed{topSide, topBack, topFront} {
		if all&pair != 0 {
			d.To7[i], d.To5[i] = readRoute(r, 2), readRoute(r, 1)
		}
	}
	if all&(topFront|topBack) != 0 {
		d.Top4ToTop2 = optional(3)
	}
	return d
}

// readRoute reads a route. The result is nil if there is none.
//
// Parameters:
//   - r: the element.
//   - last: the last possible destination. The destination is the number of zeros before a one.
func readRoute(r *reader, last int) *Route {
	if !r.flag() {
		return nil
	}
	route := new(Route)
	for route.Destination < last && !r.flag() {
		route.Destination++
	}
	route.Gain = r.number(3)
	return route
}
