// G.723.1 encoder
// Copyright (c) 2010 Mohamed Naufal Basheer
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

// Ported to Go from libavcodec/g723_1enc.c in FFmpeg 9.1.

package g723

import (
	"fmt"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audioenc"
	"github.com/avsuite-go/ffmpeg/internal/celp"
)

const (
	sampleRate = 8000
	bitRate    = 6300
)

func init() {
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor:    avcodec.Descriptor{Name: string(id), LongName: "G.723.1", ID: id, Type: avcodec.Audio, Options: []string{"b"}},
		SampleFormats: []avutil.SampleFormat{avutil.SampleS16}, Layouts: []avutil.ChannelLayout{avutil.Mono}, New: newEncoder,
	})
}

// encoder makes the frames of a stream with 6.3 kbit/s.
type encoder struct {
	audioenc.Base
	fields
	dcFilter
	voice        [2*subframe + frameSamples]int16 // The samples of the frame, and two subframes on each side.
	weighted     [longestLag + frameSamples]int16 // The samples after the filter for the ear.
	lastSpectrum spectrum                         // The frequencies of the last frame.
	history      [longestLag]int16                // The last samples of the excitation.
	sound        [longestLag]int16                // The last samples of the sound of the decoder, after the filter for the ear.
	state        filterState
}

// newEncoder makes an encoder.
//
// Parameters:
//   - frames: the format of the frames.
//   - options: the options of the encoder.
func newEncoder(frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
	e := &encoder{Base: audioenc.NewBase(id, frames, options), lastSpectrum: meanSpectrum}
	rate := options.Int("b", bitRate, 0, 1<<30)
	if frames.SampleRate != sampleRate || rate != bitRate {
		return nil, fmt.Errorf("the G.723.1 encoder needs %d Hz and %d bit/s", sampleRate, bitRate)
	}
	e.Stream.FrameSize, e.Stream.BitRate = frameSamples, bitRate
	return e, nil
}

// Encode implements [avcodec.Encoder].
func (e *encoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	return e.Run(frame, emit, e.append)
}

// append implements [audioenc.AppendFunc].
func (e *encoder) append(dst []byte, frame *avutil.Frame) ([]byte, error) {
	copy(e.voice[:], e.voice[frameSamples:])
	e.dcFilter.apply(e.voice[2*subframe:], avutil.View[int16](frame.Data[0])[:frameSamples])

	var raw [subframes]spectrum
	for i := range raw {
		raw[i] = newFilter((*[windowSize]int16)(e.voice[i*subframe:]))
	}
	present := raw[subframes-1].frequencies(&e.lastSpectrum)
	e.fields.quantize(present, &e.lastSpectrum)
	present = e.fields.spectrum(&e.lastSpectrum, false)
	filters := present.interpolate(&e.lastSpectrum)
	e.lastSpectrum = present

	weights, shapers := e.weigh(&raw)
	for i := range filters {
		f := subframeFilter{filters[i], weights[i], shapers[i]}
		var target [subframe]int16
		f.shaper.apply(target[:], e.weighted[:], longestLag+i*subframe)
		e.search(i, &target, &f)
	}
	return e.fields.write(dst), nil
}

// weigh applies the filter for the ear to the frame, and finds the pitch.
//
// Parameters:
//   - raw: the filter of each subframe, before the quantization.
func (e *encoder) weigh(raw *[subframes]spectrum) (weights [subframes]weighting, shapers [subframes]shaper) {
	copy(e.weighted[:], e.weighted[frameSamples:])
	for i := range raw {
		weights[i] = newWeighting(&raw[i])
		at := i * subframe
		weights[i].apply(e.weighted[longestLag-order+at:], e.voice[subframe-order+at:])
	}
	var scaled [longestLag + frameSamples]int16
	normalize(scaled[:], e.weighted[:])
	for i := range e.lags {
		e.lags[i] = estimateLag(scaled[:], longestLag+i*2*subframe)
	}
	for i := range shapers {
		shapers[i] = newShaper(scaled[:], longestLag+i*subframe, e.lags[i>>1])
	}
	return weights, shapers
}

// search selects the values of a subframe, and makes the excitation as the decoder does.
//
// Parameters:
//   - index: the index of the subframe.
//   - target: the samples that the encoder needs, after the filter for the ear.
//   - f: the filter.
func (e *encoder) search(index int, target *[subframe]int16, f *subframeFilter) {
	// The response of all filters to one pulse.
	signal := [longestLag + subframe]int16{}
	var response, past [subframe]int16
	f.apply((*[subframe]int16)(signal[longestLag:]), &[subframe]int16{1 << 13}, &filterState{}, 1)
	f.shaper.apply(response[:], signal[:], longestLag)

	// The sound that comes from the samples before.
	state := e.state
	copy(signal[:], e.sound[:])
	f.apply((*[subframe]int16)(signal[longestLag:]), &[subframe]int16{}, &state, 0)
	f.shaper.subtract(target, &signal)

	e.searchPitch(index, target, &response)
	e.repeatPitch(past[:], e.history[:], index)
	for i, v := range target {
		sum := int64(v) << 14
		for j, p := range past[:i+1] {
			sum -= int64(int32(p) * int32(response[i-j]))
		}
		target[i] = high(sum << 2)
	}
	pulses := e.searchPulses(index, target, &response)

	copy(e.history[:], e.history[subframe:])
	excitation := (*[subframe]int16)(e.history[longestLag-subframe:])
	for i, v := range pulses {
		excitation[i] = celp.ClipInt16(int32(v)*2 + int32(past[i]))
	}
	copy(e.sound[:], e.sound[subframe:])
	f.apply((*[subframe]int16)(e.sound[longestLag-subframe:]), excitation, &e.state, 0)
}

// searchPitch finds the lag and the gain of the part that comes from the past excitation.
//
// Parameters:
//   - index: the index of the subframe.
//   - target: the samples that the encoder needs.
//   - response: the response of the filters to one pulse.
func (e *encoder) searchPitch(index int, target, response *[subframe]int16) {
	// A number for each product of two samples in the filter of the pitch, in the order of the tables of the gains.
	const products = 20
	lag, isSecond := &e.lags[index>>1], index&1 != 0
	count := 4
	if !isSecond {
		count = 3
		if *lag == shortestLag {
			*lag++
		} else {
			*lag = min(*lag, longestLag-5)
		}
	}
	var values [4][products]int32
	largest := int32(0)
	for i := range values[:count] {
		values[i] = correlatePast(newPastSignal(e.history[:], *lag+i-1), target, response)
		for _, v := range values[i] {
			largest = max(largest, v, -v)
		}
	}
	shift := 30 - celp.Log2(largest)

	table := pitchGains85[:]
	best, bestGain, bestOffset := int32(0), 0, 1
	for i := range values[:count] {
		if !isSecond && *lag+i-1 >= subframe-2 || isSecond && *lag >= subframe-2 {
			table = pitchGains170[:]
		}
		var short [products]int16
		for j, v := range values[i] {
			short[j] = high(int64(v << shift))
		}
		for j := 0; j < len(table); j += products {
			if v := celp.ClipInt32(celp.DotInt16(short[:], table[j:])); v > best {
				best, bestGain, bestOffset = v, j/products, i
			}
		}
	}
	if !isSecond {
		*lag += bestOffset - 1
		bestOffset = 1
	}
	e.subframes[index].lagOffset, e.subframes[index].pitchGain = bestOffset, bestGain
}

// correlatePast compares each tap of the filter of the pitch with the target and with the other taps.
//
// Parameters:
//   - past: the past excitation.
//   - target: the samples that the encoder needs.
//   - response: the response of the filters to one pulse.
func correlatePast(past pastSignal, target, response *[subframe]int16) (values [20]int32) {
	var sounds [pitchTaps][subframe]int16
	last := &sounds[pitchTaps-1]
	for i := range last {
		sum := int64(0)
		for j, v := range past[pitchTaps-1 : pitchTaps+i] {
			sum += int64(int32(v) * int32(response[i-j]))
		}
		last[i] = high(sum * 2)
	}
	// Each other sound is the next one with a delay of one sample, plus the sound of its first sample.
	for i := pitchTaps - 2; i >= 0; i-- {
		sounds[i][0] = (past[i] + 2) >> 2
		for j := 1; j < subframe; j++ {
			sounds[i][j] = high(2 * (int64(sounds[i+1][j-1])<<15 + int64(int32(past[i])*int32(response[j]))))
		}
	}
	at := 2 * pitchTaps
	for i := range sounds {
		values[i] = celp.ClipInt32(celp.DotInt16(target[:], sounds[i][:]) * 2)
		values[pitchTaps+i] = energy(sounds[i][:])
		for j := range sounds[:i] {
			values[at] = celp.ClipInt32(celp.DotInt16(sounds[i][:], sounds[j][:]) << 2)
			at++
		}
	}
	return values
}
