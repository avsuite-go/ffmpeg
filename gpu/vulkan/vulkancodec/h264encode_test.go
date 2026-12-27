// Tests of the H.264 encoder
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

package vulkancodec

import (
	"slices"
	"testing"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/cbs"
	"github.com/avsuite-go/ffmpeg/avcodec/h264"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/vulkan"
	"github.com/avsuite-go/ffmpeg/internal/gop"
)

// newTestEncoder makes the common part of an encoder that has no card.
//
// Parameters:
//   - t: the current test.
//   - id: the type of video.
//   - s: the structure of the groups of pictures.
func newTestEncoder(t *testing.T, id avcodec.ID, s gop.Structure) *encoder {
	t.Helper()
	pool := &avutil.SurfacePool{SurfaceFormat: avutil.SurfaceFormat{Contents: avutil.PixelFormatNV12}}
	e := &encoder{pool: pool, queue: gop.NewQueue[coded](s), session: &vulkan.EncodeSession{}, driver: &vulkan.Device{Name: "card"}}
	e.session.Slots = s.Kept() + 1
	e.parameters = avcodec.Parameters{Width: 322, Height: 242, FrameRate: avutil.Rational{Num: 25, Den: 1}}
	e.settings.bitRate, e.settings.buffer, e.settings.fullness = 2_000_000, 4_000_000, 3_000_000
	e.settings.mode = rateModes["vbr"]
	var err error
	if e.stream, err = cbs.NewStream(id); err != nil {
		t.Fatal(err)
	}
	return e
}

// examinePictures gives 100 pictures to an encoder, and examines the work for the card and the headers.
//
// Parameters:
//   - t: the current test.
//   - e: the encoder.
//   - check: examines a picture.
func examinePictures(t *testing.T, e *encoder, check func(p *picture, w *vulkan.EncodePicture)) {
	t.Helper()
	const count = 100
	for i := range count {
		e.queue.Add(&avutil.Frame{PTS: int64(i)})
		if i == count-1 {
			e.queue.End()
		}
		for p := e.queue.Next(); p != nil; p = e.queue.Next() {
			w, err := e.prepare(p)
			if err != nil {
				t.Fatal(err)
			}
			check(p, w)
			e.queue.Complete(p)
		}
	}
}

// groupChoices are the groups of pictures for the tests.
var groupChoices = []gop.Choice{
	{Size: 1}, {Size: 300}, {Size: 300, B: 2, Depth: 1}, {Size: 20, B: 3, Depth: 2}, {Size: 30, B: 7, Depth: 3, KeyInterval: 2},
	{Size: 7, B: 2, Depth: 2, KeyInterval: 1, Closed: true},
}

// reorder does the operations on a reference list as a decoder does.
//
// Parameters:
//   - number: the number of the current picture.
//   - usual: the list before the operations.
//   - first: the first operation.
//   - count: the number of operations with the end marker, or zero.
func reorder(number int, usual []*picture, first *vk.StdVideoEncodeH264RefListModEntry, count uint8) []*picture {
	if count == 0 {
		return usual
	}
	var list []*picture
	for _, o := range unsafe.Slice(first, count) {
		switch o.ModificationOfPicNumsIdc {
		case vk.StdVideoH264ModificationOfPicNumsIdcShortTermSubtract:
			number -= int(o.AbsDiffPicNumMinus1) + 1
		case vk.StdVideoH264ModificationOfPicNumsIdcShortTermAdd:
			number += int(o.AbsDiffPicNumMinus1) + 1
		default:
			continue
		}
		list = append(list, usual[slices.IndexFunc(usual, func(r *picture) bool { return r.Data.number == number })])
	}
	return list
}

// TestH264References makes sure that a decoder that obeys the headers has the same references as the encoder.
func TestH264References(t *testing.T) {
	limits := gop.Limits{Backward: 1, Forward: 1, KeepsB: true, IntraNotKey: true}
	for _, choice := range groupChoices {
		s := gop.NewStructure(limits, choice)
		common := newTestEncoder(t, avcodec.H264, s)
		e := &h264Encoder{encoder: common, profile: h264EncoderProfiles["high"], units: allUnits, quantizers: quantizers{26, 26, 26}}
		common.format = e
		e.setSequence(s, s.Kept(), -1)
		e.setPicture(true)
		reader, err := cbs.NewStream(avcodec.H264)
		if err != nil {
			t.Fatal(err)
		}
		var memory []*picture // The references that the decoder has.
		examinePictures(t, common, func(p *picture, w *vulkan.EncodePicture) {
			units, err := reader.Read(w.Header, false)
			if err != nil {
				t.Fatalf("%+v: the headers of the picture %d are not correct: %v", choice, p.Display, err)
			}
			if _, isSequence := units[0].Content.(*h264.RawSPS); isSequence != (p.Type == gop.Key) {
				t.Errorf("%+v: the picture %d has incorrect headers", choice, p.Display)
			}
			info := (*vk.VideoEncodeH264PictureInfoKHR)(w.Info).StdPictureInfo
			if p.Type == gop.Key {
				memory = nil
			} else if p.Type != gop.Intra {
				usual := h264UsualLists(p)
				first := reorder(p.Data.number, usual[0], info.RefLists.RefList0ModOperations, info.RefLists.RefList0ModOpCount)
				second := reorder(p.Data.number, usual[1], info.RefLists.RefList1ModOperations, info.RefLists.RefList1ModOpCount)
				if !slices.Equal(first[:len(p.Backward)], p.Backward) || !slices.Equal(second[:len(p.Forward)], p.Forward) {
					t.Errorf("%+v: the picture %d has incorrect lists", choice, p.Display)
				}
			}
			if !p.IsReference {
				return
			}
			if info.RefLists.RefPicMarkingOpCount > 0 {
				for _, o := range unsafe.Slice(info.RefLists.RefPicMarkingOperations, info.RefLists.RefPicMarkingOpCount-1) {
					number := p.Data.number - int(o.DifferenceOfPicNumsMinus1) - 1
					memory = slices.DeleteFunc(memory, func(r *picture) bool { return r.Data.number == number })
				}
			}
			memory = append(memory, p)
			if len(memory) != len(p.Kept) || len(memory) > e.sps.MaxNumRefFrames && s.Size > 1 {
				t.Errorf("%+v: after the picture %d, the decoder has %d references and the encoder has %d", choice, p.Display, len(memory), len(p.Kept))
			}
		})
	}
}
