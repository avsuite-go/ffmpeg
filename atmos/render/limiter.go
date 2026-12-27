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

// Ported to Go from openjoc-render/src/final_linked_gain.rs in OpenJOC
// 0.23.0.

package render

import "math"

// limiter prevents that the sound is louder than the maximum. It uses the same gain for all channels. The output is one block later
// than the input, thus the gain can decrease before a loud sound.
type limiter struct {
	last   [][blockSize]float32 // The samples of the last block, for each channel.
	window [blockSize]float32   // The change from the old gain to the new gain.

	peak   float32    // The largest sample of the last block.
	scale  float32    // The gain that changes slowly.
	gain   float32    // The gain at the end of the last block.
	smooth float32    // The gain relative to scale while the gain increases.
	recent [3]float32 // The gains for the peaks of the last blocks, relative to scale.
	next   int        // The oldest value in recent.
}

// newLimiter makes a limiter.
//
// Parameters:
//   - channels: the number of channels.
func newLimiter(channels int) *limiter {
	l := &limiter{last: make([][blockSize]float32, channels), scale: 1, gain: 1, smooth: 1, recent: [3]float32{1, 1, 1}}
	for i := range l.window {
		sin := math.Sin(math.Pi * (float64(i) + 0.5) / (2 * blockSize))
		l.window[i] = float32(math.Round(sin*sin*steps)) / steps
	}
	return l
}

// run replaces a block by the block before it, with the correct gain.
//
// Parameters:
//   - block: the samples for each channel.
func (l *limiter) run(block [][blockSize]float32) {
	peak := float32(0)
	for i := range block {
		for _, v := range block[i] {
			peak = max(peak, v, -v)
		}
	}
	from := l.gain
	to := l.update(peak)
	for i := range block {
		for j, v := range l.last[i] {
			l.last[i][j], block[i][j] = block[i][j], float32(l.window[blockSize-1-j]*v*from)+float32(v*to*l.window[j])
		}
	}
}

// update calculates the gain for the end of a block.
//
// Parameters:
//   - peak: the largest sample of the next block.
func (l *limiter) update(peak float32) float32 {
	const (
		// These are the parts of an old value that stay after a block.
		keepScale, keepRest, keepSmooth = 0.988525390625, 0.997100830078125, 0.911712646484375

		// Below this gain, the slow gain also decreases.
		loud = 0.84140015
	)
	candidate := float32(1) // The gain that is necessary now, relative to scale.
	if product := float32(max(l.peak, peak) * l.scale); product > 1 {
		candidate = float32(1 / float64(product))
	}
	target := float32(l.scale * candidate)
	lowest := min(candidate, l.recent[0], l.recent[1], l.recent[2])
	l.recent[l.next] = candidate
	l.next = (l.next + 1) % len(l.recent)

	if l.gain <= target {
		l.smooth = lowest - float32(keepSmooth*lowest) + float32(keepSmooth*l.smooth)
		l.gain = min(target, max(l.gain, float32(l.scale*l.smooth)))
	} else {
		l.smooth, l.gain = candidate, target
	}
	if l.smooth < loud {
		l.scale = float32(l.scale*l.smooth*1.188495*(1-keepScale)) + float32(l.scale*keepScale)
	} else {
		l.scale = float32(l.scale*keepRest) + (1 - keepRest)
	}
	l.peak = peak
	return l.gain
}
