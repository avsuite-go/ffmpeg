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

package ac3

import (
	"bytes"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// TestMetadata makes frames with other data, and compares the data that the decoder finds.
func TestMetadata(t *testing.T) {
	layout := avutil.DefaultLayout(2)
	first, second := []byte("the data of the first block"), []byte("more data")
	encoder, err := NewEncoderWithMetadata(&avcodec.Parameters{
		Type: avcodec.Audio, SampleFormat: avutil.SampleFloatPlanar, SampleRate: 48000, Layout: layout, BitRate: 192000,
	}, avutil.NewOptions(nil), 0, func(block int) []byte {
		switch block {
		case 0:
			return first
		case 3:
			return second
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var found [][]byte
	decoder, err := NewWithMetadata(new(avcodec.Parameters), avutil.NewOptions(nil), func(data []byte) {
		if len(data) > 0 {
			found = append(found, bytes.Clone(data))
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	frame := &avutil.Frame{SampleFormat: avutil.SampleFloatPlanar, SampleRate: 48000, Layout: layout, Samples: 1536}
	frame.AllocateAudio()
	const packets = 3
	for range packets {
		err := encoder.Encode(frame, func(p *avcodec.Packet) error {
			return decoder.Decode(p, func(*avutil.Frame) error { return nil })
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(found) != 2*packets {
		t.Fatalf("the decoder found %d parts, want %d", len(found), 2*packets)
	}
	for i, data := range found {
		if want := [][]byte{first, second}[i%2]; !bytes.Equal(data, want) {
			t.Errorf("part %d is %q, want %q", i, data, want)
		}
	}
}
