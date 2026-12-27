// The AV1 decoder of a graphics card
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

// Ported to Go from libavcodec/vulkan_av1.c in FFmpeg 9.1.

package vulkancodec

import (
	"fmt"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/av1"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/vulkan"
)

// av1Engine is the [av1.Engine] for a graphics card.
type av1Engine struct {
	*card
	format av1Format
}

// av1Format contains the properties of a stream that need a new session after a change.
type av1Format struct {
	profile  int
	contents avutil.PixelFormat
	grain    bool
}

// openAV1 is the [opener] for AV1.
//
// Parameters:
//   - stream: the format of the stream.
//   - options: the options of the usual decoder.
//   - c: the card.
func openAV1(stream *avcodec.Parameters, options *avutil.Options, c *card) (avcodec.Decoder, error) {
	return av1.NewEngineDecoder(stream, options, &av1Engine{card: c})
}

// Configure implements [av1.Engine].
func (e *av1Engine) Configure(f av1.EngineFormat, contents avutil.PixelFormat) (*avutil.SurfacePool, error) {
	s := f.Sequence
	limits := &vk.VideoDecodeAV1CapabilitiesKHR{SType: vk.StructureTypeVideoDecodeAV1CapabilitiesKHR}
	format := &vulkan.VideoFormat{
		Extension: vulkan.DecodeAV1, Operation: vk.VideoCodecOperationDecodeAV1KHR, Contents: contents,
		Width: s.MaxFrameWidthMinus1 + 1, Height: s.MaxFrameHeightMinus1 + 1,
		References: vk.MaxVideoAV1ReferencesPerFrameKHR, Kept: len(av1.EnginePicture{}.References), Separate: f.Grain,
		Profile: decodeUsage(unsafe.Pointer(&vk.VideoDecodeAV1ProfileInfoKHR{
			SType: vk.StructureTypeVideoDecodeAV1ProfileInfoKHR, StdProfile: vk.StdVideoAV1Profile(s.SeqProfile),
			FilmGrainSupport: vk.Bool(f.Grain),
		})),
		Capabilities: unsafe.Pointer(limits),
	}
	if target := (av1Format{s.SeqProfile, contents, f.Grain}); target != e.format {
		e.stop()
		e.format = target
	}
	known := e.pool != nil
	pool, err := e.resize(format, f.Width, f.Height)
	const anyLevel = 31 // The stream has no limits.
	if level := s.SeqLevelIdx[0]; err == nil && !known && level != anyLevel && vk.StdVideoAV1Level(level) > limits.MaxLevel {
		return nil, fmt.Errorf("the level %d.%d on this graphics card: %w", 2+level>>2, level&3, avutil.ErrUnsupported)
	}
	return pool, err
}

// av1Sequence converts a sequence header.
//
// Parameters:
//   - s: the sequence header.
func av1Sequence(s *av1.RawSequenceHeader) *vk.StdVideoAV1SequenceHeader {
	timing := &vk.StdVideoAV1TimingInfo{
		NumUnitsInDisplayTick: uint32(s.TimingInfo.NumUnitsInDisplayTick), TimeScale: uint32(s.TimingInfo.TimeScale),
		NumTicksPerPictureMinus1: uint32(s.TimingInfo.NumTicksPerPictureMinus1),
	}
	timing.Flags.Bits = flags(flag{vk.StdVideoAV1TimingInfoFlagsEqualPictureInterval, s.TimingInfo.EqualPictureInterval})

	c := &s.ColorConfig
	color := &vk.StdVideoAV1ColorConfig{
		BitDepth: 8, SubsamplingX: uint8(vk.Bool(c.SubsamplingX)), SubsamplingY: uint8(vk.Bool(c.SubsamplingY)),
		ColorPrimaries:          vk.StdVideoAV1ColorPrimaries(c.ColorPrimaries),
		TransferCharacteristics: vk.StdVideoAV1TransferCharacteristics(c.TransferCharacteristics),
		MatrixCoefficients:      vk.StdVideoAV1MatrixCoefficients(c.MatrixCoefficients),
		ChromaSamplePosition:    vk.StdVideoAV1ChromaSamplePosition(c.ChromaSamplePosition),
	}
	if c.TwelveBit {
		color.BitDepth = 12
	} else if c.HighBitdepth {
		color.BitDepth = 10
	}
	color.Flags.Bits = flags(
		flag{vk.StdVideoAV1ColorConfigFlagsMonoChrome, c.MonoChrome},
		flag{vk.StdVideoAV1ColorConfigFlagsColorRange, c.ColorRange},
		flag{vk.StdVideoAV1ColorConfigFlagsSeparateUvDeltaQ, c.SeparateUVDeltaQ},
		flag{vk.StdVideoAV1ColorConfigFlagsColorDescriptionPresentFlag, c.ColorDescriptionPresentFlag},
	)

	p := &vk.StdVideoAV1SequenceHeader{
		SeqProfile: vk.StdVideoAV1Profile(s.SeqProfile), FrameWidthBitsMinus1: uint8(s.FrameWidthBitsMinus1),
		FrameHeightBitsMinus1: uint8(s.FrameHeightBitsMinus1), MaxFrameWidthMinus1: uint16(s.MaxFrameWidthMinus1),
		MaxFrameHeightMinus1: uint16(s.MaxFrameHeightMinus1), DeltaFrameIdLengthMinus2: uint8(s.DeltaFrameIDLengthMinus2),
		AdditionalFrameIdLengthMinus1: uint8(s.AdditionalFrameIDLengthMinus1), OrderHintBitsMinus1: uint8(s.OrderHintBitsMinus1),
		SeqForceIntegerMv: uint8(s.SeqForceIntegerMV), SeqForceScreenContentTools: uint8(s.SeqForceScreenContentTools),
		ColorConfig: color, TimingInfo: timing,
	}
	p.Flags.Bits = flags(
		flag{vk.StdVideoAV1SequenceHeaderFlagsStillPicture, s.StillPicture},
		flag{vk.StdVideoAV1SequenceHeaderFlagsReducedStillPictureHeader, s.ReducedStillPictureHeader},
		flag{vk.StdVideoAV1SequenceHeaderFlagsUse128x128Superblock, s.Use128x128Superblock},
		flag{vk.StdVideoAV1SequenceHeaderFlagsEnableFilterIntra, s.EnableFilterIntra},
		flag{vk.StdVideoAV1SequenceHeaderFlagsEnableIntraEdgeFilter, s.EnableIntraEdgeFilter},
		flag{vk.StdVideoAV1SequenceHeaderFlagsEnableInterintraCompound, s.EnableInterintraCompound},
		flag{vk.StdVideoAV1SequenceHeaderFlagsEnableMaskedCompound, s.EnableMaskedCompound},
		flag{vk.StdVideoAV1SequenceHeaderFlagsEnableWarpedMotion, s.EnableWarpedMotion},
		flag{vk.StdVideoAV1SequenceHeaderFlagsEnableDualFilter, s.EnableDualFilter},
		flag{vk.StdVideoAV1SequenceHeaderFlagsEnableOrderHint, s.EnableOrderHint},
		flag{vk.StdVideoAV1SequenceHeaderFlagsEnableJntComp, s.EnableJntComp},
		flag{vk.StdVideoAV1SequenceHeaderFlagsEnableRefFrameMvs, s.EnableRefFrameMVs},
		flag{vk.StdVideoAV1SequenceHeaderFlagsFrameIdNumbersPresentFlag, s.FrameIDNumbersPresentFlag},
		flag{vk.StdVideoAV1SequenceHeaderFlagsEnableSuperres, s.EnableSuperres},
		flag{vk.StdVideoAV1SequenceHeaderFlagsEnableCdef, s.EnableCDEF},
		flag{vk.StdVideoAV1SequenceHeaderFlagsEnableRestoration, s.EnableRestoration},
		flag{vk.StdVideoAV1SequenceHeaderFlagsFilmGrainParamsPresent, s.FilmGrainParamsPresent},
		flag{vk.StdVideoAV1SequenceHeaderFlagsTimingInfoPresentFlag, s.TimingInfoPresentFlag},
		flag{vk.StdVideoAV1SequenceHeaderFlagsInitialDisplayDelayPresentFlag, s.InitialDisplayDelayPresentFlag},
	)
	return p
}

// narrow copies numbers to a list with a different type. The lists can have different lengths.
//
// Parameters:
//   - to: the other list.
//   - from: the numbers.
func narrow[T uint8 | int8 | uint16 | int16 | int32](to []T, from []int) {
	for i := range min(len(to), len(from)) {
		to[i] = T(from[i])
	}
}

// av1Tiles converts the positions of the tiles.
//
// Parameters:
//   - h: the frame header.
//   - s: the sequence header.
func av1Tiles(h *av1.RawFrameHeader, s *av1.RawSequenceHeader) *vk.StdVideoAV1TileInfo {
	shift := 4 // The unit of the positions is 4 samples. A superblock usually has 64 samples.
	if s.Use128x128Superblock {
		shift = 5
	}
	var widths, heights, columns, rows [len(h.WidthInSbsMinus1)]uint16
	narrow(widths[:], h.WidthInSbsMinus1[:])
	narrow(heights[:], h.HeightInSbsMinus1[:])
	narrow(columns[:], h.TileStartColSb[:])
	narrow(rows[:], h.TileStartRowSb[:])
	for i := range columns {
		columns[i] <<= shift
		rows[i] <<= shift
	}
	t := &vk.StdVideoAV1TileInfo{
		TileCols: uint8(h.TileCols), TileRows: uint8(h.TileRows), ContextUpdateTileId: uint16(h.ContextUpdateTileID),
		TileSizeBytesMinus1: uint8(h.TileSizeBytesMinus1), MiColStarts: &columns[0], MiRowStarts: &rows[0],
		WidthInSbsMinus1: &widths[0], HeightInSbsMinus1: &heights[0],
	}
	t.Flags.Bits = flags(flag{vk.StdVideoAV1TileInfoFlagsUniformTileSpacingFlag, h.UniformTileSpacingFlag})
	return t
}

// av1Quantization converts the quantizers.
//
// Parameters:
//   - h: the frame header.
func av1Quantization(h *av1.RawFrameHeader) *vk.StdVideoAV1Quantization {
	q := &vk.StdVideoAV1Quantization{
		BaseQIdx: uint8(h.BaseQIdx), DeltaQYDc: int8(h.DeltaQYDc), DeltaQUDc: int8(h.DeltaQUDc), DeltaQUAc: int8(h.DeltaQUAc),
		DeltaQVDc: int8(h.DeltaQVDc), DeltaQVAc: int8(h.DeltaQVAc), QmY: uint8(h.QmY), QmU: uint8(h.QmU), QmV: uint8(h.QmV),
	}
	q.Flags.Bits = flags(
		flag{vk.StdVideoAV1QuantizationFlagsUsingQmatrix, h.UsingQmatrix},
		flag{vk.StdVideoAV1QuantizationFlagsDiffUvDelta, h.DiffUVDelta},
	)
	return q
}

// av1Segmentation converts the features of the segments.
//
// Parameters:
//   - h: the frame header.
func av1Segmentation(h *av1.RawFrameHeader) *vk.StdVideoAV1Segmentation {
	s := &vk.StdVideoAV1Segmentation{}
	for i := range h.FeatureEnabled {
		for j, enabled := range h.FeatureEnabled[i] {
			s.FeatureEnabled[i] |= uint8(vk.Bool(enabled) << j)
		}
		narrow(s.FeatureData[i][:], h.FeatureValue[i][:])
	}
	return s
}

// av1LoopFilter converts the elements for the filter at the edges of the blocks.
//
// Parameters:
//   - h: the frame header.
func av1LoopFilter(h *av1.RawFrameHeader) *vk.StdVideoAV1LoopFilter {
	f := &vk.StdVideoAV1LoopFilter{LoopFilterSharpness: uint8(h.LoopFilterSharpness)}
	f.Flags.Bits = flags(
		flag{vk.StdVideoAV1LoopFilterFlagsLoopFilterDeltaEnabled, h.LoopFilterDeltaEnabled},
		flag{vk.StdVideoAV1LoopFilterFlagsLoopFilterDeltaUpdate, h.LoopFilterDeltaUpdate},
	)
	narrow(f.LoopFilterLevel[:], h.LoopFilterLevel[:])
	narrow(f.LoopFilterRefDeltas[:], h.LoopFilterRefDeltas[:])
	narrow(f.LoopFilterModeDeltas[:], h.LoopFilterModeDeltas[:])
	for i, update := range h.UpdateRefDelta {
		f.UpdateRefDelta |= uint8(vk.Bool(update) << i)
	}
	for i, update := range h.UpdateModeDelta {
		f.UpdateModeDelta |= uint8(vk.Bool(update) << i)
	}
	return f
}

// av1Directional converts the elements for the directional filter.
//
// Parameters:
//   - h: the frame header.
func av1Directional(h *av1.RawFrameHeader) *vk.StdVideoAV1CDEF {
	c := &vk.StdVideoAV1CDEF{CdefDampingMinus3: uint8(h.CDEFDampingMinus3), CdefBits: uint8(h.CDEFBits)}
	narrow(c.CdefYPriStrength[:], h.CDEFYPriStrength[:])
	narrow(c.CdefYSecStrength[:], h.CDEFYSecStrength[:])
	narrow(c.CdefUvPriStrength[:], h.CDEFUVPriStrength[:])
	narrow(c.CdefUvSecStrength[:], h.CDEFUVSecStrength[:])
	return c
}

// av1RestorationTypes gives the constants for the types of the restoration filter in the stream.
var av1RestorationTypes = [4]vk.StdVideoAV1FrameRestorationType{
	vk.StdVideoAV1FrameRestorationTypeNone, vk.StdVideoAV1FrameRestorationTypeSwitchable,
	vk.StdVideoAV1FrameRestorationTypeWiener, vk.StdVideoAV1FrameRestorationTypeSgrproj,
}

// av1Restoration converts the elements for the restoration filter.
//
// Parameters:
//   - h: the frame header.
func av1Restoration(h *av1.RawFrameHeader) *vk.StdVideoAV1LoopRestoration {
	r := &vk.StdVideoAV1LoopRestoration{}
	for plane, kind := range h.LRType {
		size := 1 + h.LRUnitShift
		if plane > 0 {
			size -= h.LRUVShift
		}
		r.FrameRestorationType[plane], r.LoopRestorationSize[plane] = av1RestorationTypes[kind], uint16(size)
	}
	return r
}

// av1Motion converts the motion of the full picture.
//
// Parameters:
//   - p: the picture.
func av1Motion(p *av1.EnginePicture) *vk.StdVideoAV1GlobalMotion {
	m := &vk.StdVideoAV1GlobalMotion{}
	for i := range p.Motion {
		m.GmType[i] = uint8(p.Motion[i].Type)
		narrow(m.GmParams[i][:], p.Motion[i].Params[:])
	}
	return m
}

// av1Grain converts the film grain.
//
// Parameters:
//   - g: the film grain.
func av1Grain(g *av1.RawFilmGrainParams) *vk.StdVideoAV1FilmGrain {
	f := &vk.StdVideoAV1FilmGrain{
		GrainScalingMinus8: uint8(g.GrainScalingMinus8), ArCoeffLag: uint8(g.ArCoeffLag),
		ArCoeffShiftMinus6: uint8(g.ArCoeffShiftMinus6), GrainScaleShift: uint8(g.GrainScaleShift), GrainSeed: uint16(g.GrainSeed),
		FilmGrainParamsRefIdx: uint8(g.FilmGrainParamsRefIdx),
		NumYPoints:            uint8(g.NumYPoints), NumCbPoints: uint8(g.NumCbPoints), NumCrPoints: uint8(g.NumCrPoints),
		CbMult: uint8(g.CbMult), CbLumaMult: uint8(g.CbLumaMult), CbOffset: uint16(g.CbOffset),
		CrMult: uint8(g.CrMult), CrLumaMult: uint8(g.CrLumaMult), CrOffset: uint16(g.CrOffset),
	}
	f.Flags.Bits = flags(
		flag{vk.StdVideoAV1FilmGrainFlagsChromaScalingFromLuma, g.ChromaScalingFromLuma},
		flag{vk.StdVideoAV1FilmGrainFlagsOverlapFlag, g.OverlapFlag},
		flag{vk.StdVideoAV1FilmGrainFlagsClipToRestrictedRange, g.ClipToRestrictedRange},
		flag{vk.StdVideoAV1FilmGrainFlagsUpdateGrain, g.UpdateGrain},
	)
	narrow(f.PointYValue[:], g.PointYValue[:])
	narrow(f.PointYScaling[:], g.PointYScaling[:])
	narrow(f.PointCbValue[:], g.PointCbValue[:])
	narrow(f.PointCbScaling[:], g.PointCbScaling[:])
	narrow(f.PointCrValue[:], g.PointCrValue[:])
	narrow(f.PointCrScaling[:], g.PointCrScaling[:])
	narrow(f.ArCoeffsYPlus128[:], g.ArCoeffsYPlus128[:])
	narrow(f.ArCoeffsCbPlus128[:], g.ArCoeffsCbPlus128[:])
	narrow(f.ArCoeffsCrPlus128[:], g.ArCoeffsCrPlus128[:])
	return f
}

// av1Info converts the header of a picture.
//
// Parameters:
//   - p: the picture.
func av1Info(p *av1.EnginePicture) *vk.StdVideoDecodeAV1PictureInfo {
	h := p.Header
	isIntra := h.FrameType == int(vk.StdVideoAV1FrameTypeKey) || h.FrameType == int(vk.StdVideoAV1FrameTypeIntraOnly)
	hasGrain := p.Format.Grain && p.Grain != nil
	info := &vk.StdVideoDecodeAV1PictureInfo{
		FrameType: vk.StdVideoAV1FrameType(h.FrameType), CurrentFrameId: uint32(h.CurrentFrameID), OrderHint: uint8(h.OrderHint),
		PrimaryRefFrame: uint8(h.PrimaryRefFrame), RefreshFrameFlags: uint8(h.RefreshFrameFlags),
		InterpolationFilter: vk.StdVideoAV1InterpolationFilter(h.InterpolationFilter), TxMode: vk.StdVideoAV1TxMode(h.TxMode),
		DeltaQRes: uint8(h.DeltaQRes), DeltaLfRes: uint8(h.DeltaLFRes), CodedDenom: uint8(h.CodedDenom),
		TileInfo: av1Tiles(h, p.Format.Sequence), Quantization: av1Quantization(h), Segmentation: av1Segmentation(h),
		LoopFilter: av1LoopFilter(h), CDEF: av1Directional(h), LoopRestoration: av1Restoration(h), GlobalMotion: av1Motion(p),
	}
	narrow(info.SkipModeFrame[:], p.SkipReferences[:])
	narrow(info.OrderHints[:], p.OrderHints[:])
	if hasGrain {
		info.FilmGrain = av1Grain(p.Grain)
	}
	info.Flags.Bits = flags(
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsErrorResilientMode, h.ErrorResilientMode},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsDisableCdfUpdate, h.DisableCDFUpdate},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsUseSuperres, h.UseSuperres},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsRenderAndFrameSizeDifferent, h.RenderAndFrameSizeDifferent},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsAllowScreenContentTools, h.AllowScreenContentTools},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsIsFilterSwitchable, h.IsFilterSwitchable},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsForceIntegerMv, h.ForceIntegerMV || isIntra},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsFrameSizeOverrideFlag, h.FrameSizeOverrideFlag},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsBufferRemovalTimePresentFlag, h.BufferRemovalTimePresentFlag},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsAllowIntrabc, h.AllowIntrabc},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsFrameRefsShortSignaling, h.FrameRefsShortSignaling},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsAllowHighPrecisionMv, h.AllowHighPrecisionMV},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsIsMotionModeSwitchable, h.IsMotionModeSwitchable},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsUseRefFrameMvs, h.UseRefFrameMVs},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsDisableFrameEndUpdateCdf, h.DisableFrameEndUpdateCDF},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsAllowWarpedMotion, h.AllowWarpedMotion},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsReducedTxSet, h.ReducedTxSet},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsReferenceSelect, h.ReferenceSelect},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsSkipModePresent, h.SkipModePresent},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsDeltaQPresent, h.DeltaQPresent},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsDeltaLfPresent, h.DeltaLFPresent},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsDeltaLfMulti, h.DeltaLFMulti},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsSegmentationEnabled, h.SegmentationEnabled},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsSegmentationUpdateMap, h.SegmentationUpdateMap},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsSegmentationTemporalUpdate, h.SegmentationTemporalUpdate},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsSegmentationUpdateData, h.SegmentationUpdateData},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsUsesLr, h.LRType != [3]int{}},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsUsesChromaLr, h.LRType[1] != 0 || h.LRType[2] != 0},
		flag{vk.StdVideoDecodeAV1PictureInfoFlagsApplyGrain, hasGrain},
	)
	return info
}

// av1Reference returns the structure for a picture in the memory for references.
//
// Parameters:
//   - f: the picture.
func av1Reference(f *av1.EngineFrame) unsafe.Pointer {
	h := f.Header
	info := &vk.StdVideoDecodeAV1ReferenceInfo{FrameType: uint8(h.FrameType), OrderHint: uint8(h.OrderHint)}
	info.Flags.Bits = flags(
		flag{vk.StdVideoDecodeAV1ReferenceInfoFlagsDisableFrameEndUpdateCdf, h.DisableFrameEndUpdateCDF},
		flag{vk.StdVideoDecodeAV1ReferenceInfoFlagsSegmentationEnabled, h.SegmentationEnabled},
	)
	for i, backward := range f.Backward {
		info.RefFrameSignBias |= uint8(vk.Bool(backward) << i)
	}
	narrow(info.SavedOrderHints[:], f.OrderHints[:])
	return unsafe.Pointer(&vk.VideoDecodeAV1DpbSlotInfoKHR{
		SType: vk.StructureTypeVideoDecodeAV1DpbSlotInfoKHR, StdReferenceInfo: info,
	})
}

// Decode implements [av1.Engine].
func (e *av1Engine) Decode(p *av1.EnginePicture) error {
	image := vulkan.ImageOf(p.Frame)
	if image == nil {
		return nil // The frame has no memory because of an earlier error.
	}
	s, h := p.Format.Sequence, p.Header
	parameters, err := e.useParameters(s, func() unsafe.Pointer {
		return unsafe.Pointer(&vk.VideoDecodeAV1SessionParametersCreateInfoKHR{
			SType: vk.StructureTypeVideoDecodeAV1SessionParametersCreateInfoKHR, StdSequenceHeader: av1Sequence(s),
		})
	})
	if err != nil {
		return err
	}
	frames := make([]*avutil.Frame, len(p.References))
	for i, r := range p.References {
		if r != nil {
			frames[i] = r.Frame
		}
	}
	place := e.takeSlot(image, imagesOf(frames))
	place.separate = p.Format.Grain && p.Grain != nil

	offsets, sizes := make([]uint32, len(p.Tiles)), make([]uint32, len(p.Tiles))
	position := 0
	for i, tile := range p.Tiles {
		offsets[i], sizes[i] = uint32(position), uint32(len(tile))
		position += len(tile)
	}
	info := &vk.VideoDecodeAV1PictureInfoKHR{
		SType: vk.StructureTypeVideoDecodeAV1PictureInfoKHR, StdPictureInfo: av1Info(p),
		TileCount: uint32(len(p.Tiles)), TileOffsets: vk.First(offsets), TileSizes: vk.First(sizes),
	}
	work := &vulkan.VideoPicture{
		VideoReference: sizedReference(p.Frame, place, av1Reference(p.EngineFrame)), Parameters: parameters, Parts: p.Tiles,
		Info: unsafe.Pointer(info),
	}
	isInter := info.StdPictureInfo.FrameType == vk.StdVideoAV1FrameTypeInter || info.StdPictureInfo.FrameType == vk.StdVideoAV1FrameTypeSwitch
	for i, index := range h.RefFrameIdx {
		info.ReferenceNameSlotIndices[i] = -1
		if !isInter {
			continue
		}
		r := p.References[index]
		s, err := e.addReference(work, r.Frame, av1Reference(r))
		if err != nil {
			return err
		}
		info.ReferenceNameSlotIndices[i] = int32(s.index)
	}
	return e.session.Decode(work)
}
