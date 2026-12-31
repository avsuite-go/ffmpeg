// PCM encoders for discs and for MPEG transport streams
// Copyright (c) 2009, 2013 Christian Schmidt
// Copyright (c) 2018 Paul B Mahol
// Copyright (c) 2010 Google, Inc.
// Copyright (c) 2013 Darryl Wallace <wallacdj@gmail.com>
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

// Ported to Go from libavcodec/pcm-blurayenc.c, libavcodec/pcm-dvdenc.c and libavcodec/s302menc.c in FFmpeg 9.1.

package discpcm

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audioenc"
)

func init() {
	for _, d := range []*avcodec.EncoderDescriptor{
		{
			Descriptor:    avcodec.Descriptor{Name: "pcm_bluray", LongName: "PCM signed 16|20|24-bit big-endian for Blu-ray media"},
			SampleFormats: []avutil.SampleFormat{avutil.SampleS16, avutil.SampleS32},
			SampleRates:   []int{48000, 96000, 192000}, New: newBlurayEncoder,
		},
		{
			Descriptor:    avcodec.Descriptor{Name: "pcm_dvd", LongName: "PCM signed 16|20|24-bit big-endian for DVD-Video media"},
			SampleFormats: []avutil.SampleFormat{avutil.SampleS16, avutil.SampleS32},
			SampleRates:   []int{48000, 96000}, Layouts: audioenc.Layouts("mono", "stereo", "5.1(side)", "7.1"), SmallLastFrame: true,
			New: newDVDEncoder,
		},
		{
			Descriptor:    avcodec.Descriptor{Name: "s302m", LongName: "SMPTE 302M", Options: []string{"strict"}, Experimental: true},
			SampleFormats: []avutil.SampleFormat{avutil.SampleS32, avutil.SampleS16},
			SampleRates:   []int{s302Rate}, AnyFrameSize: true, New: newS302Encoder,
		},
	} {
		d.ID, d.Type = avcodec.ID(d.Name), avcodec.Audio
		if d.Name == "pcm_bluray" {
			for _, layout := range blurayLayouts {
				if layout.mask != 0 {
					d.Layouts = append(d.Layouts, avutil.LayoutFromMask(layout.mask))
				}
			}
		}
		avcodec.RegisterEncoder(d)
	}
}

// encoder makes one packet from each frame.
type encoder struct {
	audioenc.Base
	header []byte // The start of a packet.
	write  audioenc.AppendFunc
}

// Encode implements [avcodec.Encoder].
func (e *encoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	return e.Run(frame, emit, e.write)
}

// sampleBits returns the number of bits in a sample of a packet: 16, or 24 for 32-bit samples.
func (e *encoder) sampleBits() int {
	if e.Stream.SampleFormat == avutil.SampleS16 {
		return 16
	}
	return 24
}

// blurayEncoder makes the packets of Blu-ray.
type blurayEncoder struct {
	encoder
	order []int // The position in the frame for each channel of the packet.
}

// newBlurayEncoder makes an encoder for Blu-ray.
//
// Parameters:
//   - frames: the format of the frames.
//   - options: the options of the encoder.
func newBlurayEncoder(frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
	e := &blurayEncoder{encoder: encoder{Base: audioenc.NewBase("pcm_bluray", frames, options)}}
	p, depth := &e.Stream, e.sampleBits()
	p.BitsPerCodedSample, p.FrameSize = depth, 15*depth
	e.header = make([]byte, blurayHeader)
	e.header[3] = byte((depth-12)/4) << 6
	for code, rate := range blurayRates {
		if rate == p.SampleRate {
			e.header[2] |= byte(code)
		}
	}
	for code, layout := range blurayLayouts {
		if layout.mask == 0 || avutil.LayoutFromMask(layout.mask).Channels != p.Layout.Channels {
			continue
		}
		// Without information about the loudspeakers, the first layout with the correct number of channels is good.
		if layout.mask == p.Layout.Mask || p.Layout.Mask == 0 {
			e.header[2] |= byte(code) << 4
			e.order = layout.order
			break
		}
	}
	if e.header[2]>>4 == 0 {
		return nil, fmt.Errorf("the channel layout %v: %w", p.Layout, avutil.ErrUnsupported)
	}
	if e.order == nil {
		for i := range p.Layout.Channels {
			e.order = append(e.order, i)
		}
	}
	e.write = e.append
	return e, nil
}

// append writes the header and the samples of a packet.
//
// Parameters:
//   - dst: the bytes before the packet.
//   - f: the frame.
func (e *blurayEncoder) append(dst []byte, f *avutil.Frame) ([]byte, error) {
	channels, depth := len(e.order), e.sampleBits()
	size := f.Samples * (channels + channels&1) * depth / 8
	binary.BigEndian.PutUint16(e.header, uint16(size))
	dst = append(dst, e.header...)
	if depth == 16 {
		for samples := avutil.View[int16](f.Data[0])[:f.Samples*channels]; len(samples) > 0; samples = samples[channels:] {
			for _, position := range e.order {
				dst = binary.BigEndian.AppendUint16(dst, uint16(samples[position]))
			}
			if channels&1 != 0 {
				dst = append(dst, 0, 0)
			}
		}
		return dst, nil
	}
	for samples := avutil.View[int32](f.Data[0])[:f.Samples*channels]; len(samples) > 0; samples = samples[channels:] {
		for _, position := range e.order {
			v := samples[position]
			dst = append(dst, byte(v>>24), byte(v>>16), byte(v>>8))
		}
		if channels&1 != 0 {
			dst = append(dst, 0, 0, 0)
		}
	}
	return dst, nil
}

const (
	dvdFrameBytes  = 2008      // The approximate number of bytes in a packet.
	dvdMostBitRate = 9_800_000 // The largest bit rate of a disc.
	dvdGroup       = 4         // The number of 24-bit samples in a group.
)

// dvdEncoder makes the packets of DVD-Video.
type dvdEncoder struct {
	encoder
	block int // The number of samples for all channels that a packet can have a multiple of.
	group int // The number of samples whose high bits come before their low bits.
}

// newDVDEncoder makes an encoder for DVD-Video.
//
// Parameters:
//   - frames: the format of the frames.
//   - options: the options of the encoder.
func newDVDEncoder(frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
	e := &dvdEncoder{encoder: encoder{Base: audioenc.NewBase("pcm_dvd", frames, options)}}
	p, channels, depth := &e.Stream, frames.Layout.Channels, e.sampleBits()
	p.BitsPerCodedSample, p.BlockAlign = depth, channels*depth/8
	p.BitRate = int64(p.BlockAlign) * 8 * int64(p.SampleRate)
	if p.BitRate > dvdMostBitRate {
		return nil, errors.New("too big bitrate: reduce sample rate, bitdepth or channels")
	}
	switch {
	case depth == 16:
		e.block = channels
	case channels == 1:
		e.block, e.group = dvdGroup, dvdGroup/2
	case channels == 6:
		e.block, e.group = dvdGroup*channels, dvdGroup
	default:
		e.block, e.group = max(channels, dvdGroup), dvdGroup
	}
	step := e.block / channels
	p.FrameSize = (dvdFrameBytes/(e.block*depth/8) + step - 1) / step * step
	e.header = []byte{0x0c, byte((depth-16)/4<<6 | (p.SampleRate/48000-1)<<4 | (channels - 1)), 0x80}
	e.write = e.append
	return e, nil
}

// append writes the header and the samples of a packet. Samples after the last full block are not in the packet.
//
// Parameters:
//   - dst: the bytes before the packet.
//   - f: the frame.
func (e *dvdEncoder) append(dst []byte, f *avutil.Frame) ([]byte, error) {
	count := f.Samples * e.Channels()
	count -= count % e.block
	if count == 0 {
		return dst, nil
	}
	dst = append(dst, e.header...)
	if e.group == 0 {
		for _, v := range avutil.View[int16](f.Data[0])[:count] {
			dst = binary.BigEndian.AppendUint16(dst, uint16(v))
		}
		return dst, nil
	}
	for samples := avutil.View[int32](f.Data[0])[:count]; len(samples) > 0; samples = samples[e.group:] {
		for _, v := range samples[:e.group] {
			dst = binary.BigEndian.AppendUint16(dst, uint16(v>>16))
		}
		for _, v := range samples[:e.group] {
			dst = append(dst, byte(v>>8))
		}
	}
	return dst, nil
}

const (
	s302Rate  = 48000
	s302Block = 192 // The number of samples in a block of AES3.
	s302Start = 8   // The flag for the first sample of a block.
)

// s302Encoder makes the packets of SMPTE 302M.
type s302Encoder struct {
	encoder
	bits  int // The number of bits in a sample.
	index int // The number of the next sample in its block.
}

// newS302Encoder makes an encoder for SMPTE 302M.
//
// Parameters:
//   - frames: the format of the frames.
//   - options: the options of the encoder.
func newS302Encoder(frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
	e := &s302Encoder{encoder: encoder{Base: audioenc.NewBase("s302m", frames, options)}}
	p, channels := &e.Stream, frames.Layout.Channels
	if channels < 2 || channels > 8 || channels&1 != 0 {
		return nil, fmt.Errorf("%d channels are not possible. The encoder supports 2, 4, 6 and 8 channels", channels)
	}
	e.bits = e.sampleBits()
	if e.bits == 24 && p.BitsPerRawSample > 0 && p.BitsPerRawSample <= 20 {
		e.bits = 20
	}
	p.BitsPerRawSample, p.BitRate = e.bits, int64(s302Rate*channels*(e.bits+4))
	e.write = e.append
	return e, nil
}

// append writes the header and the samples of a packet.
//
// Parameters:
//   - dst: the bytes before the packet.
//   - f: the frame.
func (e *s302Encoder) append(dst []byte, f *avutil.Frame) ([]byte, error) {
	channels := e.Channels()
	size := f.Samples * channels * (e.bits + 4) / 8
	if size > math.MaxUint16 {
		return nil, errors.New("number of samples in frame too big")
	}
	dst = binary.BigEndian.AppendUint32(dst, uint32(size<<16|(channels-2)/2<<14|(e.bits-16)/4<<4))
	if e.bits == 16 {
		return appendPairs(e, dst, avutil.View[int16](f.Data[0])[:f.Samples*channels], 0), nil
	}
	return appendPairs(e, dst, avutil.View[int32](f.Data[0])[:f.Samples*channels], 32-e.bits), nil
}

// appendPairs writes pairs of samples. Each sample has four more bits. They contain only the flag for the start of a block, in
// the first sample of a pair.
//
// Parameters:
//   - e: the encoder.
//   - dst: the bytes before the samples.
//   - samples: the samples. The channels alternate.
//   - shift: the number of low bits of a sample that the packet does not contain.
func appendPairs[S int16 | int32](e *s302Encoder, dst []byte, samples []S, shift int) []byte {
	channels, mask := e.Channels(), uint64(1)<<e.bits-1
	bytes := (e.bits + 4) / 4
	for ; len(samples) > 0; samples = samples[channels:] {
		flags := uint64(0)
		if e.index == 0 {
			flags = s302Start << e.bits
		}
		for ch := 0; ch < channels; ch += 2 {
			pair := uint64(samples[ch]>>shift)&mask | flags | uint64(samples[ch+1]>>shift)&mask<<(e.bits+4)
			dst = binary.BigEndian.AppendUint64(dst, bits.Reverse64(pair)) // The first bit of a byte is the lowest one.
			dst = dst[:len(dst)-8+bytes]
		}
		e.index = (e.index + 1) % s302Block
	}
	return dst
}
