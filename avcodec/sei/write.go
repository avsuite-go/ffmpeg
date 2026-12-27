// Messages for encoders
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

// Ported to Go from libavcodec/atsc_a53.c and libavcodec/utils.c in FFmpeg 9.1.

package sei

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// CaptionMessage makes the contents of a registered message with closed captions of ATSC A/53.
//
// Parameters:
//   - captions: the captions. Each one has three bytes.
func CaptionMessage(captions string) []byte {
	const country, provider, captionType = "\xB5", "\x00\x31", "\x03"
	const captionSize, mostCaptions = 3, 0x1F
	count := byte(len(captions)/captionSize)&mostCaptions | 0x40
	return []byte(country + provider + "GA94" + captionType + string([]byte{count, 0}) + captions + "\xFF")
}

// writeTime writes the syntax elements that a time has in HEVC and in AV1.
//
// Parameters:
//   - w: the writer.
//   - t: the time.
//   - rate: the number of frames in one second.
func writeTime(w *bitio.Writer, t avutil.BinaryTimecode, rate avutil.Rational) {
	drop, hours, minutes, seconds, frame := t.Time(rate)
	w.Bits(5, 0)  // The counting type.
	w.Flag(true)  // The time has all parts.
	w.Flag(false) // The time continues the last one.
	w.Flag(drop)
	w.Bits(9, uint32(frame))
	w.Bits(6, uint32(seconds))
	w.Bits(6, uint32(minutes))
	w.Bits(5, uint32(hours))
}

// TimeCodeMessage makes the contents of a message with time codes for HEVC. It has the size of the message in FFmpeg.
//
// Parameters:
//   - codes: the times of the fields.
//   - rate: the number of frames in one second.
func TimeCodeMessage(codes avcodec.FrameTimecodes, rate avutil.Rational) []byte {
	const messageSize = 16
	w := bitio.NewWriter(make([]byte, messageSize))
	w.Bits(2, uint32(codes.Count))
	for _, t := range codes.Codes[:codes.Count] {
		w.Flag(true) // The message contains this time.
		w.Flag(true) // The unit is a field.
		writeTime(&w, t, rate)
		w.Bits(5, 0) // There is no offset.
	}
	return w.Bytes()[:messageSize] // The other bytes of the buffer are zero.
}

// TimeCodeMetadata makes the contents of a metadata unit with a time code for AV1. The result is nil if there is no time.
//
// Parameters:
//   - codes: the times of the fields. The unit contains only the first one.
//   - rate: the number of frames in one second.
func TimeCodeMetadata(codes avcodec.FrameTimecodes, rate avutil.Rational) []byte {
	if codes.Count == 0 {
		return nil
	}
	w := bitio.NewWriter(nil)
	writeTime(&w, codes.Codes[0], rate)
	w.Bits(5, 1) // The offset has one bit.
	w.Bits(1, 0)
	return w.Bytes()
}
