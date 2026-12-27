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

// Queue runs the jobs of a decoder in goroutines. A job decodes one picture, and it can wait for the rows of the pictures of
// earlier jobs. Only the goroutine of the decoder calls the methods.
type Queue[W any] struct {
	Threads int       // The maximum number of jobs at the same time. If it is one, the queue makes no goroutines.
	New     func() *W // Makes the memory of a job. A later job uses it again.

	jobs []entry[W] // The oldest job is first.
	idle []*W       // The memory that no job uses.
	last int        // The number of the last job. The first job has the number 1.
}

// entry is a job in a queue.
type entry[W any] struct {
	worker   *W
	finished func()
	done     chan struct{}
}

// Start starts a job and returns its number. If the queue is full, it first waits for the oldest job.
//
// Parameters:
//   - run: the job.
//   - finished: the function that the goroutine of the decoder calls after the job.
func (q *Queue[W]) Start(run func(worker *W), finished func()) int {
	for len(q.jobs) >= max(q.Threads, 1) {
		q.finish()
	}
	var worker *W
	if last := len(q.idle) - 1; last >= 0 {
		worker, q.idle = q.idle[last], q.idle[:last]
	} else {
		worker = q.New()
	}
	q.last++
	if q.Threads <= 1 {
		run(worker)
		q.idle = append(q.idle, worker)
		finished()
		return q.last
	}
	job := entry[W]{worker, finished, make(chan struct{})}
	q.jobs = append(q.jobs, job)
	go func() {
		defer close(job.done)
		run(worker)
	}()
	return q.last
}

// FinishTo waits for a job and for all earlier jobs. The memory and the sequence of the calls do not depend on the speed of the
// goroutines, thus a decoder gives the same result each time.
//
// Parameters:
//   - number: the number of the job. For zero, the function does nothing.
func (q *Queue[W]) FinishTo(number int) {
	for len(q.jobs) > q.last-number {
		q.finish()
	}
}

// finish waits for the oldest job. There must be one.
func (q *Queue[W]) finish() {
	job := q.jobs[0]
	q.jobs = q.jobs[1:]
	<-job.done
	q.idle = append(q.idle, job.worker)
	job.finished()
}

// FinishAll waits for all jobs.
func (q *Queue[W]) FinishAll() { q.FinishTo(q.last) }
