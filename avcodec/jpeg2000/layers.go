// The sizes of the layers in the JPEG 2000 encoder
// Copyright (c) 2007 Kamil Nowosad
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

// Ported to Go from libavcodec/j2kenc.c in FFmpeg 9.1.

package jpeg2000

import (
	"iter"
	"math"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// allBlocks returns all code blocks of a tile and their bands.
func (t *encodedTile) allBlocks() iter.Seq2[*encodedBand, *encodedBlock] {
	return func(yield func(*encodedBand, *encodedBlock) bool) {
		for c := range t.components {
			for l := range t.components[c].levels {
				bands := t.components[c].levels[l].bands
				for i := range bands {
					for j := range bands[i].blocks {
						if !yield(&bands[i], &bands[i].blocks[j]) {
							return
						}
					}
				}
			}
		}
	}
}

// step returns the bytes and the decrease of the error from one pass to a later one.
//
// Parameters:
//   - from: the number of passes before the first one, or 0.
//   - to: the number of passes with the last one.
func (b *encodedBlock) step(from, to int) (size int, decrease int64) {
	size, decrease = b.passes[to-1].size, b.passes[to-1].error
	if from > 0 {
		size, decrease = size-b.passes[from-1].size, decrease-b.passes[from-1].error
	}
	return size, decrease
}

// setLayer sets the passes of a layer.
//
// Parameters:
//   - layer: the number of the layer.
//   - from, to: the number of passes before the layer and after it.
func (b *encodedBlock) setLayer(layer, from, to int) {
	l := &b.layers[layer]
	*l = blockLayer{passes: to - from, total: to}
	if to > from {
		l.end = b.passes[to-1].size
		if from > 0 {
			l.start = b.passes[from-1].size
		}
	}
}

// selectByQuality makes one layer. It has the passes that decrease the error sufficiently for their size.
//
// Parameters:
//   - t: the tile.
//   - lambda: the smallest decrease of the error for a byte. If it is zero, the layer has all passes.
func selectByQuality(t *encodedTile, lambda int64) {
	for band, b := range t.allBlocks() {
		least := uint64(avutil.Rescale(lambda, 1<<13, band.norm*band.norm, avutil.RoundNearest))
		used := 0
		for i := range b.passes {
			if size, decrease := b.step(used, i+1); uint64(decrease) >= uint64(size)*least {
				used = i + 1
			}
		}
		b.setLayer(0, 0, used)
	}
}

// makeLayer selects the passes of a layer.
//
// Parameters:
//   - t: the tile. The layers before this one are complete.
//   - layer: the number of the layer.
//   - threshold: the smallest decrease of the error for a byte. If it is negative, the layer has all passes.
func makeLayer(t *encodedTile, layer int, threshold float64) {
	const epsilon = 0x1p-52
	for _, b := range t.allBlocks() {
		from := 0
		if layer > 0 {
			from = b.layers[layer-1].total
		}
		to := from
		if threshold < 0 {
			to = len(b.passes)
		} else {
			for i := from; i < len(b.passes); i++ {
				size, decrease := b.step(to, i+1)
				if size == 0 && decrease != 0 || size != 0 && threshold-float64(decrease)/float64(size) < epsilon {
					to = i + 1
				}
			}
		}
		b.setLayer(layer, from, to)
	}
}

// selectBySize makes the layers. Each one uses its size as well as possible.
//
// Parameters:
//   - w: calculates the sizes.
//   - t: the tile, with the sizes.
//   - o: the properties of the packets.
func (w *packetWriter) selectBySize(t *encodedTile, o *packetOptions) {
	least, most := math.MaxFloat64, 0.0
	for _, b := range t.allBlocks() {
		for i := range b.passes {
			if size, decrease := b.step(i, i+1); size > 0 {
				slope := float64(decrease) / float64(size)
				least, most = min(least, slope), max(most, slope)
			}
		}
	}
	for layer, size := range t.sizes {
		threshold := -1.0 // All passes.
		if size != 0 {
			threshold = w.findThreshold(t, layer, least, most, o)
		}
		makeLayer(t, layer, threshold)
	}
}

// findThreshold finds the smallest threshold for makeLayer that makes a layer sufficiently small.
//
// Parameters:
//   - t: the tile.
//   - layer: the number of the layer.
//   - low, high: the limits of the threshold.
//   - o: the properties of the packets.
func (w *packetWriter) findThreshold(t *encodedTile, layer int, low, high float64, o *packetOptions) float64 {
	const steps = 128
	w.isEstimate = true
	defer func() { w.isEstimate = false }()
	threshold, best, last := 0.0, 0.0, -1.0
	for range steps {
		threshold = (low + high) / 2
		if threshold == last {
			break // The number has no more bits that can change.
		}
		last = threshold
		makeLayer(t, layer, threshold)
		start := len(w.data)
		w.omitted = 0
		w.writePackets(t, layer+1, o)
		size := w.size() - start
		w.data = w.data[:start]
		if float64(size) > math.Ceil(t.sizes[layer]) {
			low = threshold
		} else {
			high, best = threshold, threshold
		}
	}
	if best == 0 {
		return threshold
	}
	return best
}
