// H.265 encoding with the port of x265
// Copyright (c) 2013-2014 Derek Buitenhuis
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

// Ported to Go from libavcodec/libx265.c in FFmpeg 9.1.

// Package libx265 registers the encoder libx265, which makes H.265 streams with the package x265.
//
// A program that imports this package must follow the GPL, version 2 or later.
package libx265

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync/atomic"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/dovi"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/x265"
)

// lambdaScale is the Lagrange factor for the quantizer 1.
const lambdaScale = 118

func init() {
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor: avcodec.Descriptor{
			Name: "libx265", LongName: "libx265 H.265 / HEVC", Type: avcodec.Video, ID: avcodec.HEVC, Options: optionNames,
		},
		VideoSupport: avcodec.VideoSupport{
			PixelFormats: []avutil.PixelFormat{
				avutil.PixelFormatYUV420P, avutil.PixelFormatYUVJ420P, avutil.PixelFormatYUV422P, avutil.PixelFormatYUVJ422P,
				avutil.PixelFormatYUV444P, avutil.PixelFormatYUVJ444P, avutil.PixelFormatGBRP,
				avutil.PixelFormatYUV420P10LE, avutil.PixelFormatYUV422P10LE, avutil.PixelFormatYUV444P10LE, avutil.PixelFormatGBRP10LE,
				avutil.PixelFormatYUV420P12LE, avutil.PixelFormatYUV422P12LE, avutil.PixelFormatYUV444P12LE, avutil.PixelFormatGBRP12LE,
				avutil.PixelFormatGRAY8, avutil.PixelFormatGRAY10LE, avutil.PixelFormatGRAY12LE,
			},
			Ranges: []avutil.ColorRange{avutil.RangeLimited, avutil.RangeFull},
		},
		StatisticsFile: true, New: newEncoder,
	})
}

// encoder connects an encoder of the package x265 to the framework. It implements [avcodec.Encoder] and [avcodec.Closer].
type encoder struct {
	parameters avcodec.Parameters
	options    options
	settings   *x265.Parameters
	encoder    *x265.Encoder
	format     *avutil.PixelDescriptor
	vision     *dovi.Writer // It writes the metadata of Dolby Vision. It is nil if the stream does not have it.
	profile    uint8        // The profile of Dolby Vision.
	warnings   func(string)
	warned     bool // The program has the warning about the regions of interest.
}

// newEncoder makes an encoder.
//
// Parameters:
//   - frames: the format of the frames.
//   - o: the options of the user.
func newEncoder(frames *avcodec.Parameters, o *avutil.Options) (avcodec.Encoder, error) {
	e := &encoder{parameters: *frames, format: frames.PixelFormat.Descriptor()}
	e.warnings = func(text string) { o.Warnings = append(o.Warnings, strings.TrimSpace(text)) }
	e.options = readOptions(o)
	p := &e.parameters
	p.ID, p.Tag, p.BitRate = avcodec.HEVC, 0, int64(e.options.bitRate)
	var err error
	if e.settings, err = e.configure(); err != nil {
		return nil, err
	}
	r := &e.settings.Rate
	average := int64(0)
	if r.Method == x265.RateABR {
		average = int64(r.Bitrate) * 1000
	}
	p.SideData.Set(avcodec.SideCPBProperties, avcodec.PackSideData(avcodec.CodedPicture{
		BufferSize: int64(r.VBVBufferSize) * 1000, MaxRate: int64(r.VBVMaxBitrate) * 1000, AverageRate: average, Delay: math.MaxUint64,
	}))
	if err = e.configureVision(); err != nil {
		return nil, err
	}

	// The goroutines of the encoder can also send messages, but the program reads the warnings only one time after the start.
	var started atomic.Bool
	e.settings.Log = func(level int, message string) {
		if level <= x265.LogWarning && !started.Load() {
			e.warnings(message)
		}
	}
	e.encoder, err = x265.NewEncoder(e.settings)
	started.Store(true)
	if err != nil {
		return nil, fmt.Errorf("Cannot open libx265 encoder: %w", err)
	}
	if e.options.flags.Has(avcodec.FlagGlobalHeader) {
		for _, unit := range e.encoder.Headers() {
			p.Extradata = append(p.Extradata, unit.Data...)
		}
	}
	return e, nil
}

// configureVision prepares the encoder to write the metadata of Dolby Vision.
func (e *encoder) configureVision() error {
	config, err := dovi.ConfigureEncoder(&e.parameters, e.options.vision, e.options.compliance, e.warnings)
	if err != nil || config.Profile == 0 {
		return err
	}
	e.parameters.SideData.Set(avcodec.SideDolbyVision, avcodec.PackSideData(config))
	e.vision, e.profile = dovi.NewWriter(config), config.Profile
	e.settings.DolbyProfile = int(config.Profile)*10 + int(config.Compatibility)
	return nil
}

// Parameters implements [avcodec.Encoder].
func (e *encoder) Parameters() *avcodec.Parameters { return &e.parameters }

// Close implements [avcodec.Closer]. It also completes the files with the statistics.
func (e *encoder) Close() {
	if e.encoder != nil {
		_ = e.encoder.Close()
		e.encoder = nil
	}
}

// Encode implements [avcodec.Encoder].
func (e *encoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	if frame != nil {
		picture, err := e.newPicture(frame)
		if err == nil {
			_, err = e.encode(picture, emit)
		}
		return err
	}
	for {
		if more, err := e.encode(nil, emit); err != nil || !more {
			return err
		}
	}
}

// encode sends a picture to the encoder, and sends the complete picture to the receiver. It returns false if there is no complete
// picture.
//
// Parameters:
//   - in: the picture, or nil at the end of the stream.
//   - emit: the receiver.
func (e *encoder) encode(in *x265.Picture, emit func(*avcodec.Packet) error) (bool, error) {
	units, out, err := e.encoder.Encode(in)
	if err != nil || len(units) == 0 {
		return false, err
	}
	if out == nil {
		return false, errors.New("x265: the stream has units without a picture at the end, and a packet cannot contain them")
	}
	size := 0
	p := &avcodec.Packet{PTS: out.PTS, DTS: out.DTS, Disposable: out.Type == x265.TypeB}
	for i := range units {
		size += len(units[i].Data)
		p.Key = p.Key || units[i].IsKeyframe()
	}
	p.Duration, _ = out.Opaque.(int64)
	defer p.Release()
	p.Allocate(size)
	data := p.Data[:0]
	for _, unit := range units {
		data = append(data, unit.Data...)
	}

	stats := avcodec.QualityStats{Lambda: int(out.Quantizer * lambdaScale)}
	switch out.Type {
	case x265.TypeIDR, x265.TypeI:
		stats.Picture = avutil.PictureI
	case x265.TypeP:
		stats.Picture = avutil.PictureP
	default:
		stats.Picture = avutil.PictureB
	}
	p.SideData.Set(avcodec.SideQualityStats, stats.Pack())
	return true, emit(p)
}
