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

package subtitles_test

import (
	"io"
	"strings"
	"testing"

	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/internal/filtertest"
)

// TestImages compares frames with checksums that are equal to those of FFmpeg.
func TestImages(t *testing.T) {
	for graph, want := range map[string]string{
		"ass=testdata/effects.ass" + fonts: "0 1 115200 0xdc666d76\n1 1 115200 0x5aeea4ad\n",
		words + "'":                        "0 1 115200 0xe1056df9\n1 1 115200 0x283b32a0\n",
	} {
		if got := filtertest.Run(t, "color=s=320x240:r=1:d=2,"+graph, avfilter.Formats{}); got != want {
			t.Errorf("%s gives %q, want %q", graph, got, want)
		}
	}
}

// TestErrors examines options that are not correct.
func TestErrors(t *testing.T) {
	for graph, want := range map[string]string{
		"ass":                                       "exactly one of filename and script must be set",
		"ass=a.ass:script=b":                        "exactly one of filename and script must be set",
		"ass=testdata/missing.ass":                  "the script cannot be read",
		"ass=script=text":                           "the text is not a subtitle script",
		"ass=script=text:original_size=1":           "original_size",
		"subtitles":                                 "no filename provided",
		"subtitles=testdata/missing.srt":            "unable to open testdata/missing.srt",
		"subtitles=testdata/words.srt:si=1":         "unable to locate subtitle stream in testdata/words.srt",
		"subtitles=testdata/words.srt:charenc=none": `the character set "none"`,
	} {
		g, _, err := filtertest.NewGraph("color,"+graph, avfilter.Formats{})
		g.Close()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s gives the error %v, want %q", graph, err, want)
		}
	}
}

// BenchmarkSubtitles measures the time for a frame.
func BenchmarkSubtitles(b *testing.B) {
	for _, v := range [][2]string{{"text", words + "'"}, {"effects", "ass=testdata/effects.ass" + fonts}} {
		b.Run(v[0], func(b *testing.B) {
			b.ReportAllocs()
			for frames := 0; frames < b.N; {
				g, sink, err := filtertest.NewGraph("color=s=1920x1080:r=1000:d=1.5,"+v[1], avfilter.Formats{})
				if err != nil {
					b.Fatal(err)
				}
				for ; frames < b.N; frames++ {
					frame, err := sink.Read()
					if err == io.EOF {
						break
					}
					if err != nil {
						b.Fatal(err)
					}
					frame.Release()
				}
				g.Close()
			}
		})
	}
}
