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

package browser

import (
	"fmt"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/av1"
	_ "github.com/avsuite-go/ffmpeg/avcodec/bsf" // For the filters that read the configuration records.
	"github.com/avsuite-go/ffmpeg/avcodec/nal"
	"github.com/avsuite-go/ffmpeg/avformat"
	"github.com/avsuite-go/ffmpeg/avformat/isom"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// streamFormat tells a browser how to decode a stream.
type streamFormat struct {
	codec       string // The name of the codec with its profile and level, such as "avc1.64001f".
	description []byte // The configuration record if the packets do not have start codes, or nil.
	header      []byte // The headers for the start of the first packet if that packet does not have them, or nil.
}

// formatReaders has the function that finds the format for each codec. Its parameters are the stream and the first packet.
var formatReaders = map[avcodec.ID]func(stream avcodec.Parameters, packet []byte) (streamFormat, error){
	avcodec.H264: func(stream avcodec.Parameters, packet []byte) (streamFormat, error) {
		return nalFormat(stream, packet, "h264_mp4toannexb", func(unit []byte) bool { return unit[0]&0x1F == 7 })
	},
	avcodec.HEVC: func(stream avcodec.Parameters, packet []byte) (streamFormat, error) {
		stream.Tag = avformat.MakeTag("hvc1") // The name of the codec depends on this tag.
		return nalFormat(stream, packet, "hevc_mp4toannexb", func(unit []byte) bool { return unit[0]>>1&0x3F == 33 })
	},
	avcodec.VP9: vp9Format,
	avcodec.AV1: av1Format,
}

// findFormat finds the format of a stream. The error is [avutil.ErrUnsupported] if the headers are not sufficient.
//
// Parameters:
//   - stream: the parameters of the stream.
//   - packet: the first packet.
func findFormat(stream *avcodec.Parameters, packet []byte) (streamFormat, error) {
	f, err := formatReaders[stream.ID](*stream, packet)
	if err == nil && f.codec == "" {
		err = fmt.Errorf("the headers do not give the profile")
	}
	if err != nil {
		return f, fmt.Errorf("the format of the %s stream is not known: %w: %w", stream.ID, err, avutil.ErrUnsupported)
	}
	return f, nil
}

// nalFormat is the function of [formatReaders] for H.264 and HEVC.
//
// Parameters:
//   - filter: the name of the bitstream filter that reads a configuration record.
//   - isSequence: tells if a unit is a sequence parameter set.
func nalFormat(stream avcodec.Parameters, packet []byte, filter string, isSequence func(unit []byte) bool) (f streamFormat, err error) {
	if len(stream.Extradata) > 0 && !nal.HasStartCode(stream.Extradata) {
		f.description = stream.Extradata
		converted := avcodec.BitstreamFormat{Parameters: stream}
		if _, err = avcodec.NewBitstreamFilter(filter, &converted, nil); err != nil {
			return f, err
		}
		stream.Extradata = converted.Extradata
	}
	sequence := func(data []byte) []byte {
		for unit := range nal.Units(data) {
			if len(unit) > 0 && isSequence(unit) {
				return nal.AppendLong(nil, unit)
			}
		}
		return nil
	}
	set := sequence(stream.Extradata)
	if f.description == nil {
		if own := sequence(packet); own != nil {
			set = own
		} else {
			f.header = stream.Extradata
		}
	}
	stream.Extradata = set
	f.codec = isom.CodecString(&stream, stream.FrameRate)
	return f, nil
}

// vp9Format is the function of [formatReaders] for VP9.
func vp9Format(stream avcodec.Parameters, packet []byte) (streamFormat, error) {
	if stream.PixelFormat == avutil.PixelNone {
		stream.PixelFormat = avutil.PixelFormatYUV420P // The packet gives the correct format.
	}
	stream.Profile = avcodec.Grade{} // The packet also has the profile.
	features, err := isom.FindVP9Features(&stream, packet, stream.FrameRate)
	if err != nil {
		return streamFormat{}, err
	}
	const lowestLevel = 10
	return streamFormat{codec: fmt.Sprintf("vp09.%02d.%02d.%02d", features.Profile, max(features.Level, lowestLevel), features.BitDepth)}, nil
}

// av1Format is the function of [formatReaders] for AV1.
func av1Format(stream avcodec.Parameters, packet []byte) (f streamFormat, err error) {
	if _, err = av1.FindSequence(packet); err == nil {
		stream.Extradata = packet
	} else {
		const recordSize = 4 // The configuration record has these bytes before the units.
		if f.header = stream.Extradata; len(f.header) > recordSize && f.header[0] == 0x81 {
			f.header = f.header[recordSize:]
		}
	}
	f.codec = isom.CodecString(&stream, stream.FrameRate)
	return f, nil
}
