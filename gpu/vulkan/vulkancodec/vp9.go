// The VP9 decoder of a graphics card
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

// Ported to Go from libavcodec/vulkan_vp9.c in FFmpeg 9.1.

package vulkancodec

import (
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/vp9"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/vulkan"
)

// vp9Engine is the [vp9.Engine] for a graphics card.
type vp9Engine struct {
	*card
	profile  int
	contents avutil.PixelFormat
}

// openVP9 is the [opener] for VP9.
//
// Parameters:
//   - stream: the format of the stream.
//   - options: the options of the usual decoder.
//   - c: the card.
func openVP9(stream *avcodec.Parameters, options *avutil.Options, c *card) (avcodec.Decoder, error) {
	return vp9.NewEngineDecoder(stream, options, &vp9Engine{card: c})
}

// Configure implements [vp9.Engine].
func (e *vp9Engine) Configure(f vp9.EngineFormat, contents avutil.PixelFormat) (*avutil.SurfacePool, error) {
	profile := &vk.VideoDecodeVP9ProfileInfoKHR{
		SType: vk.StructureTypeVideoDecodeVP9ProfileInfoKHR, StdProfile: vk.StdVideoVP9Profile(f.Profile),
	}
	format := &vulkan.VideoFormat{
		Extension: vulkan.DecodeVP9, Operation: vk.VideoCodecOperationDecodeVP9KHR, Contents: contents,
		Width: f.Width, Height: f.Height, References: vk.MaxVideoVP9ReferencesPerFrameKHR, Kept: len(vp9.EnginePicture{}.References),
		Profile:      decodeUsage(unsafe.Pointer(profile)),
		Capabilities: unsafe.Pointer(&vk.VideoDecodeVP9CapabilitiesKHR{SType: vk.StructureTypeVideoDecodeVP9CapabilitiesKHR}),
	}
	if f.Profile != e.profile || contents != e.contents {
		e.stop()
		e.profile, e.contents = f.Profile, contents
	}
	return e.resize(format, f.Width, f.Height)
}

// vp9Filters gives the filters of Vulkan for the numbers in the stream.
var vp9Filters = [4]vk.StdVideoVP9InterpolationFilter{
	vk.StdVideoVP9InterpolationFilterEighttapSmooth, vk.StdVideoVP9InterpolationFilterEighttap,
	vk.StdVideoVP9InterpolationFilterEighttapSharp, vk.StdVideoVP9InterpolationFilterBilinear,
}

// vp9Color converts the elements for the samples.
//
// Parameters:
//   - p: the picture.
func vp9Color(p *vp9.EnginePicture) *vk.StdVideoVP9ColorConfig {
	h, info := p.Header, p.Format.Contents.Descriptor()
	c := &vk.StdVideoVP9ColorConfig{
		BitDepth: uint8(info.Component[0].Depth), SubsamplingX: uint8(info.ChromaShiftX), SubsamplingY: uint8(info.ChromaShiftY),
		ColorSpace: vk.StdVideoVP9ColorSpace(h.ColorSpace),
	}
	c.Flags.Bits = flags(flag{vk.StdVideoVP9ColorConfigFlagsColorRange, h.ColorRange})
	return c
}

// vp9LoopFilter converts the elements for the loop filter.
//
// Parameters:
//   - p: the picture.
func vp9LoopFilter(p *vp9.EnginePicture) *vk.StdVideoVP9LoopFilter {
	h := p.Header
	f := &vk.StdVideoVP9LoopFilter{LoopFilterLevel: uint8(h.LoopFilterLevel), LoopFilterSharpness: uint8(h.LoopFilterSharpness)}
	f.Flags.Bits = flags(
		flag{vk.StdVideoVP9LoopFilterFlagsLoopFilterDeltaEnabled, h.LoopFilterDeltaEnabled},
		flag{vk.StdVideoVP9LoopFilterFlagsLoopFilterDeltaUpdate, h.LoopFilterDeltaUpdate},
	)
	for i, delta := range p.ReferenceDeltas {
		f.LoopFilterRefDeltas[i] = int8(delta)
		f.UpdateRefDelta |= uint8(vk.Bool(h.RefDeltas[i].Update) << i)
	}
	for i, delta := range p.ModeDeltas {
		f.LoopFilterModeDeltas[i] = int8(delta)
		f.UpdateModeDelta |= uint8(vk.Bool(h.ModeDeltas[i].Update) << i)
	}
	return f
}

// vp9Segmentation converts the elements for the segments.
//
// Parameters:
//   - p: the picture.
func vp9Segmentation(p *vp9.EnginePicture) *vk.StdVideoVP9Segmentation {
	h := p.Header
	s := &vk.StdVideoVP9Segmentation{SegmentationTreeProbs: p.MapTree, SegmentationPredProb: p.MapPredictions}
	s.Flags.Bits = flags(
		flag{vk.StdVideoVP9SegmentationFlagsSegmentationUpdateMap, h.SegmentationUpdateMap},
		flag{vk.StdVideoVP9SegmentationFlagsSegmentationTemporalUpdate, h.SegmentationTemporalUpdate},
		flag{vk.StdVideoVP9SegmentationFlagsSegmentationUpdateData, h.SegmentationUpdateData},
		flag{vk.StdVideoVP9SegmentationFlagsSegmentationAbsOrDeltaUpdate, p.Absolute},
	)
	for i, segment := range p.Segments {
		for j, enabled := range segment.Enabled {
			if enabled {
				s.FeatureEnabled[i] |= 1 << j
				s.FeatureData[i][j] = int16(segment.Values[j])
			}
		}
	}
	return s
}

// vp9Info converts the header of a picture.
//
// Parameters:
//   - p: the picture.
func vp9Info(p *vp9.EnginePicture) *vk.StdVideoDecodeVP9PictureInfo {
	h := p.Header
	info := &vk.StdVideoDecodeVP9PictureInfo{
		Profile: vk.StdVideoVP9Profile(p.Format.Profile), FrameType: vk.StdVideoVP9FrameType(vk.Bool(h.IsInter)),
		FrameContextIdx: uint8(h.FrameContextIdx), ResetFrameContext: uint8(h.ResetFrameContext),
		RefreshFrameFlags: uint8(h.RefreshFrameFlags), InterpolationFilter: vp9Filters[h.RawInterpolationFilterType],
		BaseQIdx: uint8(h.BaseQIdx), DeltaQYDc: int8(h.DeltaQYDC), DeltaQUvDc: int8(h.DeltaQUVDC), DeltaQUvAc: int8(h.DeltaQUVAC),
		TileColsLog2: uint8(h.TileColsLog2), TileRowsLog2: uint8(h.TileRowsLog2),
		ColorConfig: vp9Color(p), LoopFilter: vp9LoopFilter(p), Segmentation: vp9Segmentation(p),
	}
	if h.IsFilterSwitchable {
		info.InterpolationFilter = vk.StdVideoVP9InterpolationFilterSwitchable
	}
	for i, opposite := range h.RefFrameSignBias {
		info.RefFrameSignBiasMask |= uint8(vk.Bool(opposite) << i)
	}
	info.Flags.Bits = flags(
		flag{vk.StdVideoDecodeVP9PictureInfoFlagsErrorResilientMode, h.ErrorResilientMode},
		flag{vk.StdVideoDecodeVP9PictureInfoFlagsIntraOnly, h.IntraOnly},
		flag{vk.StdVideoDecodeVP9PictureInfoFlagsAllowHighPrecisionMv, h.AllowHighPrecisionMV},
		flag{vk.StdVideoDecodeVP9PictureInfoFlagsRefreshFrameContext, h.RefreshFrameContext},
		flag{vk.StdVideoDecodeVP9PictureInfoFlagsFrameParallelDecodingMode, h.FrameParallelDecodingMode},
		flag{vk.StdVideoDecodeVP9PictureInfoFlagsSegmentationEnabled, h.SegmentationEnabled},
		flag{vk.StdVideoDecodeVP9PictureInfoFlagsShowFrame, h.ShowFrame},
		flag{vk.StdVideoDecodeVP9PictureInfoFlagsUsePrevFrameMvs, p.UsesLastVectors},
	)
	return info
}

// Decode implements [vp9.Engine].
func (e *vp9Engine) Decode(p *vp9.EnginePicture) error {
	image := vulkan.ImageOf(p.Frame)
	if image == nil {
		return nil // The frame has no memory because of an earlier error.
	}
	place := e.takeSlot(image, imagesOf(p.References[:]))
	h := p.Header
	info := &vk.VideoDecodeVP9PictureInfoKHR{
		SType: vk.StructureTypeVideoDecodeVP9PictureInfoKHR, StdPictureInfo: vp9Info(p),
		CompressedHeaderOffset: uint32(p.HeaderSize), TilesOffset: uint32(p.HeaderSize + h.HeaderSizeInBytes),
	}
	work := &vulkan.VideoPicture{VideoReference: sizedReference(p.Frame, place, nil), Parts: [][]byte{p.Data}, Info: unsafe.Pointer(info)}
	for i, index := range h.RefFrameIdx {
		info.ReferenceNameSlotIndices[i] = -1
		if !h.IsInter || h.IntraOnly {
			continue
		}
		s, err := e.addReference(work, p.References[index], nil)
		if err != nil {
			return err
		}
		info.ReferenceNameSlotIndices[i] = int32(s.index)
	}
	return e.session.Decode(work)
}
