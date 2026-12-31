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

package png_test

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoders, their options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
png rgb24 101x67 = 1bb99e62
png rgb24 101x67 -pred mixed = 049138dc
png rgb24 3x2 -pred up -flags +ildct = fab5ed70
png rgb24 101x67 -pred none -compression_level 0 = bd399eeb
png rgba 101x67 -pred avg -compression_level 9 = 3726c9bc
png rgba 101x67 -flags +ildct -dpi 300 = 13e05239
png rgb48be 101x67 -pred sub -compression_level 1 = 3ed0df23
png rgba64be 101x67 -pred up = eae8dffb
png pal8 101x67 -dpm 5000 = bfd92ce2
png gray 101x67 -flags +ildct -pred mixed = 0ee27854
png ya8 101x67 = 8d58dda1
png gray16be 101x67 = 48c607df
png ya16be 101x67 -flags +ildct = 976bfc45
png monob 101x67 = 8b4ccd89
png monob 101x67 -flags +ildct = 6713b67e
apng rgb24 101x67 = e0b1760b
apng rgba 101x67 -pred mixed = cb42ee9a
apng rgba64be 67x35 -flags +ildct = 387f667f
apng pal8 101x67 = b1fd9815
apng gray16be 101x67 -compression_level 2 = fe1b4c1b
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 3) }

// BenchmarkEncoders measures the speed of the filters and of the compression levels.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
png rgb24 1x1 = 0
png rgb24 1x1 -pred mixed = 0
png rgb24 1x1 -compression_level 1 = 0
png rgba 1x1 -flags +ildct -compression_level 1 = 0
apng rgb24 1x1 -compression_level 1 = 0
`)
}

// TestRoundTrip encodes pictures and decodes them.
func TestRoundTrip(t *testing.T) {
	for _, format := range []avutil.PixelFormat{
		avutil.PixelFormatRGB24, avutil.PixelFormatRGBA, avutil.PixelFormatRGB48BE, avutil.PixelFormatRGBA64BE, avutil.PixelFormatPAL8,
		avutil.PixelFormatGRAY8, avutil.PixelFormatYA8, avutil.PixelFormatGRAY16BE, avutil.PixelFormatYA16BE,
	} {
		frames := codectest.StillPictures(format, 101, 67, 5)
		for _, options := range []string{"-pred mixed", "-flags +ildct", "-threads 3 -compression_level 0"} {
			packets, stream := codectest.EncodeVideo(t, "png", options, frames)
			for i, f := range codectest.DecodePictures(t, stream, packets) {
				if !codectest.SamePixels(f, frames[i]) || f.PTS != int64(i) {
					t.Errorf("png %s %s: the picture %d is different", format, options, i)
				}
			}
		}
	}
}

// TestAnimationSize makes sure that an image in an animation has only the area that changes.
func TestAnimationSize(t *testing.T) {
	frames := codectest.StillPictures(avutil.PixelFormatRGB24, 320, 200, 4)
	packets, _ := codectest.EncodeVideo(t, "apng", "", frames)
	if len(packets) != len(frames) || !packets[0].SideData.Has(avcodec.SideNewExtradata) {
		t.Fatalf("got %d packets, and the first one has the header: %v", len(packets), packets[0].SideData.Has(avcodec.SideNewExtradata))
	}
	for i, p := range packets {
		if i > 0 && len(p.Data) > len(packets[0].Data)/20 {
			t.Errorf("the image %d has %d bytes, but the first one has %d bytes", i, len(p.Data), len(packets[0].Data))
		}
	}
}

// TestPalettes makes sure that an animation cannot have two palettes.
func TestPalettes(t *testing.T) {
	frames := codectest.Pictures(avutil.PixelFormatPAL8, 32, 20, 2)
	avutil.View[uint32](frames[1].Data[1])[7]++
	encode, packets := codectest.OpenEncoder(t, "apng", &avcodec.Parameters{
		Type: avcodec.Video, PixelFormat: avutil.PixelFormatPAL8, Width: 32, Height: 20, SampleRate: 25,
	}, nil)
	defer packets()
	if err := encode(frames[0]); err != nil {
		t.Fatal(err)
	}
	if encode(frames[1]) == nil {
		t.Error("there was no error")
	}
}
