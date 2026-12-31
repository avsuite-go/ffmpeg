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

package picture

import (
	"math"
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// Output receives the packet of one picture.
type Output struct {
	Data []byte // The contents. The coder appends to it.

	// Dependent is true if a decoder needs the packets before this one.
	Dependent bool

	SideData avcodec.SideDataList
}

// Coder compresses pictures. Each packet contains one picture.
type Coder interface {
	// EncodePicture compresses a frame.
	//
	// Parameters:
	//   - f: the frame. The coder must not change it or keep it without a new reference.
	//   - out: receives the packet.
	EncodePicture(f *avutil.Frame, out *Output) error
}

// Encoding describes an encoder to [RegisterEncoder].
type Encoding struct {
	Parameters avcodec.Parameters // The format of the packets.

	// New makes a coder. If the pictures are independent, each thread has its own coder.
	New func() Coder

	// Threads is the number of frames that the encoder compresses at the same time. It must be 1 if a coder keeps something from
	// one picture to the next. Then, one coder gets all frames in the correct order.
	Threads Threads
}

// job is the work for one frame. An encoder uses it again for later frames.
type job struct {
	coder Coder
	frame *avutil.Frame
	out   Output
	err   error
	done  chan struct{} // Receives a value when the packet is complete.
}

// run compresses the frame.
func (j *job) run() {
	j.err = j.coder.EncodePicture(j.frame, &j.out)
	j.done <- struct{}{}
}

// encoder connects coders to the interface [avcodec.Encoder].
type encoder struct {
	Encoding
	idle    []*job
	waiting []*job // The jobs whose packets the program did not get yet, in the order of the frames.
}

// Parameters implements [avcodec.Encoder].
func (e *encoder) Parameters() *avcodec.Parameters { return &e.Encoding.Parameters }

// Encode implements [avcodec.Encoder].
func (e *encoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	if frame == nil {
		return e.finish(0, emit)
	}
	if p := e.Parameters(); frame.Width != p.Width || frame.Height != p.Height || frame.PixelFormat != p.PixelFormat {
		return Unsupported("change of the format of the pictures")
	}
	if err := e.finish(max(int(e.Threads), 1)-1, emit); err != nil {
		return err
	}
	j := e.newJob(frame)
	e.waiting = append(e.waiting, j)
	if e.Threads > 1 {
		go j.run()
		return nil
	}
	j.run()
	return e.finish(0, emit)
}

// newJob returns a job for a frame.
//
// Parameters:
//   - frame: the frame. The job keeps a reference.
func (e *encoder) newJob(frame *avutil.Frame) *job {
	var j *job
	if last := len(e.idle) - 1; last >= 0 {
		j, e.idle = e.idle[last], e.idle[:last]
	} else {
		j = &job{coder: e.New(), done: make(chan struct{}, 1)}
	}
	j.frame, j.out = frame.Share(), Output{Data: j.out.Data[:0]}
	return j
}

// finish waits for the first jobs and gives their packets to the program.
//
// Parameters:
//   - left: the largest number of jobs that can continue.
//   - emit: gets the packets, or is nil if the program does not need them.
func (e *encoder) finish(left int, emit func(*avcodec.Packet) error) error {
	for len(e.waiting) > left {
		j := e.waiting[0]
		e.waiting = e.waiting[1:]
		<-j.done
		err := j.err
		if err == nil && emit != nil {
			err = j.emit(emit)
		}
		j.frame.Release()
		e.idle = append(e.idle, j)
		if err != nil {
			return err
		}
	}
	return nil
}

// emit gives the packet to the program.
//
// Parameters:
//   - emit: gets the packet.
func (j *job) emit(emit func(*avcodec.Packet) error) error {
	var p avcodec.Packet
	defer p.Release()
	p.Allocate(len(j.out.Data)) // The job keeps its memory, because packets can have very different sizes.
	copy(p.Data, j.out.Data)
	p.SetTimes(j.frame)
	p.Key, p.SideData = !j.out.Dependent, j.out.SideData
	return emit(&p)
}

// FinalStatistics implements [avcodec.FinalStatisticsEncoder]. Only an encoder with one coder can have statistics.
func (e *encoder) FinalStatistics() string {
	if len(e.idle) == 1 {
		if source, hasStatistics := e.idle[0].coder.(interface{ FinalStatistics() string }); hasStatistics {
			return source.FinalStatistics()
		}
	}
	return ""
}

// Close implements [avcodec.Closer].
func (e *encoder) Close() {
	for len(e.waiting) > 0 {
		_ = e.finish(0, nil) // The program stopped. Thus the errors have no effect.
	}
	for _, j := range e.idle {
		avcodec.Close(j.coder)
	}
	e.idle = nil
}

// RegisterEncoder adds an encoder in which each packet contains one picture.
//
// Parameters:
//   - descriptor: the name and the options. The function sets the type, and also the codec if it is empty.
//   - support: the formats of the frames.
//   - open: describes the encoder for frames with a format.
func RegisterEncoder(descriptor avcodec.Descriptor, support avcodec.VideoSupport,
	open func(frames *avcodec.Parameters, options *avutil.Options) (Encoding, error)) {
	const usualRate = 200000
	descriptor.Type, descriptor.Options = avcodec.Video, append(slices.Clone(descriptor.Options), "b")
	if descriptor.ID == "" {
		descriptor.ID = avcodec.ID(descriptor.Name)
	}
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor:   descriptor,
		VideoSupport: support,
		New: func(frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
			encoding, err := open(frames, options)
			if err != nil {
				return nil, err
			}
			encoding.Parameters.ID = descriptor.ID
			if encoding.Parameters.BitRate == 0 { // The bit rate has no effect, but some formats contain it.
				encoding.Parameters.BitRate = int64(options.Int("b", usualRate, 0, math.MaxInt64))
			}
			return &encoder{Encoding: encoding}, nil
		},
	})
}
