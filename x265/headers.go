// The headers of the stream in the x265 encoder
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

// Ported to Go from encoder/entropy.cpp in x265 4.2, commit e444744c.

package x265

// writeVPS writes the data for the full stream.
//
// Parameters:
//   - v: The data.
func (b *bitstream) writeVPS(v *videoParameterSet) {
	b.write(0, 4) // The number of the set.
	b.write(3, 2)
	b.write(0, 6)
	b.write(uint32(v.layers-1), 3)
	b.flag(v.layers == 1)
	b.write(0xffff, 16)
	b.writeProfile(&v.profile, v.layers)
	b.writeBuffering(v.layers, &v.maxBuffering, &v.reorder, &v.maxLatencyIncrease)
	b.write(0, 6)
	b.unsigned(0)
	b.flag(false) // The sequence has the time of the frames.
	b.flag(false)
}

// writeBuffering writes the number of pictures that a decoder must keep.
//
// Parameters:
//   - layers: The number of temporal layers.
//   - buffering: The largest number of pictures in the buffer for each layer.
//   - reorder: The number of pictures that change their position for each layer.
//   - latency: The limit for the delay for each layer.
func (b *bitstream) writeBuffering(layers int, buffering, reorder, latency *[maxLayers]int) {
	b.flag(true)
	for i := range layers {
		b.unsigned(buffering[i] - 1)
		b.unsigned(reorder[i])
		b.unsigned(latency[i] + 1)
	}
}

// writeSPS writes the data for a sequence of pictures.
//
// Parameters:
//   - s: The data.
//   - lists: The factors of the quantizer.
//   - profile: The profile and the level.
//   - depth: The number of bits of a pixel.
func (b *bitstream) writeSPS(s *sequenceParameterSet, lists *scalingList, profile *profileTierLevel, depth int) {
	b.write(0, 4)
	b.write(uint32(s.layers-1), 3)
	b.flag(s.layers == 1)
	b.writeProfile(profile, s.layers)
	b.unsigned(0)
	b.unsigned(s.chromaFormat)
	if s.chromaFormat == chroma444 {
		b.flag(false)
	}
	b.unsigned(s.width)
	b.unsigned(s.height)
	w := &s.conformance
	b.flag(w.enabled)
	if w.enabled {
		sx, sy := chromaShiftX(s.chromaFormat), chromaShiftY(s.chromaFormat)
		b.unsigned(w.left >> sx)
		b.unsigned(w.right >> sx)
		b.unsigned(w.top >> sy)
		b.unsigned(w.bottom >> sy)
	}
	b.unsigned(depth - 8)
	b.unsigned(depth - 8)
	b.unsigned(s.log2MaxOrder - 4)
	b.writeBuffering(s.layers, &s.maxBuffering, &s.reorder, &s.maxLatencyIncrease)
	b.unsigned(s.log2MinCUSize - 3)
	b.unsigned(s.log2DiffCUSize)
	b.unsigned(s.log2MinTUSize - 2)
	b.unsigned(s.log2MaxTUSize - s.log2MinTUSize)
	b.unsigned(s.interDepth - 1)
	b.unsigned(s.intraDepth - 1)
	b.flag(lists.enabled)
	if lists.enabled {
		b.flag(lists.present)
		if lists.present {
			b.writeScalingLists(lists)
		}
	}
	b.flag(s.asymmetric)
	b.flag(s.sao)
	b.flag(false) // There are no blocks with pixels that the stream has without a code.
	b.unsigned(len(s.referenceSets))
	for i := range s.referenceSets {
		b.writeReferenceSet(&s.referenceSets[i], i)
	}
	b.flag(false)
	b.flag(s.temporalPrediction)
	b.flag(s.strongIntra)
	b.flag(true)
	b.writeDisplay(s)
	b.flag(false)
}

// writePPS writes the data for pictures with the same tools.
//
// Parameters:
//   - p: The data.
//   - filterAcross: True if the loop filters can change pixels at the two sides of an edge between slices.
//   - baseQP: The start value of the quantizer, less 26.
func (b *bitstream) writePPS(p *pictureParameterSet, filterAcross bool, baseQP int) {
	b.unsigned(0)
	b.unsigned(0)
	b.flag(false)
	b.flag(false)
	b.write(0, 3)
	b.flag(p.signHiding)
	b.flag(false)
	b.unsigned(p.defaultReferences[0] - 1)
	b.unsigned(p.defaultReferences[1] - 1)
	b.signed(baseQP)
	b.flag(p.constrainedIntra)
	b.flag(p.transformSkip)
	b.flag(p.deltaQP)
	if p.deltaQP {
		b.unsigned(p.maxDeltaQPDepth)
	}
	b.signed(p.chromaOffset[0])
	b.signed(p.chromaOffset[1])
	b.flag(p.sliceChromaOffset)
	b.flag(p.weightedP)
	b.flag(p.weightedB)
	b.flag(p.bypass)
	b.flag(false) // There are no tiles.
	b.flag(p.wavefront)
	b.flag(filterAcross)
	b.flag(p.deblockControl)
	if p.deblockControl {
		b.flag(false)
		b.flag(p.deblockOff)
		if !p.deblockOff {
			b.signed(p.betaOffset)
			b.signed(p.tcOffset)
		}
	}
	b.flag(false)
	b.flag(false)
	b.unsigned(0)
	b.flag(false)
	b.flag(false)
}

// writeProfile writes the profile and the level.
//
// Parameters:
//   - p: The profile and the level.
//   - layers: The number of temporal layers.
func (b *bitstream) writeProfile(p *profileTierLevel, layers int) {
	b.write(0, 2)
	b.flag(p.highTier)
	b.write(uint32(p.profile), 5)
	for _, v := range p.compatible {
		b.flag(v)
	}
	b.flag(p.progressiveSource)
	b.flag(p.interlacedSource)
	b.flag(p.nonPacked)
	b.flag(p.frameOnly)
	if p.profile == profileMainRExt || p.profile == profileHighThroughputRExt {
		depth, format := p.bitDepthConstraint, p.chromaFormatConstraint
		b.flag(depth <= 12)
		b.flag(depth <= 10)
		b.flag(depth <= 8 && format != chroma422)
		b.flag(format != chroma444)
		b.flag(format == chroma420 || format == chroma400)
		b.flag(format == chroma400)
		b.flag(p.intraConstraint)
		b.flag(p.onePictureOnly)
		b.flag(p.lowerBitRate)
		b.write(0, 32)
		b.write(0, 3)
	} else {
		b.write(0, 32)
		b.write(0, 12)
	}
	b.write(uint32(p.level), 8)
	if layers > 1 {
		for range layers - 1 {
			b.write(0, 2)
		}
		for range 9 - layers {
			b.write(0, 2)
		}
	}
}

// writeDisplay writes the data that tells a decoder how to show the pictures.
//
// Parameters:
//   - s: The data of the sequence.
func (b *bitstream) writeDisplay(s *sequenceParameterSet) {
	d := &s.display
	b.flag(d.aspectRatioPresent)
	if d.aspectRatioPresent {
		b.write(uint32(d.AspectRatio), 8)
		if d.AspectRatio == 255 {
			b.write(uint32(d.SampleWidth), 16)
			b.write(uint32(d.SampleHeight), 16)
		}
	}
	b.flag(d.OverscanInfoPresent)
	if d.OverscanInfoPresent {
		b.flag(d.OverscanAppropriate)
	}
	b.flag(d.SignalTypePresent)
	if d.SignalTypePresent {
		b.write(uint32(d.VideoFormat), 3)
		b.flag(d.FullRange)
		b.flag(d.ColorPresent)
		if d.ColorPresent {
			b.write(uint32(d.Primaries), 8)
			b.write(uint32(d.Transfer), 8)
			b.write(uint32(d.Matrix), 8)
		}
	}
	b.flag(d.ChromaLocationPresent)
	if d.ChromaLocationPresent {
		b.unsigned(d.ChromaLocationTop)
		b.unsigned(d.ChromaLocationBottom)
	}
	b.flag(false)
	b.flag(d.fieldSequence)
	b.flag(d.fieldInfoPresent)
	b.flag(d.window.enabled)
	if d.window.enabled {
		b.unsigned(d.window.left)
		b.unsigned(d.window.right)
		b.unsigned(d.window.top)
		b.unsigned(d.window.bottom)
	}
	b.flag(s.timingInfo)
	if s.timingInfo {
		b.write(uint32(d.unitsInTick), 32)
		b.write(uint32(d.timeScale), 32)
		b.flag(false)
	}
	present := s.bufferInfoPresent && d.bufferPresent
	b.flag(present)
	if present {
		b.writeBufferInfo(&d.buffer, s.layers)
	}
	b.flag(false)
}

// writeScalingLists writes the factors of the quantizer.
//
// Parameters:
//   - l: The factors.
func (b *bitstream) writeScalingLists(l *scalingList) {
	for size := range transformSizes {
		step := 1
		if size == 3 {
			step = 3
		}
		for list := 0; list < scalingLists; list += step {
			same := l.sameAs(size, list)
			b.flag(same < 0)
			if same >= 0 {
				b.unsigned(list - same)
				continue
			}
			scan := scanGroupOrders[scanDiagonal][min(size, 1)+2]
			next := int32(8)
			if size > 1 {
				next = l.first[size][list]
				b.signed(int(next) - 8)
			}
			for _, at := range scan {
				value := l.factors[size][list][at]
				b.signed(int(int8(value - next)))
				next = value & 255
			}
		}
	}
}

// writeBufferInfo writes the description of the buffer of the decoder.
//
// Parameters:
//   - r: The description.
//   - layers: The number of temporal layers.
func (b *bitstream) writeBufferInfo(r *bufferInfo, layers int) {
	b.flag(true)
	b.flag(false)
	b.flag(false)
	b.write(uint32(r.bitRateScale), 4)
	b.write(uint32(r.cpbSizeScale), 4)
	b.write(uint32(r.initialRemovalLength-1), 5)
	b.write(uint32(r.removalLength-1), 5)
	b.write(uint32(r.outputLength-1), 5)
	for range layers {
		b.flag(true)
		b.unsigned(0)
		b.unsigned(0)
		b.unsigned(r.bitRateValue - 1)
		b.unsigned(r.cpbSizeValue - 1)
		b.flag(r.constantRate)
	}
}

// writeAUD writes the unit that is at the start of a picture.
//
// Parameters:
//   - kind: The type of the slices in the picture.
func (b *bitstream) writeAUD(kind int) { b.write(uint32(sliceI-kind), 3) }

// writeSliceHeader writes the start of a slice.
//
// Parameters:
//   - s: The data of the slice.
//   - sao: The parameters of the filter for the offsets.
//   - address, addressBits: The number of the first coding tree unit and the size of this number.
func (b *bitstream) writeSliceHeader(s *slice, sao *saoParameters, address, addressBits int) {
	p := s.params
	b.flag(address == 0)
	if s.isIRAP() {
		b.flag(false)
	}
	b.unsigned(0)
	if address != 0 {
		b.write(uint32(address), addressBits)
	}
	b.unsigned(s.kind)
	if !s.isIDR() {
		b.write(uint32(s.order-s.lastIDR)&(1<<s.sps.log2MaxOrder-1), s.sps.log2MaxOrder)
		b.flag(s.setIndex >= 0)
		if s.setIndex < 0 {
			b.writeReferenceSet(&s.set, len(s.sps.referenceSets))
		} else if n := ceilLog2(s.setsInSequence); n > 0 {
			b.write(uint32(s.setIndex), n)
		}
		if s.sps.temporalPrediction {
			b.flag(true)
		}
	}
	if s.sao || p.SelectiveSAO != 0 {
		b.flag(s.sao && sao.enabled[0])
		if p.ColorSpace != chroma400 {
			b.flag(s.sao && sao.enabled[1])
		}
	}
	if !s.isIntra() {
		b.writeReferenceCounts(s)
	}
	if s.isB() {
		b.flag(false)
	}
	if s.sps.temporalPrediction {
		if s.isB() {
			b.flag(s.fromList0)
		}
		if !s.isIntra() && s.count[toInt(!s.fromList0)] > 1 {
			b.unsigned(s.collocated)
		}
	}
	if s.hasWeights() {
		b.writeWeights(s)
	}
	if !s.isIntra() {
		b.unsigned(maxMergeCandidates - s.mergeLimit)
	}
	b.signed(s.qp - (s.baseQP + 26))
	if s.pps.sliceChromaOffset {
		b.signed(s.chromaOffset[0])
		b.signed(s.chromaOffset[1])
	}
	if p.Slices <= 1 && (s.sao && (sao.enabled[0] || sao.enabled[1]) || !s.pps.deblockOff) {
		b.flag(s.filterAcross)
	}
}

// writeReferenceCounts writes the number of references if it is different from the number for the sequence.
//
// Parameters:
//   - s: The data of the slice.
func (b *bitstream) writeReferenceCounts(s *slice) {
	different := s.count[0] != s.defaultCount[0] || s.isB() && s.count[1] != s.defaultCount[1]
	b.flag(different)
	if !different {
		return
	}
	b.unsigned(s.count[0] - 1)
	if s.isB() {
		b.unsigned(s.count[1] - 1)
	}
}

// ceilLog2 returns the number of bits that are necessary for the numbers that are less than a limit.
//
// Parameters:
//   - limit: The limit.
func ceilLog2(limit int) (n int) {
	for 1<<n < limit {
		n++
	}
	return n
}

// writeEntryPoints writes the positions of the rows in the data of a slice.
//
// Parameters:
//   - sizes: The number of bytes in each row but the last one.
//   - largest: The largest of these numbers.
func (b *bitstream) writeEntryPoints(sizes []int, largest int) {
	bits := 1
	for largest >= 1<<bits {
		bits++
	}
	b.unsigned(len(sizes))
	if len(sizes) > 0 {
		b.unsigned(bits - 1)
	}
	for _, size := range sizes {
		b.write(uint32(size-1), bits)
	}
}

// writeReferenceSet writes a set of reference pictures.
//
// Parameters:
//   - r: The set.
//   - index: The number of sets before this set.
func (b *bitstream) writeReferenceSet(r *referenceSet, index int) {
	if index > 0 {
		b.flag(false)
	}
	b.unsigned(r.negative)
	b.unsigned(r.positive)
	before := 0
	for i := range r.negative {
		b.unsigned(before - r.delta[i] - 1)
		before = r.delta[i]
		b.flag(r.used[i])
	}
	before = 0
	for i := r.negative; i < r.negative+r.positive; i++ {
		b.unsigned(r.delta[i] - before - 1)
		before = r.delta[i]
		b.flag(r.used[i])
	}
}

// writeWeights writes the weights of the references.
//
// Parameters:
//   - s: The data of the slice.
func (b *bitstream) writeWeights(s *slice) {
	color := s.sps.chromaFormat != chroma400
	first := &s.weights[0][0]
	b.unsigned(first[0].log2Denominator)
	if color {
		b.signed(first[1].log2Denominator - first[0].log2Denominator)
	}
	for list := range 1 + toInt(s.isB()) {
		weights := s.weights[list][:s.count[list]]
		for i := range weights {
			b.flag(weights[i][0].present)
		}
		if color {
			for i := range weights {
				b.flag(weights[i][1].present)
			}
		}
		for i := range weights {
			w := &weights[i]
			if w[0].present {
				b.signed(w[0].scale - 1<<w[0].log2Denominator)
				b.signed(w[0].offset)
			}
			if !color || !w[1].present {
				continue
			}
			for _, c := range w[1:] {
				b.signed(c.scale - 1<<w[1].log2Denominator)
				b.signed(c.offset - (128 - (128*c.scale)>>c.log2Denominator))
			}
		}
	}
}
