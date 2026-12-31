// Tests for the null codecs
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

package null

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// TestCodecs checks that the codecs have the correct parameters and that they discard all data.
func TestCodecs(t *testing.T) {
	for _, name := range []string{"anull", "vnull"} {
		stream := &avcodec.Parameters{ID: "other", Tag: 1, Width: 16, Height: 8, SampleRate: 8000}
		e, err := avcodec.EncoderByName(name)
		if err != nil {
			t.Fatal(err)
		}
		encoder, err := e.New(stream, nil)
		if err != nil {
			t.Fatal(err)
		}
		if p := encoder.Parameters(); p.ID != avcodec.ID(name) || p.Tag != 0 || p.Width != 16 || p.SampleRate != 8000 {
			t.Errorf("%s: the parameters of the packets are %+v", name, p)
		}
		for _, frame := range []*avutil.Frame{{}, nil} {
			if err := encoder.Encode(frame, func(*avcodec.Packet) error { t.Error("there is a packet"); return nil }); err != nil {
				t.Error(err)
			}
		}
		d, err := avcodec.DecoderByName(name)
		if err != nil {
			t.Fatal(err)
		}
		decoder, err := d.New(encoder.Parameters(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, packet := range []*avcodec.Packet{{Data: []byte{1}}, nil} {
			if err := decoder.Decode(packet, func(*avutil.Frame) error { t.Error("there is a frame"); return nil }); err != nil {
				t.Error(err)
			}
		}
	}
}
