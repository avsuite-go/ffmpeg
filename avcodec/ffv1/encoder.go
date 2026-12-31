// Encoder for FFV1 video
// Copyright (c) 2003-2013 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/ffv1enc.c and libavcodec/ffv1.c in FFmpeg 9.1.

package ffv1

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avcodec/rangecoder"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/avutil/crc"
)

func init() {
	picture.RegisterEncoder(avcodec.Descriptor{
		Name: "ffv1", LongName: "FFmpeg video codec #1",
		Options: []string{
			"slicecrc", "coder", "context", "qtable", "remap_mode", "remap_optimizer", "g", "level", "slices", "strict", "flags", "stats", "threads",
		},
	}, avcodec.VideoSupport{
		PixelFormats: []avutil.PixelFormat{
			avutil.PixelFormatYUV420P, avutil.PixelFormatYUVA420P, avutil.PixelFormatYUVA422P, avutil.PixelFormatYUV444P,
			avutil.PixelFormatYUVA444P, avutil.PixelFormatYUV440P, avutil.PixelFormatYUV422P, avutil.PixelFormatYUV411P,
			avutil.PixelFormatYUV410P, avutil.PixelFormatBGR0, avutil.PixelFormatBGRA, avutil.PixelFormatYUV420P16LE,
			avutil.PixelFormatYUV422P16LE, avutil.PixelFormatYUV444P16LE, avutil.PixelFormatYUV444P9LE, avutil.PixelFormatYUV422P9LE,
			avutil.PixelFormatYUV420P9LE, avutil.PixelFormatYUV420P10LE, avutil.PixelFormatYUV422P10LE, avutil.PixelFormatYUV444P10LE,
			avutil.PixelFormatYUV420P12LE, avutil.PixelFormatYUV422P12LE, avutil.PixelFormatYUV444P12LE, avutil.PixelFormatYUVA444P16LE,
			avutil.PixelFormatYUVA422P16LE, avutil.PixelFormatYUVA420P16LE, avutil.PixelFormatYUVA444P12LE, avutil.PixelFormatYUVA422P12LE,
			avutil.PixelFormatYUVA444P10LE, avutil.PixelFormatYUVA422P10LE, avutil.PixelFormatYUVA420P10LE, avutil.PixelFormatYUVA444P9LE,
			avutil.PixelFormatYUVA422P9LE, avutil.PixelFormatYUVA420P9LE, avutil.PixelFormatGRAY16LE, avutil.PixelFormatGRAY8,
			avutil.PixelFormatGBRP9LE, avutil.PixelFormatGBRP10LE, avutil.PixelFormatGBRP12LE, avutil.PixelFormatGBRP14LE,
			avutil.PixelFormatGBRAP14LE, avutil.PixelFormatGBRAP10LE, avutil.PixelFormatGBRAP12LE, avutil.PixelFormatYA8,
			avutil.PixelFormatGRAY10LE, avutil.PixelFormatGRAY12LE, avutil.PixelFormatGRAY14LE, avutil.PixelFormatGBRP16LE,
			avutil.PixelFormatRGB48LE, avutil.PixelFormatGBRAP16LE, avutil.PixelFormatRGBA64LE, avutil.PixelFormatGRAY9LE,
			avutil.PixelFormatYUV420P14LE, avutil.PixelFormatYUV422P14LE, avutil.PixelFormatYUV444P14LE, avutil.PixelFormatYUV440P10LE,
			avutil.PixelFormatYUV440P12LE, avutil.PixelFormatYAF16LE, avutil.PixelFormatGRAYF16LE, avutil.PixelFormatGBRPF16LE,
			avutil.PixelFormatGBRPF32LE, avutil.PixelFormatBAYERRGGB16LE,
		},
		Ranges: []avutil.ColorRange{avutil.RangeLimited},
	}, openEncoder)
}

// encoderSettings contains the properties of a stream and the options.
type encoderSettings struct {
	header
	stream      avcodec.Parameters
	threads     picture.Threads
	flags       avcodec.Flags
	keyDistance int // The number of frames from one key frame to the next.
	level       int // The version from the options. It is negative if the user did not select one.
	sliceCount  int // The number of slices from the options. It is zero if the user did not select it.
	checksums   int // The method of the checksums: 0 for none, or 1 or 2.
	context     int // The number of the context table that all slices use.
	mapping     int // Refer to [area.mapping].
	effort      int // The effort to find small lists of values, from 0 to 5.
	statistics  string
}

// openEncoder makes an encoder.
//
// Parameters:
//   - frames: the format of the frames.
//   - o: the options.
func openEncoder(frames *avcodec.Parameters, o *avutil.Options) (picture.Encoding, error) {
	const unknown = -99 // The level if there is no such option.
	s := &encoderSettings{stream: *frames, threads: picture.ReadThreads(o), flags: avcodec.ReadFlags(o)}
	s.checksums = o.Int("slicecrc", -1, -1, 2)
	coder := o.NamedInt("coder", 0, -2, 2, map[string]int{"rice": 0, "range_def": -2, "range_tab": 2, "ac": 1})
	s.context = o.Int("context", 0, 0, 2)
	qtable := o.NamedInt("qtable", -1, -1, 2, map[string]int{"default": -1, "8bit": 0, "greater8bit": 1})
	s.mapping = o.NamedInt("remap_mode", -1, -1, 2, map[string]int{"auto": -1, "off": 0, "dualrle": 1, "flipdualrle": 2})
	s.effort = o.Int("remap_optimizer", 3, 0, 5)
	s.keyDistance = o.Int("g", 12, math.MinInt32, math.MaxInt32)
	s.level = o.Int("level", unknown, math.MinInt32, math.MaxInt32)
	s.sliceCount = o.Int("slices", 0, 0, math.MaxInt32)
	s.statistics = o.String("stats", "")
	compliance := o.Compliance()
	if o.Err() != nil {
		return picture.Encoding{}, o.Err()
	}

	switch coder {
	case -1:
		return picture.Encoding{}, errors.New("the option coder must be rice, range_def or range_tab")
	case -2:
		s.coder = coderDefault
	case 1, 2:
		s.coder = coderCustom
	}
	version, err := s.setFormat(frames)
	if err != nil {
		return picture.Encoding{}, err
	}
	if version, err = s.selectVersion(version); err != nil {
		return picture.Encoding{}, err
	}
	if (version == 2 || version > 3) && compliance > avutil.ComplianceExperimental {
		return picture.Encoding{}, fmt.Errorf("version %d of FFV1 is experimental. To use it, add the option -strict experimental", version)
	}
	minors := [...]int{3: 4, 4: 10}
	s.version = minor(version, minors[version])
	s.hasChecksum = s.checksums != 0
	if s.checksums == 2 {
		s.firstChecksum = 0x79408c7a
	}
	s.transitions = rangecoder.Default
	if s.coder == coderCustom {
		s.transitions = customTransitions
	}
	s.tables = newContextTables(qtable == -1 && s.depth <= 8 || qtable == 1, s.context)
	if s.statistics != "" && s.flags.Has(avcodec.FlagSecondPass) {
		if err := s.useStatistics(); err != nil {
			return picture.Encoding{}, err
		}
	}
	s.columns, s.rows = 1, 1
	if version > 1 {
		if err := s.selectSlices(); err != nil {
			return picture.Encoding{}, err
		}
		s.stream.Extradata = s.extradata()
	}
	s.stream.BitsPerRawSample = s.depth
	return picture.Encoding{Parameters: s.stream, New: func() picture.Coder { return newEncoder(s) }}, nil
}

// setFormat finds the properties of the samples. It returns the lowest version of FFV1 that has the pixel format.
//
// Parameters:
//   - frames: the format of the frames.
func (s *encoderSettings) setFormat(frames *avcodec.Parameters) (version int, err error) {
	const floating = 4 // The first version with floating-point numbers and with data from an image sensor.
	d := frames.PixelFormat.Descriptor()
	if s.depth = d.Component[0].Depth; s.depth > 8 {
		version = 1
	}
	s.hasChroma, s.hasAlpha = d.Components >= 3, d.Flags&avutil.PixelAlpha != 0
	s.shiftX, s.shiftY = d.ChromaShiftX, d.ChromaShiftY
	s.isFloat = d.Flags&avutil.PixelFloat != 0
	hint := frames.BitsPerRawSample
	switch {
	case d.Flags&avutil.PixelBayer != 0:
		s.colors, s.hasChroma, s.depth, version = colorBayer, true, 16, floating
		if (frames.Width|frames.Height)&1 != 0 {
			return 0, errors.New("the size of a picture from an image sensor must be even")
		}
	case d.Flags&avutil.PixelRGB != 0:
		s.colors = colorRGB
	case s.depth > 8 && !s.isFloat && hint != 0:
		if s.depth = hint; hint <= 8 || hint > 16 {
			return 0, errors.New("the option bits_per_raw_sample is not possible with this pixel format")
		}
	}
	if s.isFloat {
		version = floating
	}
	if s.mapping < 0 {
		if s.mapping = 0; s.isFloat {
			s.mapping = 2
		}
	}
	if s.mapping != 0 && !s.isFloat {
		return 0, errors.New("the option remap_mode is only possible with floating-point numbers")
	} else if s.mapping == 0 && s.depth == 32 {
		return 0, errors.New("samples with 32 bits are not possible with the option -remap_mode off")
	}
	return version, nil
}

// selectVersion returns the version of the stream. It also selects the method of the checksums.
//
// Parameters:
//   - version: the lowest version that has the pixel format.
func (s *encoderSettings) selectVersion(version int) (int, error) {
	const newest, usual, usualSize = 4, 3, 720 * 576
	mostDepth := 8 // The largest number of bits for Golomb-Rice codes.
	if version > usual {
		mostDepth = 16
	}
	if s.coder == coderRice && s.depth > mostDepth && s.mapping == 0 {
		s.coder = coderCustom
	}
	hasPasses := s.flags&(avcodec.FlagFirstPass|avcodec.FlagSecondPass) != 0
	if hasPasses && s.coder == coderRice {
		return 0, errors.New("two passes are not possible with -coder rice. Use -coder range_tab")
	}
	if hasPasses || s.sliceCount > 1 || s.sliceCount == 0 && s.level < 0 && s.stream.Width*s.stream.Height > usualSize {
		version = max(version, 2)
	}
	if s.level <= 0 && version == 2 {
		version = usual
	}
	if s.level < 0 || s.level > newest {
		version = max(version, usual)
	} else if s.level < version {
		return 0, fmt.Errorf("the options need the level %d or more", version)
	} else {
		version = s.level
	}
	if s.checksums < 0 {
		s.checksums = max(version-2, 0)
	}
	if s.checksums > 0 {
		version = max(version, s.checksums+2)
	}
	return version, nil
}

// selectSlices selects the number of slices.
func (s *encoderSettings) selectSlices() error {
	const (
		mostRows, mostSlices = 32, 1024
		smallWidth           = 352
		smallHeight          = 288
		usualSize            = 360 * 288 // The largest size of a slice if the user did not select the number of slices.
		mostBits             = 8 << 24
	)
	width, height := s.stream.Width, s.stream.Height
	shiftX, shiftY := s.shiftX, s.shiftY
	planes := 1
	if s.hasChroma {
		planes = 3
	}
	if s.hasAlpha {
		planes++
	}
	if s.colors == colorBayer {
		shiftX, shiftY = 1, 1
		planes++
	}
	mostColumns, most := -(-width >> shiftX), -(-height >> shiftY)
	first := 1
	if width > smallWidth || height > smallHeight || s.sliceCount == 0 {
		first = min(2, most)
	}
	for rows := first; rows <= min(mostRows, most); rows++ {
		for columns := rows; columns <= min(2*rows, mostColumns); columns++ {
			size := ((width + columns - 1) / columns) * ((height + rows - 1) / rows)
			if size*(s.depth+1)*planes > mostBits {
				continue
			}
			if s.major() < 4 && (isDivided(width, columns, s.shiftX) || isDivided(height, rows, s.shiftY)) {
				continue
			}
			if s.sliceCount == rows*columns && s.sliceCount <= mostSlices || s.sliceCount == 0 && size <= usualSize {
				s.columns, s.rows = columns, rows
				return nil
			}
		}
	}
	return fmt.Errorf("the option slices cannot be %d. Try 4, 6, 9, 12 or 16", s.sliceCount)
}

// isDivided tells if the first pixel of the last slice is in the middle of a chroma sample. Only the newest version prevents this.
//
// Parameters:
//   - size: the size of the picture.
//   - count: the number of slices.
//   - shift: the base-2 logarithm of the chroma subsampling.
func isDivided(size, count, shift int) bool {
	mask := 1<<shift - 1
	return size&mask != 0 && (size-size*(count-1)/count)&mask == 0
}

// encoder compresses pictures. The contexts of the slices stay the same until the next key frame.
type encoder struct {
	*encoderSettings
	slices   []sliceEncoder
	count    int // The number of frames.
	keyCount int // The number of key frames.
}

// newEncoder makes an encoder.
//
// Parameters:
//   - s: the settings.
func newEncoder(s *encoderSettings) *encoder {
	e := &encoder{encoderSettings: s, slices: make([]sliceEncoder, s.columns*s.rows)}
	limit := s.largestPacket() / len(e.slices)
	for i := range e.slices {
		p := &e.slices[i]
		p.header, p.mapping, p.effort, p.limit = &s.header, s.mapping, s.effort, limit
		p.column, p.row = i%s.columns, i/s.columns
		p.setPosition(s.stream.Width, s.stream.Height, p.column, p.row, 1, 1)
		for c := range s.contextPlanes() {
			p.planes[c].setTable(s.context, s.tables[s.context].count)
			p.planes[c].allocate(s.coder == coderRice)
		}
		if s.flags.Has(avcodec.FlagFirstPass) {
			p.statistics = newStatistics(s.tables[s.context].count)
		}
	}
	return e
}

// largestPacket returns the number of bytes that FFmpeg allocates for a packet. If the encoder needs more, it writes all bits of the
// samples.
func (s *encoderSettings) largestPacket() int {
	const (
		reserve     = 16384
		sliceHeader = 800
		listSize    = 70000
		most        = math.MaxInt32 - 96
	)
	slices := s.columns * s.rows
	width, height := s.stream.Width+s.columns, s.stream.Height+s.rows
	size, planes := width*height, 1
	if s.hasAlpha {
		size, planes = 2*size, 2
	}
	if s.hasChroma {
		size, planes = size+-(-width>>s.shiftX)*-(-height>>s.shiftY)*2, planes+2
	}
	if size += slices * sliceHeader; s.major() > 3 {
		size *= s.depth + 1
		if s.mapping != 0 {
			size += slices * listSize * planes
		}
	} else {
		size = (size + slices*2*(s.stream.Width+s.stream.Height)) * 8 * (2*s.depth + 5)
	}
	return min(size>>3+reserve, most)
}

// EncodePicture implements [picture.Coder].
func (e *encoder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	isKey := e.keyDistance == 0 || e.count%e.keyDistance == 0
	e.count++
	for i := range e.slices {
		s := &e.slices[i]
		s.coder.Reset(s.memory)
		if i == 0 {
			state := uint8(rangecoder.Middle)
			if s.coder.Bit(&state, isKey); isKey {
				e.keyCount++
				e.writeKeyHeader(&s.coder)
			}
		}
		if e.coder == coderCustom {
			s.coder.SetTransitions(&e.transitions)
		}
	}
	e.threads.Each(len(e.slices), func(i int) { e.slices[i].encode(f, isKey) })
	for i := range e.slices {
		s := &e.slices[i]
		if s.err != nil {
			return s.err
		}
		start := len(out.Data)
		out.Data = append(out.Data, s.data...)
		if size := len(s.data); i > 0 || e.major() > 2 {
			out.Data = append(out.Data, byte(size>>16), byte(size>>8), byte(size))
		}
		if e.hasChecksum {
			out.Data = append(out.Data, 0)
			out.Data = appendChecksum(out.Data, start, e.firstChecksum)
		}
	}
	out.Dependent = !isKey
	return nil
}

// appendChecksum adds the checksum of some bytes. Refer to [isCorrect].
//
// Parameters:
//   - data: the bytes.
//   - start: the number of bytes at the start that the checksum does not include.
//   - first: the first value of the checksum.
func appendChecksum(data []byte, start int, first uint32) []byte {
	sum := crc.IEEE32.Update(first, data[start:])
	if first != 0 {
		sum ^= 0x9681d88c // Thus the checksum of the data with the checksum is the first value.
	}
	return binary.BigEndian.AppendUint32(data, sum)
}
