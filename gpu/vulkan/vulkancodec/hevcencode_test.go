// Tests of the HEVC encoder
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

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/cbs"
	"github.com/avsuite-go/ffmpeg/avcodec/hevc"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/vulkan"
	"github.com/avsuite-go/ffmpeg/internal/gop"
)

// newHEVCTest makes an encoder that has no card.
//
// Parameters:
//   - t: the current test.
//   - s: the structure of the groups of pictures.
func newHEVCTest(t *testing.T, s gop.Structure) *hevcEncoder {
	t.Helper()
	e := &hevcEncoder{encoder: newTestEncoder(t, avcodec.HEVC, s), units: allHEVCUnits, quantizers: quantizers{26, 26, 26}}
	e.encoder.format = e
	e.limits.CtbSizes, e.limits.TransformBlockSizes = vk.VideoEncodeH265CtbSize32KHR, 0xF
	e.setSequence(s, hevcMain, -1, false)
	e.setPicture()
	return e
}

// TestHEVCReferences makes sure that a decoder that obeys the headers has the same references as the encoder.
func TestHEVCReferences(t *testing.T) {
	limits := gop.Limits{Backward: 1, Forward: 1, KeepsB: true, IntraNotKey: true}
	for _, choice := range groupChoices {
		s := gop.NewStructure(limits, choice)
		e := newHEVCTest(t, s)
		reader, err := cbs.NewStream(avcodec.HEVC)
		if err != nil {
			t.Fatal(err)
		}
		var memory []*picture // The pictures that the decoder has.
		examinePictures(t, e.encoder, func(p *picture, w *vulkan.EncodePicture) {
			if len(w.Header) > 0 {
				units, err := reader.Read(w.Header, false)
				if err != nil {
					t.Fatalf("%+v: the headers of the picture %d are not correct: %v", choice, p.Display, err)
				}
				if sps, ok := units[1].Content.(*hevc.RawSPS); !ok || sps.PicWidthInLumaSamples != 336 || sps.ConformanceWindow.RightOffset != 7 {
					t.Errorf("%+v: the picture %d has an incorrect sequence parameter set", choice, p.Display)
				}
			}
			info := (*vk.VideoEncodeH265PictureInfoKHR)(w.Info).StdPictureInfo
			set, order := info.ShortTermRefPicSet, info.PicOrderCntVal
			if p.Type == gop.Key {
				memory = nil
			}
			// A decoder keeps only the pictures of the set.
			var kept, earlier, later []*picture
			find := func(order int32, used uint16) *picture {
				i := slices.IndexFunc(memory, func(r *picture) bool { return r.Data.order == order })
				if i < 0 {
					t.Fatalf("%+v: the picture %d needs the picture with the order %d, which the decoder does not have", choice, p.Display, order)
				}
				kept = append(kept, memory[i])
				if used == 0 {
					return nil
				}
				return memory[i]
			}
			position := order
			for i, step := range set.DeltaPocS0Minus1[:set.NumNegativePics] {
				position -= int32(step) + 1
				if r := find(position, set.UsedByCurrPicS0Flag>>i&1); r != nil {
					earlier = append(earlier, r)
				}
			}
			position = order
			for i, step := range set.DeltaPocS1Minus1[:set.NumPositivePics] {
				position += int32(step) + 1
				if r := find(position, set.UsedByCurrPicS1Flag>>i&1); r != nil {
					later = append(later, r)
				}
			}
			if !slices.Equal(earlier, p.Backward) || !slices.Equal(later, p.Forward) {
				t.Errorf("%+v: the picture %d has incorrect lists", choice, p.Display)
			}
			if most := e.sps.Ordering.SubLayers[0].MaxDecPicBufferingMinus1; len(kept) > most {
				t.Errorf("%+v: the picture %d needs %d pictures, but the largest number is %d", choice, p.Display, len(kept), most)
			}
			memory = append(kept, p)
		})
	}
}

// TestHEVCMessages examines the messages with the properties of the display and the light level.
func TestHEVCMessages(t *testing.T) {
	e := newHEVCTest(t, gop.Structure{Size: 1, KeyPeriod: 1})
	number := func(num, den int32) avcodec.SideRational { return avcodec.SideRational{Num: num, Den: den} }
	display := avcodec.MasteringDisplay{
		Primaries:  [3][2]avcodec.SideRational{{number(68, 100), number(32, 100)}, {number(265, 1000), number(69, 100)}, {number(15, 100), number(6, 100)}},
		WhitePoint: [2]avcodec.SideRational{number(3127, 10000), number(329, 1000)}, MinLuminance: number(1, 200), MaxLuminance: number(1000, 1),
		HasPrimaries: 1, HasLuminance: 1,
	}
	frame := &avutil.Frame{}
	frame.SideData = avutil.SetFrameData(frame.SideData, avcodec.FrameMasteringDisplay{MasteringDisplay: display})
	frame.SideData = avutil.SetFrameData(frame.SideData, avcodec.FrameContentLight{ContentLight: avcodec.ContentLight{Max: 1000, MaxAverage: 400}})
	message := masteringMessage(&display)
	if message.DisplayPrimariesX != [3]int{13250, 7500, 34000} || message.DisplayPrimariesY != [3]int{34500, 3000, 16000} ||
		message.WhitePointX != 15635 || message.WhitePointY != 16450 || message.MaxDisplayMasteringLuminance != 10_000_000 || message.MinDisplayMasteringLuminance != 50 {
		t.Errorf("incorrect message: %+v", message)
	}
	if messages := e.messages(&picture{Frame: frame}); len(messages) != 2 {
		t.Errorf("there are %d messages", len(messages))
	}
}

// TestPadding makes sure that the units without contents have the correct size.
func TestPadding(t *testing.T) {
	s := gop.Structure{Size: 1, KeyPeriod: 1}
	for id, f := range map[avcodec.ID]format{
		avcodec.H264: &h264Encoder{encoder: newTestEncoder(t, avcodec.H264, s)}, avcodec.HEVC: newHEVCTest(t, s),
	} {
		for size := smallestPadding; size < 40; size++ {
			if data, err := f.padding(size); err != nil || len(data) != size {
				t.Errorf("type %v: the unit has %d bytes and not %d (%v)", id, len(data), size, err)
			}
		}
	}
}
