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

package dsd_test

import (
	"bytes"
	_ "embed"
	"math/rand/v2"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	_ "github.com/avsuite-go/ffmpeg/avcodec/dsd"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
	"github.com/avsuite-go/ffmpeg/swresample"
)

//go:embed testdata/decoders.txt
var decoders string

// correct writes a correct start of a compressed DST packet. The other packets have no header.
//
// Parameters:
//   - p: the format of the stream.
//   - packet: the packet. The function changes it.
func correct(p *avcodec.Parameters, packet []byte) {
	if p.ID == "dst" && len(packet) > 1 {
		if packet[0] |= 0xf0; packet[1]&7 == 0 {
			packet[0] = 0 // The packet is not compressed.
		}
	}
}

// TestDecoders compares the samples with the samples of the C version.
func TestDecoders(t *testing.T) { codectest.CheckList(t, decoders, correct) }

// TestBits encodes random bits. The packets must contain the same bits. A conversion of the bits to floating-point numbers must give
// the same samples as the decoder.
func TestBits(t *testing.T) {
	const channels, count, rate = 2, 3000, 352800
	bits := make([]byte, channels*count)
	random := rand.New(rand.NewPCG(1, 2))
	for i := range bits {
		bits[i] = byte(random.Uint32())
	}
	format := &avcodec.Parameters{SampleFormat: avutil.SampleDSD, SampleRate: rate, Layout: avutil.DefaultLayout(channels)}
	packets := codectest.Encode(t, "dsd_msbf", format, nil, bits)
	if len(packets) != 1 || !bytes.Equal(packets[0].Data, bits) {
		t.Fatalf("the encoder changed the bits, or it made %d packets", len(packets))
	}
	decoded := codectest.Decode(t, format, packets)

	in := swresample.Format{Sample: avutil.SampleDSD, Rate: rate, Layout: format.Layout}
	out := in
	out.Sample = avutil.SampleFloatPlanar
	converter, err := swresample.New(out, in, avutil.Rational{Num: 1, Den: rate}, swresample.Options{})
	if err != nil {
		t.Fatal(err)
	}
	src, dst := &avutil.Frame{SampleFormat: avutil.SampleDSD, SampleRate: rate, Layout: format.Layout, Samples: count}, &avutil.Frame{}
	src.AllocateAudio()
	defer src.Release()
	copy(src.Data[0], bits)
	if err := converter.Convert(dst, src); err != nil {
		t.Fatal(err)
	}
	defer dst.Release()
	for i, want := range decoded {
		if !bytes.Equal(dst.Data[i][:len(want)], want) {
			t.Errorf("channel %d: the conversion and the decoder gave different samples", i)
		}
	}
	if _, err := swresample.New(in, out, avutil.Rational{Num: 1, Den: rate}, swresample.Options{}); err == nil {
		t.Error("a conversion to bits gave no error")
	}
}

// FuzzDecoders gives random packets to the decoders.
func FuzzDecoders(f *testing.F) { codectest.FuzzList(f, decoders) }

// BenchmarkDecoders measures the speed of each decoder.
func BenchmarkDecoders(b *testing.B) { codectest.BenchmarkDecoders(b, decoders, correct) }
