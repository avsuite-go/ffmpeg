// The H.264 decoder of a graphics card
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

// Ported to Go from libavcodec/vulkan_h264.c in FFmpeg 9.1.

package vulkancodec

import (
	"fmt"
	"slices"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/h264"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/vulkan"
)

// h264Engine is the [h264.Engine] for a graphics card.
type h264Engine struct {
	*card
	format h264Format

	images []*vulkan.Image // The references of the last picture. It keeps its memory for the next one.
}

// h264Format contains the properties of a stream that need a new session after a change.
type h264Format struct {
	contents                  avutil.PixelFormat
	profile, level            uint8
	width, height, references int
	progressive               bool
}

// openH264 is the [opener] for H.264.
//
// Parameters:
//   - stream: the format of the stream.
//   - options: the options of the usual decoder.
//   - c: the card.
func openH264(stream *avcodec.Parameters, options *avutil.Options, c *card) (avcodec.Decoder, error) {
	d, err := h264.NewEngineDecoder(stream, options, &h264Engine{card: c})
	if err != nil {
		c.Close()
	}
	return d, err
}

// h264Profiles contains the profiles that Vulkan has.
var h264Profiles = []vk.StdVideoH264ProfileIdc{
	vk.StdVideoH264ProfileIdcBaseline, vk.StdVideoH264ProfileIdcMain, vk.StdVideoH264ProfileIdcHigh, vk.StdVideoH264ProfileIdcHigh444Predictive,
}

// h264Levels gives the levels in the order of the constants of Vulkan.
var h264Levels = []uint8{10, 11, 12, 13, 20, 21, 22, 30, 31, 32, 40, 41, 42, 50, 51, 52, 60, 61, 62}

// h264Level returns the constant for a level.
//
// Parameters:
//   - level: the level in the stream.
func h264Level(level uint8) vk.StdVideoH264LevelIdc {
	return vk.StdVideoH264LevelIdc(levelIndex(h264Levels, int(level)))
}

// Configure implements [h264.Engine].
func (e *h264Engine) Configure(s *h264.SPS, contents avutil.PixelFormat) (*avutil.SurfacePool, error) {
	format := h264Format{contents, s.Profile, s.Level, 16 * s.WidthInBlocks, 16 * s.HeightInBlocks, s.ReferenceFrames, s.FramesOnly}
	if e.pool != nil && format == e.format {
		return e.pool, nil
	}
	profile := &vk.VideoDecodeH264ProfileInfoKHR{
		SType: vk.StructureTypeVideoDecodeH264ProfileInfoKHR, StdProfileIdc: vk.StdVideoH264ProfileIdc(s.Profile),
		PictureLayout: vk.VideoDecodeH264PictureLayoutProgressiveKHR,
	}
	if !slices.Contains(h264Profiles, profile.StdProfileIdc) {
		return nil, fmt.Errorf("the profile %d on a graphics card: %w", s.Profile, avutil.ErrUnsupported)
	}
	if !s.FramesOnly {
		profile.PictureLayout = vk.VideoDecodeH264PictureLayoutInterlacedInterleavedLinesKHR
	}
	limits := &vk.VideoDecodeH264CapabilitiesKHR{SType: vk.StructureTypeVideoDecodeH264CapabilitiesKHR}
	pool, err := e.start(&vulkan.VideoFormat{
		Extension: vulkan.DecodeH264, Operation: vk.VideoCodecOperationDecodeH264KHR, Contents: contents,
		Width: format.width, Height: format.height, References: s.ReferenceFrames,
		Profile: decodeUsage(unsafe.Pointer(profile)), Capabilities: unsafe.Pointer(limits),
	})
	if err != nil {
		return nil, err
	}
	if h264Level(s.Level) > limits.MaxLevelIdc {
		return nil, fmt.Errorf("the level %d on this graphics card: %w", s.Level, avutil.ErrUnsupported)
	}
	e.format = format
	return pool, nil
}

// h264SPS converts a sequence parameter set. The scaling lists are in the picture parameter set, and the driver does not need
// the information for the display.
//
// Parameters:
//   - s: the parameter set.
func h264SPS(s *h264.SPS) *vk.StdVideoH264SequenceParameterSet {
	rows := s.HeightInBlocks
	if !s.FramesOnly {
		rows /= 2
	}
	p := &vk.StdVideoH264SequenceParameterSet{
		ProfileIdc: vk.StdVideoH264ProfileIdc(s.Profile), LevelIdc: h264Level(s.Level), SeqParameterSetId: uint8(s.ID),
		ChromaFormatIdc:      vk.StdVideoH264ChromaFormatIdc(s.ChromaFormat),
		BitDepthLumaMinus8:   s.BitDepth - 8,
		BitDepthChromaMinus8: s.BitDepth - 8, Log2MaxFrameNumMinus4: uint8(s.FrameNumberBits - 4),
		PicOrderCntType: vk.StdVideoH264PocType(s.OrderType), MaxNumRefFrames: uint8(s.ReferenceFrames),
		OffsetForNonRefPic: s.OffsetForNonReference, OffsetForTopToBottomField: s.OffsetForBottom,
		NumRefFramesInPicOrderCntCycle: uint8(len(s.OffsetsForReference)), OffsetForRefFrame: vk.First(s.OffsetsForReference),
		PicWidthInMbsMinus1: uint32(s.WidthInBlocks - 1), PicHeightInMapUnitsMinus1: uint32(rows - 1),
	}
	if s.OrderType == 0 {
		p.Log2MaxPicOrderCntLsbMinus4 = uint8(s.OrderBits - 4)
	}
	p.Flags.Bits = flags(
		flag{vk.StdVideoH264SpsFlagsDirect8x8InferenceFlag, s.Direct8x8},
		flag{vk.StdVideoH264SpsFlagsMbAdaptiveFrameFieldFlag, s.AdaptiveFields},
		flag{vk.StdVideoH264SpsFlagsFrameMbsOnlyFlag, s.FramesOnly},
		flag{vk.StdVideoH264SpsFlagsDeltaPicOrderAlwaysZeroFlag, s.OrderDeltaAlwaysZero},
		flag{vk.StdVideoH264SpsFlagsGapsInFrameNumValueAllowedFlag, s.GapsAllowed},
		flag{vk.StdVideoH264SpsFlagsQpprimeYZeroTransformBypassFlag, s.TransformBypass},
	) | uint32(s.Constraints&0x3F) // The first flags are the six constraints.
	return p
}

// h264PPS converts a picture parameter set.
//
// Parameters:
//   - s: the parameter set.
func h264PPS(s *h264.PPS) *vk.StdVideoH264PictureParameterSet {
	lists := s.Scaling.Coded()
	p := &vk.StdVideoH264PictureParameterSet{
		SeqParameterSetId: uint8(s.SPS.ID), PicParameterSetId: uint8(s.ID),
		NumRefIdxL0DefaultActiveMinus1: uint8(s.ReferenceCounts[0] - 1), NumRefIdxL1DefaultActiveMinus1: uint8(s.ReferenceCounts[1] - 1),
		WeightedBipredIdc: vk.StdVideoH264WeightedBipredIdc(s.WeightedBipred),
		PicInitQpMinus26:  int8(s.InitialQP - 26), PicInitQsMinus26: int8(s.InitialQS - 26),
		ChromaQpIndexOffset: int8(s.ChromaOffsets[0]), SecondChromaQpIndexOffset: int8(s.ChromaOffsets[1]),
		ScalingLists: &vk.StdVideoH264ScalingLists{
			ScalingListPresentMask: 1<<(len(lists.Small)+len(lists.Large)) - 1, ScalingList4x4: lists.Small, ScalingList8x8: lists.Large,
		},
	}
	p.Flags.Bits = flags(
		flag{vk.StdVideoH264PpsFlagsTransform8x8ModeFlag, s.Transform8x8},
		flag{vk.StdVideoH264PpsFlagsRedundantPicCntPresentFlag, s.HasRedundantSlices},
		flag{vk.StdVideoH264PpsFlagsConstrainedIntraPredFlag, s.ConstrainedIntra},
		flag{vk.StdVideoH264PpsFlagsDeblockingFilterControlPresentFlag, s.HasDeblocking},
		flag{vk.StdVideoH264PpsFlagsWeightedPredFlag, s.Weighted},
		flag{vk.StdVideoH264PpsFlagsBottomFieldPicOrderInFramePresentFlag, s.HasOrderDelta},
		flag{vk.StdVideoH264PpsFlagsEntropyCodingModeFlag, s.Arithmetic},
		flag{vk.StdVideoH264PpsFlagsPicScalingMatrixPresentFlag, true},
	)
	return p
}

// h264Parameters returns the structure with the parameter sets of a picture.
//
// Parameters:
//   - s: the picture parameter set.
func h264Parameters(s *h264.PPS) unsafe.Pointer {
	return unsafe.Pointer(&vk.VideoDecodeH264SessionParametersCreateInfoKHR{
		SType: vk.StructureTypeVideoDecodeH264SessionParametersCreateInfoKHR, MaxStdSPSCount: 1, MaxStdPPSCount: 1,
		ParametersAddInfo: &vk.VideoDecodeH264SessionParametersAddInfoKHR{
			SType:       vk.StructureTypeVideoDecodeH264SessionParametersAddInfoKHR,
			StdSPSCount: 1, StdSPSs: h264SPS(s.SPS), StdPPSCount: 1, StdPPSs: h264PPS(s),
		},
	})
}

// h264Fields returns the fields of a picture.
//
// Parameters:
//   - f: the picture.
func h264Fields(f *h264.EngineFrame) (set fields) {
	if f.Top {
		set |= topField
	}
	if f.Bottom {
		set |= bottomField
	}
	return set
}

// h264Reference describes a picture in the memory for references.
//
// Parameters:
//   - f: the picture.
//   - s: its place in the memory.
//   - used: the fields that the operation uses.
func h264Reference(f *h264.EngineFrame, s *slot, used fields) vulkan.VideoReference {
	info := &vk.StdVideoDecodeH264ReferenceInfo{FrameNum: uint16(f.Number), PicOrderCnt: f.Orders}
	info.Flags.Bits = flags(
		flag{vk.StdVideoDecodeH264ReferenceInfoFlagsTopFieldFlag, f.Field && used&topField != 0},
		flag{vk.StdVideoDecodeH264ReferenceInfoFlagsBottomFieldFlag, f.Field && used&bottomField != 0},
		flag{vk.StdVideoDecodeH264ReferenceInfoFlagsUsedForLongTermReference, f.Long},
		flag{vk.StdVideoDecodeH264ReferenceInfoFlagsIsNonExisting, f.Missing},
	)
	return vulkan.VideoReference{Image: vulkan.ImageOf(f.Frame), Slot: s.index, Info: unsafe.Pointer(&vk.VideoDecodeH264DpbSlotInfoKHR{
		SType: vk.StructureTypeVideoDecodeH264DpbSlotInfoKHR, StdReferenceInfo: info,
	})}
}

// Decode implements [h264.Engine].
func (e *h264Engine) Decode(p *h264.EnginePicture) error {
	image := vulkan.ImageOf(p.Frame)
	if image == nil {
		return nil // The frame has no memory because of an earlier error.
	}
	parameters, err := e.useParameters(p.PPS, func() unsafe.Pointer { return h264Parameters(p.PPS) })
	if err != nil {
		return err
	}
	e.images = e.images[:0]
	for i := range p.References {
		e.images = append(e.images, vulkan.ImageOf(p.References[i].Frame))
	}
	place := e.slots[image]
	if place == nil || !p.SecondField {
		place = e.takeSlot(image, e.images)
	}
	current := h264Fields(&p.EngineFrame)
	work := &vulkan.VideoPicture{VideoReference: h264Reference(&p.EngineFrame, place, current), Parameters: parameters}
	for i := range p.References {
		// The card cannot use a picture that it did not decode. An image can be in the list two times, because it also replaces
		// the pictures that are not in the stream.
		r, s := &p.References[i], e.slots[e.images[i]]
		if s == nil || h264Fields(r)&s.fields == 0 || len(work.References) == e.session.References ||
			slices.Contains(e.images[:i], e.images[i]) {
			continue
		}
		work.References = append(work.References, h264Reference(r, s, h264Fields(r)&s.fields))
	}

	info := &vk.StdVideoDecodeH264PictureInfo{
		SeqParameterSetId: uint8(p.PPS.SPS.ID), PicParameterSetId: uint8(p.PPS.ID),
		FrameNum: uint16(p.Number), IdrPicId: uint16(p.KeyNumber), PicOrderCnt: p.Orders,
	}
	info.Flags.Bits = flags(
		flag{vk.StdVideoDecodeH264PictureInfoFlagsFieldPicFlag, p.Field},
		flag{vk.StdVideoDecodeH264PictureInfoFlagsIsIntra, p.Intra},
		flag{vk.StdVideoDecodeH264PictureInfoFlagsIdrPicFlag, p.Key},
		flag{vk.StdVideoDecodeH264PictureInfoFlagsBottomFieldFlag, p.Field && p.Bottom},
		flag{vk.StdVideoDecodeH264PictureInfoFlagsIsReference, p.IsReference},
		flag{vk.StdVideoDecodeH264PictureInfoFlagsComplementaryFieldPair, p.Field && !p.SecondField},
	)
	parts, offsets := e.join(p.Slices)
	work.Parts = parts
	work.Info = unsafe.Pointer(&vk.VideoDecodeH264PictureInfoKHR{
		SType: vk.StructureTypeVideoDecodeH264PictureInfoKHR, StdPictureInfo: info, SliceCount: uint32(len(offsets)), SliceOffsets: vk.First(offsets),
	})
	if err := e.session.Decode(work); err != nil {
		return err
	}
	place.fields |= current
	return nil
}
