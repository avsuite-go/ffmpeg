// Tests of the queue of jobs
// Copyright (c) 2026 the ffmpeg-go authors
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

package progress

import (
	"slices"
	"testing"
)

// TestQueue makes sure that the calls and the memory of the jobs have the same sequence each time.
func TestQueue(t *testing.T) {
	for _, threads := range []int{0, 1, 2, 5} {
		made := 0
		q := Queue[int]{Threads: threads, New: func() *int { made++; return new(int) }}
		var started, finished []int
		rows := make([]Rows, 20)
		for i := range rows {
			number := q.Start(func(worker *int) {
				if i > 0 {
					rows[i-1].Wait(All) // As a picture that uses the picture before it.
				}
				*worker++
				rows[i].Report(All)
			}, func() { finished = append(finished, i+1) })
			started = append(started, number)
			if i == 10 {
				q.FinishTo(number - 1)
				if len(finished) < number-1 {
					t.Errorf("%d threads: %d jobs finished, want %d", threads, len(finished), number-1)
				}
				q.FinishTo(0)
			}
		}
		q.FinishAll()
		q.FinishAll()
		if !slices.Equal(started, finished) || len(finished) != len(rows) {
			t.Errorf("%d threads: started %v, finished %v", threads, started, finished)
		}
		if want := max(threads, 1); made != want {
			t.Errorf("%d threads: made %d workers, want %d", threads, made, want)
		}
		total := 0
		for _, worker := range q.idle {
			total += *worker
		}
		if total != len(rows) {
			t.Errorf("%d threads: the workers did %d jobs, want %d", threads, total, len(rows))
		}
	}
}
