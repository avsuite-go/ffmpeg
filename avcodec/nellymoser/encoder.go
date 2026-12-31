// Nellymoser encoder
// Copyright (c) 2008 Bartlomiej Wolowiec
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

// Ported to Go from libavcodec/nellymoserenc.c in FFmpeg 9.1.

package nellymoser

import (
	"errors"
	"math"
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/avutil/tx"
	"github.com/avsuite-go/ffmpeg/internal/audioenc"
	"github.com/avsuite-go/ffmpeg/internal/audiowindow"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/libm"
)

func init() {
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor: avcodec.Descriptor{
			Name: "nellymoser", LongName: "Nellymoser Asao", ID: "nellymoser", Type: avcodec.Audio, Options: []string{"b", "trellis", "strict"},
		},
		SampleFormats: []avutil.SampleFormat{avutil.SampleFloat}, Layouts: []avutil.ChannelLayout{avutil.Mono}, SmallLastFrame: true,
		New: newEncoder,
	})
}

// errRange is the error for samples that are too loud or not finite.
var errRange = errors.New("the samples are not in the permitted range")

// fractions contains two to the power of -i / levelsPerOctave.
var fractions = func() (table [levelsPerOctave]float32) {
	const half = levelsPerOctave / 2
	table[0], table[half] = 1, math.Sqrt2/2
	for i := 1; i <= half/2; i++ {
		v := libm.Exp2(float64(-i) / levelsPerOctave)
		table[i] = float32(v)
		table[half-i] = float32(math.Sqrt2 / 2 / v)
		table[half+i] = float32(v * (math.Sqrt2 / 2))
		table[2*half-i] = float32(0.5 / v)
	}
	return table
}()

// encoder makes the blocks of a stream.
type encoder struct {
	audioenc.Base
	times        avcodec.FrameTimes
	transform    *tx.Transform[float32]
	window       [bufferSize]float32
	samples      [3 * bufferSize]float32 // The last samples of the frame before this one, and this frame.
	coefficients [2][bufferSize]float32
	search       *levelSearch // It is nil if the encoder selects the levels without a search.
	isAtEnd      bool         // The last packet has all samples.
}

// newEncoder makes an encoder.
//
// Parameters:
//   - frames: the format of the frames.
//   - options: the options of the encoder.
func newEncoder(frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
	rates := []int{8000, 11025, 16000, 22050, 44100}
	if options.Compliance() >= avutil.ComplianceNormal && !slices.Contains(rates, frames.SampleRate) {
		return nil, errors.New("Nellymoser Asao permits only the sample rates 8000, 11025, 16000, 22050 and 44100")
	}
	e := &encoder{Base: audioenc.NewBase("nellymoser", frames, options), times: avcodec.NewFrameTimes(bufferSize)}
	if options.Int("trellis", 0, math.MinInt32, math.MaxInt32) != 0 {
		e.search = new(levelSearch)
	}
	e.Stream.FrameSize, e.Stream.InitialPadding = blockSamples, bufferSize
	audiowindow.SineWindow(e.window[:])
	var err error
	e.transform, err = tx.New[float32](tx.MDCT, bufferSize, false, 32768, 0)
	return e, err
}

// Encode implements [avcodec.Encoder].
func (e *encoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	if e.isAtEnd {
		return nil
	}
	copy(e.samples[:], e.samples[blockSamples:])
	count := 0
	if frame != nil {
		count = copy(e.samples[bufferSize:], avutil.View[float32](frame.Data[0])[:frame.Samples])
		e.times.Add(frame)
	}
	clear(e.samples[bufferSize+count:])
	e.isAtEnd = frame == nil || count >= bufferSize && count < blockSamples
	return e.Send(frame, emit, e.append, func(p *avcodec.Packet) { e.times.Remove(p, blockSamples) })
}

// transformSamples calculates the coefficients of the two transforms of a block.
func (e *encoder) transformSamples() {
	var input [2 * bufferSize]float32
	for i := range e.coefficients {
		for j, v := range e.samples[i*bufferSize:][:2*bufferSize] {
			input[j] = v * e.window[min(j, 2*bufferSize-1-j)]
		}
		e.transform.Real(e.coefficients[i][:], input[:], 1)
	}
}

// append writes a block, which contains two transforms.
//
// Parameters:
//   - dst: the memory for the block.
func (e *encoder) append(dst []byte, _ *avutil.Frame) ([]byte, error) {
	e.transformSamples()
	wanted, ok := e.loudness()
	if !ok {
		return nil, errRange
	}
	var indices [bandCount]uint8
	if e.search == nil {
		indices = nearestLevels(&wanted)
	} else if indices, ok = e.search.run(&wanted); !ok {
		return nil, errRange
	}

	w := bitio.NewLittleWriter(dst)
	var levels [bandCount]float32
	level, start := 0, 0
	for band, size := range bandSizes {
		if band == 0 {
			level = int(firstLevels[indices[0]])
			w.Bits(6, uint32(indices[0]))
		} else {
			level += int(levelChanges[indices[band]])
			w.Bits(5, uint32(indices[band]))
		}
		if level >= 28*levelsPerOctave {
			return nil, errRange
		}
		levels[band] = float32(level)
		factor := fractions[level&(levelsPerOctave-1)] / float32(int(1)<<(level>>11+3))
		for i := range e.coefficients {
			for j := range e.coefficients[i][start:][:size] {
				e.coefficients[i][start+j] *= factor
			}
		}
		start += size
	}
	sizes := allocateBits(&levels)
	for i := range e.coefficients {
		for j, n := range sizes {
			if n > 0 {
				w.Bits(int(n), nearestCode(e.coefficients[i][j], n))
			}
		}
		for end := headerBits + (i+1)*detailBits; w.Len() < end; {
			w.Bits(min(end-w.Len(), 32), 0)
		}
	}
	return w.Bytes(), nil
}

// loudness returns the best level for each band. The second result is false if the samples are not finite.
func (e *encoder) loudness() (levels [bandCount]float32, ok bool) {
	start := 0
	for band, size := range bandSizes {
		sum := float32(0)
		for i := start; i < start+size; i++ {
			a, b := e.coefficients[0][i], e.coefficients[1][i]
			sum += float32(float32(a*a) + float32(b*b))
		}
		// The macro FFMAX selects its second argument if the comparison is false. Thus a number that is not finite stays.
		mean := float64(sum / float32(size<<7))
		if 1 > mean {
			mean = 1
		}
		levels[band] = float32(libm.Log2(mean) * 1024)
		if math.IsNaN(mean) || math.IsInf(mean, 0) {
			return levels, false
		}
		start += size
	}
	return levels, true
}

// nearest returns the index of the entry of a table that is nearest to a number.
//
// Parameters:
//   - v: the number.
//   - table: the table, whose numbers increase.
//   - estimates: the index for each 256 numbers.
//   - offset: the position in estimates for the number zero.
func nearest[T uint16 | int16](v float32, table []T, estimates []uint8, offset int) uint8 {
	i := estimates[min(max(int(math.RoundToEven(float64(v)))>>8+offset, 0), len(estimates)-1)]
	if distance(v, float32(table[i])) > distance(v, float32(table[i+1])) {
		i++
	}
	return i
}

// distance returns the size of the difference between two numbers.
//
// Parameters:
//   - a, b: the numbers.
func distance(a, b float32) float32 { return max(a-b, b-a) }

// nearestLevels returns the index for the level of each band. It selects the bands one after the other.
//
// Parameters:
//   - wanted: the best levels.
func nearestLevels(wanted *[bandCount]float32) (indices [bandCount]uint8) {
	indices[0] = nearest(wanted[0], firstLevels[:], firstEstimates[:], -20)
	level := int(firstLevels[indices[0]])
	for band := 1; band < bandCount; band++ {
		indices[band] = nearest(wanted[band]-float32(level), levelChanges[:], changeEstimates[:], 37)
		level += int(levelChanges[indices[band]])
	}
	return indices
}

// nearestCode returns the code for a coefficient.
//
// Parameters:
//   - v: the coefficient, divided by the factor of its band.
//   - size: the number of bits.
func nearestCode(v float32, size int32) uint32 {
	r := &codeRanges[size]
	i := uint32(codeEstimates[min(max(int32(float32(v*r.factor)+r.offset), r.first), r.last)])
	table := values[1<<size-1:]
	if distance(v, table[i]) > distance(v, table[i+1]) {
		i++
	}
	return i
}

// levelCount is the number of levels that the search knows.
const levelCount = 1<<15 + 3000

// levelSearch finds the levels of all bands that together have the smallest error. It knows the best way to each level.
type levelSearch struct {
	errors [2][levelCount]float32 // The smallest sum of the errors for each level of the last band and of the present band.
	paths  [bandCount][levelCount]uint8
}

// run returns the index for the level of each band. The second result is false if there is no solution.
//
// Parameters:
//   - wanted: the best levels.
func (s *levelSearch) run(wanted *[bandCount]float32) (indices [bandCount]uint8, ok bool) {
	infinity := float32(math.Inf(1))
	last, present := &s.errors[0], &s.errors[1]
	for i := range last {
		last[i] = infinity
	}
	for i, level := range firstLevels {
		last[level] = squaredError(wanted[0], level)
		s.paths[0][level] = uint8(i)
	}
	for band := 1; band < bandCount; band++ {
		for i := range present {
			present[i] = infinity
		}
		for reach := float32(1000); reach < 2*levelCount && !s.step(band, last, present, wanted, reach); reach *= 4 {
		}
		last, present = present, last
	}
	best, level := infinity, -1
	for i, v := range last {
		if best > v {
			best, level = v, i
		}
	}
	if level < 0 {
		return indices, false
	}
	for band := bandCount - 1; band >= 0; band-- {
		indices[band] = s.paths[band][level]
		if band > 0 {
			level -= int(levelChanges[indices[band]])
		}
	}
	return indices, true
}

// step finds the best way to each level of a band. The result is false if there is no way.
//
// Parameters:
//   - band: the band.
//   - last: the errors for the band before it.
//   - present: the function writes the errors here.
//   - wanted: the best levels.
//   - reach: the largest distance from the best level.
func (s *levelSearch) step(band int, last, present *[levelCount]float32, wanted *[bandCount]float32, reach float32) (found bool) {
	low, high := int(max(wanted[band]-reach, 0)), int(min(wanted[band-1]+reach, levelCount-1))
	end := min(wanted[band-1]+reach, levelCount)
	for i := int(max(wanted[band-1]-reach, 0)); float32(i) < end; i++ {
		if math.IsInf(float64(last[i]), 1) {
			continue
		}
		for j, change := range levelChanges {
			level := i + int(change)
			if level > high {
				break
			}
			if level < low {
				continue
			}
			if sum := last[i] + squaredError(wanted[band], level); present[level] > sum {
				present[level], s.paths[band][level], found = sum, uint8(j), true
			}
		}
	}
	return found
}

// squaredError returns the square of the difference between two levels.
//
// Parameters:
//   - wanted: the best level.
//   - level: the other level.
func squaredError[T int | uint16](wanted float32, level T) float32 {
	d := wanted - float32(level)
	return float32(d * d)
}
