// Copyright 2026 chyinan and the contributors of OpenJOC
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

// Ported to Go from openjoc-scene/src/bridge_control.rs, openjoc-scene/src/joc_spatial_bridge.rs and openjoc-oamd/src/position.rs in OpenJOC
// 0.23.0.

// Package render converts the objects of Dolby Atmos to the channels of a set of loudspeakers. The filter atmosrender does this for
// the decoders truehd_atmos and eac3_atmos.
package render

import (
	"fmt"
	"math"

	"github.com/avsuite-go/ffmpeg/atmos/oamd"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// blockSize is the number of samples that the renderer processes together. The metadata can change only at the start of a block.
const blockSize = 32

// renderer calculates the sound for the loudspeakers. Each source is a channel of the input: an object, or a channel of a bed.
type renderer struct {
	room    *room
	low     []int // The channels of the output for low frequencies.
	rooms   map[limits]*room
	sources []source
	blocks  int // The number of blocks before the present one.
	changes []change
	limiter *limiter // It can be nil.
	sound   [][blockSize]float32
}

// limits are the properties of an object that forbid some loudspeakers.
type limits struct {
	zone      int
	elevation bool
}

// source is an input channel with its state.
type source struct {
	isLow bool // The channel is for low frequencies.
	state state
	ramps []ramp // For each channel of the output.
}

// state has the properties that decide the gains of a source.
type state struct {
	isActive bool
	gain     float64
	oamd.Place
}

// change is an update of the metadata that is not complete.
type change struct {
	block  int // The first block with the new state.
	ramp   int // The number of blocks from the old gains to the new gains.
	states []state
}

// newRenderer makes a renderer.
//
// Parameters:
//   - from: the channels of the input. The channels of objects are unknown.
//   - to: the channels of the output.
//   - hasLimiter: the renderer must decrease the volume of a sound that is too loud.
func newRenderer(from, to []avutil.Channel, hasLimiter bool) (*renderer, error) {
	r := &renderer{rooms: map[limits]*room{}, sources: make([]source, len(from)), sound: make([][blockSize]float32, len(to))}
	var err error
	if r.room, err = newRoom(to); err != nil {
		return nil, err
	}
	for i, c := range to {
		if isLow(c) {
			r.low = append(r.low, i)
		}
	}
	if hasLimiter {
		r.limiter = newLimiter(len(to))
	}
	for i, c := range from {
		s := &r.sources[i]
		s.ramps, s.isLow = make([]ramp, len(to)), isLow(c)
		s.state.Elevation = true
		if c == avutil.ChannelUnknown || s.isLow {
			continue // An object is silent before its first update.
		}
		speaker, isKnown := oamd.SpeakerFor(c)
		if !isKnown {
			return nil, fmt.Errorf("the channel %v is not a channel of Dolby Atmos: %w", c, avutil.ErrUnsupported)
		}
		p := speaker.Position()
		s.state.isActive, s.state.gain, s.state.Position = true, 1, oamd.Position{(p[0] + 1) / 2, (1 - p[1]) / 2, p[2]}
		r.aim(s, 0)
	}
	return r, nil
}

// add adds the metadata of a frame.
//
// Parameters:
//   - list: the metadata.
//   - start: the number of samples before the frame.
func (r *renderer) add(list *oamd.List, start int) error {
	for _, m := range list.Payloads {
		if m.Objects == nil {
			continue
		}
		if m.ObjectCount != len(r.sources) || m.Program.Spatial > 0 {
			return fmt.Errorf("metadata for %d objects, with %d channels of the intermediate spatial format, for %d channels: %w",
				m.ObjectCount, m.Program.Spatial, len(r.sources), avutil.ErrUnsupported)
		}
		_, order := oamd.Arrange(m.Program.Channels())
		for i, u := range m.Objects.Updates {
			c := change{ramp: (u.Ramp + blockSize/2 - 1) / blockSize, states: make([]state, len(r.sources))}
			c.block = (max(start+m.Offset+m.Objects.Offset+u.Offset-blockSize/2, 0) + blockSize - 1) / blockSize
			for j, object := range order {
				c.states[j] = r.stateOf(m, object, i, &r.sources[j])
			}
			r.changes = append(r.changes, c)
		}
	}
	return nil
}

// stateOf converts the metadata of an object.
//
// Parameters:
//   - m: the metadata.
//   - object: the index of the object.
//   - update: the index of the update.
//   - s: the source of the object.
func (r *renderer) stateOf(m *oamd.Metadata, object, update int, s *source) state {
	b := &m.Objects.Blocks[object][update]
	if s.isLow {
		return s.state // The metadata has no effect on this channel.
	}
	next := state{isActive: b.Active, Place: b.Place}
	if b.Anchored {
		next.Place = s.state.Place
	} else if m.Extended != nil && object < len(m.Extended.Offsets) {
		for axis, v := range m.Extended.Offsets[object][update] {
			next.Position[axis] += v
		}
	}
	if b.Gain != oamd.MinusInfinity {
		const unit = 4096
		next.gain = math.Floor(unit*math.Pow(10, float64(b.Gain)/20)) / unit
	}
	return next
}

// apply starts the changes for the present block.
func (r *renderer) apply() {
	isNew, ramp := false, 0
	for len(r.changes) > 0 && r.changes[0].block <= r.blocks {
		for i := range r.sources {
			s := &r.sources[i]
			next := r.changes[0].states[i]
			if !next.isActive {
				next.gain, next.Place = s.state.gain, s.state.Place // These values have no effect.
			}
			if next != s.state {
				s.state, isNew = next, true
			}
		}
		ramp = r.changes[0].ramp
		r.changes = r.changes[1:]
	}
	if !isNew {
		return
	}
	for i := range r.sources {
		r.aim(&r.sources[i], ramp)
	}
}

// aim calculates the gains for the state of a source.
//
// Parameters:
//   - s: the source.
//   - blocks: the number of blocks from the old gains to the new gains.
func (r *renderer) aim(s *source, blocks int) {
	gains := make([]float64, r.room.count)
	if s.state.isActive && s.state.gain != 0 {
		r.place(&s.state.Place, gains)
	}
	for i := range gains {
		// Without the last bits, the result does not depend on the processor.
		const unit = 1 << 22
		s.ramps[i].start(float32(math.Round(gains[i]*s.state.gain*unit)/unit), blocks)
	}
}

// place calculates the gains of the loudspeakers for an object. Their power is 1.
//
// Parameters:
//   - p: the properties of the object.
//   - gains: the result, with one value for each channel of the output.
func (r *renderer) place(p *oamd.Place, gains []float64) {
	l := limits{p.Zone, p.Elevation}
	selected := r.rooms[l]
	if selected == nil {
		selected = r.room.limit(p.Zone, p.Elevation)
		r.rooms[l] = selected
	}
	position := p.Position
	if p.Distance != 0 {
		position = moveOut(position, p.Distance)
	}
	position = oamd.Position{quantize(position[0]), quantize(position[1]), math.Copysign(quantize(math.Abs(position[2])), position[2])}
	selected.point(position, gains)
	if p.Snap {
		selected.snap(position, gains)
	} else {
		selected.widen(position, p.Size, gains)
	}
}

// moveOut moves a position away from the center of the room. The result can be outside the room.
//
// Parameters:
//   - p: the position.
//   - distance: the distance from the center. 1 is the distance of the wall. For an infinite distance, the result is at the wall.
func moveOut(p oamd.Position, distance float64) oamd.Position {
	center, half := oamd.Position{0.5, 0.5, 0}, oamd.Position{0.5, 0.5, 1}
	scale := math.Inf(1)
	for i := range p {
		if offset := math.Abs(p[i] - center[i]); offset > 0 {
			scale = min(scale, half[i]/offset)
		}
	}
	if math.IsInf(scale, 1) {
		return p
	}
	if !math.IsInf(distance, 1) {
		scale *= distance
	}
	for i := range p {
		p[i] = center[i] + float64(scale*(p[i]-center[i]))
	}
	return p
}

// quantize changes a value to a multiple of a step.
//
// Parameters:
//   - v: the value. The function limits it to the range from 0 to 1.
func quantize(v float64) float64 {
	return min(math.Floor(float64(min(max(v, 0), 1)*steps)+0.5)/steps, most)
}

// run calculates the next block. If there is a limiter, the result is the block before it.
//
// Parameters:
//   - src: the samples of each source.
//
// The result has the samples for each channel of the output. It is correct until the next call.
func (r *renderer) run(src [][blockSize]float32) [][blockSize]float32 {
	r.apply()
	r.blocks++
	clear(r.sound)
	for i := range r.sources {
		s := &r.sources[i]
		if s.isLow {
			for _, output := range r.low[:min(len(r.low), 1)] {
				for j, v := range src[i] {
					r.sound[output][j] += v
				}
			}
			continue
		}
		for j := range s.ramps {
			s.ramps[j].add(&r.sound[j], &src[i])
		}
	}
	if r.limiter != nil {
		r.limiter.run(r.sound)
	}
	return r.sound
}

// ramp is a gain that changes to a new value.
type ramp struct {
	gain, target float32
	step         float32 // The change for each block.
	blocks       int     // The number of blocks before the gain is equal to the target.
}

// start starts a change.
//
// Parameters:
//   - target: the new gain.
//   - blocks: the number of blocks of the change.
func (r *ramp) start(target float32, blocks int) {
	const smallest = 0.0001 // The gain can jump by a smaller value.
	r.target, r.blocks = target, blocks
	if difference := target - r.gain; max(difference, -difference) < smallest || blocks == 0 {
		r.gain, r.blocks = target, 0
	} else {
		r.step = difference / float32(blocks)
	}
}

// add adds a block with this gain to the output.
//
// Parameters:
//   - dst: the output.
//   - src: the block.
func (r *ramp) add(dst, src *[blockSize]float32) {
	if r.blocks == 0 {
		if r.gain != 0 {
			for i, v := range src {
				dst[i] += float32(v * r.gain)
			}
		}
		return
	}
	for i, v := range src {
		dst[i] += float32(v * (r.gain + float32(r.step*(float32(i)/blockSize))))
	}
	r.gain += r.step
	if r.blocks--; r.blocks == 0 {
		r.gain = r.target
	}
}
