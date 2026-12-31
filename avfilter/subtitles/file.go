// Subtitles from a media file
// Copyright (c) 2012 Clément Bœsch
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

// Ported to Go from libavfilter/vf_subtitles.c in FFmpeg 9.1.

package subtitles

import (
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/avformat"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/imagelibs/ass"
)

// fontTypes are the types of the attachments that contain a font.
var fontTypes = []string{
	"font/ttf", "font/otf", "font/sfnt", "font/woff", "font/woff2", "application/font-sfnt", "application/font-woff",
	"application/x-truetype-font", "application/vnd.ms-opentype", "application/x-font-ttf",
}

// newSubtitles makes the filter subtitles. It reads all subtitles of the stream.
func newSubtitles(c *avfilter.Context, o *avutil.Options) (avfilter.Filter, error) {
	r := newRenderer(c, o)
	name, index := o.String("filename", ""), o.Int("stream_index", -1, -1, math.MaxInt32)
	charset, wrap := o.String("charenc", ""), o.AutoBool("wrap_unicode")
	styles := strings.FieldsFunc(o.String("force_style", ""), func(char rune) bool { return char == ',' })
	if name == "" {
		return nil, errors.New("no filename provided")
	}
	file, err := avformat.OpenInput(name, avformat.InputOptions{Warn: func(message string) { c.Log("%s", message) }})
	if err != nil {
		return nil, fmt.Errorf("unable to open %s: %w", name, err)
	}
	defer file.Close()
	stream := findStream(&file.Contents, index)
	if stream == nil {
		return nil, fmt.Errorf("unable to locate subtitle stream in %s", name)
	}
	r.addAttachments(file.Streams)
	r.addFonts()

	descriptor, err := avcodec.FindDecoder(stream.ID)
	if err != nil {
		return nil, err
	}
	if !stream.ID.Has(avcodec.TextSubtitle) {
		return nil, fmt.Errorf("%w: only text based subtitles are currently supported", avutil.ErrUnsupported)
	}
	parameters := stream.Parameters
	options := avutil.NewOptions(map[string]string{"sub_charenc": charset})
	decoder, err := avcodec.OpenDecoder(descriptor, &parameters, stream.TimeBase, options)
	if err != nil {
		return nil, fmt.Errorf("decoder %s: %w", descriptor.Name, err)
	}
	defer avcodec.Close(decoder)

	track := ass.NewTrack(parameters.SubtitleHeader, styles)
	track.WrapUnicode = wrap == 1 || wrap == -1 && stream.ID != "ass"
	r.setTrack(track)
	return r, r.readEvents(file, stream, decoder)
}

// findStream returns a stream with subtitles, or nil if there is none.
//
// Parameters:
//   - contents: the streams of the file.
//   - index: the number of the stream in a list of all subtitle streams. The value -1 selects the best stream.
func findStream(contents *avformat.Contents, index int) *avformat.Stream {
	if index < 0 {
		return contents.BestStream(avcodec.Subtitle, -1)
	}
	for _, s := range contents.Streams {
		if s.Type != avcodec.Subtitle {
			continue
		}
		if index == 0 {
			return s
		}
		index--
	}
	return nil
}

// addAttachments gives the fonts in a file to the engine.
//
// Parameters:
//   - streams: the streams of the file.
func (r *renderer) addAttachments(streams []*avformat.Stream) {
	for _, s := range streams {
		kind, _ := s.Metadata.GetExact("mimetype")
		isFont := slices.ContainsFunc(fontTypes, func(name string) bool { return strings.EqualFold(name, kind) })
		if s.Type != avcodec.Attachment || !isFont {
			continue
		}
		if _, ok := s.Metadata.GetExact("filename"); !ok {
			r.context.Log("Font attachment has no filename, ignored.")
			continue
		}
		r.engine.AddFile(s.Extradata)
	}
}

// readEvents adds all subtitles of a stream to the track. It ignores a packet that the decoder cannot read. As in FFmpeg, an error
// in the file ends it.
//
// Parameters:
//   - file: the file.
//   - stream: the stream.
//   - decoder: the decoder of the stream.
func (r *renderer) readEvents(file *avformat.Input, stream *avformat.Stream, decoder avcodec.Decoder) error {
	add := func(frame *avutil.Frame) error {
		start := avutil.RescaleTime(frame.PTS, avutil.Microseconds, avutil.Rational{Num: 1, Den: 1000})
		for _, region := range frame.Subtitle.Regions {
			r.track.AddEvent(region.Event, start, int64(frame.Subtitle.End))
		}
		return nil
	}
	for _, s := range file.Streams {
		if s != stream {
			s.Discard = avcodec.DiscardAll
		}
	}
	for {
		var packet avcodec.Packet
		if err := file.ReadPacket(&packet); err != nil {
			if err != io.EOF {
				r.context.Log("The end of the subtitles is missing: %v", err)
			}
			return nil
		}
		if packet.Stream == stream.Index {
			if err := decoder.Decode(&packet, add); err != nil {
				r.context.Log("Error decoding: %v (ignored)", err)
			}
		}
		packet.Release()
	}
}
