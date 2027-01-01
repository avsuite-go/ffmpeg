// Conversion of the frames and of their side data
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

package libx265

import (
	"errors"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/dovi"
	"github.com/avsuite-go/ffmpeg/avcodec/sei"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/x265"
)

// These are the types of the messages in the stream.
const (
	messageRegistered   = 4 // The syntax is from an organization with a number.
	messageUnregistered = 5 // Only the sender knows the syntax.
)

// newPicture converts a frame.
//
// Parameters:
//   - frame: the frame.
func (e *encoder) newPicture(frame *avutil.Frame) (*x265.Picture, error) {
	p := &x265.Picture{PTS: frame.PTS, BitDepth: e.format.Component[0].Depth, Opaque: frame.Duration}
	if len(frame.Data) < e.format.Planes() {
		return nil, avutil.ErrInvalidData
	}
	for i := range e.format.Planes() {
		p.Planes[i], p.Strides[i] = frame.Data[i], frame.Linesize[i]
	}
	switch frame.Picture {
	case avutil.PictureI:
		if p.Type = x265.TypeI; e.options.forcedIDR {
			p.Type = x265.TypeIDR
		}
	case avutil.PictureP:
		p.Type = x265.TypeP
	case avutil.PictureB:
		p.Type = x265.TypeB
	}
	e.addMessages(p, frame.SideData)
	if err := e.addRegions(p, frame); err != nil {
		return nil, err
	}
	if e.vision != nil {
		metadata, found := avutil.FindFrameData[*dovi.Metadata](frame.SideData)
		if !found {
			return nil, errors.New("Dolby Vision enabled, but received frame without the metadata")
		}
		rpu, err := e.vision.Write(metadata, false)
		if err != nil {
			return nil, err
		}
		p.DolbyVision = dovi.Pack(rpu, e.profile)
	}
	return p, nil
}

// addMessages adds the captions and the messages with user data.
//
// Parameters:
//   - p: gets the messages.
//   - list: the information of the frame.
func (e *encoder) addMessages(p *x265.Picture, list avutil.FrameDataList) {
	if captions, found := avutil.FindFrameData[avcodec.FrameCaptions](list); found && e.options.captions {
		p.Messages = append(p.Messages, x265.Message{Type: messageRegistered, Data: sei.CaptionMessage(captions.Data)})
	}
	if !e.options.userData {
		return
	}
	for _, data := range list {
		if user, isUserData := data.(avcodec.FrameUserData); isUserData {
			p.Messages = append(p.Messages, x265.Message{Type: messageUnregistered, Data: []byte(user.Data)})
		}
	}
}

// addRegions sets the change of the quantizer for each block if the frame has regions of interest.
//
// Parameters:
//   - p: gets the values.
//   - frame: the frame.
func (e *encoder) addRegions(p *x265.Picture, frame *avutil.Frame) error {
	regions, found := avutil.FindFrameData[*avutil.RegionsOfInterest](frame.SideData)
	if !found {
		return nil
	}
	rate := &e.settings.Rate
	if rate.AQMode == 0 {
		if !e.warned {
			e.warned = true
			e.warnings("Adaptive quantization must be enabled to use ROI encoding, skipping ROI.")
		}
		return nil
	}
	size := 16
	if rate.QuantGroupSize == 8 {
		size = 8
	}
	columns, rows := (frame.Width+size-1)/size, (frame.Height+size-1)/size
	p.QuantizerOffsets = make([]float32, columns*rows)
	limit := float32(51 + 6*(p.BitDepth-8))
	// If two regions have a common part, the first one applies.
	for i := len(regions.Regions) - 1; i >= 0; i-- {
		r := &regions.Regions[i]
		if r.Offset.Den == 0 {
			return errors.New("AVRegionOfInterest.qoffset.den must not be zero.")
		}
		top, bottom := min(rows, r.Top/size), min(rows, (r.Bottom+size-1)/size)
		left, right := min(columns, r.Left/size), min(columns, (r.Right+size-1)/size)
		offset := float32(r.Offset.Num) / float32(r.Offset.Den)
		offset = min(max(float32(offset*limit), -limit), limit)
		for y := top; y < bottom; y++ {
			for x := left; x < right; x++ {
				p.QuantizerOffsets[y*columns+x] = offset
			}
		}
	}
	return nil
}
