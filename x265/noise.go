// The reduction of noise in the coefficients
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

// Ported to Go from frameencoder.cpp, encoder.cpp in x265 4.2, commit e444744c.

package x265

import "github.com/avsuite-go/ffmpeg/internal/libm"

// noiseOffsets has the values to subtract from the coefficients, for each category.
type noiseOffsets [noiseCategories][maxTUSize * maxTUSize]uint16

// add adds the sums of a different part of a picture, and sets these sums to zero.
//
// Parameters:
//   - o: The sums.
func (n *noiseReduction) add(o *noiseReduction) {
	for category := range n.sums {
		for i, v := range o.sums[category] {
			n.sums[category][i] += v
		}
		n.counts[category] += o.counts[category]
	}
	o.sums, o.counts = [noiseCategories][maxTUSize * maxTUSize]uint32{}, [noiseCategories]uint32{}
}

// update calculates the offsets for the next picture.
//
// Parameters:
//   - intra, inter: The strength for each type of prediction.
func (n *noiseReduction) update(intra, inter int) {
	limits := [transformSizes]uint32{1 << 18, 1 << 16, 1 << 14, 1 << 12}
	for category := range n.sums {
		size := category & 3
		sums := n.sums[category][:1<<((size+2)*2)]
		if n.counts[category] > limits[size] {
			for i := range sums {
				sums[i] >>= 1
			}
			n.counts[category] >>= 1
		}
		strength := inter
		if category < 8 {
			strength = intra
		}
		scaled := uint64(strength) * uint64(n.counts[category])
		for i, sum := range sums {
			n.offsets[category][i] = uint16((scaled + uint64(sum)/2) / (uint64(sum) + 1))
		}
		n.offsets[category][0] = 0 // The mean value must not change.
	}
}

// emergencySteps is the number of quantizers that are larger than the largest quantizer of the stream.
const emergencySteps = maxQPMax - qpMaxSpec

// newEmergencyOffsets returns the offsets for quantizers that the stream cannot have. They remove more coefficients as
// the quantizer increases.
//
// Parameters:
//   - p: The settings.
//   - lists: The factors of the quantizer.
func newEmergencyOffsets(p *Parameters, lists *scalingList) (*[emergencySteps]noiseOffsets, error) {
	if !lists.enabled {
		usual := *p
		usual.ScalingLists = "default"
		var err error
		if lists, err = newScalingList(&usual); err != nil {
			return nil, err
		}
		lists.prepare(p.ColorSpace)
	}
	all := new([emergencySteps]noiseOffsets)
	for step := range all {
		for category := range all[step] {
			size := category & 3
			for i := range 1 << ((size + 2) * 2) {
				all[step][category][i] = emergencyOffset(lists, step, category, i)
			}
		}
	}
	return all, nil
}

// emergencyOffset returns the value to subtract from one coefficient.
//
// Parameters:
//   - lists: The factors of the quantizer.
//   - step: The number of the quantizer, which starts at 0.
//   - category: The category of the transform.
//   - i: The position of the coefficient.
func emergencyOffset(lists *scalingList, step, category, i int) uint16 {
	const largest = 1<<15 - 1
	if step == emergencySteps-1 {
		return largest
	}
	// The color planes are first, then the brightness, and then the mean value of the brightness.
	first := 0
	if i == 0 || category&4 == 0 {
		first = emergencySteps * 2 / 3
	}
	if step < first {
		return 0
	}
	list := toInt(category >= 8)*3 + toInt(first == 0)
	position := float64(step-first+1) / float64(emergencySteps-first)
	start := float64(uint64(1)<<(step/6+16+8)) / float64(lists.quant[category&3][list][qpMaxSpec%6][i])
	bias := float64((float64(libm.Pow(2, position*emergencySteps)*0.003) - 0.003) * start)
	return uint16(min(bias+0.5, largest))
}
