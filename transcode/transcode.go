// Conversion of media inside a different program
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

// Package transcode does the work of the ffmpeg command inside a different program, without a new process.
//
// The files of a job can be in memory. The program must import the packages with the components that it needs, such as
// avcodec/h264 and avformat/mov. A component that is not there gives the same error as in a small build of FFmpeg.
package transcode

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/avsuite-go/ffmpeg/avformat"
	"github.com/avsuite-go/ffmpeg/internal/ffmpeg"
)

// Scheme is the start of the address of a file in [Job.Files].
const Scheme = "job:"

// Job is one call of the ffmpeg command.
type Job struct {
	Arguments []string // The arguments, without the name of the program.

	// Files has the files with the addresses "job:NAME". Thus, "-i job:in.mp4" reads the file "in.mp4". The job closes them. A
	// playlist or a script in such a file cannot open other addresses than those of this map.
	Files map[string]avformat.Resource

	Messages io.Writer // It gets the messages of the command, or it is nil.
}

// filesKey is the key for the files of a job in a context.
type filesKey struct{}

func init() {
	name := strings.TrimSuffix(Scheme, ":")
	avformat.RegisterProtocol(&avformat.Protocol{Name: name, Allowed: name, Open: open})
}

// Run does the work, and returns when all outputs are complete.
//
// Parameters:
//   - ctx: the context that stops the work. The outputs are then complete, but shorter.
func (j *Job) Run(ctx context.Context) error {
	ctx = context.WithValue(ctx, filesKey{}, j.Files)
	return ffmpeg.Convert(ctx, j.Arguments, cmp.Or(j.Messages, io.Discard))
}

// open finds a file of the job.
//
// Parameters:
//   - address: the address.
//   - a: the access. Its context has the files.
func open(address string, a *avformat.Access) (avformat.Resource, error) {
	files, _ := a.Context.Value(filesKey{}).(map[string]avformat.Resource)
	file := files[strings.TrimPrefix(address, Scheme)]
	if file == nil {
		return nil, fmt.Errorf("the job has no file %q", address)
	}
	return file, nil
}
