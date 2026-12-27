// Decoding of the pictures of VVC in goroutines
// Copyright (C) 2023 Nuo Mi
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

// Ported to Go from libavcodec/vvc/thread.c in FFmpeg 9.1.

package vvc

// job is the decoding of a picture after its headers.
type job struct {
	picture *picture
	header  *header
	slices  []*slice
	uses    []*picture // The picture and its references.
	worker  *worker
	done    chan struct{}
	err     error // It is valid after the end of the job.
}

// isDone tells if the job is complete.
func (j *job) isDone() bool {
	select {
	case <-j.done:
		return true
	default:
		return false
	}
}

// worker decodes pictures. It keeps its memory for the subsequent picture.
type worker struct {
	tree     tree
	depth    int     // The depth of the samples for the painter.
	finished []int32 // The number of complete blocks in each row of coding tree blocks.
	decoded  int     // The number of rows, from the top, with only complete blocks.
}

// run decodes a picture.
//
// Parameters:
//   - j: the job.
func (w *worker) run(j *job) {
	// The other goroutines must not wait for a picture that is damaged.
	defer func() {
		j.picture.complete()
		close(j.done)
	}()
	t := &w.tree
	if l := j.picture.layout; t.painter == nil || w.depth != l.depth {
		t.painter, w.depth = newPainter(l.depth), l.depth
	}
	t.prepare(j.picture.layout, j.picture)
	t.slices, t.transform = j.slices, transformKernels.Best
	t.painter.startPicture(t)
	w.finished, w.decoded = cleared(w.finished, t.rows), 0
	for _, s := range j.slices {
		if j.err = t.decodeSlice(s, func(address int) { w.finish(address / t.columns) }); j.err != nil {
			return
		}
	}
}

// finish counts the complete blocks in a row, and operates the filters after the last one.
//
// Parameters:
//   - row: the row of the block.
func (w *worker) finish(row int) {
	w.finished[row]++
	t := &w.tree
	for w.decoded < t.rows && int(w.finished[w.decoded]) == t.columns {
		w.decoded++
		t.picture.motionRows.Report(w.decoded << t.blockBits)
		// The filters cannot change a row before the prediction of the subsequent row used its samples.
		if w.decoded > 1 {
			t.painter.filter(t, w.decoded-2)
		}
		if w.decoded == t.rows {
			t.painter.filter(t, w.decoded-1)
		}
	}
}
