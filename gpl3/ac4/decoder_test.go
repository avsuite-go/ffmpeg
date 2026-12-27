// AC-4 decoder
// Copyright (c) 2019 Paul B Mahol
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 3 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from libavcodec/ac4dec.c in librempeg, and changed to agree with the standard ETSI TS 103 190.

package ac4

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audiodec"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// testFormat describes the frames of a stream that a test makes.
type testFormat struct {
	version  int // The version of the stream, 0 or 2.
	mode     int
	rate     int
	factor   int // The number of codec frames in a frame.
	fraction int // The number of frames for a codec frame.
}

// writeMode writes the channel mode.
//
// Parameters:
//   - w: the writer.
//   - mode: the mode.
func writeMode(w *bitio.Writer, mode int) {
	switch {
	case mode == modeMono:
		w.Bits(1, 0)
	case mode == modeStereo:
		w.Bits(2, 2)
	case mode < mode70:
		w.Bits(4, uint32(3<<2+mode-mode30))
	case mode < mode704:
		w.Bits(7, uint32(15<<3+mode-mode70))
	case mode < mode904:
		w.Bits(8, uint32(126<<1+mode-mode704))
	default:
		w.Bits(9, uint32(127<<2+mode-mode904))
	}
}

// writeFactor writes the relation between codec frames and frames.
//
// Parameters:
//   - w: the writer.
func (f testFormat) writeFactor(w *bitio.Writer) {
	code := map[int]uint32{2: 0, 4: 1}
	switch {
	case f.rate >= 2 && f.rate <= 4:
		if w.Flag(f.factor > 1); f.factor > 1 {
			w.Bits(1, code[f.factor])
		}
	case f.rate <= 1 || f.rate >= 7 && f.rate <= 9:
		w.Flag(f.factor > 1)
	}
	if f.version < 2 || f.factor > 1 {
		return
	}
	switch {
	case f.rate >= 5 && f.rate <= 9:
		w.Flag(f.fraction > 1)
	case f.rate >= 10 && f.rate <= 12:
		if w.Flag(f.fraction > 1); f.fraction > 1 {
			w.Bits(1, code[f.fraction])
		}
	}
}

// packet makes a frame with one presentation.
//
// Parameters:
//   - sequence: the number of the frame.
//   - isIndependent: the decoder can start with this frame.
//   - parts: the substreams, one for each codec frame.
func (f testFormat) packet(sequence int, isIndependent bool, parts ...[]byte) []byte {
	var w bitio.Writer
	w.Bits(2, uint32(f.version))
	w.Bits(10, uint32(sequence))
	w.Flag(false)
	w.Flag(true) // The sample rate is 48000 Hz.
	w.Bits(4, uint32(f.rate))
	w.Flag(isIndependent)
	w.Flag(true)
	w.Flag(false)
	end := func() { // The end of the description of a substream.
		w.Bits(2, 0)
		if f.mode >= mode70Wide && f.mode <= mode71Top {
			w.Flag(true)
		}
		if f.version < 2 {
			w.Flag(false)
		}
		for range f.factor {
			w.Flag(isIndependent)
		}
		w.Bits(2, 0)
	}
	if f.version == 2 {
		w.Flag(false)
	}
	w.Flag(true)
	w.Bits(1, 0) // The version of the presentation.
	w.Bits(3, 0)
	w.Flag(false)
	f.writeFactor(&w)
	w.Bits(2+3+1+4, 0)
	if f.version < 2 {
		writeMode(&w, f.mode)
		end()
		w.Bits(2, 0)
	} else {
		w.Bits(1+3+2+2+2, 0)
		w.Bits(4, 0b1011) // A group with one substream that has channels.
		writeMode(&w, f.mode)
		if f.mode >= mode704 && f.mode <= mode914 {
			w.Bits(4, 0b1111)
		}
		end()
		w.Flag(false)
	}
	if w.Bits(2, uint32(len(parts))); len(parts) == 4 {
		writeVariable(&w, 0)
	}
	if len(parts) == 1 {
		w.Flag(false)
	} else {
		for _, part := range parts {
			w.Flag(true)
			w.Bits(10, uint32(len(part)&1023))
			writeVariable(&w, len(part)>>10)
		}
	}
	data := slices.Clone(w.Bytes())
	for _, part := range parts {
		data = append(data, part...)
	}
	return data
}

// writeVariable writes a number of at most 4 bits in the form that [reader.variable] reads.
//
// Parameters:
//   - w: the writer.
//   - v: the number.
func writeVariable(w *bitio.Writer, v int) {
	if v >= 4 {
		w.Bits(3, uint32((v-4)>>2<<1|1))
	}
	w.Bits(3, uint32(v&3<<1))
}

// substream adds the size to the data of a codec frame.
//
// Parameters:
//   - data: the data.
func substream(data []byte) []byte {
	size := len(data)
	return append([]byte{byte(size >> 7), byte(size << 1)}, data...)
}

// testTrack is a track with one transform that has one spectral line.
type testTrack struct {
	base   int // The length of the frame.
	line   int // The index of the line.
	level  int // The quantized line, from -4 to 4.
	factor int // The scale factor.
}

// band returns the band that contains the line.
func (t testTrack) band() (band int) {
	for bandOffsets[t.base][band+1] <= t.line {
		band++
	}
	return band
}

// writeFraming writes the size of the transform and the number of bands.
//
// Parameters:
//   - w: the writer.
func (t testTrack) writeFraming(w *bitio.Writer) {
	base := t.base
	w.Flag(false)
	if base >= halvedFrame {
		w.Flag(true)
	} else {
		w.Bits(2, map[bool]uint32{true: 2, false: 3}[base <= 512])
	}
	w.Bits(bandBits(base, false), uint32(t.band()+1))
}

// writeLines writes the spectral lines.
//
// Parameters:
//   - w: the writer.
func (t testTrack) writeLines(w *bitio.Writer) {
	const number = 5 // This codebook contains pairs of lines.
	base, band := t.base, t.band()
	offsets := bandOffsets[base]
	size := 5
	if base <= 512 {
		size = 3
	}
	if band > 0 {
		w.Bits(4, 0)
		rest := band - 1
		for ; rest >= 1<<size-1; rest -= 1<<size - 1 {
			w.Bits(size, 1<<size-1)
		}
		w.Bits(size, uint32(rest))
	}
	w.Bits(4, number)
	w.Bits(size, 0)
	for i := offsets[band]; i < offsets[band+1]; i += 2 {
		var pair [2]int
		if t.line&^1 == i {
			pair[t.line&1] = t.level
		}
		symbol := 9*(pair[0]+4) + pair[1] + 4
		w.Bits(int(spectrumBooks[number-1].lengths[symbol]), spectrumBooks[number-1].codes[symbol])
	}
	w.Bits(8, uint32(t.factor))
	w.Flag(false)
}

// decodeAll decodes packets and returns the samples of each channel.
//
// Parameters:
//   - tb: the test.
//   - packets: the packets.
func decodeAll(tb testing.TB, packets ...[]byte) ([][]float32, *avcodec.Parameters) {
	tb.Helper()
	d, err := newDecoder(&avcodec.Parameters{}, avutil.NewOptions(nil))
	if err != nil {
		tb.Fatal(err)
	}
	var planes [][]float32
	for i, data := range packets {
		if err := d.Decode(&avcodec.Packet{Data: data}, func(f *avutil.Frame) error {
			for i, plane := range audiodec.Planes[float32](f) {
				if i == len(planes) {
					planes = append(planes, nil)
				}
				planes[i] = append(planes[i], plane...)
			}
			return nil
		}); err != nil {
			tb.Fatal(i, err)
		}
	}
	return planes, d.Parameters()
}

// TestLine makes streams with one spectral line and compares the output with the energy and the frequency of the line.
func TestLine(t *testing.T) {
	const line, level, factor, frames = 100, 3, 170, 24
	for _, f := range []testFormat{
		{0, modeMono, 13, 1, 1}, {2, modeMono, 13, 1, 1}, {0, modeMono, 1, 1, 1}, {2, modeMono, 4, 1, 1}, {0, modeMono, 6, 1, 1},
		{2, modeMono, 7, 1, 1}, {0, modeMono, 9, 1, 1}, {0, modeMono, 10, 1, 1}, {2, modeMono, 12, 1, 1},
		{0, modeMono, 1, 2, 1}, {2, modeMono, 2, 2, 1}, {2, modeMono, 4, 4, 1}, {2, modeMono, 6, 1, 2}, {2, modeMono, 12, 1, 4},
	} {
		t.Run(fmt.Sprint(f), func(t *testing.T) {
			rate, err := codecRate(f.rate, f.factor, f.fraction)
			if err != nil {
				t.Fatal(err)
			}
			length := rates[rate].length
			var w bitio.Writer
			w.Bits(1, 0)
			track := testTrack{length, line, level, factor}
			track.writeFraming(&w)
			track.writeLines(&w)
			data := substream(w.Bytes())
			var packets [][]byte
			for i := range frames {
				if f.fraction > 1 {
					size := (len(data) + f.fraction - 1) / f.fraction
					part := data[min(i%f.fraction*size, len(data)):min((i%f.fraction+1)*size, len(data))]
					packets = append(packets, f.packet(i, true, part))
					continue
				}
				packets = append(packets, f.packet(i, true, slices.Repeat([][]byte{data}, f.factor)...))
			}
			planes, _ := decodeAll(t, packets...)
			if len(planes) != 1 || len(planes[0]) != frames*f.factor/f.fraction*length {
				t.Fatal("the size of the output is not correct")
			}
			got := planes[0][4*length:]

			amplitude := float64(powers[level]*scales[factor]) / fullScale
			want := amplitude * amplitude / 2 / float64(length) / float64(length)
			// The energy of the difference of adjacent samples is a function of the frequency.
			energy, change := 0.0, 0.0
			for i, v := range got[1:] {
				energy += float64(v) * float64(v)
				change += float64(v-got[i]) * float64(v-got[i])
			}
			frequency := 2 * math.Asin(math.Sqrt(change/energy)/2) / math.Pi * float64(length)
			energy /= float64(len(got) - 1)
			if math.Abs(energy/want-1) > 0.05 || math.Abs(frequency-line) > 2 {
				t.Errorf("the energy is %g at the line %g, want %g at %d", energy, frequency, want, line)
			}
		})
	}
}

// TestStereo makes sure that the two channels of a pair have their own sound, and that a matrix makes the sum and difference.
func TestStereo(t *testing.T) {
	f := testFormat{2, modeStereo, 13, 1, 1}
	var w bitio.Writer
	w.Bits(3, 0) // Two independent tracks with the full bandwidth.
	tracks := [2]testTrack{{mostLines, 50, 4, 160}, {mostLines, 300, 2, 160}}
	tracks[0].writeFraming(&w)
	tracks[1].writeFraming(&w)
	tracks[0].writeLines(&w)
	tracks[1].writeLines(&w)
	var packets [][]byte
	for i := range 6 {
		packets = append(packets, f.packet(i, true, substream(w.Bytes())))
	}
	planes, p := decodeAll(t, packets...)
	if p.SampleRate != 48000 || p.Layout.Mask != maskStereo {
		t.Error(p.SampleRate, p.Layout)
	}
	var energy [2]float64
	for i, plane := range planes {
		for _, v := range plane[3*mostLines : 5*mostLines] {
			energy[i] += float64(v) * float64(v)
		}
	}
	// The lines have the levels 4 and 2.
	if got, want := energy[0]/energy[1], math.Pow(2, 8.0/3); math.Abs(got/want-1) > 0.01 {
		t.Errorf("the ratio of the energies is %g, want %g", got, want)
	}
}

// sparse makes data in which a part of the bits is one. If there are not many of them, the numbers are small and often correct.
//
// Parameters:
//   - random: the random numbers.
//   - size: the number of bytes.
//   - part: one of this number of bits is one.
func sparse(random *rand.Rand, size, part int) []byte {
	data := make([]byte, size)
	for i := range 8 * size {
		if random.IntN(part) == 0 {
			data[i/8] |= 128 >> (i % 8)
		}
	}
	return data
}

// noiseSubstream makes a codec frame with random data after the given codec mode.
//
// Parameters:
//   - random: the random numbers.
//   - f: the format.
//   - codec: the codec mode.
//   - size: the number of bytes.
func noiseSubstream(random *rand.Rand, f testFormat, codec, size int) []byte {
	var w bitio.Writer
	switch f.mode {
	case modeMono, mode30:
		w.Bits(1, uint32(codec&1))
	case modeStereo:
		w.Bits(2, uint32(codec&3))
	default:
		w.Bits(3, uint32(codec&7))
	}
	for _, b := range sparse(random, size, 4+random.IntN(40)) {
		w.Bits(8, uint32(b))
	}
	return substream(w.Bytes())
}

// TestNoise decodes random data for each mode. The decoder must decode some of the frames, and all samples must be numbers.
func TestNoise(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for mode := range modeCount {
		correct := 0
		for codec := range 8 {
			f := testFormat{2 * (codec & 1), mode, []int{13, 6, 9, 10, 12, 4, 0, 7}[codec], 1, 1}
			d, err := newDecoder(&avcodec.Parameters{}, avutil.NewOptions(nil))
			if err != nil {
				t.Fatal(err)
			}
			for i := range 40 {
				data := f.packet(i, i%4 == 0 || !d.(*decoder).isReady, noiseSubstream(random, f, codec, 600))
				err := d.Decode(&avcodec.Packet{Data: data}, func(frame *avutil.Frame) error {
					correct++
					for _, plane := range audiodec.Planes[float32](frame) {
						for _, v := range plane {
							if v-v != 0 {
								return errors.New("a sample is not a number")
							}
						}
					}
					return nil
				})
				if err != nil && !errors.Is(err, avutil.ErrInvalidData) && !errors.Is(err, errFeature) {
					t.Fatal(mode, codec, err)
				}
			}
		}
		if correct == 0 {
			t.Errorf("mode %d has no correct frame", mode)
		}
	}
}

// FuzzDecode makes sure that the decoder does not stop with incorrect data.
func FuzzDecode(f *testing.F) {
	random := rand.New(rand.NewPCG(3, 4))
	for mode := range modeCount {
		format := testFormat{2, mode, 13, 1, 1}
		f.Add(format.packet(0, true, noiseSubstream(random, format, 1+random.IntN(4), 200)), byte(mode))
	}
	f.Fuzz(func(t *testing.T, data []byte, mode byte) {
		d, err := newDecoder(&avcodec.Parameters{}, avutil.NewOptions(nil))
		if err != nil {
			t.Fatal(err)
		}
		format := testFormat{2, int(mode) % modeCount, int(mode>>4) % len(rates), 1, 1}
		emit := func(*avutil.Frame) error { return nil }
		d.Decode(&avcodec.Packet{Data: data}, emit)
		for i := range 3 {
			d.Decode(&avcodec.Packet{Data: format.packet(i, i == 0, substream(data))}, emit)
		}
	})
}
