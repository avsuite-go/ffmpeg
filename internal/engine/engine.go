// The connection of a video decoder to a device that makes the pictures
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

// Package engine connects a video decoder to a device that makes the pictures, such as a graphics card.
package engine

import (
	"fmt"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// Engine makes the pixels of the pictures, for example on a graphics card. The decoder reads the headers, controls the
// references and finds the output order. S is the type of the header that describes a sequence of pictures, and P is the type
// that describes a picture.
type Engine[S, P any] interface {
	// Configure prepares for a sequence of pictures. It returns the pool for the pictures. The pool belongs to the engine. The
	// error [avutil.ErrUnsupported] tells that the engine cannot decode the stream.
	//
	// Parameters:
	//   - sequence: the header.
	//   - contents: the pixel format of the stream.
	Configure(sequence S, contents avutil.PixelFormat) (*avutil.SurfacePool, error)
	// Decode makes one picture, or one field. It must not keep the memory of the data.
	//
	// Parameters:
	//   - picture: the description of the picture.
	Decode(picture P) error
	// Close releases the resources.
	Close()
}

// State controls an [Engine] for a decoder. A nil State has no errors.
type State[S comparable, P any] struct {
	Engine[S, P]
	Name string // The name of the type of video, for the errors.

	sequence S
	pool     *avutil.SurfacePool // The result of Configure, or nil.
	failed   error               // The error that the decoder must return after the current packet.
}

// Prepare configures the engine if the header is new.
//
// Parameters:
//   - sequence: the header.
//   - p: receives the format of the frames for the user.
//   - contents: the pixel format of the stream.
func (s *State[S, P]) Prepare(sequence S, p *avcodec.Parameters, contents avutil.PixelFormat) error {
	if s.pool == nil || s.sequence != sequence {
		s.pool = nil
		pool, err := s.Configure(sequence, contents)
		if err != nil {
			return s.Fail(err)
		}
		s.sequence, s.pool = sequence, pool
	}
	p.PixelFormat, p.Pool = s.pool.Format, s.pool
	return nil
}

// NewFrame returns a frame for a picture. After an error, the frame has no memory, and the decoder stops after the packet.
func (s *State[S, P]) NewFrame() *avutil.Frame {
	if s.pool == nil {
		return &avutil.Frame{}
	}
	f, err := s.pool.NewFrame()
	if err != nil {
		_ = s.Fail(err)
		return &avutil.Frame{}
	}
	return f
}

// Run makes a picture if there was no error.
//
// Parameters:
//   - picture: the description of the picture.
func (s *State[S, P]) Run(picture P) {
	if s.failed == nil {
		if err := s.Decode(picture); err != nil {
			_ = s.Fail(err)
		}
	}
}

// Fail keeps an error and returns it. A decoder ignores the errors of damaged slices, but not this one.
//
// Parameters:
//   - err: the error.
func (s *State[S, P]) Fail(err error) error {
	if s.failed == nil {
		s.failed = fmt.Errorf("%s: %w", s.Name, err)
	}
	return err
}

// TakeError returns the error for the current packet, or nil.
func (s *State[S, P]) TakeError() error {
	if s == nil {
		return nil
	}
	err := s.failed
	s.failed = nil
	return err
}
