// The metadata of Dolby Vision in a video decoder
// Copyright (C) 2021 Jan Ekström
// Copyright (C) 2021-2024 Niklas Haas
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

// Ported to Go from libavcodec/dovi_rpudec.c and libavcodec/hevc/hevcdec.c in FFmpeg 9.1.

package dovi

import "github.com/avsuite-go/ffmpeg/avcodec"

// Tracker reads the RPUs of a video stream for a decoder. It keeps the metadata of the last picture.
type Tracker struct {
	reader *Reader
	last   *Metadata
}

// NewTracker makes a tracker.
//
// Parameters:
//   - stream: the side data of the stream. It can have the configuration.
//   - profile: the profile if the stream has no configuration. The value 0 lets the tracker find it in each RPU.
func NewTracker(stream avcodec.SideDataList, profile uint8) *Tracker {
	t := &Tracker{reader: NewReader(avcodec.DolbyVision{Profile: profile}, func(string) {})}
	t.Configure(stream)
	return t
}

// Configure changes the configuration if the side data has one.
//
// Parameters:
//   - side: the side data of the stream or of a packet.
func (t *Tracker) Configure(side avcodec.SideDataList) {
	if config, ok := avcodec.UnpackSideData[avcodec.DolbyVision](side.Get(avcodec.SideDolbyVision)); ok {
		t.reader.config = config
	}
}

// Read reads an RPU and tells if it is correct. After a damaged RPU, the tracker has no metadata.
//
// Parameters:
//   - rpu: refer to [Reader.Read].
func (t *Tracker) Read(rpu []byte) bool {
	m, err := t.reader.Read(rpu)
	t.last = m
	return err == nil
}

// Last returns the metadata of the last RPU, or nil. Do not change it, because several frames can share it.
func (t *Tracker) Last() *Metadata { return t.last }
