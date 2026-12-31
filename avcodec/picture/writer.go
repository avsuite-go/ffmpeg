// Encoders for independent pictures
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

package picture

import (
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// Writer compresses one picture. Different goroutines can call it at the same time.
//
// Parameters:
//   - out: the function appends the packet to it and returns the result.
//   - f: the frame.
type Writer func(out []byte, f *avutil.Frame) ([]byte, error)

// EncodePicture implements [Coder].
func (w Writer) EncodePicture(f *avutil.Frame, out *Output) (err error) {
	out.Data, err = w(out.Data, f)
	return err
}

// OpenWriter makes a [Writer].
//
// Parameters:
//   - stream: the format of the frames and of the packets. The function can change the properties of the packets.
//   - options: the options.
type OpenWriter func(stream *avcodec.Parameters, options *avutil.Options) (Writer, error)

// Open implements the function type [OpenWriter] for a writer that has no options.
func (w Writer) Open(*avcodec.Parameters, *avutil.Options) (Writer, error) { return w, nil }

// Formats returns the properties of an encoder that only limits the pixel formats.
//
// Parameters:
//   - formats: the pixel formats, with the best one first.
func Formats(formats ...avutil.PixelFormat) avcodec.VideoSupport {
	return avcodec.VideoSupport{PixelFormats: formats}
}

// RegisterWriter adds an encoder in which each packet is an independent picture. It compresses some frames at the same time.
//
// Parameters:
//   - descriptor: refer to [RegisterEncoder]. The function adds the option threads.
//   - support: the formats of the frames.
//   - open: makes the function that compresses a picture.
func RegisterWriter(descriptor avcodec.Descriptor, support avcodec.VideoSupport, open OpenWriter) {
	descriptor.Options = append(slices.Clone(descriptor.Options), "threads")
	RegisterEncoder(descriptor, support,
		func(frames *avcodec.Parameters, options *avutil.Options) (Encoding, error) {
			e := Encoding{Parameters: *frames, Threads: ReadThreads(options)}
			write, err := open(&e.Parameters, options)
			if err == nil {
				err = options.Err()
			}
			e.New = func() Coder { return write }
			return e, err
		})
}

// CheckSize returns an error if the width or the height is larger than the largest number with 16 bits.
//
// Parameters:
//   - stream: the format of the frames.
func CheckSize(stream *avcodec.Parameters) error {
	const largest = 1<<16 - 1
	if stream.Width > largest || stream.Height > largest {
		return Unsupported("size of the picture")
	}
	return nil
}

// AppendRows copies the rows of the first plane of a frame.
//
// Parameters:
//   - out: the function appends the rows to it.
//   - f: the frame.
//   - size: the number of bytes of a row.
//   - aligned: the number of bytes of a row in the output. The function adds zeros.
//   - isFlipped: start with the lowest row.
func AppendRows(out []byte, f *avutil.Frame, size, aligned int, isFlipped bool) []byte {
	out = slices.Grow(out, aligned*f.Height)
	for y := range f.Height {
		if isFlipped {
			y = f.Height - 1 - y
		}
		out = append(out, Row(f, 0, y)[:size]...)
		out = append(out, make([]byte, aligned-size)...)
	}
	return out
}
