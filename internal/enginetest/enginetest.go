// Tests for the decoders that use a device for the pixels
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

// Package enginetest tests the decoders that use an engine for the pixels.
package enginetest

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/hardwaretest"
)

// Recorder is the common part of the engines for tests. Such an engine examines the work and makes no pixels.
type Recorder struct {
	T       *testing.T
	Largest int // The largest number of references that a picture had.

	device *avutil.Device
	pool   *avutil.SurfacePool
	fail   error // The result of Prepare.
}

// Prepare returns the pool for the frames. The pixel format is always the same, because the frames have no pixels.
//
// Parameters:
//   - width, height: the size.
func (r *Recorder) Prepare(width, height int) (*avutil.SurfacePool, error) {
	if r.fail != nil {
		return nil, r.fail
	}
	r.pool.Release()
	var err error
	r.pool, err = r.device.NewPool(avutil.SurfaceFormat{
		Format: hardwaretest.MemoryFormat, Contents: avutil.PixelFormatYUV420P, Width: width, Height: height,
	}, 0)
	return r.pool, err
}

// Close releases the pool.
func (r *Recorder) Close() { r.pool.Release() }

// Open makes a decoder with a [Recorder].
type Open func(r *Recorder) (avcodec.Decoder, error)

// start makes a recorder and its decoder.
//
// Parameters:
//   - t: the current test.
//   - open: makes the decoder.
//   - fail: the result of [Recorder.Prepare].
func start(t *testing.T, open Open, fail error) (*Recorder, avcodec.Decoder) {
	t.Helper()
	kind, err := avutil.DeviceTypeByName("memory")
	if err != nil {
		t.Fatal(err)
	}
	device, err := kind.OpenDevice("", nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &Recorder{T: t, device: device, fail: fail}
	d, err := open(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		avcodec.Close(d)
		device.Release()
		if err := hardwaretest.Leaks(); err != nil {
			t.Error(err)
		}
	})
	return r, d
}

// describe returns the properties of the frames that a decoder makes.
//
// Parameters:
//   - t: the current test.
//   - d: the decoder.
//   - packets: the stream.
func describe(t *testing.T, d avcodec.Decoder, packets [][]byte) (frames []string) {
	t.Helper()
	emit := func(f *avutil.Frame) error {
		frames = append(frames, fmt.Sprint(f.PTS, f.Width, f.Height, f.Picture, f.Key, f.Interlaced, f.TopFieldFirst))
		return nil
	}
	for i, data := range packets {
		if err := d.Decode(&avcodec.Packet{Data: data, PTS: int64(i), DTS: int64(i)}, emit); err != nil {
			t.Error(err)
		}
	}
	if err := d.Decode(nil, emit); err != nil {
		t.Error(err)
	}
	return frames
}

// Check compares the frames of a decoder with an engine with those of the usual decoder.
//
// Parameters:
//   - t: the current test.
//   - id: the type of video.
//   - open: makes the decoder with the engine.
//   - packets: the stream.
func Check(t *testing.T, id avcodec.ID, open Open, packets [][]byte) {
	t.Helper()
	usual, err := avcodec.FindDecoder(id)
	if err != nil {
		t.Fatal(err)
	}
	d, err := usual.New(&avcodec.Parameters{ID: id, Type: avcodec.Video}, avutil.NewOptions(nil))
	if err != nil {
		t.Fatal(err)
	}
	want := describe(t, d, packets)
	r, d := start(t, open, nil)
	if got := describe(t, d, packets); !slices.Equal(got, want) {
		t.Errorf("the frames are\n%q\ninstead of\n%q", got, want)
	}
	if r.Largest == 0 {
		t.Error("no picture has a reference")
	}
	if p := d.Parameters(); p.Pool != r.pool || p.PixelFormat != hardwaretest.MemoryFormat {
		t.Errorf("the format of the frames is %v", p.PixelFormat)
	}
}

// CheckError makes sure that the decoder returns the error of the engine for the first packet.
//
// Parameters:
//   - t: the current test.
//   - open: makes the decoder with the engine.
//   - packet: the first packet of a stream.
func CheckError(t *testing.T, open Open, packet []byte) {
	t.Helper()
	_, d := start(t, open, avutil.ErrUnsupported)
	err := d.Decode(&avcodec.Packet{Data: packet}, func(*avutil.Frame) error { return nil })
	if !errors.Is(err, avutil.ErrUnsupported) {
		t.Errorf("the error is %v", err)
	}
}
