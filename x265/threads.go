// The number of threads
// Copyright (C) 2013-2020 MulticoreWare, Inc
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from threadpool.cpp, encoder.cpp in x265 4.2, commit e444744c.

package x265

import (
	"runtime"
	"strconv"
	"strings"
)

const maxPoolThreads = 64 // The largest number of threads in a pool.

// threadPlan has the number of goroutines for the parts of the encoder.
type threadPlan struct {
	rows      int // The number of coding tree units that the encoder codes at the same time.
	lookahead int // The number of goroutines for the lookahead, or 0. The stream can depend on this number.
}

// poolThreads returns the number of threads from the option "pools".
//
// Parameters:
//   - cpus: The number of processors.
func (p *Parameters) poolThreads(cpus int) int {
	first, _, several := strings.Cut(p.Pools, ",")
	count, err := strconv.Atoi(strings.TrimSpace(first))
	switch {
	case first == "none" || first == "-":
		return 0
	case err != nil:
		return cpus
	case several:
		return min(count, cpus)
	}
	return min(count, maxPoolThreads)
}

// selectFrameThreads returns the number of frames that the encoder codes at the same time.
//
// Parameters:
//   - threads: The number of threads.
//   - rows: The number of rows of coding tree units.
func (p *Parameters) selectFrameThreads(threads, rows int) int {
	switch {
	case !p.Wavefront:
		return max(1, min(threads, (rows+1)/2, maxFrameThreads))
	case threads >= 32:
		if p.Height > 2000 {
			return 6
		}
		return 5
	case threads >= 16:
		return 4
	case threads >= 8:
		return 3
	case threads >= 4:
		return 2
	}
	return 1
}

// planThreads selects the number of threads. It switches off the parallel rows if they are not possible.
func (p *Parameters) planThreads() (plan threadPlan) {
	rows, columns := (p.Height+p.MaxCUSize-1)/p.MaxCUSize, (p.Width+p.MaxCUSize-1)/p.MaxCUSize
	if rows == 1 || columns < 3 {
		p.log(LogWarning, "Too few rows/columns, --wpp disabled")
		p.Wavefront = false
	}
	cpus, pool := runtime.GOMAXPROCS(0), 0
	if p.Wavefront || p.LookaheadSlices != 0 {
		pool = p.poolThreads(cpus)
	}
	threads := pool
	if threads == 0 {
		threads = cpus
	}
	if p.FrameThreads == 0 {
		p.FrameThreads = p.selectFrameThreads(threads, rows)
	}
	plan = threadPlan{pool, min(pool, maxPoolThreads)}
	if pool == 0 {
		if p.Wavefront {
			p.log(LogWarning, "No thread pool allocated, --wpp disabled")
		}
		if p.LookaheadSlices != 0 {
			p.log(LogWarning, "No thread pool allocated, --lookahead-slices disabled")
		}
		p.Wavefront, p.LookaheadSlices = false, 0
	} else {
		if p.LookaheadThreads > pool/2 {
			p.LookaheadThreads = pool / 2
			p.log(LogDebug, "Setting lookahead threads to a maximum of half the total number of threads")
		}
		if p.LookaheadThreads > 0 {
			plan.lookahead = p.LookaheadThreads
			plan.rows -= p.LookaheadThreads
		}
		p.log(LogInfo, "Thread pool created using %d threads", plan.rows)
	}
	features := "none"
	if p.Wavefront {
		features = "wpp(" + strconv.Itoa(rows) + " rows)"
	}
	p.log(LogInfo, "Slices                              : %d", p.Slices)
	p.log(LogInfo, "frame threads / pool features       : %d / %s", p.FrameThreads, features)
	if pool != 0 && p.LookaheadThreads > 0 {
		p.log(LogInfo, "Thread pool created using %d threads", plan.lookahead)
	}
	if !p.Wavefront {
		// Each frame encoder then codes one coding tree unit at a time.
		plan.rows = p.FrameThreads
	}
	return plan
}
