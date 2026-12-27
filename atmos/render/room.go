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

// Ported to Go from openjoc-scene/src/speaker_layouts.rs, openjoc-scene/src/joc_spatial_bridge.rs and openjoc-scene/src/region.rs in OpenJOC
// 0.23.0.

package render

import (
	"cmp"
	"fmt"
	"math"
	"slices"

	"github.com/avsuite-go/ffmpeg/atmos/oamd"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// These are the numbers of the channels for loudspeakers in the core.
const (
	channelL    avutil.Channel = 0
	channelR    avutil.Channel = 1
	channelC    avutil.Channel = 2
	channelLFE  avutil.Channel = 3
	channelLrs  avutil.Channel = 4 // The left rear surround.
	channelRrs  avutil.Channel = 5
	channelLss  avutil.Channel = 9 // The left side surround.
	channelRss  avutil.Channel = 10
	channelLfh  avutil.Channel = 12 // The left front height.
	channelRfh  avutil.Channel = 14
	channelLrh  avutil.Channel = 15 // The left rear height.
	channelRrh  avutil.Channel = 17
	channelLw   avutil.Channel = 31 // The left wide.
	channelRw   avutil.Channel = 32
	channelLFE2 avutil.Channel = 35
	channelLts  avutil.Channel = 36 // The left top side.
	channelRts  avutil.Channel = 37
)

const (
	// steps is the number of steps of a coordinate. The largest coordinate is one step less than 1.
	steps = 32768
	most  = (steps - 1.0) / steps

	middle = 0.5 // The middle between the front and the rear.
)

// area is a set of parts of the room. An object can forbid some of them.
type area int

// These are the bits of [area].
const (
	areaScreen area = 1 << iota
	areaCenter
	areaSide // The side loudspeakers, if there are also rear loudspeakers.
	areaSurround
	areaBack
)

// places has the position and the areas of each loudspeaker. The coordinates go from the left to the right, and from the front to
// the rear.
var places = map[avutil.Channel]struct {
	x, y  float64
	isTop bool
	area  area
}{
	channelL: {0, 0, false, areaScreen}, channelR: {most, 0, false, areaScreen}, channelC: {0.5, 0, false, areaScreen | areaCenter},
	channelLw: {0, 5285.0 / steps, false, areaSide}, channelRw: {most, 5285.0 / steps, false, areaSide},
	channelLss: {0, middle, false, areaSide | areaSurround}, channelRss: {most, middle, false, areaSide | areaSurround},
	channelLrs: {0, most, false, areaBack}, channelRrs: {most, most, false, areaBack},
	channelLfh: {topLeft, topLeft, true, 0}, channelRfh: {topRight, topLeft, true, 0},
	channelLts: {topLeft, middle, true, 0}, channelRts: {topRight, middle, true, 0},
	channelLrh: {topLeft, topRight, true, 0}, channelRrh: {topRight, topRight, true, 0},
}

// These are the coordinates of the loudspeakers for heights. They are not at the walls.
const (
	topLeft  = 7928.0 / steps
	topRight = 24840.0 / steps
)

// room has the loudspeakers in one or two layers. The second layer is for heights.
type room struct {
	layers []layer
	count  int // The number of channels in the output.
	spread *spread
}

// layer has the rows of loudspeakers from the front to the rear.
type layer struct {
	isTop bool
	rows  []row
}

// row has loudspeakers from the left to the right.
type row struct {
	y        float64
	speakers []speaker
}

// speaker is a loudspeaker for objects.
type speaker struct {
	x      float64
	output int // The channel of the output.
	area   area
}

// newRoom makes the room for a layout.
//
// Parameters:
//   - channels: the channels of the output.
func newRoom(channels []avutil.Channel) (*room, error) {
	r := &room{count: len(channels)}
	hasSides := slices.Contains(channels, channelLss)
	hasOtherHeights := slices.Contains(channels, channelLts) || slices.Contains(channels, channelLrh)
	hasRear := hasSides && slices.Contains(channels, channelLrs)
	layers := [2]layer{{}, {isTop: true}}
	for i, c := range channels {
		if isLow(c) {
			continue
		}
		p, isKnown := places[c]
		if !isKnown {
			return nil, fmt.Errorf("a room for objects cannot have the loudspeaker %v: %w", c, avutil.ErrUnsupported)
		}
		switch {
		case p.isTop && !hasOtherHeights, p.area == areaBack && !hasSides:
			p.y = middle // The only pair is in the middle.
		}
		if p.y == middle && !p.isTop && !hasRear {
			p.area = areaSurround | areaBack
		}
		l := &layers[0]
		if p.isTop {
			l = &layers[1]
		}
		l.add(p.y, speaker{p.x, i, p.area})
	}
	for _, l := range layers {
		if len(l.rows) > 0 {
			r.layers = append(r.layers, l)
		}
	}
	if len(r.layers) == 0 {
		return nil, fmt.Errorf("the output has no loudspeaker for objects: %w", avutil.ErrUnsupported)
	}
	return r, nil
}

// isLow tells if a channel is for low frequencies.
//
// Parameters:
//   - c: the channel.
func isLow(c avutil.Channel) bool { return c == channelLFE || c == channelLFE2 }

// add adds a loudspeaker.
//
// Parameters:
//   - y: the position of the row.
//   - s: the loudspeaker.
func (l *layer) add(y float64, s speaker) {
	i, isFound := slices.BinarySearchFunc(l.rows, y, func(r row, y float64) int { return cmp.Compare(r.y, y) })
	if !isFound {
		l.rows = slices.Insert(l.rows, i, row{y: y})
	}
	speakers := &l.rows[i].speakers
	j, _ := slices.BinarySearchFunc(*speakers, s.x, func(s speaker, x float64) int { return cmp.Compare(s.x, x) })
	*speakers = slices.Insert(*speakers, j, s)
}

// limit returns the room without the loudspeakers that an object must not use. If no loudspeaker stays, the result is the
// complete room.
//
// Parameters:
//   - zone: refer to [oamd.Place].
//   - elevation: the object can use the loudspeakers for heights.
func (r *room) limit(zone int, elevation bool) *room {
	isPermitted := func(a area) bool {
		switch zone {
		case 1:
			return a&areaBack == 0
		case 2:
			return a&areaSide == 0
		case 3:
			return a&(areaCenter|areaBack) != 0
		case 4:
			return a&areaScreen != 0
		case 5:
			return a&areaSurround != 0
		}
		return true
	}
	limited := &room{count: r.count}
	for _, l := range r.layers {
		if l.isTop && !elevation {
			continue
		}
		next := layer{isTop: l.isTop}
		for _, line := range l.rows {
			for _, s := range line.speakers {
				if l.isTop || isPermitted(s.area) {
					next.add(line.y, s)
				}
			}
		}
		if len(next.rows) > 0 {
			limited.layers = append(limited.layers, next)
		}
	}
	if len(limited.layers) == 0 {
		return r
	}
	return limited
}

// share divides the sound between two neighbors, so that its power does not change.
//
// Parameters:
//   - count: the number of candidates.
//   - at: returns the coordinate of a candidate. The coordinates increase.
//   - v: the coordinate of the sound.
//
// The results are the two neighbors and their gains.
func share(count int, at func(i int) float64, v float64) (indexes [2]int, gains [2]float64) {
	if v <= at(0) {
		return indexes, [2]float64{1, 0}
	}
	last := count - 1
	if v >= at(last) {
		return [2]int{last, last}, [2]float64{1, 0}
	}
	upper := 1
	for at(upper) < v {
		upper++
	}
	low := at(upper - 1)
	return [2]int{upper - 1, upper}, fade((v - low) / (at(upper) - low))
}

// fade returns two gains whose power is 1.
//
// Parameters:
//   - part: the level of the second gain, from 0 to 1.
func fade(part float64) [2]float64 {
	sin, cos := math.Sincos(math.Pi * part / 2)
	return [2]float64{cos, sin}
}

// layerGains returns the gains of the two layers for a height. The second one is zero if there is only one layer.
//
// Parameters:
//   - z: the height, from -1 to 1.
func (r *room) layerGains(z float64) [2]float64 {
	switch {
	case len(r.layers) == 1 || z <= 0:
		return [2]float64{1, 0}
	case math.Floor(z*steps) >= steps-1:
		return [2]float64{0, 1}
	}
	return fade(z)
}

// rowGains returns two rows of a layer and their gains.
//
// Parameters:
//   - y: the position between the front and the rear.
func (l *layer) rowGains(y float64) ([2]int, [2]float64) {
	return share(len(l.rows), func(i int) float64 { return l.rows[i].y }, y)
}

// speakerGains returns two loudspeakers of a row and their gains.
//
// Parameters:
//   - x: the position between the left and the right.
func (r *row) speakerGains(x float64) ([2]int, [2]float64) {
	return share(len(r.speakers), func(i int) float64 { return r.speakers[i].x }, x)
}

// point calculates the gains of the loudspeakers for a point. Their power is 1.
//
// Parameters:
//   - p: the position. Each coordinate is a multiple of a step.
//   - gains: the result, with one value for each channel of the output.
func (r *room) point(p oamd.Position, gains []float64) {
	clear(gains)
	layerGains := r.layerGains(p[2])
	for i := range r.layers {
		l := &r.layers[i]
		rows, rowGains := l.rowGains(p[1])
		for j, rowGain := range rowGains {
			speakers, speakerGains := l.rows[rows[j]].speakerGains(p[0])
			for k, gain := range speakerGains {
				gains[l.rows[rows[j]].speakers[speakers[k]].output] += float64(layerGains[i] * rowGain * gain)
			}
		}
	}
	normalize(gains)
}

// snap moves all sound of a point to the loudest loudspeaker, if this one is near the point.
//
// Parameters:
//   - p: the position.
//   - gains: the gains for the point. The function changes them.
func (r *room) snap(p oamd.Position, gains []float64) {
	const farthest = 0.2
	loudest := 0
	for i, gain := range gains {
		if gain > gains[loudest] {
			loudest = i
		}
	}
	for _, l := range r.layers {
		z := 0.0
		if l.isTop {
			z = most
		}
		for _, line := range l.rows {
			for _, s := range line.speakers {
				dx, dy, dz := p[0]-s.x, p[1]-line.y, p[2]-z
				if s.output == loudest && float64(dx*dx)+float64(dy*dy)+float64(dz*dz) < farthest*farthest {
					clear(gains)
					gains[loudest] = 1
					return
				}
			}
		}
	}
}

// normalize changes the gains so that their power is 1.
//
// Parameters:
//   - gains: the gains.
func normalize(gains []float64) {
	power := 0.0
	for _, v := range gains {
		power += float64(v * v)
	}
	if power <= 0 {
		clear(gains)
		return
	}
	power = math.Sqrt(power)
	for i := range gains {
		gains[i] /= power
	}
}
