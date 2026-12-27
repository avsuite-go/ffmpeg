// MLP encoder
// Copyright (c) 2008 Ramiro Polla
// Copyright (c) 2016-2019 Jai Luthra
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

// Ported to Go from libavcodec/mlpenc.c in FFmpeg 9.1.

package mlp

import (
	"math"
	"math/bits"
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/lpc"
)

func init() {
	register := func(name, longName string, id avcodec.ID, layouts []avutil.ChannelLayout) {
		avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
			Descriptor: avcodec.Descriptor{
				Name: name, LongName: longName, ID: id, Type: avcodec.Audio, Experimental: true,
				Options: []string{
					"b", "strict", "max_interval", "lpc_coeff_precision", "lpc_type", "lpc_passes", "codebook_search", "prediction_order",
					"rematrix_precision",
				},
			},
			SampleFormats:  []avutil.SampleFormat{avutil.SampleS16Planar, avutil.SampleS32Planar},
			SampleRates:    []int{44100, 48000, 88200, 96000, 176400, 192000},
			Layouts:        layouts,
			SmallLastFrame: id == avcodec.TrueHD, // Only TrueHD can tell the number of samples in the last access unit.
			New: func(frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
				return newEncoder(id, layouts, frames, options)
			},
		})
	}
	register("mlp", "MLP (Meridian Lossless Packing)", avcodec.MLP, layoutsOf(
		"mono", "stereo", "3.0(back)", "quad", "2.1", "3.0", "4.0", "5.0", "3.1", "4.1", "5.1"))
	register("truehd", "TrueHD", avcodec.TrueHD, layoutsOf(
		"mono", "stereo", "2.1", "3.0", "3.1", "4.0", "4.1", "5.0(side)", "5.1(side)"))
}

// layoutsOf returns the layouts with the given names.
//
// Parameters:
//   - names: the names, which are correct.
func layoutsOf(names ...string) (layouts []avutil.ChannelLayout) {
	for _, name := range names {
		layout, _ := avutil.ParseLayout(name)
		layouts = append(layouts, layout)
	}
	return layouts
}

// These are the limits of the encoder.
const (
	leastInterval = 8
	mostInterval  = 128
	firstBlock    = 8  // The number of samples in the first block of a group. They have no prediction.
	fractionBits  = 14 // The number of fractional bits of a factor in a matrix.
)

// encoderSettings contains the options of the encoder.
type encoderSettings struct {
	interval        int // The number of access units in a group.
	codebookSearch  int // The number of worse offsets after which the search stops.
	matrixPrecision int // The number of fractional bits of the factors in the matrix.
	prediction      lpc.Settings
}

// readEncoderSettings reads the options of the encoder.
//
// Parameters:
//   - o: the options.
func readEncoderSettings(o *avutil.Options) encoderSettings {
	s := encoderSettings{
		interval:        o.Int("max_interval", 16, leastInterval, mostInterval),
		codebookSearch:  o.Int("codebook_search", 3, 1, 100),
		matrixPrecision: o.Int("rematrix_precision", 1, 0, fractionBits),
		prediction: lpc.Settings{
			Type:     avutil.Choice(o, "lpc_type", lpc.Levinson, map[string]lpc.Type{"levinson": lpc.Levinson, "cholesky": lpc.Cholesky}),
			Passes:   o.Int("lpc_passes", 2, 1, math.MaxInt32),
			MinOrder: 1, MaxOrder: maxForward, MaxShift: 15,
			// FFmpeg also accepts a precision of zero, but then the result of its calculation is not defined.
			Precision: o.Int("lpc_coeff_precision", 15, 1, 15),
		},
	}
	// The encoder uses the largest order for all methods that are not an estimate.
	s.prediction.Search = lpc.Search(o.NamedInt("prediction_order", int(lpc.Estimate), int(lpc.Estimate), int(lpc.Full),
		map[string]int{"estimation": int(lpc.Estimate), "search": int(lpc.Full)}))
	return s
}

// encoder converts frames to access units. It collects a group of frames and then selects the parameters for all of them. The first
// access unit of a group has a major header, thus a decoder can start there.
type encoder struct {
	encoderSettings
	parameters avcodec.Parameters
	header     [headerSize]byte // The major header, which is the same for all groups.
	times      avcodec.FrameTimes
	output     uint16 // The number of samples before the access unit. The number starts again after 65535.
	analyzer   lpc.Analyzer
	filters    lpc.Coefficients
	parts      []encoderPart
	matrix     encoderMatrix // The matrix for two channels.
	channels   []encoderChannel
	data, part []byte // The memory for an access unit and for a substream.

	// These fields are for the present group.
	count   int // The number of frames.
	missing int // The number of samples that the last frame does not have.
}

// encoderPart is a substream. It has some of the channels, and a decoder also uses the channels of the substreams before it.
type encoderPart struct {
	first, last int
	check       uint32 // The check of all samples in the group before.
}

// newEncoder makes an encoder.
//
// Parameters:
//   - id: MLP or TrueHD.
//   - layouts: the layouts for this codec.
//   - frames: the format of the frames.
//   - options: the options of the encoder.
func newEncoder(id avcodec.ID, layouts []avutil.ChannelLayout, frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
	e := &encoder{encoderSettings: readEncoderSettings(options), parameters: *frames, times: avcodec.NewFrameTimes(0)}
	p := &e.parameters
	if !p.Layout.Known() {
		// The caller examined the number of channels.
		p.Layout = layouts[slices.IndexFunc(layouts, func(l avutil.ChannelLayout) bool { return l.Channels == p.Layout.Channels })]
	}
	rateCode := bits.TrailingZeros(uint(p.SampleRate / 44100)) // The rates are 44100 Hz or 48000 Hz, multiplied by 1, 2 or 4.
	p.ID, p.Tag, p.FrameSize = id, 0, 40<<rateCode
	p.BitsPerRawSample = 24
	if p.SampleFormat == avutil.SampleS16Planar {
		p.BitsPerRawSample = 16
	}
	p.BitRate = int64(options.Int("b", 128_000, 0, math.MaxInt64)) // It has no effect, but some formats contain it.

	count := p.Layout.Channels
	e.parts = []encoderPart{{last: count - 1}}
	if id == avcodec.TrueHD && count > 2 {
		e.parts = []encoderPart{{last: 1}, {first: 2, last: count - 1}}
	}
	e.channels = make([]encoderChannel, count)
	for i := range e.channels {
		e.channels[i].allocate(e.interval * p.FrameSize)
	}
	if id == avcodec.TrueHD {
		e.header = trueHDHeader(p, rateCode, len(e.parts))
	} else {
		var err error
		if e.header, err = mlpHeader(p, rateCode, len(e.parts)); err != nil {
			return nil, err
		}
	}
	return e, nil
}

// Parameters implements [avcodec.Encoder].
func (e *encoder) Parameters() *avcodec.Parameters { return &e.parameters }

// Encode implements [avcodec.Encoder].
func (e *encoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	if frame == nil {
		if e.count == 0 {
			return nil
		}
		// FFmpeg writes access units that no decoder accepts if the stream has fewer frames than a group.
		return e.finishGroup(emit, true)
	}
	if e.count == e.interval {
		if err := e.finishGroup(emit, false); err != nil {
			return err
		}
	}
	e.times.Add(frame)
	size := e.parameters.FrameSize
	for i := range e.channels {
		e.channels[i].add(frame, i, e.count*size, size)
	}
	e.count++
	e.missing = size - frame.Samples
	return nil
}

// finishGroup selects the parameters for the frames of a group and writes the access units.
//
// Parameters:
//   - emit: the receiver of the packets.
//   - isLast: the stream ends after the group.
func (e *encoder) finishGroup(emit func(*avcodec.Packet) error, isLast bool) error {
	e.analyze()
	for i := range e.count {
		if err := e.writeUnit(i, isLast && i == e.count-1, emit); err != nil {
			return err
		}
	}
	for i := range e.channels {
		e.channels[i].start()
	}
	e.count = 0
	return nil
}

// block returns the range of the samples in a block. The first frame has two blocks, and each of the other frames has one.
//
// Parameters:
//   - index: the index of the block.
func (e *encoder) block(index int) (start, end int) {
	size := e.parameters.FrameSize
	switch index {
	case 0:
		return 0, firstBlock
	case 1:
		return firstBlock, size
	default:
		return (index - 1) * size, index * size
	}
}

// analyze selects the parameters for the frames of a group, and replaces the samples by their residual.
func (e *encoder) analyze() {
	samples := e.count * e.parameters.FrameSize
	for i := range e.channels {
		e.channels[i].removeZeros(samples)
	}
	if len(e.channels) == 2 {
		e.matrix.join(e.channels, samples, e.matrixPrecision)
	}
	for i := range e.channels {
		c := &e.channels[i]
		c.predict(e, samples)
		c.selectCodings(e)
	}
}
