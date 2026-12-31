// Tests of the conversion inside a program
// Copyright (c) 2026 The ffmpeg-go authors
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

package transcode_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	_ "github.com/avsuite-go/ffmpeg/avcodec/pictureparse"
	_ "github.com/avsuite-go/ffmpeg/avcodec/pnm"
	_ "github.com/avsuite-go/ffmpeg/avcodec/rawvideo"
	_ "github.com/avsuite-go/ffmpeg/avfilter/flow"
	_ "github.com/avsuite-go/ffmpeg/avfilter/picture"
	"github.com/avsuite-go/ffmpeg/avformat"
	_ "github.com/avsuite-go/ffmpeg/avformat/concat"
	_ "github.com/avsuite-go/ffmpeg/avformat/file"
	_ "github.com/avsuite-go/ffmpeg/avformat/image2"
	_ "github.com/avsuite-go/ffmpeg/avformat/rawvideo"
	"github.com/avsuite-go/ffmpeg/transcode"
)

// output is a file in memory that stays after the job closes it.
type output struct {
	avformat.NotSeekable
	bytes.Buffer
}

// Close implements [avformat.Resource].
func (*output) Close() error { return nil }

// two is a stream with two small gray pictures.
const two = "P5 2 1 255\n\x10\x20P5 2 1 255\n\x30\x40"

// TestRun converts pictures in memory.
func TestRun(t *testing.T) {
	var out output
	var messages strings.Builder
	job := transcode.Job{
		Arguments: strings.Fields("-v error -f pgm_pipe -i job:in -f rawvideo -pix_fmt gray job:out"),
		Files:     map[string]avformat.Resource{"in": avformat.NewMemoryResource([]byte(two)), "out": &out},
		Messages:  &messages,
	}
	if err := job.Run(t.Context()); err != nil {
		t.Fatalf("%v\n%s", err, &messages)
	}
	if want := "\x10\x20\x30\x40"; out.String() != want {
		t.Errorf("the output is %q, want %q\n%s", &out, want, &messages)
	}
}

// TestErrors makes sure that a job reports its errors and cannot open other files.
func TestErrors(t *testing.T) {
	stopped, stop := context.WithCancel(t.Context())
	stop()
	for _, c := range []struct {
		ctx             context.Context
		arguments, want string
	}{
		{t.Context(), "-i job:absent -f rawvideo job:out", "has no file"},
		{t.Context(), "-f concat -safe 0 -i job:list -f rawvideo job:out", "permitted protocols"},
		{stopped, "-f pgm_pipe -i job:in -f rawvideo job:out", context.Canceled.Error()},
	} {
		var out output
		job := transcode.Job{Arguments: strings.Fields("-v quiet " + c.arguments), Files: map[string]avformat.Resource{
			"in":   avformat.NewMemoryResource([]byte(two)),
			"list": avformat.NewMemoryResource([]byte("ffconcat version 1.0\nfile file:/etc/passwd\n")),
			"out":  &out,
		}}
		err := job.Run(c.ctx)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: the error is %v, want %q", c.arguments, err, c.want)
		}
		if c.ctx == stopped && !errors.Is(err, context.Canceled) {
			t.Errorf("the error of a stopped job is %v", err)
		}
	}
}
