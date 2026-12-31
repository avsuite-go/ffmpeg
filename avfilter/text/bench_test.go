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

package text_test

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/internal/filtertest"
)

// BenchmarkDrawtext measures the time for a frame with a title. The names tell what changes between two frames.
func BenchmarkDrawtext(b *testing.B) {
	const style = ":x=100:y=100:box=1:boxcolor=black@0.5:borderw=4:shadowx=3"
	for _, v := range [][2]string{
		{"nothing", "text='Static title text':fontsize=60"}, {"text", "text='Frame %{n}':fontsize=60"}, {"size", "text='Zoom':fontsize=60+mod(n\\,50)"},
	} {
		b.Run(v[0], func(b *testing.B) {
			graph, sink, err := filtertest.NewGraph("color=s=1920x1080,drawtext=fontfile=testdata/letters.ttf:"+v[1]+style, avfilter.Formats{})
			if err != nil {
				b.Fatal(err)
			}
			defer graph.Close()
			b.ReportAllocs()
			for b.Loop() {
				frame, err := sink.Read()
				if err != nil {
					b.Fatal(err)
				}
				frame.Release()
			}
		})
	}
}
