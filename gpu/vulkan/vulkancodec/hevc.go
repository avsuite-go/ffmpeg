// The HEVC decoder of a graphics card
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

// Ported to Go from libavcodec/vulkan_hevc.c in FFmpeg 9.1.

package vulkancodec

import (
	"fmt"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/hevc"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/vulkan"
)

// hevcEngine is the [hevc.Engine] for a graphics card.
type hevcEngine struct {
	*card
	format hevcFormat
}

// hevcFormat contains the properties of a stream that need a new session after a change.
type hevcFormat struct {
	contents                  avutil.PixelFormat
	profile, level            int
	width, height, references int
}

// openHEVC is the [opener] for HEVC.
//
// Parameters:
//   - stream: the format of the stream.
//   - options: the options of the usual decoder.
//   - c: the card.
func openHEVC(stream *avcodec.Parameters, options *avutil.Options, c *card) (avcodec.Decoder, error) {
	return hevc.NewEngineDecoder(stream, options, &hevcEngine{card: c})
}

// hevcProfiles gives the profiles of Vulkan for the profiles in a stream. A still picture has the tools of the main profile.
var hevcProfiles = map[int]vk.StdVideoH265ProfileIdc{
	1: vk.StdVideoH265ProfileIdcMain, 2: vk.StdVideoH265ProfileIdcMain10, 3: vk.StdVideoH265ProfileIdcMain,
	4: vk.StdVideoH265ProfileIdcFormatRangeExtensions,
}

// hevcLevels gives the levels in the order of the constants of Vulkan. The unit is 1/30.
var hevcLevels = []uint8{30, 60, 63, 90, 93, 120, 123, 150, 153, 156, 180, 183, 186}

// hevcLevel returns the constant for a level.
//
// Parameters:
//   - level: the level in the stream.
func hevcLevel(level int) vk.StdVideoH265LevelIdc {
	return vk.StdVideoH265LevelIdc(levelIndex(hevcLevels, level))
}

// Configure implements [hevc.Engine].
func (e *hevcEngine) Configure(s *hevc.RawSPS, contents avutil.PixelFormat) (*avutil.SurfacePool, error) {
	grade := &s.ProfileTierLevel
	format := hevcFormat{
		contents, grade.ProfileIDC, grade.LevelIDC, s.PicWidthInLumaSamples, s.PicHeightInLumaSamples,
		s.Ordering.SubLayers[s.MaxSubLayersMinus1].MaxDecPicBufferingMinus1,
	}
	if e.pool != nil && format == e.format {
		return e.pool, nil
	}
	profile, ok := hevcProfiles[grade.ProfileIDC]
	if !ok {
		return nil, fmt.Errorf("the profile %d on a graphics card: %w", grade.ProfileIDC, avutil.ErrUnsupported)
	}
	limits := &vk.VideoDecodeH265CapabilitiesKHR{SType: vk.StructureTypeVideoDecodeH265CapabilitiesKHR}
	pool, err := e.start(&vulkan.VideoFormat{
		Extension: vulkan.DecodeHEVC, Operation: vk.VideoCodecOperationDecodeH265KHR, Contents: contents,
		Width: format.width, Height: format.height, References: format.references,
		Profile: decodeUsage(unsafe.Pointer(&vk.VideoDecodeH265ProfileInfoKHR{
			SType: vk.StructureTypeVideoDecodeH265ProfileInfoKHR, StdProfileIdc: profile,
		})),
		Capabilities: unsafe.Pointer(limits),
	})
	if err != nil {
		return nil, err
	}
	if hevcLevel(grade.LevelIDC) > limits.MaxLevelIdc {
		return nil, fmt.Errorf("the level %d/30 on this graphics card: %w", grade.LevelIDC, avutil.ErrUnsupported)
	}
	e.format = format
	return pool, nil
}

// hevcGrade converts the profile and the level.
//
// Parameters:
//   - s: the profile and the level.
func hevcGrade(s *hevc.RawProfileTierLevel) *vk.StdVideoH265ProfileTierLevel {
	p := &vk.StdVideoH265ProfileTierLevel{GeneralProfileIdc: hevcProfiles[s.ProfileIDC], GeneralLevelIdc: hevcLevel(s.LevelIDC)}
	p.Flags.Bits = flags(
		flag{vk.StdVideoH265ProfileTierLevelFlagsGeneralTierFlag, s.TierFlag},
		flag{vk.StdVideoH265ProfileTierLevelFlagsGeneralProgressiveSourceFlag, s.ProgressiveSourceFlag},
		flag{vk.StdVideoH265ProfileTierLevelFlagsGeneralInterlacedSourceFlag, s.InterlacedSourceFlag},
		flag{vk.StdVideoH265ProfileTierLevelFlagsGeneralNonPackedConstraintFlag, s.NonPackedConstraintFlag},
		flag{vk.StdVideoH265ProfileTierLevelFlagsGeneralFrameOnlyConstraintFlag, s.FrameOnlyConstraintFlag},
	)
	return p
}

// hevcOrdering converts the limits for the order of the pictures.
//
// Parameters:
//   - s: the limits.
func hevcOrdering(s *hevc.RawOrdering) *vk.StdVideoH265DecPicBufMgr {
	p := &vk.StdVideoH265DecPicBufMgr{}
	for i, layer := range s.SubLayers {
		p.MaxLatencyIncreasePlus1[i] = uint32(layer.MaxLatencyIncreasePlus1)
		p.MaxDecPicBufferingMinus1[i] = uint8(layer.MaxDecPicBufferingMinus1)
		p.MaxNumReorderPics[i] = uint8(layer.MaxNumReorderPics)
	}
	return p
}

// hevcVPS converts a video parameter set. The driver does not need the clock and the model of the decoder.
//
// Parameters:
//   - s: the parameter set.
func hevcVPS(s *hevc.RawVPS) *vk.StdVideoH265VideoParameterSet {
	p := &vk.StdVideoH265VideoParameterSet{
		VpsVideoParameterSetId: uint8(s.VideoParameterSetID), VpsMaxSubLayersMinus1: uint8(s.MaxSubLayersMinus1),
		DecPicBufMgr: hevcOrdering(&s.Ordering), ProfileTierLevel: hevcGrade(&s.ProfileTierLevel),
	}
	p.Flags.Bits = flags(
		flag{vk.StdVideoH265VpsFlagsVpsTemporalIdNestingFlag, s.TemporalIDNestingFlag},
		flag{vk.StdVideoH265VpsFlagsVpsSubLayerOrderingInfoPresentFlag, s.Ordering.InfoPresentFlag},
	)
	return p
}

// hevcReferenceSet converts a set of short-term references. The structure has the elements of the stream and the result of the
// prediction from a different set.
//
// Parameters:
//   - s: the set.
func hevcReferenceSet(s *hevc.RawRefPicSet) (p vk.StdVideoH265ShortTermRefPicSet) {
	p.Flags.Bits = flags(
		flag{vk.StdVideoH265ShortTermRefPicSetFlagsInterRefPicSetPredictionFlag, s.InterRefPicSetPredictionFlag},
		flag{vk.StdVideoH265ShortTermRefPicSetFlagsDeltaRpsSign, s.DeltaRPSSign},
	)
	p.DeltaIdxMinus1, p.AbsDeltaRpsMinus1 = uint32(s.DeltaIdxMinus1), uint16(s.AbsDeltaRPSMinus1)
	for i := range s.UseDeltaFlag {
		p.UseDeltaFlag |= uint16(vk.Bool(s.UseDeltaFlag[i]) << i)
		p.UsedByCurrPicFlag |= uint16(vk.Bool(s.UsedByCurrPicFlag[i]) << i)
	}
	p.NumNegativePics, p.NumPositivePics = uint8(len(s.Negative)), uint8(len(s.Positive))
	for i, picture := range s.Negative {
		p.DeltaPocS0Minus1[i] = uint16(picture.DeltaPOCMinus1)
		p.UsedByCurrPicS0Flag |= uint16(vk.Bool(picture.UsedByCurrPicFlag) << i)
	}
	for i, picture := range s.Positive {
		p.DeltaPocS1Minus1[i] = uint16(picture.DeltaPOCMinus1)
		p.UsedByCurrPicS1Flag |= uint16(vk.Bool(picture.UsedByCurrPicFlag) << i)
	}
	return p
}

// hevcSPS converts a sequence parameter set.
//
// Parameters:
//   - s: the parameter set.
//   - scaling: the factors for the coefficients, or nil. The factors can come from the picture parameter set.
func hevcSPS(s *hevc.RawSPS, scaling *hevc.CodedScaling) *vk.StdVideoH265SequenceParameterSet {
	p := &vk.StdVideoH265SequenceParameterSet{
		ChromaFormatIdc:       vk.StdVideoH265ChromaFormatIdc(s.ChromaFormatIDC),
		PicWidthInLumaSamples: uint32(s.PicWidthInLumaSamples), PicHeightInLumaSamples: uint32(s.PicHeightInLumaSamples),
		SpsVideoParameterSetId: uint8(s.VideoParameterSetID), SpsMaxSubLayersMinus1: uint8(s.MaxSubLayersMinus1),
		SpsSeqParameterSetId: uint8(s.SeqParameterSetID),
		BitDepthLumaMinus8:   uint8(s.BitDepthLumaMinus8), BitDepthChromaMinus8: uint8(s.BitDepthChromaMinus8),
		Log2MaxPicOrderCntLsbMinus4:          uint8(s.Log2MaxPicOrderCntLsbMinus4),
		Log2MinLumaCodingBlockSizeMinus3:     uint8(s.Log2MinLumaCodingBlockSizeMinus3),
		Log2DiffMaxMinLumaCodingBlockSize:    uint8(s.Log2DiffMaxMinLumaCodingBlockSize),
		Log2MinLumaTransformBlockSizeMinus2:  uint8(s.Log2MinLumaTransformBlockSizeMinus2),
		Log2DiffMaxMinLumaTransformBlockSize: uint8(s.Log2DiffMaxMinLumaTransformBlockSize),
		MaxTransformHierarchyDepthInter:      uint8(s.MaxTransformHierarchyDepthInter),
		MaxTransformHierarchyDepthIntra:      uint8(s.MaxTransformHierarchyDepthIntra),
		NumShortTermRefPicSets:               uint8(len(s.ShortTermRefPicSets)), NumLongTermRefPicsSps: uint8(s.NumLongTermRefPics),
		PcmSampleBitDepthLumaMinus1:          uint8(s.PCMSampleBitDepthLumaMinus1),
		PcmSampleBitDepthChromaMinus1:        uint8(s.PCMSampleBitDepthChromaMinus1),
		Log2MinPcmLumaCodingBlockSizeMinus3:  uint8(s.Log2MinPCMLumaCodingBlockSizeMinus3),
		Log2DiffMaxMinPcmLumaCodingBlockSize: uint8(s.Log2DiffMaxMinPCMLumaCodingBlockSize),
		ConfWinLeftOffset:                    uint32(s.ConformanceWindow.LeftOffset), ConfWinRightOffset: uint32(s.ConformanceWindow.RightOffset),
		ConfWinTopOffset: uint32(s.ConformanceWindow.TopOffset), ConfWinBottomOffset: uint32(s.ConformanceWindow.BottomOffset),
		ProfileTierLevel: hevcGrade(&s.ProfileTierLevel), DecPicBufMgr: hevcOrdering(&s.Ordering),
	}
	more := &s.RangeExtension
	p.Flags.Bits = flags(
		flag{vk.StdVideoH265SpsFlagsSpsTemporalIdNestingFlag, s.TemporalIDNestingFlag},
		flag{vk.StdVideoH265SpsFlagsSeparateColourPlaneFlag, s.SeparateColourPlaneFlag},
		flag{vk.StdVideoH265SpsFlagsConformanceWindowFlag, s.ConformanceWindow.Flag},
		flag{vk.StdVideoH265SpsFlagsSpsSubLayerOrderingInfoPresentFlag, s.Ordering.InfoPresentFlag},
		flag{vk.StdVideoH265SpsFlagsScalingListEnabledFlag, scaling != nil},
		flag{vk.StdVideoH265SpsFlagsSpsScalingListDataPresentFlag, scaling != nil},
		flag{vk.StdVideoH265SpsFlagsAmpEnabledFlag, s.AmpEnabledFlag},
		flag{vk.StdVideoH265SpsFlagsSampleAdaptiveOffsetEnabledFlag, s.SampleAdaptiveOffsetEnabledFlag},
		flag{vk.StdVideoH265SpsFlagsPcmEnabledFlag, s.PCMEnabledFlag},
		flag{vk.StdVideoH265SpsFlagsPcmLoopFilterDisabledFlag, s.PCMLoopFilterDisabledFlag},
		flag{vk.StdVideoH265SpsFlagsLongTermRefPicsPresentFlag, s.LongTermRefPicsPresentFlag},
		flag{vk.StdVideoH265SpsFlagsSpsTemporalMvpEnabledFlag, s.TemporalMVPEnabledFlag},
		flag{vk.StdVideoH265SpsFlagsStrongIntraSmoothingEnabledFlag, s.StrongIntraSmoothingEnabledFlag},
		flag{vk.StdVideoH265SpsFlagsSpsExtensionPresentFlag, s.RangeExtensionFlag},
		flag{vk.StdVideoH265SpsFlagsSpsRangeExtensionFlag, s.RangeExtensionFlag},
		flag{vk.StdVideoH265SpsFlagsTransformSkipRotationEnabledFlag, more.TransformSkipRotationEnabledFlag},
		flag{vk.StdVideoH265SpsFlagsTransformSkipContextEnabledFlag, more.TransformSkipContextEnabledFlag},
		flag{vk.StdVideoH265SpsFlagsImplicitRdpcmEnabledFlag, more.ImplicitRDPCMEnabledFlag},
		flag{vk.StdVideoH265SpsFlagsExplicitRdpcmEnabledFlag, more.ExplicitRDPCMEnabledFlag},
		flag{vk.StdVideoH265SpsFlagsExtendedPrecisionProcessingFlag, more.ExtendedPrecisionProcessingFlag},
		flag{vk.StdVideoH265SpsFlagsIntraSmoothingDisabledFlag, more.IntraSmoothingDisabledFlag},
		flag{vk.StdVideoH265SpsFlagsHighPrecisionOffsetsEnabledFlag, more.HighPrecisionOffsetsEnabledFlag},
		flag{vk.StdVideoH265SpsFlagsPersistentRiceAdaptationEnabledFlag, more.PersistentRiceAdaptationEnabledFlag},
		flag{vk.StdVideoH265SpsFlagsCabacBypassAlignmentEnabledFlag, more.CABACBypassAlignmentEnabledFlag},
	)
	if scaling != nil {
		p.ScalingLists = &vk.StdVideoH265ScalingLists{
			ScalingList4x4: scaling.Factors4, ScalingList8x8: scaling.Factors8, ScalingList16x16: scaling.Factors16,
			ScalingList32x32: scaling.Factors32, ScalingListDCCoef16x16: scaling.First16, ScalingListDCCoef32x32: scaling.First32,
		}
	}
	sets := make([]vk.StdVideoH265ShortTermRefPicSet, len(s.ShortTermRefPicSets))
	for i := range sets {
		sets[i] = hevcReferenceSet(&s.ShortTermRefPicSets[i])
	}
	p.ShortTermRefPicSet = vk.First(sets)
	far := &vk.StdVideoH265LongTermRefPicsSps{}
	for i, picture := range s.LongTermRefPics[:s.NumLongTermRefPics] {
		far.LtRefPicPocLsbSps[i] = uint32(picture.POCLsb)
		far.UsedByCurrPicLtSpsFlag |= uint32(vk.Bool(picture.UsedByCurrPicFlag)) << i
	}
	p.LongTermRefPicsSps = far
	return p
}

// hevcPPS converts a picture parameter set. The factors for the coefficients are in the sequence parameter set.
//
// Parameters:
//   - s: the parameter set.
//   - sps: the sequence parameter set.
func hevcPPS(s *hevc.RawPPS, sps *hevc.RawSPS) *vk.StdVideoH265PictureParameterSet {
	more, tiles := &s.RangeExtension, &s.Tiles
	p := &vk.StdVideoH265PictureParameterSet{
		PpsPicParameterSetId: uint8(s.PicParameterSetID), PpsSeqParameterSetId: uint8(s.SeqParameterSetID),
		SpsVideoParameterSetId: uint8(sps.VideoParameterSetID), NumExtraSliceHeaderBits: uint8(s.NumExtraSliceHeaderBits),
		NumRefIdxL0DefaultActiveMinus1: uint8(s.NumRefIdxDefaultActiveMinus1[0]),
		NumRefIdxL1DefaultActiveMinus1: uint8(s.NumRefIdxDefaultActiveMinus1[1]),
		InitQpMinus26:                  int8(s.InitQPMinus26), DiffCuQpDeltaDepth: uint8(s.DiffCuQPDeltaDepth),
		PpsCbQpOffset: int8(s.CbQPOffset), PpsCrQpOffset: int8(s.CrQPOffset),
		PpsBetaOffsetDiv2: int8(s.Deblocking.BetaOffsetDiv2), PpsTcOffsetDiv2: int8(s.Deblocking.TcOffsetDiv2),
		Log2ParallelMergeLevelMinus2:        uint8(s.Log2ParallelMergeLevelMinus2),
		Log2MaxTransformSkipBlockSizeMinus2: uint8(more.Log2MaxTransformSkipBlockSizeMinus2),
		DiffCuChromaQpOffsetDepth:           uint8(more.DiffCuChromaQPOffsetDepth),
		ChromaQpOffsetListLenMinus1:         uint8(more.ChromaQPOffsetListLenMinus1),
		Log2SaoOffsetScaleLuma:              uint8(more.Log2SaoOffsetScaleLuma), Log2SaoOffsetScaleChroma: uint8(more.Log2SaoOffsetScaleChroma),
		NumTileColumnsMinus1: uint8(tiles.NumColumnsMinus1), NumTileRowsMinus1: uint8(tiles.NumRowsMinus1),
	}
	for i := range more.CbQPOffsetList {
		p.CbQpOffsetList[i], p.CrQpOffsetList[i] = int8(more.CbQPOffsetList[i]), int8(more.CrQPOffsetList[i])
	}
	for i := range min(tiles.NumColumnsMinus1, len(p.ColumnWidthMinus1)) {
		p.ColumnWidthMinus1[i] = uint16(tiles.ColumnWidthMinus1[i])
	}
	for i := range min(tiles.NumRowsMinus1, len(p.RowHeightMinus1)) {
		p.RowHeightMinus1[i] = uint16(tiles.RowHeightMinus1[i])
	}
	p.Flags.Bits = flags(
		flag{vk.StdVideoH265PpsFlagsDependentSliceSegmentsEnabledFlag, s.DependentSliceSegmentsEnabledFlag},
		flag{vk.StdVideoH265PpsFlagsOutputFlagPresentFlag, s.OutputFlagPresentFlag},
		flag{vk.StdVideoH265PpsFlagsSignDataHidingEnabledFlag, s.SignDataHidingEnabledFlag},
		flag{vk.StdVideoH265PpsFlagsCabacInitPresentFlag, s.CABACInitPresentFlag},
		flag{vk.StdVideoH265PpsFlagsConstrainedIntraPredFlag, s.ConstrainedIntraPredFlag},
		flag{vk.StdVideoH265PpsFlagsTransformSkipEnabledFlag, s.TransformSkipEnabledFlag},
		flag{vk.StdVideoH265PpsFlagsCuQpDeltaEnabledFlag, s.CuQPDeltaEnabledFlag},
		flag{vk.StdVideoH265PpsFlagsPpsSliceChromaQpOffsetsPresentFlag, s.SliceChromaQPOffsetsPresentFlag},
		flag{vk.StdVideoH265PpsFlagsWeightedPredFlag, s.WeightedPredFlag},
		flag{vk.StdVideoH265PpsFlagsWeightedBipredFlag, s.WeightedBipredFlag},
		flag{vk.StdVideoH265PpsFlagsTransquantBypassEnabledFlag, s.TransquantBypassEnabledFlag},
		flag{vk.StdVideoH265PpsFlagsTilesEnabledFlag, s.TilesEnabledFlag},
		flag{vk.StdVideoH265PpsFlagsEntropyCodingSyncEnabledFlag, s.EntropyCodingSyncEnabledFlag},
		flag{vk.StdVideoH265PpsFlagsUniformSpacingFlag, tiles.UniformSpacingFlag},
		flag{vk.StdVideoH265PpsFlagsLoopFilterAcrossTilesEnabledFlag, tiles.LoopFilterAcrossTilesFlag},
		flag{vk.StdVideoH265PpsFlagsPpsLoopFilterAcrossSlicesEnabledFlag, s.LoopFilterAcrossSlicesEnabledFlag},
		flag{vk.StdVideoH265PpsFlagsDeblockingFilterControlPresentFlag, s.DeblockingFilterControlPresentFlag},
		flag{vk.StdVideoH265PpsFlagsDeblockingFilterOverrideEnabledFlag, s.DeblockingFilterOverrideEnabledFlag},
		flag{vk.StdVideoH265PpsFlagsPpsDeblockingFilterDisabledFlag, s.Deblocking.DisabledFlag},
		flag{vk.StdVideoH265PpsFlagsListsModificationPresentFlag, s.ListsModificationPresentFlag},
		flag{vk.StdVideoH265PpsFlagsSliceSegmentHeaderExtensionPresentFlag, s.SliceSegmentHeaderExtensionPresentFlag},
		flag{vk.StdVideoH265PpsFlagsPpsExtensionPresentFlag, s.RangeExtensionFlag},
		flag{vk.StdVideoH265PpsFlagsCrossComponentPredictionEnabledFlag, more.CrossComponentPredictionEnabledFlag},
		flag{vk.StdVideoH265PpsFlagsChromaQpOffsetListEnabledFlag, more.ChromaQPOffsetListEnabledFlag},
		flag{vk.StdVideoH265PpsFlagsPpsRangeExtensionFlag, s.RangeExtensionFlag},
	)
	return p
}

// hevcParameters returns the structure with the parameter sets of a picture.
//
// Parameters:
//   - p: the picture.
func hevcParameters(p *hevc.EnginePicture) unsafe.Pointer {
	return unsafe.Pointer(&vk.VideoDecodeH265SessionParametersCreateInfoKHR{
		SType:          vk.StructureTypeVideoDecodeH265SessionParametersCreateInfoKHR,
		MaxStdVPSCount: 1, MaxStdSPSCount: 1, MaxStdPPSCount: 1,
		ParametersAddInfo: &vk.VideoDecodeH265SessionParametersAddInfoKHR{
			SType:       vk.StructureTypeVideoDecodeH265SessionParametersAddInfoKHR,
			StdVPSCount: 1, StdVPSs: hevcVPS(p.VPS), StdSPSCount: 1, StdSPSs: hevcSPS(p.SPS, p.PPS.Scaling(p.SPS)),
			StdPPSCount: 1, StdPPSs: hevcPPS(p.PPS, p.SPS),
		},
	})
}

// hevcReference describes a picture in the memory for references.
//
// Parameters:
//   - f: the picture.
//   - s: its place in the memory.
func hevcReference(f *hevc.EngineFrame, s *slot) vulkan.VideoReference {
	info := &vk.StdVideoDecodeH265ReferenceInfo{PicOrderCntVal: f.Order}
	info.Flags.Bits = flags(flag{vk.StdVideoDecodeH265ReferenceInfoFlagsUsedForLongTermReference, f.Far})
	return vulkan.VideoReference{Image: vulkan.ImageOf(f.Frame), Slot: s.index, Info: unsafe.Pointer(&vk.VideoDecodeH265DpbSlotInfoKHR{
		SType: vk.StructureTypeVideoDecodeH265DpbSlotInfoKHR, StdReferenceInfo: info,
	})}
}

// Decode implements [hevc.Engine].
func (e *hevcEngine) Decode(p *hevc.EnginePicture) error {
	image := vulkan.ImageOf(p.Frame)
	if image == nil {
		return nil // The frame has no memory because of an earlier error.
	}
	parameters, err := e.useParameters(p.PPS, func() unsafe.Pointer { return hevcParameters(p) })
	if err != nil {
		return err
	}
	info := &vk.StdVideoDecodeH265PictureInfo{
		SpsVideoParameterSetId: uint8(p.SPS.VideoParameterSetID), PpsSeqParameterSetId: uint8(p.SPS.SeqParameterSetID),
		PpsPicParameterSetId: uint8(p.PPS.PicParameterSetID), PicOrderCntVal: p.Order,
	}
	if set, sets := &p.First.ShortTermRefPicSet, p.SPS.ShortTermRefPicSets; !p.First.ShortTermRefPicSetSPSFlag {
		info.NumBitsForSTRefPicSetInSlice = uint16(p.First.ShortTermRefPicSetSize)
		if set.InterRefPicSetPredictionFlag {
			source := &sets[len(sets)-1-set.DeltaIdxMinus1]
			info.NumDeltaPocsOfRefRpsIdx = uint8(len(source.Negative) + len(source.Positive))
		}
	}
	info.Flags.Bits = flags(
		flag{vk.StdVideoDecodeH265PictureInfoFlagsIrapPicFlag, p.Key},
		flag{vk.StdVideoDecodeH265PictureInfoFlagsIdrPicFlag, p.Instant},
		flag{vk.StdVideoDecodeH265PictureInfoFlagsIsReference, p.IsReference},
		flag{vk.StdVideoDecodeH265PictureInfoFlagsShortTermRefPicSetSpsFlag, p.First.ShortTermRefPicSetSPSFlag},
	)

	sets := [][]hevc.EngineFrame{p.Before, p.After, p.FarReferences, p.Other}
	images := []*vulkan.Image{}
	for _, set := range sets {
		for i := range set {
			images = append(images, vulkan.ImageOf(set[i].Frame))
		}
	}
	place := e.takeSlot(image, images)
	work := &vulkan.VideoPicture{VideoReference: hevcReference(&p.EngineFrame, place), Parameters: parameters}
	const absent = 0xFF // The number of a picture that the card does not have.
	indexes := [][]uint8{info.RefPicSetStCurrBefore[:], info.RefPicSetStCurrAfter[:], info.RefPicSetLtCurr[:]}
	for _, list := range indexes {
		for i := range list {
			list[i] = absent
		}
	}
	for n, set := range sets {
		for i := range set {
			s := e.slots[vulkan.ImageOf(set[i].Frame)]
			if s == nil || s == place || len(work.References) == e.session.References {
				continue
			}
			if n < len(indexes) && i < len(indexes[n]) {
				indexes[n][i] = uint8(s.index)
			}
			work.References = append(work.References, hevcReference(&set[i], s))
		}
	}
	parts, offsets := e.join(p.Slices)
	work.Parts = parts
	work.Info = unsafe.Pointer(&vk.VideoDecodeH265PictureInfoKHR{
		SType: vk.StructureTypeVideoDecodeH265PictureInfoKHR, StdPictureInfo: info,
		SliceSegmentCount: uint32(len(offsets)), SliceSegmentOffsets: vk.First(offsets),
	})
	if err := e.session.Decode(work); err != nil {
		return err
	}
	place.fields = allFields
	return nil
}
