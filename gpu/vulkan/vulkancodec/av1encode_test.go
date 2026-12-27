// Tests of the AV1 encoder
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
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/av1"
	"github.com/avsuite-go/ffmpeg/avcodec/cbs"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/vulkan"
	"github.com/avsuite-go/ffmpeg/internal/gop"
)

// newAV1Test makes an encoder that has no card.
//
// Parameters:
//   - t: the current test.
//   - choice: the groups of pictures.
func newAV1Test(t *testing.T, choice gop.Choice) *av1Encoder {
	t.Helper()
	e := &av1Encoder{units: allAV1Units, quantizers: quantizers{100, 120, 140}}
	e.limits.MaxSingleReferenceCount, e.limits.SingleReferenceNameMask = 1, 0x7F
	e.limits.MaxUnidirectionalCompoundReferenceCount, e.limits.UnidirectionalCompoundReferenceNameMask = 2, 0x9
	e.limits.MaxBidirectionalCompoundReferenceCount, e.limits.BidirectionalCompoundReferenceNameMask = 2, 0x11
	s := gop.NewStructure(e.groupLimits(), choice)
	e.encoder = newTestEncoder(t, avcodec.AV1, s)
	e.encoder.format = e
	e.setSequence(0, -1, false)
	return e
}

// TestAV1Order makes sure that a decoder has the correct references and shows all pictures in the correct order.
func TestAV1Order(t *testing.T) {
	for _, choice := range groupChoices {
		e := newAV1Test(t, choice)
		reader, err := cbs.NewStream(avcodec.AV1)
		if err != nil {
			t.Fatal(err)
		}
		var memory [8]*picture // The pictures that the decoder has.
		next := int64(0)       // The next picture for the display.
		examinePictures(t, e.encoder, func(p *picture, w *vulkan.EncodePicture) {
			p.Data.reference = w.VideoReference
			units, err := reader.Read(w.Header, false)
			if err != nil || (len(units) > 0) != (p.Type == gop.Key) {
				t.Fatalf("%+v: the picture %d has %d headers (%v)", choice, p.Display, len(units), err)
			}
			work := (*vk.VideoEncodeAV1PictureInfoKHR)(w.Info)
			info := work.StdPictureInfo
			wanted := map[*picture]bool{}
			if p.Type != gop.Key {
				for _, r := range append(p.Backward[:len(p.Backward):len(p.Backward)], p.Forward...) {
					wanted[r] = true
				}
				for name, index := range info.RefFrameIdx {
					r := memory[index]
					if r == nil || uint8(r.Data.order) != info.RefOrderHint[index] {
						t.Errorf("%+v: the picture %d has an incorrect reference with the name %d", choice, p.Display, name)
					} else if slot := work.ReferenceNameSlotIndices[name]; slot == int32(index) {
						delete(wanted, r)
					} else if slot >= 0 {
						t.Errorf("%+v: the picture %d uses the slot %d but the number %d for the name %d", choice, p.Display, slot, index, name)
					}
				}
			}
			if len(wanted) > 0 {
				t.Errorf("%+v: the picture %d does not use %d of its references", choice, p.Display, len(wanted))
			}
			for i := range memory {
				if info.RefreshFrameFlags>>i&1 != 0 {
					memory[i] = p
				}
			}
			for i, f := range e.arrange(p, []byte{1}) {
				if f.Display != next || f.dts != f.PTS {
					t.Errorf("%+v: the packet has the picture %d and not the picture %d", choice, f.Display, next)
				}
				if next++; i == 0 {
					continue
				}
				if len(f.data) != 3 || memory[f.data[2]>>4&7] != f.picture {
					t.Errorf("%+v: the decoder does not have the picture %d that it must show", choice, f.Display)
				}
			}
		})
		if next != 100 || len(e.kept) > 0 {
			t.Errorf("%+v: the decoder shows %d pictures", choice, next)
		}
	}
}

// TestAV1Units examines the units that the encoder makes itself.
func TestAV1Units(t *testing.T) {
	e := newAV1Test(t, gop.Choice{Size: 1})
	reader, err := cbs.NewStream(avcodec.AV1)
	if err != nil {
		t.Fatal(err)
	}
	for size := smallestPadding; size < 300; size++ {
		data, err := e.padding(size)
		if err != nil || len(data) != size {
			t.Fatalf("the unit has %d bytes and not %d (%v)", len(data), size, err)
		}
		if units, err := reader.Read(data, false); err != nil || len(units) != 1 || units[0].Type != int(av1.Padding) {
			t.Fatalf("the unit with %d bytes is not correct: %v", size, err)
		}
	}
	number := func(num, den int32) avcodec.SideRational { return avcodec.SideRational{Num: num, Den: den} }
	frame := &avutil.Frame{}
	frame.SideData = avutil.SetFrameData(frame.SideData, avcodec.FrameMasteringDisplay{MasteringDisplay: avcodec.MasteringDisplay{
		Primaries:  [3][2]avcodec.SideRational{{number(1, 2), number(1, 4)}, {number(1, 4), number(1, 2)}, {number(1, 8), number(1, 1)}},
		WhitePoint: [2]avcodec.SideRational{number(1, 2), number(1, 2)}, MinLuminance: number(1, 2), MaxLuminance: number(1000, 1), HasPrimaries: 1, HasLuminance: 1,
	}})
	frame.SideData = avutil.SetFrameData(frame.SideData, avcodec.FrameContentLight{ContentLight: avcodec.ContentLight{Max: 1000, MaxAverage: 400}})
	data, err := e.metadata(&picture{Frame: frame})
	if err != nil {
		t.Fatal(err)
	}
	units, err := reader.Read(data, false)
	if err != nil || len(units) != 2 {
		t.Fatalf("there are %d units (%v)", len(units), err)
	}
	display, light := units[0].Content.(*av1.OBU).Metadata.HDRMDCV, units[1].Content.(*av1.OBU).Metadata.HDRCLL
	want := av1.RawMetadataHDRMDCV{
		PrimaryChromaticityX: [3]int{32768, 16384, 8192}, PrimaryChromaticityY: [3]int{16384, 32768, 65535},
		WhitePointChromaticityX: 32768, WhitePointChromaticityY: 32768, LuminanceMax: 256000, LuminanceMin: 8192,
	}
	if *display != want || light.MaxCll != 1000 || light.MaxFall != 400 {
		t.Errorf("incorrect metadata: %+v, %+v", display, light)
	}
}
