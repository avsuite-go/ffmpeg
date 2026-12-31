// Rate control for the encoders of other packages
// Copyright (c) 2002-2004 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/ratecontrol.c and libavcodec/snowenc.c in FFmpeg 9.1.

package mpegenc

import (
	"errors"
	"fmt"
	"strings"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// PictureSize has the numbers of bits in a picture.
type PictureSize struct{ Vectors, Coefficients, Other int }

// PictureRate selects the Lagrange factor of each picture for a constant bit rate. It has no buffer of a decoder and no factors for
// macroblocks.
type PictureRate struct {
	rates      *rateControl
	statistics strings.Builder
}

// NewPictureRate starts the rate control.
//
// Parameters:
//   - frames: the properties of the pictures.
//   - o: the options of the user. Refer to [MotionOptions].
func NewPictureRate(frames *avcodec.Parameters, o *avutil.Options) (*PictureRate, error) {
	e := &encoder{options: readOptions(o), messages: o, frameRate: frames.FrameRate, mbCount: (frames.Width*frames.Height + 255) / 256}
	if e.frameRate.Num <= 0 || e.frameRate.Den <= 0 {
		e.frameRate = frames.TimeBase.Inverse()
	}
	e.options.bPictures = 0
	rates := &e.options.rates
	// These options are only for MPEG.
	rates.squash, rates.modulation, rates.modulationPeriod, rates.complexity, rates.aggressivity = 0, 0, 0, 0, 0
	rates.lowest, rates.highest = rates.blockLowest, rates.blockHighest
	control, err := newRateControl(e, rates)
	if err != nil {
		return nil, err
	}
	return &PictureRate{rates: control}, nil
}

// Start starts a picture.
//
// Parameters:
//   - kind: the type of the picture. In the second pass, the first pass selects the type.
func (r *PictureRate) Start(kind avutil.PictureType) (avutil.PictureType, error) {
	e := r.rates.encoder
	if entries := r.rates.entries; entries != nil {
		if e.pictureNumber >= len(entries) {
			return kind, errors.New("the statistics of the first pass have fewer pictures than the input")
		}
		kind = avutil.PictureType("?IPB"[entries[e.pictureNumber].kind])
	}
	r.SetKind(kind)
	return kind, nil
}

// SetKind changes the type of the current picture.
//
// Parameters:
//   - kind: the type.
func (r *PictureRate) SetKind(kind avutil.PictureType) {
	e := r.rates.encoder
	if e.kind = kind; kind != avutil.PictureI {
		e.forwardCode = 1
	}
}

// Select returns the Lagrange factor of the current picture.
//
// Parameters:
//   - detail: a measure of the complexity of the picture.
//   - time: the time of the reference picture, or [avutil.NoTimestamp]. The unit is a picture.
func (r *PictureRate) Select(detail, time int64) (int, error) {
	e := r.rates.encoder
	if e.differenceSum, e.varianceSum = detail, 0; e.kind == avutil.PictureI {
		e.differenceSum, e.varianceSum = 0, detail
	}
	return r.scale(time, true)
}

// Plan returns the Lagrange factor of the current picture in the second pass.
//
// Parameters:
//   - time: refer to [PictureRate.Select].
func (r *PictureRate) Plan(time int64) (int, error) { return r.scale(time, false) }

// scale returns the Lagrange factor of the current picture. The parameters are those of [PictureRate.Select] and
// [rateControl.selectScale].
func (r *PictureRate) scale(time int64, isEstimate bool) (int, error) {
	r.rates.previous = &picture{pts: time}
	return r.rates.selectScale(isEstimate)
}

// Measure adds the size of the current picture. The encoder must call it when the packet is complete.
//
// Parameters:
//   - size: the number of bits.
func (r *PictureRate) Measure(size int) {
	r.rates.frameBits = size
	r.rates.totalBits += int64(size)
}

// Update corrects the estimates after the current picture. Only an encoder without statistics from a first pass must call it.
//
// Parameters:
//   - time: refer to [PictureRate.Select].
func (r *PictureRate) Update(time int64) error {
	_, err := r.scale(time, false)
	return err
}

// Finish goes to the next picture.
func (r *PictureRate) Finish() {
	r.rates.lastPictureKind = r.rates.kind
	r.rates.pictureNumber++
}

// AddStatistics adds the current picture to the statistics for the second pass.
//
// Parameters:
//   - lambda: the Lagrange factor.
//   - size: the numbers of bits.
func (r *PictureRate) AddStatistics(lambda int, size PictureSize) {
	e := r.rates.encoder
	fmt.Fprintf(&r.statistics, statisticsFormat, e.pictureNumber, e.pictureNumber, kindIndex(e.kind), lambda, 0, size.Coefficients,
		size.Vectors, size.Other, e.forwardCode, e.backwardCode, e.differenceSum, e.varianceSum, 0, 0)
}

// Statistics returns the statistics of all pictures.
func (r *PictureRate) Statistics() string { return r.statistics.String() }
