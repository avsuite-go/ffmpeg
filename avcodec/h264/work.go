// H.264 decoder: the jobs that decode the macroblocks
// Copyright (c) 2003 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/h264dec.c, h264_slice.c and h264_picture.c in FFmpeg 9.1.

package h264

import (
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec/conceal"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/progress"
)

// The decoder reads the headers of all slices of a field or a frame first, and it changes the buffer of the references. Then a
// job reads the macroblocks. Thus the next job can start before this one ends. Its prediction waits for the necessary rows.

// completion shows which rows of a picture are complete. The zero value shows that all are complete.
type completion struct {
	rows     [2]*progress.Rows // The rows for the two fields. For a frame, the two elements are the same.
	separate bool              // The elements count the rows of one field.
	job      int               // The number of the last job in the queue that decodes a part of the picture.
}

// start prepares for a job that decodes a frame or a field.
//
// Parameters:
//   - fields: the fields that the job decodes.
func (c *completion) start(fields structure) *progress.Rows {
	rows := new(progress.Rows)
	c.separate = fields != fullFrame
	for i := range c.rows {
		if fields&(topField<<i) != 0 {
			c.rows[i] = rows
		}
	}
	return rows
}

// wait waits until some rows are complete.
//
// Parameters:
//   - count: the number of rows from the top.
//   - fields: the field that contains the rows. If it is fullFrame, count is a number of rows in the frame.
//   - own: the rows that the caller makes. A damaged stream can use a picture as its own reference. The function does not wait then.
func (c *completion) wait(count int, fields structure, own *progress.Rows) {
	for i, rows := range c.rows {
		if rows == nil || rows == own || fields&(topField<<i) == 0 {
			continue
		}
		switch {
		case c.separate && fields == fullFrame:
			rows.Wait(count/2 + 1)
		case !c.separate && fields != fullFrame:
			rows.Wait(2 * count)
		default:
			rows.Wait(count)
		}
	}
}

// waitForPair waits until the vectors of two rows of macroblocks are complete. The vectors of a row are ready before its samples.
//
// Parameters:
//   - pair: the number of the pair.
//   - own: refer to [completion.wait].
func (c *completion) waitForPair(pair int, own *progress.Rows) {
	if c.separate {
		c.wait(2*(16*pair+1), fullFrame, own)
	} else {
		c.wait(32*pair+17, fullFrame, own)
	}
}

// waitForAll waits until the picture is complete.
//
// Parameters:
//   - own: refer to [completion.wait].
func (c *completion) waitForAll(own *progress.Rows) {
	for _, rows := range c.rows {
		if rows != nil && rows != own {
			rows.Wait(progress.All)
		}
	}
}

// sliceJob is a slice for a worker.
type sliceJob struct {
	setup      sliceSetup
	partitions [3]*bitio.Reader // Refer to [runSymbols].
	size       int              // The number of bits in the unit of the slice.
}

// job is a frame or a field for a worker.
type job struct {
	picture   *picture
	fields    structure
	kind      avutil.PictureType
	slices    []*sliceJob
	rows      *progress.Rows
	uses      []*picture // The picture and all pictures that the worker reads.
	cut       bool       // An error stopped the decoder. The worker does not filter the remaining rows.
	repair    bool       // The worker repairs the damaged macroblocks.
	last      sliceSetup // The last header, for the repair.
	beforeKey *picture   // Refer to [decoder.beforeKey].
}

// addUse adds a picture to the list of the pictures that the worker uses.
//
// Parameters:
//   - p: the picture. It can be nil.
func (j *job) addUse(p *picture) {
	if p != nil && !slices.Contains(j.uses, p) {
		p.jobs++
		j.uses = append(j.uses, p)
	}
}

// addReferences adds all pictures in the lists of a slice to the list of the pictures that the worker uses.
//
// Parameters:
//   - s: the slice.
func (j *job) addReferences(s *sliceSetup) {
	for list := range s.references {
		for i := range s.references[list] {
			j.addUse(s.references[list][i].picture)
		}
	}
}

// worker has the memory to decode the macroblocks of a picture or a field.
type worker struct {
	format pictureFormat
	slice  *slice
	filter *filter
	status conceal.Status // Shows the damaged macroblocks.
	job    *job
	limit  int // The number of rows that the worker can report before the end of the job. A later slice or the repair can change the others.
}

// newWorker makes a worker.
func newWorker() *worker {
	w := &worker{slice: newSlice()}
	w.slice.finishRow = w.finishRow
	return w
}

// prepare makes the tables for a format.
//
// Parameters:
//   - f: the format.
func (w *worker) prepare(f pictureFormat) {
	if w.format == f && w.filter != nil {
		return
	}
	s := w.slice
	w.format = f
	s.grid, s.painter, s.emptyBits = newGrid(f.width, f.height), newPainter(f.depth), 0
	if f.depth == 8 {
		s.emptyBits = 16
	}
	w.filter = newFilter(s.grid, s.painter)
}

// run decodes a frame or a field.
//
// Parameters:
//   - j: the frame or the field.
func (w *worker) run(j *job) {
	// The other goroutines must not wait for a picture that is damaged.
	defer j.rows.Report(progress.All)
	w.prepare(j.picture.pictureFormat)
	w.job, w.slice.rows = j, j.rows
	w.filter.start(j.picture, j.fields)
	w.status.Start(w.format.width, w.format.height)
	damaged := progress.All // The first row that the repair can change.
	for i, one := range j.slices {
		w.limit = damaged
		for _, later := range j.slices[i+1:] {
			_, y, _ := later.setup.position(&w.slice.layout)
			w.limit = min(w.limit, w.rowsBefore(y))
		}
		damaged = min(damaged, w.decode(one))
	}
	w.filter.clearAbsent()
	if !j.cut {
		w.filter.finish()
	}
	if j.repair && w.status.Damaged() {
		w.repair()
	}
}

// rowsBefore returns the number of rows of samples before a row of macroblocks. For a field, these are the rows of the field.
//
// Parameters:
//   - y: the row of macroblocks in the frame.
func (w *worker) rowsBefore(y int) int {
	if w.job.fields != fullFrame {
		y >>= 1
	}
	return 16 * y
}

// decode decodes a slice. It returns the number of rows that the repair does not change.
//
// Parameters:
//   - one: the slice.
func (w *worker) decode(one *sliceJob) (correct int) {
	s := w.slice
	s.start(&one.setup)
	w.filter.addSlice(s)
	first := s.y*s.width + s.x
	err := s.decode(one.partitions, one.size)
	last := s.y*s.width + s.x
	correct = progress.All
	if err == nil {
		last--
	} else {
		if last < s.width*s.height {
			w.job.picture.clear(s.x, s.y, s.field) // The decoder stopped before it made these samples.
		}
		w.filter.skip(last-max(first, s.y*s.width)+1, s.x, s.y)
		correct = w.rowsBefore(max(first, last-conceal.HiddenErrors) / s.width)
	}
	if w.job.fields == fullFrame {
		w.status.AddSlice(first, last, err != nil)
	}
	return correct
}

// finishRow filters the rows for which all samples are available, and tells the other goroutines about them.
func (w *worker) finishRow() {
	f, s := w.filter, w.slice
	f.finishRow()
	// The filter of the next row can change 3 rows of samples, or 3 rows of each field.
	rows := 16*f.next - 4
	if f.picture.adaptive {
		rows = 32*f.next - 8
	}
	// If the decoder finds an error in the next macroblocks, the repair changes some macroblocks before it.
	if w.job.repair {
		rows = min(rows, w.rowsBefore(max(s.y*s.width-conceal.HiddenErrors, 0)/s.width))
	}
	if rows = min(rows, w.limit); rows > 0 && !s.rows.Has(rows) {
		s.rows.Report(rows)
	}
}
