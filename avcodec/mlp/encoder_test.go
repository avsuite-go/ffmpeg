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

package mlp_test

import (
	_ "embed"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

//go:embed testdata/encoders.txt
var encoders string

// TestEncoders compares the packets with the packets of the C version.
func TestEncoders(t *testing.T) { codectest.CheckEncodeList(t, encoders) }

// BenchmarkEncoders measures the speed of each line of the list.
func BenchmarkEncoders(b *testing.B) { codectest.BenchmarkEncoders(b, encoders) }

// signals has functions that make test signals. A function returns the sample i of channel c, from -1 to 1.
var signals = map[string]func(r *rand.Rand, i, c int) float64{
	"silence":  func(*rand.Rand, int, int) float64 { return 0 },
	"constant": func(*rand.Rand, int, int) float64 { return 0.3 },
	"tones": func(r *rand.Rand, i, c int) float64 {
		return 0.6*math.Sin(float64(i)*0.05) + 0.2*math.Sin(float64(i*(c+1))*0.02) + 0.001*r.Float64()
	},
	"noise": func(r *rand.Rand, _, _ int) float64 { return 2*r.Float64() - 1 },
	// FFmpeg loses the lowest bits of some of the samples of these two signals.
	"square": func(_ *rand.Rand, i, c int) float64 { return 1 - 2*float64(i/(c+3)&1) },
	"impulses": func(r *rand.Rand, _, _ int) float64 {
		if r.IntN(500) > 0 {
			return 0
		}
		return 2*r.Float64() - 1
	},
}

// encode encodes samples and returns the format of the stream and the packets.
//
// Parameters:
//   - tb: the test.
//   - name: the encoder.
//   - format: the format of the samples.
//   - options: the options of the encoder.
//   - channels: the samples of each channel, with 32 bits. A format with 16 bits uses only the high bits.
func encode(tb testing.TB, name string, format avcodec.Parameters, options map[string]string, channels [][]int32) (*avcodec.Parameters, []avcodec.Packet) {
	tb.Helper()
	planes := make([][]byte, len(channels))
	for c, samples := range channels {
		if format.SampleFormat == avutil.SampleS32Planar {
			planes[c] = avutil.Bytes(samples)
			continue
		}
		short := make([]int16, len(samples))
		for i, v := range samples {
			short[i] = int16(v >> 16)
		}
		planes[c] = avutil.Bytes(short)
	}
	all := map[string]string{"strict": "experimental"}
	maps.Copy(all, options)
	return &format, codectest.Encode(tb, name, &format, all, planes...)
}

// checkRoundTrip encodes and decodes samples, and verifies that they stay the same.
//
// Parameters: refer to [encode].
func checkRoundTrip(tb testing.TB, name string, format avcodec.Parameters, options map[string]string, channels [][]int32) {
	tb.Helper()
	stream, packets := encode(tb, name, format, options, channels)
	if !packets[0].Key {
		tb.Error("a decoder cannot start with the first packet")
	}
	total := int64(0)
	for i := range packets {
		total += packets[i].Duration
	}
	if total != int64(len(channels[0])) {
		tb.Errorf("the packets have %d samples, want %d", total, len(channels[0]))
	}
	data := codectest.Decode(tb, stream, packets)[0]
	at := func(i int) int32 { return avutil.View[int32](data)[i] }
	mask, count := int32(-1<<8), len(data)/4
	if format.SampleFormat == avutil.SampleS16Planar {
		mask = -1 << 16
	}
	if name == "mlp" && format.SampleFormat == avutil.SampleS16Planar { // The decoder for TrueHD always returns 32 bits.
		at, count = func(i int) int32 { return int32(avutil.View[int16](data)[i]) << 16 }, len(data)/2
	}
	if want := len(channels[0]) * len(channels); count != want {
		tb.Fatalf("got %d samples, want %d", count, want)
	}
	for i := range count {
		c := i % len(channels)
		if got, want := at(i), channels[c][i/len(channels)]&mask; got != want {
			tb.Fatalf("sample %d of channel %d: got %#x, want %#x", i/len(channels), c, got, want)
		}
	}
}

// TestLossless encodes signals with all layouts, sample formats and sample rates. The decoder must return the same samples.
func TestLossless(t *testing.T) {
	options := []map[string]string{
		{}, {"max_interval": "8", "rematrix_precision": "14"}, {"lpc_type": "cholesky", "max_interval": "128"},
		{"lpc_coeff_precision": "1", "prediction_order": "search"},
	}
	for _, name := range []string{"mlp", "truehd"} {
		encoder, err := avcodec.EncoderByName(name)
		if err != nil {
			t.Fatal(err)
		}
		for l, layout := range encoder.Layouts {
			for f, sampleFormat := range encoder.SampleFormats {
				for kind, signal := range signals {
					t.Run(fmt.Sprint(name, " ", layout, " ", sampleFormat, " ", kind), func(t *testing.T) {
						t.Parallel()
						random := rand.New(rand.NewPCG(1, 2))
						// The numbers are for a stream with less than a frame, less than a group, and several groups.
						for i, count := range []int{1, 1300, 11_111} {
							channels := make([][]int32, layout.Channels)
							for c := range channels {
								for i := range count {
									channels[c] = append(channels[c], int32(math.MaxInt32*signal(random, i, c)))
								}
							}
							format := avcodec.Parameters{
								Type: avcodec.Audio, SampleFormat: sampleFormat, Layout: layout,
								SampleRate: encoder.SampleRates[(l+i+f)%len(encoder.SampleRates)],
							}
							checkRoundTrip(t, name, format, options[(l+i+f)%len(options)], channels)
						}
					})
				}
			}
		}
	}
}

// TestEncoderErrors verifies that the encoders refuse formats and options that are not possible.
func TestEncoderErrors(t *testing.T) {
	for _, c := range []struct {
		name, layout string
		rate         int
		options      map[string]string
	}{
		{"truehd", "7.1", 48000, map[string]string{"strict": "-2"}},
		{"mlp", "5.1(side)", 48000, map[string]string{"strict": "-2"}},
		{"mlp", "stereo", 32000, map[string]string{"strict": "-2"}},
		{"mlp", "stereo", 48000, nil}, // The encoder is experimental.
		{"truehd", "stereo", 48000, map[string]string{"strict": "-2", "max_interval": "7"}},
		{"truehd", "stereo", 48000, map[string]string{"strict": "-2", "lpc_type": "fixed"}},
	} {
		d, err := avcodec.EncoderByName(c.name)
		if err != nil {
			t.Fatal(err)
		}
		layout, err := avutil.ParseLayout(c.layout)
		if err != nil {
			t.Fatal(err)
		}
		format := &avcodec.Parameters{Type: avcodec.Audio, SampleFormat: avutil.SampleS16Planar, SampleRate: c.rate, Layout: layout}
		if _, err := avcodec.OpenEncoder(d, format, avutil.Rational{Num: 1, Den: c.rate}, avutil.NewOptions(c.options)); err == nil {
			t.Errorf("%+v: there is no error", c)
		}
	}
}

// FuzzLossless encodes all types of stereo samples. The decoder must return the same samples.
func FuzzLossless(f *testing.F) {
	f.Add([]byte("some samples for two channels"), uint8(1), false)
	f.Add(slices.Repeat([]byte{255, 127, 0, 128, 255, 127, 255, 127}, 100), uint8(14), true)
	f.Fuzz(func(t *testing.T, data []byte, precision uint8, isWide bool) {
		if len(data) < 4 || precision > 14 {
			return
		}
		channels := make([][]int32, 2)
		for i := 0; i+4 <= len(data); i += 4 {
			for c := range channels {
				channels[c] = append(channels[c], int32(data[i+2*c])<<16|int32(int8(data[i+2*c+1]))<<24)
			}
		}
		format := avcodec.Parameters{Type: avcodec.Audio, SampleFormat: avutil.SampleS16Planar, SampleRate: 48000, Layout: avutil.DefaultLayout(2)}
		if isWide {
			format.SampleFormat = avutil.SampleS32Planar
		}
		checkRoundTrip(t, "truehd", format, map[string]string{"rematrix_precision": fmt.Sprint(precision)}, channels)
	})
}
