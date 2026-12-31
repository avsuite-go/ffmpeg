// Encoder for DV video
// Copyright (c) 2002 Fabrice Bellard
// Copyright (c) 2004 Roman Shaposhnik
// Copyright (c) 2006 Daniel Maas <dmaas@maasdigital.com>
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

// Ported to Go from libavcodec/dvenc.c in FFmpeg 9.1.

package dv

import (
	"fmt"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avcodec/pixeldiff"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterEncoder(
		avcodec.Descriptor{Name: "dvvideo", LongName: "DV (Digital Video)", Options: []string{
			"quant_deadzone", "flags", "strict", "ildctcmp", "dct", "threads",
		}},
		avcodec.VideoSupport{
			PixelFormats: []avutil.PixelFormat{avutil.PixelFormatYUV411P, avutil.PixelFormatYUV422P, avutil.PixelFormatYUV420P},
			Ranges:       []avutil.ColorRange{avutil.RangeLimited},
			Location:     avutil.ChromaTopleft,
		}, openEncoder)
}

// compareRows compares the rows of a block to select the transform for fields. The parameters are the same as for [pixeldiff.Rows].
type compareRows func(block []byte, stride, width, height int) int

// rowComparisons has the methods of the option "ildctcmp".
var rowComparisons = map[string]compareRows{
	"vsad": func(block []byte, stride, width, height int) int {
		return pixeldiff.Rows(pixeldiff.Absolute, block, stride, width, height)
	},
	"vsse": func(block []byte, stride, width, height int) int {
		return pixeldiff.Rows(pixeldiff.Square, block, stride, width, height)
	},
	"zero": nil, // The encoder never uses the transform for fields.
}

// openEncoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openEncoder(frames *avcodec.Parameters, o *avutil.Options) (picture.Encoding, error) {
	const widest = 1.7 // The smallest shape of a picture that has the mark for 16:9.
	// The frames show their numbers, thus one coder makes all frames. The threads share the parts of a frame.
	e := picture.Encoding{Parameters: *frames, Threads: 1}
	c := coder{threads: picture.ReadThreads(o), deadZone: int32(o.Int("quant_deadzone", 7, 0, 1024)), codes: newLevelCodes()}
	if name := o.String("dct", "auto"); name != "auto" && name != "int" {
		o.Warnings = append(o.Warnings, fmt.Sprintf("the transform -dct %s is not available. The encoder uses the usual transform", name))
	}
	flags, compliance := avcodec.ReadFlags(o), o.Compliance()
	method := o.String("ildctcmp", "vsad")
	if o.Err() != nil {
		return e, o.Err()
	}
	if location := frames.Color.Location; location != avutil.ChromaTopleft && compliance > avutil.ComplianceNormal {
		return e, picture.Unsupported("position of the chroma samples")
	}
	if flags.Has(avcodec.FlagFieldTransform) {
		var isKnown bool
		if c.compare, isKnown = rowComparisons[method]; !isKnown {
			return e, picture.Unsupported("method " + method + " to compare fields")
		}
	}
	p := FindProfile(frames.Width, frames.Height, frames.PixelFormat, frames.TimeBase)
	if p == nil {
		return e, picture.Unsupported(fmt.Sprintf("format %dx%d %s in DV", frames.Width, frames.Height, frames.PixelFormat))
	}
	c.profile, c.segments = p, p.segments()
	aspect := float64(frames.SampleAspect.Num) / float64(max(frames.SampleAspect.Den, 1))
	c.isWide = p.isHD() || aspect*float64(p.Width)/float64(p.Height) >= widest
	switch {
	case !p.isHD():
	case p.Height == 720:
		c.weights = [2]*[64]int32{highWeights(&luma720), highWeights(&chroma720)}
	default:
		c.weights = [2]*[64]int32{highWeights(&luma1080), highWeights(&chroma1080)}
	}
	e.New = func() picture.Coder { return &c }
	return e, nil
}

// coder makes DV frames.
type coder struct {
	profile  *Profile
	segments []segment
	threads  picture.Threads
	compare  compareRows // Nil if all blocks have the usual transform.
	deadZone int32       // The encoder removes the coefficients that are not larger.
	codes    *levelCodes
	weights  [2]*[64]int32 // For luma and chroma with high resolution.
	isWide   bool          // The picture has the shape 16:9.
	number   int           // The number of the frame.
}

// EncodePicture implements [picture.Coder].
func (c *coder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	p := c.profile
	data := append(out.Data, make([]byte, p.FrameSize)...)
	out.Data = data
	c.writeFormat(data, f.TopFieldFirst)
	c.number++
	c.threads.Each(len(c.segments), func(i int) {
		w := segmentWriter{coder: c, frame: f}
		w.encode(data, &c.segments[i])
	})
	return nil
}

// These are the types of the sections of a frame.
const (
	sectionHeader  = 0x1f
	sectionSubcode = 0x3f
	sectionExtra   = 0x56 // Additional information about the video.
	sectionAudio   = 0x76
	sectionVideo   = 0x96
)

// writeFormat writes all parts of a frame but not the pixels.
//
// Parameters:
//   - data: the frame. It contains only zeros.
//   - isTopFirst: true if the top field is the first one.
func (c *coder) writeFormat(data []byte, isTopFirst bool) {
	const (
		videoBlocks  = 135 // The number of video blocks in a sequence. An audio block is before each group of 15.
		audioGroup   = 15
		controlCount = 6 // The number of blocks before the audio and the video.
	)
	p, firstChannel := c.profile, 0
	if p.Height == 720 {
		firstChannel = 2 * (c.number & 1) // The channels 2 and 3 are for each second frame.
	}
	// next writes the identification of the next block. It fills the other bytes with ones, but not in a block with pixels.
	next := func(section, channel, sequence, number int) []byte {
		block := data[:blockSize]
		data = data[blockSize:]
		if section != sectionVideo {
			for i := range block {
				block[i] = 0xff
			}
		}
		block[0] = byte(section)
		block[1] = byte(sequence<<4 | channel&1<<3 | (1-channel>>1)<<2 | 3)
		block[2] = byte(number)
		return block[3:]
	}
	control := c.controlPacks(isTopFirst)
	for channel := firstChannel; channel < firstChannel+p.Channels; channel++ {
		for sequence := range p.Segments {
			c.writeHeader(next(sectionHeader, channel, sequence, 0))
			for number := range 2 {
				c.writeSubcode(next(sectionSubcode, channel, sequence, number), sequence < p.Segments/2)
			}
			for number := range controlCount - 3 {
				block := next(sectionExtra, channel, sequence, number)
				copy(block, control)
				copy(block[9*packSize:], control)
			}
			for number := range videoBlocks {
				if number%audioGroup == 0 {
					next(sectionAudio, channel, sequence, number/audioGroup)
				}
				next(sectionVideo, channel, sequence, number)
			}
		}
	}
}

// packSize is the size of a pack, which is a small group of related information.
const packSize = 5

// writeHeader writes the header of a sequence.
//
// Parameters:
//   - to: the block without its identification.
func (c *coder) writeHeader(to []byte) {
	const header525, header625 = 0x3f, 0xbf
	application := byte(1) // The standard that describes the tracks.
	if c.profile.Format == avutil.PixelFormatYUV420P {
		application = 0
	}
	kind := byte(header525)
	if c.profile.Second {
		kind = header625
	}
	const reserved = 0x0f << 3
	copy(to, []byte{kind, 0xf8 | application, reserved | application, reserved | application, reserved | application})
}

// writeSubcode writes the identifications of the subcode. The subcode itself has no information.
//
// Parameters:
//   - to: the block without its identification.
//   - isFirstHalf: true for the first half of the sequences.
func (c *coder) writeSubcode(to []byte, isFirstHalf bool) {
	const count, size = 6, 8
	first := byte(0x0f)
	if isFirstHalf {
		first |= 0x80
	}
	for i := range count {
		to[i*size], to[i*size+1] = first, 0xf0|byte(i)
	}
}

// controlPacks returns the packs that describe the video.
//
// Parameters:
//   - isTopFirst: true if the top field is the first one.
func (c *coder) controlPacks(isTopFirst bool) []byte {
	const (
		videoSource, videoControl = 0x60, 0x61
		firstField                = 0x40
		wide                      = 2
	)
	p := c.profile
	system, shape, field := byte(0), byte(0), byte(0)
	if p.Second {
		system = 1 << 5
	}
	if c.isWide {
		shape = wide
	}
	if p.Height == 720 || (p.Height > 720) == isTopFirst {
		field = firstField
	}
	return []byte{
		videoSource, 0xff, 0xff, 0xc0 | system | p.Type, 0xff,
		videoControl, 0x3f, 0xc8 | shape, 0xbc | field, 0xff,
	}
}
