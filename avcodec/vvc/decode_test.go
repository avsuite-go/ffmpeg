// Tests for the VVC decoder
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

package vvc_test

import (
	"bytes"
	_ "embed"
	"os"
	"path/filepath"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// decoded has the name of each file in testdata, and the frames that FFmpeg 9.1 decodes from it. The files are the first pictures of
// the conformance streams of the standard.
//
//go:embed testdata/decoded.txt
var decoded string

// TestDecode compares the frames of small streams with those of FFmpeg.
func TestDecode(t *testing.T) { codectest.CheckVideoList(t, avcodec.VVC, "testdata", decoded) }

// TestThreads makes sure that the number of threads does not have an effect on the frames.
func TestThreads(t *testing.T) {
	stream := load(t, "tools.vvc")
	var want []byte
	codectest.DecodeVideo(t, avcodec.VVC, stream, func(f *avutil.Frame) error {
		want = codectest.AppendImage(want, f)
		return ignore(f)
	})
	descriptor, err := avcodec.FindDecoder(avcodec.VVC)
	if err != nil {
		t.Fatal(err)
	}
	for _, threads := range []string{"1", "2", "7"} {
		options := avutil.NewOptions(map[string]string{"threads": threads})
		decoder, err := descriptor.New(&avcodec.Parameters{ID: avcodec.VVC}, options)
		if err != nil {
			t.Fatal(err)
		}
		var got []byte
		add := func(f *avutil.Frame) error {
			got = codectest.AppendImage(got, f)
			return ignore(f)
		}
		for _, p := range append(codectest.Parse(t, avcodec.VVC, stream, len(stream)), nil) {
			if err := decoder.Decode(&avcodec.Packet{Data: p}, add); err != nil {
				t.Fatal(err)
			}
		}
		if avcodec.Close(decoder); !bytes.Equal(got, want) {
			t.Errorf("%s threads: the frames are different", threads)
		}
	}
}

// TestDiscard makes sure that the decoder obeys the property Discard.
func TestDiscard(t *testing.T) { codectest.CheckDiscard(t, avcodec.VVC, load(t, "tools.vvc")) }

// load reads a file from testdata.
//
// Parameters:
//   - tb: the test.
//   - name: the name of the file.
func load(tb testing.TB, name string) []byte {
	tb.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		tb.Fatal(err)
	}
	return data
}

// ignore releases a frame.
//
// Parameters:
//   - f: the frame.
func ignore(f *avutil.Frame) error {
	f.Release()
	return nil
}

// FuzzDecode decodes damaged streams. The decoder must not fail with a panic.
func FuzzDecode(f *testing.F) {
	for _, name := range benchmarked {
		f.Add(load(f, name+".vvc"))
	}
	f.Fuzz(func(t *testing.T, data []byte) { codectest.DecodeVideo(t, avcodec.VVC, data, ignore) })
}

// benchmarked has the names of the streams for the benchmark.
var benchmarked = []string{"tools", "brightness", "screen"}

// BenchmarkDecode measures the speed of the decoder.
func BenchmarkDecode(b *testing.B) {
	for _, name := range benchmarked {
		data := load(b, name+".vvc")
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			pixels := 0
			for b.Loop() {
				codectest.DecodeVideo(b, avcodec.VVC, data, func(f *avutil.Frame) error {
					pixels += f.Width * f.Height
					return ignore(f)
				})
			}
			b.ReportMetric(float64(pixels)/1e6/b.Elapsed().Seconds(), "Mpixel/s")
		})
	}
}
