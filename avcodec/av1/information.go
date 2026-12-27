// Information about the colors and other metadata of AV1 video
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

package av1

import (
	"bytes"
	"fmt"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/dovi"
	"github.com/avsuite-go/ffmpeg/avcodec/sei"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// errInformation shows that a unit with metadata is too short.
var errInformation = fmt.Errorf("the metadata of the AV1 stream are too short: %w", avutil.ErrInvalidData)

// dolbyCode is the start of a registered message that contains an RPU of Dolby Vision.
var dolbyCode = append([]byte{dovi.CountryUSA}, dovi.ProviderCode...)

// FrameInformation contains the metadata of a frame.
type FrameInformation struct {
	messages sei.Messages
	forAll   avutil.FrameDataList
	vision   *dovi.Metadata // The metadata of Dolby Vision, or nil.
}

// Attach adds the metadata to a frame.
//
// Parameters:
//   - f: the frame.
func (i *FrameInformation) Attach(f *avutil.Frame) {
	f.SideData = i.forAll
	i.messages.Attach(f)
	if i.vision != nil {
		f.SideData = append(f.SideData, i.vision)
	}
}

// Information collects the metadata of a stream for a decoder.
type Information struct {
	next    FrameInformation // The metadata for the next frame. The part forAll is also for all subsequent frames.
	tracker *dovi.Tracker
}

// NewInformation makes an Information.
//
// Parameters:
//   - stream: the format of the stream.
func NewInformation(stream *avcodec.Parameters) Information {
	return Information{tracker: dovi.NewTracker(stream.SideData, 10)} // The profile 10 is the usual one for AV1.
}

// Take returns the metadata for a frame that the stream shows.
func (i *Information) Take() FrameInformation {
	f := i.next
	i.next = FrameInformation{forAll: f.forAll}
	return f
}

// Forget removes the metadata for all frames. Call it for a new sequence.
func (i *Information) Forget() { i.next.forAll = nil }

// Read reads a unit with metadata.
//
// Parameters:
//   - payload: the unit without its header.
func (i *Information) Read(payload []byte) error {
	r := bitio.NewReader(payload)
	kind := r.LEB128()
	if r.Left() < 0 {
		return errInformation
	}
	switch kind {
	case metadataTypeHDRCLL:
		light := avcodec.ContentLight{Max: r.Bits(16), MaxAverage: r.Bits(16)}
		if r.Flag(); r.Left() < 0 {
			return errInformation
		}
		i.next.forAll = avutil.SetFrameData(i.next.forAll, avcodec.FrameContentLight{ContentLight: light})
	case metadataTypeHDRMDCV:
		position := func() avcodec.SideRational { return avcodec.SideRational{Num: int32(r.Bits(16)), Den: 1 << 16} }
		m := avcodec.MasteringDisplay{HasPrimaries: 1, HasLuminance: 1}
		for i := range m.Primaries {
			m.Primaries[i] = [2]avcodec.SideRational{position(), position()}
		}
		m.WhitePoint = [2]avcodec.SideRational{position(), position()}
		m.MaxLuminance = avcodec.SideRational{Num: int32(r.Bits(32)), Den: 1 << 8}
		m.MinLuminance = avcodec.SideRational{Num: int32(r.Bits(32)), Den: 1 << 14}
		if r.Flag(); r.Left() < 0 {
			return errInformation
		}
		// The list of the user starts with this information.
		others := avutil.RemoveFrameData[avcodec.FrameMasteringDisplay](i.next.forAll)
		i.next.forAll = append(avutil.FrameDataList{avcodec.FrameMasteringDisplay{MasteringDisplay: m}}, others...)
	case metadataTypeITUTT35:
		// A bit with the value 1 is after the message.
		data, ok := bytes.CutSuffix(bytes.TrimRight(payload[r.Position()/8:], "\x00"), []byte{0x80})
		if !ok || len(data) == 0 {
			return nil
		}
		i.next.messages.AddRegistered(data)
		if rpu, ok := bytes.CutPrefix(data, dolbyCode); ok && i.tracker.Read(rpu) {
			i.next.vision = i.tracker.Last()
		}
	}
	return nil
}
