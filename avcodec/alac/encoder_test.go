// Tests for the ALAC encoder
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

package alac_test

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the options and the results of the encoder. Refer to [codectest.CheckEncodeList].
const encoders = `alac 1 44100 10000 = 4096 0 0 128000 0 2 9631 e815bd069e499717
alac 2 44100 20000 = 4096 0 0 128000 0 3 34084 e04d77f845711ade
alac 2 48000 20000 compression_level=0 = 4096 0 0 128000 0 3 60016 fc2fd17cbd8b4aeb
alac 2 48000 20000 compression_level=1 = 4096 0 0 128000 0 3 35425 44746b31f395e7ae
alac 2 48000 20000 min_prediction_order=8 max_prediction_order=30 = 4096 0 0 128000 0 3 31922 792003c3ea8040fe
alac 6 48000 20000 = 4096 0 0 128000 0 3 96218 ae94cf2d6fc0c012`

// TestEncoder compares the packets with their checksums.
func TestEncoder(t *testing.T) { codectest.CheckEncodeList(t, encoders) }

// BenchmarkEncoder measures the speed of the encoder.
func BenchmarkEncoder(b *testing.B) {
	codectest.BenchmarkEncoders(b, "alac 2 48000 200000 = 0\nalac 2 48000 200000 compression_level=1 = 0")
}

// losslessOptions has the options for [checkLossless].
var losslessOptions = []map[string]string{
	{}, {"compression_level": "0"}, {"compression_level": "1"}, {"min_prediction_order": "1", "max_prediction_order": "30"},
	{"min_prediction_order": "30", "max_prediction_order": "30"},
}

// checkLossless encodes and decodes samples, and compares them.
//
// Parameters:
//   - isWide: true for samples with 24 bits, false for 16 bits.
//   - channels: the number of channels.
//   - options: the options of the encoder.
//   - planes: the bytes of the samples for each channel.
func checkLossless(t *testing.T, isWide bool, channels int, options map[string]string, planes [][]byte) {
	format := avcodec.Parameters{Type: avcodec.Audio, SampleFormat: avutil.SampleS16Planar, SampleRate: 44100, BitsPerRawSample: 16}
	if isWide {
		format.SampleFormat, format.BitsPerRawSample = avutil.SampleS32Planar, 24
		for _, plane := range planes {
			for i := 0; i < len(plane); i += 4 {
				plane[i] = 0 // The encoder does not keep the lowest byte.
			}
		}
	}
	name := []string{"mono", "stereo", "3.0", "4.0", "5.0", "5.1", "6.1(back)", "7.1(wide)"}[channels-1]
	format.Layout, _ = avutil.ParseLayout(name)
	packets := codectest.Encode(t, "alac", &format, options, planes...)
	got := codectest.Decode(t, &format, packets)
	if len(got) != channels {
		t.Fatalf("got %d channels, want %d", len(got), channels)
	}
	for i := range got {
		if !bytes.Equal(got[i], planes[i]) {
			t.Fatalf("the samples of channel %d changed", i)
		}
	}
}

// TestLossless uses silence, constant samples, quiet noise, loud noise, the largest differences and short sounds.
func TestLossless(t *testing.T) {
	signals := map[string]func(r *rand.Rand, i int) int32{
		"silence":  func(*rand.Rand, int) int32 { return 0 },
		"constant": func(*rand.Rand, int) int32 { return 0x12345678 },
		"quiet":    func(r *rand.Rand, _ int) int32 { return int32(r.IntN(3)-1) << 16 },
		"loud":     func(r *rand.Rand, _ int) int32 { return int32(r.Uint32()) },
		"extreme":  func(_ *rand.Rand, i int) int32 { return []int32{-1 << 31, 1<<31 - 1, 0, -1 << 31, -1 << 31}[i%5] },
		"smooth":   func(_ *rand.Rand, i int) int32 { return int32(i*i) << 3 },
	}
	for name, signal := range signals {
		for channels := 1; channels <= 8; channels++ {
			t.Run(fmt.Sprintf("%s %d", name, channels), func(t *testing.T) {
				t.Parallel()
				random := rand.New(rand.NewPCG(1, 2))
				for _, isWide := range []bool{false, true} {
					for _, options := range losslessOptions {
						for _, count := range []int{1, 2, 7, 100, 9000} {
							planes := make([][]byte, channels)
							for i := range count {
								for c := range planes {
									v := uint32(signal(random, i+c))
									if isWide {
										planes[c] = append(planes[c], byte(v), byte(v>>8))
									}
									planes[c] = append(planes[c], byte(v>>16), byte(v>>24))
								}
							}
							checkLossless(t, isWide, channels, options, planes)
						}
					}
				}
			})
		}
	}
}

// FuzzEncoder encodes any samples and compares the decoded samples.
func FuzzEncoder(f *testing.F) {
	f.Add(uint8(0), uint8(1), []byte{1, 2, 3, 200, 255, 0, 9, 0})
	f.Add(uint8(3), uint8(2), bytes.Repeat([]byte{255, 255, 0, 0, 0, 0, 0, 1, 2, 0, 7, 128}, 1000))
	f.Fuzz(func(t *testing.T, option, format uint8, data []byte) {
		isWide, channels := format>>7 != 0, int(format&7)+1
		size := 2
		if isWide {
			size = 4
		}
		count := len(data) / (size * channels) * size
		if count == 0 {
			return
		}
		planes := make([][]byte, channels)
		for c := range planes {
			planes[c] = bytes.Clone(data[c*count:][:count])
		}
		checkLossless(t, isWide, channels, losslessOptions[int(option)%len(losslessOptions)], planes)
	})
}
