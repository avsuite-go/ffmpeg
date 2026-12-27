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

// Ported to Go from openjoc-scene/src/extent.rs in OpenJOC
// 0.23.0.

package render

import (
	"math"

	"github.com/avsuite-go/ffmpeg/atmos/oamd"
)

// These are the axes of a room.
const (
	axisX = iota
	axisY
	axisZ
)

// These are the numbers of values in the tables for the size of objects.
const (
	radiusCount    = 20
	centerCount    = 35
	heightCount    = 4
	largestRadius  = 0.7
	smallestRadius = 2.5e-5
	sampleCount    = 20
	heightSamples  = 8
)

// spread calculates the gains for objects that have a size. It multiplies the gains of the three axes.
type spread struct {
	axes [3]axis
}

// axis has the gains of the loudspeakers for one coordinate.
type axis struct {
	kind    int
	centers int          // The number of positions in the table.
	table   [][]float64  // The gains for each position and each radius.
	ends    [2][]float64 // The gains for a point at the start and at the end of the axis.
}

// newSpread calculates the tables for a room.
//
// Parameters:
//   - r: the room.
func newSpread(r *room) *spread {
	s := new(spread)
	for kind := range s.axes {
		a := &s.axes[kind]
		a.kind, a.centers = kind, centerCount
		samples := sampleCount
		if kind == axisZ {
			if len(r.layers) == 1 {
				continue
			}
			a.centers, samples = heightCount, heightSamples
		}
		points := make([][]float64, samples)
		for i := range points {
			points[i] = r.axisGains(kind, float64(i)/float64(samples-1))
		}
		a.ends = [2][]float64{points[0], points[samples-1]}
		a.table = make([][]float64, 0, a.centers*radiusCount)
		for center := range a.centers {
			for radius := range radiusCount {
				a.table = append(a.table, a.integrate(points, float64(center)/float64(a.centers-1), largestRadius*float64(radius)/(radiusCount-1)))
			}
		}
	}
	return s
}

// axisGains returns the gains of all loudspeakers for one coordinate of a point.
//
// Parameters:
//   - kind: the axis.
//   - v: the coordinate.
func (r *room) axisGains(kind int, v float64) []float64 {
	gains := make([]float64, r.count)
	layerGains := r.layerGains(v)
	for i := range r.layers {
		l := &r.layers[i]
		rows, rowGains := l.rowGains(v)
		for j := range l.rows {
			line := &l.rows[j]
			if kind == axisX {
				speakers, speakerGains := line.speakerGains(v)
				for k, gain := range speakerGains {
					gains[line.speakers[speakers[k]].output] += gain
				}
				continue
			}
			gain := layerGains[i]
			if kind == axisY {
				gain = 0
				for k := range rows {
					if rows[k] == j {
						gain += rowGains[k]
					}
				}
			}
			for _, s := range line.speakers {
				gains[s.output] = gain
			}
		}
	}
	return gains
}

// integrate adds the gains of all points in an object.
//
// Parameters:
//   - points: the gains for points with equal distances on the axis.
//   - center, radius: the position and the size of the object.
func (a *axis) integrate(points [][]float64, center, radius float64) []float64 {
	sums := make([]float64, len(points[0]))
	for i, gains := range points {
		a.addPoint(sums, gains, float64(i)/float64(len(points)-1), center, radius)
	}
	return sums
}

// addPoint adds the gains of a point in an object.
//
// Parameters:
//   - sums: the target.
//   - gains: the gains for the point.
//   - v: the position of the point.
//   - center, radius: the position and the size of the object.
func (a *axis) addPoint(sums, gains []float64, v, center, radius float64) {
	if radius < smallestRadius {
		return
	}
	ratio := (v - center) / 4 / radius
	if math.Abs(ratio) > 1 {
		return
	}
	level := exp2(-16.8172606265625 * ratio * ratio * ratio * ratio)
	if a.kind == axisZ {
		level *= math.Cos(1.365909936 * v)
	}
	for i, gain := range gains {
		if product := float64(level * gain); product > 0 {
			sums[i] += exp2(exponent(radius) * log2(product))
		}
	}
}

// at returns the gains for an object from the table.
//
// Parameters:
//   - center, radius: the position and the size of the object.
//   - channel: the channel of the output.
func (a *axis) at(center, radius float64, channel int) float64 {
	i, partI := split(center, a.centers)
	j, partJ := split(radius/largestRadius, radiusCount)
	value := func(i, j int) float64 {
		return a.table[min(i, a.centers-1)*radiusCount+min(j, radiusCount-1)][channel]
	}
	low, high := mix(value(i, j), value(i, j+1), partJ), mix(value(i+1, j), value(i+1, j+1), partJ)
	return mix(low, high, partI)
}

// split returns the index in a table with equal distances, and the distance from it.
//
// Parameters:
//   - v: the coordinate, from 0 to 1.
//   - count: the number of values in the table.
func split(v float64, count int) (index int, part float64) {
	position := float64(v * float64(count-1))
	index = int(position)
	return index, position - float64(index)
}

// mix returns a value between two values.
//
// Parameters:
//   - from, to: the values.
//   - part: the level of the second value, from 0 to 1.
func mix(from, to, part float64) float64 { return from + float64(part*(to-from)) }

// widen changes the gains of a point to the gains of an object with a size.
//
// Parameters:
//   - p: the position.
//   - size: the width, the depth and the height, from 0 to 1.
//   - gains: the gains of the point. The function changes them.
func (r *room) widen(p oamd.Position, size [3]float64, gains []float64) {
	sum := 0
	for _, v := range size {
		sum += int(quantize(v) * steps)
	}
	radius := radiusOf(float64(sum/3) / steps)
	if sum/3 == 0 || radius < smallestRadius {
		return
	}
	if r.spread == nil {
		r.spread = newSpread(r)
	}
	p[2] = max(p[2], 0)
	field := r.spread.field(p, radius, r.count, len(r.layers) > 1)
	normalize(field)
	const smallest = 0.05 // A smaller object is a mix with the point.
	if radius > smallest {
		copy(gains, field)
		return
	}
	levels := fade(radius / smallest)
	for i := range gains {
		gains[i] = float64(levels[0]*gains[i]) + float64(levels[1]*field[i])
	}
	normalize(gains)
}

// field calculates the gains of an object with a size.
//
// Parameters:
//   - p: the position.
//   - radius: the size.
//   - count: the number of channels in the output.
//   - hasHeight: there are two layers.
func (s *spread) field(p oamd.Position, radius float64, count int, hasHeight bool) []float64 {
	axes := s.axes[:]
	if !hasHeight {
		axes = axes[:axisZ]
	}
	factors := make([][3]float64, count)
	inside := make([]float64, count)
	for i := range inside {
		inside[i] = 1
		for k := range axes {
			factors[i][k] = axes[k].at(p[k], radius, i)
			inside[i] *= factors[i][k]
		}
	}

	// Near a wall, the sound at this wall becomes louder. The floor is not a wall.
	nearest, side, distance := axisX, 0, p[axisX]
	for k := range axes {
		if k != axisZ && p[k] < distance {
			nearest, side, distance = k, 0, p[k]
		}
		if 1-p[k] < distance {
			nearest, side, distance = k, 1, 1-p[k]
		}
	}
	if distance/4 > radius && distance/4 > 0.05 || distance == 0 {
		return inside
	}
	level := 25 * distance * distance * distance / (4 * radius)
	wall := make([]float64, count)
	s.axes[nearest].addPoint(wall, s.axes[nearest].ends[side], float64(side), p[nearest], radius)
	for i := range inside {
		product := wall[i]
		for k := range axes {
			if k != nearest {
				product *= factors[i][k]
			}
		}
		if sum := 0.5 * 0.6328125 * (inside[i] + float64(level*product)); sum > 0 {
			inside[i] = exp2(log2(sum) / exponent(radius))
		}
	}
	return inside
}

// radiusOf returns the radius for the size of an object.
//
// Parameters:
//   - size: the size, from 0 to 1.
func radiusOf(size float64) float64 {
	knots := [...][2]float64{{0, 0}, {0.2, 0.075}, {0.5, 0.25}, {0.75, 0.45}, {1, largestRadius}}
	i := 1
	for size > knots[i][0] {
		i++
	}
	from, to := knots[i-1], knots[i]
	return mix(from[1], to[1], (size-from[0])/(to[0]-from[0]))
}

// exponent returns the exponent for the gains in an object. A large object has almost the same gain for all loudspeakers.
//
// Parameters:
//   - radius: the size of the object.
func exponent(radius float64) float64 {
	if radius <= 0.125 {
		return 6
	}
	return 6.86956501 - float64(6.95652199*radius)
}

// exp2 calculates a power of 2 approximately. The other implementations use the same formula.
//
// Parameters:
//   - v: the exponent.
func exp2(v float64) float64 {
	whole := math.Floor(v)
	part := v - whole
	sum := 1 + float64(0.686279297*part) + float64(0.254821777*part*part) + float64(0.0588989258*part*part*part)
	return math.Ldexp(sum, int(whole))
}

// log2 calculates a logarithm approximately. The other implementations use the same formula.
//
// Parameters:
//   - v: the value. It is larger than zero.
func log2(v float64) float64 {
	part, exponent := math.Frexp(v)
	return float64(part*4.07934570) - 2.69311523 - float64(part*part*1.38623047) + float64(exponent)
}
