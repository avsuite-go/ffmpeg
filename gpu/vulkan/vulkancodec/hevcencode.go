// HEVC video on a graphics card: the encoder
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
// Ported to Go from libavcodec/vulkan_encode_h265.c and libavcodec/hw_base_encode_h265.c in FFmpeg 9.1.

package vulkancodec

import (
	"fmt"
	"math"
	"math/bits"
	"slices"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/cbs"
	"github.com/avsuite-go/ffmpeg/avcodec/h2645"
	"github.com/avsuite-go/ffmpeg/avcodec/hevc"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/vulkan"
	"github.com/avsuite-go/ffmpeg/internal/gop"
)

// These are the types of the units that the encoder makes itself.
const (
	hevcVideo    = 32
	hevcSequence = 33
	hevcPicture  = 34
	hevcFiller   = 38
	hevcMessages = 39
)

// These are the profiles.
const (
	hevcMain          = 1
	hevcMain10        = 2
	hevcExtendedRange = 4
)

// These are the units that a decoder does not need. The numbers are the same as in FFmpeg.
const (
	hevcDisplay  extraUnits = 1 << 1
	hevcLight    extraUnits = 1 << 2
	hevcCaptions extraUnits = 1 << 3
	allHEVCUnits            = hevcDisplay | hevcLight | hevcCaptions
)

var (
	hevcUnits           = map[string]extraUnits{"hdr": hevcDisplay | hevcLight, "a53_cc": hevcCaptions}
	hevcEncoderProfiles = map[string]int{"main": hevcMain, "main10": hevcMain10, "rext": hevcExtendedRange}
	hevcTiers           = map[string]int{"main": 0, "high": 1}
	hevcLevelNames      = map[string]int{
		"1": 30, "2": 60, "2.1": 63, "3": 90, "3.1": 93, "4": 120, "4.1": 123, "5": 150, "5.1": 153, "5.2": 156, "6": 180, "6.1": 183, "6.2": 186,
	}
)

func init() {
	registerEncoder("hevc", "H.265/HEVC", avcodec.HEVC, []string{"tier"}, usual{1, 6.0 / 5, 0, -1, -1}, func(e *encoder) format {
		return &hevcEncoder{encoder: e}
	})
}

// hevcEncoder is the [format] for HEVC.
type hevcEncoder struct {
	*encoder
	units      extraUnits
	limits     vk.VideoEncodeH265CapabilitiesKHR
	quantizers quantizers

	vps hevc.RawVPS
	sps hevc.RawSPS
	pps hevc.RawPPS
}

// open implements [format].
func (e *hevcEncoder) open(o *avutil.Options) (err error) {
	const unknown, largest = -99, 0xFFFF
	profile := o.NamedInt("profile", unknown, unknown, largest, hevcEncoderProfiles)
	level := o.NamedInt("level", unknown, unknown, 0xFF, hevcLevelNames)
	tier := o.NamedInt("tier", 0, 0, 1, hevcTiers)
	e.units = avutil.Flags(o, "units", allHEVCUnits, hevcUnits)
	if err := o.Err(); err != nil {
		return err
	}
	if profile == unknown {
		profile = hevcUsualProfile(e.pool.Contents.Descriptor())
	}
	if err := e.examineProfile(profile); err != nil {
		return err
	}
	if e.quantizers, err = e.selectRate(int(e.limits.MinQp), int(e.limits.MaxQp)); err != nil {
		return err
	}
	structure := gop.NewStructure(e.groupLimits(), e.settings.group)
	if _, err := e.startSession(structure); err != nil {
		return err
	}
	e.setSequence(structure, profile, level, tier != 0)
	e.setPicture()
	if err := e.useHeaders(); err != nil {
		return err
	}
	e.setRate(e.rateStructures(structure))
	return e.finish(profile, e.sps.ProfileTierLevel.LevelIDC, e.sequenceHeaders)
}

// hevcUsualProfile returns the profile for a format of the frames.
//
// Parameters:
//   - format: the format.
func hevcUsualProfile(format *avutil.PixelDescriptor) int {
	switch depth := format.Component[0].Depth; {
	case depth > 10 || format.Components == 1 || format.ChromaShiftX != 1 || format.ChromaShiftY != 1:
		return hevcExtendedRange
	case depth > 8:
		return hevcMain10
	}
	return hevcMain
}

// examineProfile asks the card for its limits with a profile.
//
// Parameters:
//   - profile: the profile.
func (e *hevcEncoder) examineProfile(profile int) (err error) {
	name, found := hevcProfiles[profile]
	if !found {
		return fmt.Errorf("the profile %d of HEVC on a graphics card: %w", profile, avutil.ErrUnsupported)
	}
	e.limits.SType = vk.StructureTypeVideoEncodeH265CapabilitiesKHR
	e.session, err = e.examine(vulkan.EncodeHEVC, vk.VideoCodecOperationEncodeH265KHR, unsafe.Pointer(&vk.VideoEncodeH265ProfileInfoKHR{
		SType: vk.StructureTypeVideoEncodeH265ProfileInfoKHR, StdProfileIdc: name,
	}), unsafe.Pointer(&e.limits))
	return err
}

// groupLimits returns what the encoder can do with references.
func (e *hevcEncoder) groupLimits() gop.Limits {
	return nalLimits(e.limits.MaxPPictureL0ReferenceCount, e.limits.MaxBPictureL0ReferenceCount, e.limits.MaxL1ReferenceCount)
}

// rateStructures returns the structures for the control of the bit rate.
//
// Parameters:
//   - s: the structure of the groups of pictures.
func (e *hevcEncoder) rateStructures(s gop.Structure) (rate, layer unsafe.Pointer) {
	info := &vk.VideoEncodeH265RateControlInfoKHR{
		SType:     vk.StructureTypeVideoEncodeH265RateControlInfoKHR,
		Flags:     vk.VideoEncodeH265RateControlReferencePatternFlatKHR | vk.VideoEncodeH265RateControlRegularGopKHR,
		IdrPeriod: uint32(s.Size), GopFrameCount: uint32(s.Size), ConsecutiveBFrameCount: uint32(s.B),
	}
	if !e.controlsRate() {
		return unsafe.Pointer(info), nil
	}
	info.SubLayerCount = 1
	limits := &vk.VideoEncodeH265RateControlLayerInfoKHR{SType: vk.StructureTypeVideoEncodeH265RateControlLayerInfoKHR}
	if q := int32(e.settings.least); q > 0 {
		limits.UseMinQp, limits.MinQp = 1, vk.VideoEncodeH265QpKHR{QpI: q, QpP: q, QpB: q}
	}
	if q := int32(e.settings.most); q > 0 {
		limits.UseMaxQp, limits.MaxQp = 1, vk.VideoEncodeH265QpKHR{QpI: q, QpP: q, QpB: q}
	}
	return unsafe.Pointer(info), unsafe.Pointer(limits)
}

// setSequence makes the video parameter set and the sequence parameter set.
//
// Parameters:
//   - s: the structure of the groups of pictures.
//   - profile, level: the profile and the level. A negative level selects the lowest sufficient one.
//   - highTier: the stream can have the higher bit rates of the level.
func (e *hevcEncoder) setSequence(s gop.Structure, profile, level int, highTier bool) {
	p, format := &e.parameters, e.pool.Contents.Descriptor()
	chroma := 1
	switch {
	case format.Components == 1:
		chroma = 0
	case format.ChromaShiftX == 0:
		chroma = 3
	case format.ChromaShiftY == 0:
		chroma = 2
	}
	blocks := hevcBlocks(&e.limits)
	const smallestBlock = 16 // The size of a picture is a multiple of the smallest coding block.
	block := e.session.Limits.EncodeInputPictureGranularity
	round := func(size int, block uint32) int {
		step := max(int(block), smallestBlock)
		return (size + step - 1) / step * step
	}
	width, height := round(p.Width, block.Width), round(p.Height, block.Height)
	units, scale, constant := ticks(p)

	header := hevc.RawNALUnitHeader{NuhTemporalIDPlus1: 1}
	timing := hevc.RawTiming{InfoPresentFlag: true, NumUnitsInTick: units, TimeScale: scale, POCProportionalToTimingFlag: constant}
	ordering := hevc.RawOrdering{}
	ordering.SubLayers[0] = hevc.RawOrder{MaxDecPicBufferingMinus1: s.Depth + 1, MaxNumReorderPics: s.Depth}
	grade := hevcMakeGrade(profile, format.Component[0].Depth, chroma, s.Size == 1)
	grade.TierFlag, grade.LevelIDC = highTier, level
	if level < 0 {
		demand := hevc.Demand{Width: width, Height: height, BitRate: e.settings.bitRate, Pictures: s.Depth + 2}
		if grade.LevelIDC = grade.GuessLevel(demand); grade.LevelIDC == 0 {
			const withoutLimits = 255
			e.warnings("The stream is too large for all levels. The encoder uses level 8.5.")
			grade.LevelIDC, grade.TierFlag = withoutLimits, true
		}
	}

	e.vps = hevc.RawVPS{
		RawNALUnitHeader: header, BaseLayerInternalFlag: true, BaseLayerAvailableFlag: true, TemporalIDNestingFlag: true,
		ProfileTierLevel: grade, Ordering: ordering, Timing: timing,
	}
	e.vps.NALUnitType = hevcVideo
	e.vps.LayerIDIncludedFlag = append(e.vps.LayerIDIncludedFlag, [len(e.vps.LayerIDIncludedFlag[0])]bool{0: true})
	e.sps = hevc.RawSPS{
		RawNALUnitHeader: header, TemporalIDNestingFlag: true, ProfileTierLevel: grade, Ordering: ordering,
		ChromaFormatIDC: chroma, PicWidthInLumaSamples: width, PicHeightInLumaSamples: height,
		ConformanceWindow: h2645.RawWindow{
			Flag:        width != p.Width || height != p.Height,
			RightOffset: (width - p.Width) >> format.ChromaShiftX, BottomOffset: (height - p.Height) >> format.ChromaShiftY,
		},
		BitDepthLumaMinus8: format.Component[0].Depth - 8, BitDepthChromaMinus8: format.Component[0].Depth - 8,
		Log2MaxPicOrderCntLsbMinus4:          orderBits(s) - 4,
		Log2MinLumaCodingBlockSizeMinus3:     blocks.smallestCoding - 3,
		Log2DiffMaxMinLumaCodingBlockSize:    blocks.tree - blocks.smallestCoding,
		Log2MinLumaTransformBlockSizeMinus2:  blocks.smallestTransform - 2,
		Log2DiffMaxMinLumaTransformBlockSize: blocks.largestTransform - blocks.smallestTransform,
		MaxTransformHierarchyDepthInter:      blocks.tree - blocks.smallestTransform,
		MaxTransformHierarchyDepthIntra:      blocks.tree - blocks.smallestTransform,
		AmpEnabledFlag:                       true,
		SampleAdaptiveOffsetEnabledFlag:      e.limits.StdSyntaxFlags&vk.VideoEncodeH265StdSampleAdaptiveOffsetEnabledFlagSetKHR != 0,
		VUIParametersPresentFlag:             true,
		VUI: hevc.RawVUI{
			RawDisplay: display(p), Timing: timing,
			// The stream does not contain these values. They are the usual ones.
			MotionVectorsOverPicBoundariesFlag: true, MaxBytesPerPicDenom: 2, MaxBitsPerMinCuDenom: 1, Log2MaxMVLengthHorizontal: 15, Log2MaxMVLengthVertical: 15,
		},
	}
	e.sps.NALUnitType = hevcSequence
}

// hevcMakeGrade returns the profile with the flags that tell what the stream does not use.
//
// Parameters:
//   - profile: the profile.
//   - depth: the number of bits of a sample.
//   - chroma: the format of the chroma samples, from 0 for no chroma to 3 for the full size.
//   - isIntra: all pictures are intra pictures.
func hevcMakeGrade(profile, depth, chroma int, isIntra bool) (g hevc.RawProfileTierLevel) {
	g.RawProfile = hevc.RawProfile{
		ProfileIDC: profile, ProgressiveSourceFlag: true, NonPackedConstraintFlag: true, FrameOnlyConstraintFlag: true,
		Max14bitConstraintFlag: depth <= 14, Max12bitConstraintFlag: depth <= 12, Max10bitConstraintFlag: depth <= 10, Max8bitConstraintFlag: depth == 8,
		Max422chromaConstraintFlag: chroma <= 2, Max420chromaConstraintFlag: chroma <= 1, MaxMonochromeConstraintFlag: chroma == 0,
		IntraConstraintFlag: isIntra, LowerBitRateConstraintFlag: true,
	}
	g.ProfileCompatibilityFlag[profile] = true
	if profile == hevcMain {
		g.ProfileCompatibilityFlag[hevcMain10] = true
	}
	return g
}

// blockSizes contains the logarithms of the sizes of the blocks.
type blockSizes struct{ tree, smallestCoding, smallestTransform, largestTransform int }

// hevcBlocks selects the sizes of the blocks.
//
// Parameters:
//   - l: the limits of the card.
func hevcBlocks(l *vk.VideoEncodeH265CapabilitiesKHR) blockSizes {
	b := blockSizes{tree: 4, smallestCoding: 3}
	switch {
	case l.CtbSizes&vk.VideoEncodeH265CtbSize64KHR != 0:
		b.tree = 6
	case l.CtbSizes&vk.VideoEncodeH265CtbSize32KHR != 0:
		b.tree = 5
	}
	if b.tree > 4 {
		b.smallestCoding = 4 // Smaller blocks make some cards much slower.
	}
	// The flags are in the order of the sizes, from 4 to 32.
	sizes := uint32(l.TransformBlockSizes)
	b.smallestTransform, b.largestTransform = 2+bits.TrailingZeros32(sizes), 1+bits.Len32(sizes)
	return b
}

// setPicture makes the picture parameter set.
func (e *hevcEncoder) setPicture() {
	const middleQuantizer = 26
	e.pps = hevc.RawPPS{
		RawNALUnitHeader:                  hevc.RawNALUnitHeader{NALUnitType: hevcPicture, NuhTemporalIDPlus1: 1},
		InitQPMinus26:                     e.quantizers.intra - middleQuantizer,
		TransformSkipEnabledFlag:          e.limits.StdSyntaxFlags&vk.VideoEncodeH265StdTransformSkipEnabledFlagSetKHR != 0,
		CuQPDeltaEnabledFlag:              !e.constantQuantizer(),
		LoopFilterAcrossSlicesEnabledFlag: true,
	}
}

// useHeaders gives the parameter sets to the driver. The driver can change the sizes and the picture parameter set, thus the
// function reads them and gives them to the driver again.
func (e *hevcEncoder) useHeaders() error {
	if err := e.setHeaders(e.driverHeaders()); err != nil {
		return err
	}
	units, err := e.driverUnits(unsafe.Pointer(&vk.VideoEncodeH265SessionParametersGetInfoKHR{
		SType: vk.StructureTypeVideoEncodeH265SessionParametersGetInfoKHR, WriteStdVPS: 1, WriteStdSPS: 1, WriteStdPPS: 1,
	}))
	if err != nil {
		return err
	}
	for _, u := range units {
		switch h := u.Content.(type) {
		case *hevc.RawSPS:
			s := &e.sps
			s.PicWidthInLumaSamples, s.PicHeightInLumaSamples, s.ConformanceWindow = h.PicWidthInLumaSamples, h.PicHeightInLumaSamples, h.ConformanceWindow
			s.Log2MinLumaCodingBlockSizeMinus3 = h.Log2MinLumaCodingBlockSizeMinus3
			s.Log2DiffMaxMinLumaCodingBlockSize = h.Log2DiffMaxMinLumaCodingBlockSize
			s.Log2MinLumaTransformBlockSizeMinus2 = h.Log2MinLumaTransformBlockSizeMinus2
			s.Log2DiffMaxMinLumaTransformBlockSize = h.Log2DiffMaxMinLumaTransformBlockSize
			s.MaxTransformHierarchyDepthInter = h.MaxTransformHierarchyDepthInter
			s.MaxTransformHierarchyDepthIntra = h.MaxTransformHierarchyDepthIntra
		case *hevc.RawPPS:
			e.pps = *h
		}
	}
	return e.setHeaders(e.driverHeaders())
}

// driverHeaders returns the structure with the parameter sets.
func (e *hevcEncoder) driverHeaders() unsafe.Pointer {
	vps, sps := hevcVPS(&e.vps), hevcSPS(&e.sps, nil)
	timing := &e.vps.Timing
	vps.VpsNumUnitsInTick, vps.VpsTimeScale = uint32(timing.NumUnitsInTick), uint32(timing.TimeScale)
	vps.Flags.Bits |= flags(
		flag{vk.StdVideoH265VpsFlagsVpsTimingInfoPresentFlag, true},
		flag{vk.StdVideoH265VpsFlagsVpsPocProportionalToTimingFlag, timing.POCProportionalToTimingFlag},
	)
	sps.Flags.Bits |= vk.StdVideoH265SpsFlagsVuiParametersPresentFlag
	sps.SequenceParameterSetVui = hevcVUI(&e.sps.VUI)
	return unsafe.Pointer(&vk.VideoEncodeH265SessionParametersCreateInfoKHR{
		SType:          vk.StructureTypeVideoEncodeH265SessionParametersCreateInfoKHR,
		MaxStdVPSCount: 1, MaxStdSPSCount: 1, MaxStdPPSCount: 1,
		ParametersAddInfo: &vk.VideoEncodeH265SessionParametersAddInfoKHR{
			SType:       vk.StructureTypeVideoEncodeH265SessionParametersAddInfoKHR,
			StdVPSCount: 1, StdVPSs: vps, StdSPSCount: 1, StdSPSs: sps, StdPPSCount: 1, StdPPSs: hevcPPS(&e.pps, &e.sps),
		},
	})
}

// hevcVUI converts the usability information of a sequence.
//
// Parameters:
//   - v: the information.
func hevcVUI(v *hevc.RawVUI) *vk.StdVideoH265SequenceParameterSetVui {
	p := &vk.StdVideoH265SequenceParameterSetVui{
		AspectRatioIdc: vk.StdVideoH265AspectRatioIdc(v.AspectRatioIDC), SarWidth: uint16(v.SARWidth), SarHeight: uint16(v.SARHeight),
		VideoFormat: uint8(v.VideoFormat), ColourPrimaries: uint8(v.ColourPrimaries), TransferCharacteristics: uint8(v.TransferCharacteristics),
		MatrixCoeffs: uint8(v.MatrixCoefficients), ChromaSampleLocTypeTopField: uint8(v.ChromaSampleLocTypeTopField),
		ChromaSampleLocTypeBottomField: uint8(v.ChromaSampleLocTypeBottomField),
		VuiNumUnitsInTick:              uint32(v.Timing.NumUnitsInTick), VuiTimeScale: uint32(v.Timing.TimeScale),
		HrdParameters: &vk.StdVideoH265HrdParameters{},
	}
	p.Flags.Bits = flags(
		flag{vk.StdVideoH265SpsVuiFlagsAspectRatioInfoPresentFlag, v.AspectRatioInfoPresentFlag},
		flag{vk.StdVideoH265SpsVuiFlagsVideoSignalTypePresentFlag, v.VideoSignalTypePresentFlag},
		flag{vk.StdVideoH265SpsVuiFlagsVideoFullRangeFlag, v.VideoFullRangeFlag},
		flag{vk.StdVideoH265SpsVuiFlagsColourDescriptionPresentFlag, v.ColourDescriptionPresentFlag},
		flag{vk.StdVideoH265SpsVuiFlagsChromaLocInfoPresentFlag, v.ChromaLocInfoPresentFlag},
		flag{vk.StdVideoH265SpsVuiFlagsVuiTimingInfoPresentFlag, v.Timing.InfoPresentFlag},
		flag{vk.StdVideoH265SpsVuiFlagsVuiPocProportionalToTimingFlag, v.Timing.POCProportionalToTimingFlag},
	)
	return p
}

// sequenceHeaders returns the units with the parameter sets.
func (e *hevcEncoder) sequenceHeaders() ([]byte, error) {
	return e.stream.Write([]cbs.Unit{
		{Type: hevcVideo, Content: &e.vps}, {Type: hevcSequence, Content: &e.sps}, {Type: hevcPicture, Content: &e.pps},
	})
}

// padding implements [format].
func (e *hevcEncoder) padding(size int) ([]byte, error) {
	const headerAndEnd = 7 // The filler has the start code, a header of 2 bytes and the last bit.
	return e.stream.Write([]cbs.Unit{{Type: hevcFiller, Content: &hevc.RawFiller{
		RawNALUnitHeader: hevc.RawNALUnitHeader{NALUnitType: hevcFiller, NuhTemporalIDPlus1: 1}, Size: size - headerAndEnd,
	}}})
}

// messages returns the information that a decoder does not need.
//
// Parameters:
//   - p: the picture.
func (e *hevcEncoder) messages(p *picture) (list []h2645.Message) {
	isIntra := p.Type == gop.Key || p.Type == gop.Intra
	if d, found := avutil.FindFrameData[avcodec.FrameMasteringDisplay](p.Frame.SideData); found && isIntra && e.units&hevcDisplay != 0 &&
		d.HasPrimaries != 0 && d.HasLuminance != 0 {
		list = append(list, h2645.Message{Type: h2645.MessageMasteringDisplay, Payload: masteringMessage(&d.MasteringDisplay)})
	}
	if l, found := avutil.FindFrameData[avcodec.FrameContentLight](p.Frame.SideData); found && isIntra && e.units&hevcLight != 0 {
		list = append(list, h2645.Message{Type: h2645.MessageLightLevel, Payload: &h2645.RawContentLightLevelInfo{
			MaxContentLightLevel: int(min(l.Max, math.MaxUint16)), MaxPicAverageLightLevel: int(min(l.MaxAverage, math.MaxUint16)),
		}})
	}
	if e.units&hevcCaptions != 0 {
		list = append(list, captions(p)...)
	}
	return list
}

// masteringMessage makes the message about the display of the author.
//
// Parameters:
//   - d: the properties of the display.
func masteringMessage(d *avcodec.MasteringDisplay) *h2645.RawMasteringDisplayColourVolume {
	const positionUnit, luminanceUnit = 50000, 10000
	scale := func(r avcodec.SideRational, unit, most int) int {
		return min(int(math.RoundToEven(float64(unit)*float64(r.Num)/float64(r.Den))), most)
	}
	m := &h2645.RawMasteringDisplayColourVolume{
		WhitePointX: scale(d.WhitePoint[0], positionUnit, positionUnit), WhitePointY: scale(d.WhitePoint[1], positionUnit, positionUnit),
		MaxDisplayMasteringLuminance: scale(d.MaxLuminance, luminanceUnit, math.MaxUint32),
	}
	m.MinDisplayMasteringLuminance = scale(d.MinLuminance, luminanceUnit, m.MaxDisplayMasteringLuminance)
	for i, color := range [...]int{1, 2, 0} { // The order of the message is green, blue and red.
		m.DisplayPrimariesX[i] = scale(d.Primaries[color][0], positionUnit, positionUnit)
		m.DisplayPrimariesY[i] = scale(d.Primaries[color][1], positionUnit, positionUnit)
	}
	return m
}

// describe implements [format].
func (e *hevcEncoder) describe(p *picture, w *vulkan.EncodePicture) (header []byte, err error) {
	kind, slice, quantizer := vk.StdVideoH265PictureTypeIdr, vk.StdVideoH265SliceTypeI, e.quantizers.intra
	switch p.Type {
	case gop.Intra:
		kind = vk.StdVideoH265PictureTypeI
	case gop.Predicted:
		kind, slice, quantizer = vk.StdVideoH265PictureTypeP, vk.StdVideoH265SliceTypeP, e.quantizers.predicted
	case gop.Bidirectional:
		kind, slice, quantizer = vk.StdVideoH265PictureTypeB, vk.StdVideoH265SliceTypeB, e.quantizers.bidirectional
	}
	p.Data.keyOrder = p.Display
	if p.Type != gop.Key {
		p.Data.keyOrder = p.Previous.Data.keyOrder
	}
	p.Data.order = int32(p.Display - p.Data.keyOrder)

	lists := &vk.StdVideoEncodeH265ReferenceListsInfo{
		NumRefIdxL0ActiveMinus1: uint8(max(len(p.Backward)-1, 0)), NumRefIdxL1ActiveMinus1: uint8(max(len(p.Forward)-1, 0)),
	}
	setList(lists.RefPicList0[:], p.Backward)
	setList(lists.RefPicList1[:], p.Forward)
	info := &vk.StdVideoEncodeH265PictureInfo{
		PicType: kind, PicOrderCntVal: p.Data.order, RefLists: lists, ShortTermRefPicSet: hevcKept(p), LongTermRefPics: &vk.StdVideoEncodeH265LongTermRefPics{},
	}
	info.Flags.Bits = flags(
		flag{vk.StdVideoEncodeH265PictureInfoFlagsIsReference, p.IsReference},
		flag{vk.StdVideoEncodeH265PictureInfoFlagsIrapPicFlag, p.Type == gop.Key},
		flag{vk.StdVideoEncodeH265PictureInfoFlagsPicOutputFlag, true},
	)
	const middleQuantizer, mostCandidates = 26, 5
	if !e.constantQuantizer() {
		quantizer = 0
	}
	contents := &vk.StdVideoEncodeH265SliceSegmentHeader{
		SliceType: slice, MaxNumMergeCand: mostCandidates, SliceQpDelta: int8(quantizer - e.pps.InitQPMinus26 - middleQuantizer),
	}
	contents.Flags.Bits = flags(
		flag{vk.StdVideoEncodeH265SliceSegmentHeaderFlagsFirstSliceSegmentInPicFlag, true},
		flag{vk.StdVideoEncodeH265SliceSegmentHeaderFlagsSliceSaoLumaFlag, e.sps.SampleAdaptiveOffsetEnabledFlag},
		flag{vk.StdVideoEncodeH265SliceSegmentHeaderFlagsSliceSaoChromaFlag, e.sps.SampleAdaptiveOffsetEnabledFlag},
		flag{vk.StdVideoEncodeH265SliceSegmentHeaderFlagsNumRefIdxActiveOverrideFlag, max(len(p.Backward), len(p.Forward)) > 1},
		flag{vk.StdVideoEncodeH265SliceSegmentHeaderFlagsCollocatedFromL0Flag, true},
	)
	w.Info = unsafe.Pointer(&vk.VideoEncodeH265PictureInfoKHR{
		SType: vk.StructureTypeVideoEncodeH265PictureInfoKHR, StdPictureInfo: info, NaluSliceSegmentEntryCount: 1,
		NaluSliceSegmentEntries: &vk.VideoEncodeH265NaluSliceSegmentInfoKHR{
			SType: vk.StructureTypeVideoEncodeH265NaluSliceSegmentInfoKHR, ConstantQp: int32(quantizer), StdSliceSegmentHeader: contents,
		},
	})
	w.VideoReference.Info = unsafe.Pointer(&vk.VideoEncodeH265DpbSlotInfoKHR{
		SType:            vk.StructureTypeVideoEncodeH265DpbSlotInfoKHR,
		StdReferenceInfo: &vk.StdVideoEncodeH265ReferenceInfo{PicType: kind, PicOrderCntVal: p.Data.order},
	})

	if p.Type == gop.Key {
		if header, err = e.sequenceHeaders(); err != nil {
			return nil, err
		}
	}
	return e.appendMessages(header, hevcMessages, e.messages(p), func(list h2645.MessageList) any {
		return &hevc.RawSEI{RawNALUnitHeader: hevc.RawNALUnitHeader{NALUnitType: hevcMessages, NuhTemporalIDPlus1: 1}, MessageList: list}
	})
}

// hevcKept describes the pictures that the decoder keeps for a picture and for the next ones.
//
// Parameters:
//   - p: the picture. Its order is known.
func hevcKept(p *picture) *vk.StdVideoH265ShortTermRefPicSet {
	s := &vk.StdVideoH265ShortTermRefPicSet{}
	if p.Type == gop.Key {
		return s
	}
	used := slices.Concat(p.Backward, p.Forward)
	kept := slices.Clone(used)
	for _, r := range p.Kept {
		if r != p && !slices.Contains(kept, r) {
			kept = append(kept, r)
		}
	}
	slices.SortFunc(kept, func(a, b *picture) int { return int(a.Data.order - b.Data.order) })
	next, _ := slices.BinarySearchFunc(kept, p.Data.order, func(r *picture, order int32) int { return int(r.Data.order - order) })

	last := p.Data.order
	for i, r := range slices.Backward(kept[:next]) {
		i = next - 1 - i
		s.DeltaPocS0Minus1[i] = uint16(last - r.Data.order - 1)
		s.UsedByCurrPicS0Flag |= uint16(vk.Bool(slices.Contains(used, r)) << i)
		last = r.Data.order
	}
	last = p.Data.order
	for i, r := range kept[next:] {
		s.DeltaPocS1Minus1[i] = uint16(r.Data.order - last - 1)
		s.UsedByCurrPicS1Flag |= uint16(vk.Bool(slices.Contains(used, r)) << i)
		last = r.Data.order
	}
	s.NumNegativePics, s.NumPositivePics = uint8(next), uint8(len(kept)-next)
	return s
}
