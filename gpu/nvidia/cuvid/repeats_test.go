// Tests of the repeated frames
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

package cuvid

import (
	"fmt"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// TestRepeats examines the order of the repeated frames and of the pictures from the parser.
func TestRepeats(t *testing.T) {
	var times []int64
	add := func(frames []*avutil.Frame) {
		for _, f := range frames {
			times = append(times, f.PTS)
		}
	}
	show := func(r *repeats, time int64) {
		times = append(times, time)
		add(r.shown())
	}
	r := &repeats{}
	add(r.hold(&avutil.Frame{PTS: 0}))
	r.pending++ // The picture 1.
	add(r.hold(&avutil.Frame{PTS: 2}))
	r.pending++ // The picture 3.
	add(r.hold(&avutil.Frame{PTS: 4}))
	add(r.hold(&avutil.Frame{PTS: 5}))
	show(r, 1)
	show(r, 3)
	r.pending = 3
	add(r.hold(&avutil.Frame{PTS: 6}))
	add(r.flush())
	if got := fmt.Sprint(times); got != "[0 1 2 3 4 5 6]" || r.pending != 0 {
		t.Errorf("the times are %s, and %d pictures are missing", got, r.pending)
	}
}
