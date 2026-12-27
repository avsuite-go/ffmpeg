// H.264 video on a graphics card: the encoder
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
// Ported to Go from libavcodec/vulkan_encode_h264.c and libavcodec/hw_base_encode_h264.c in FFmpeg 9.1.

package vulkancodec

import (
	"fmt"
	"math/bits"
	"slices"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/cbs"
	"github.com/avsuite-go/ffmpeg/avcodec/h264"
	"github.com/avsuite-go/ffmpeg/avcodec/h2645"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/vulkan"
	"github.com/avsuite-go/ffmpeg/internal/gop"
)

// These are the types of the units that the encoder makes itself.
const (
	h264Messages = 6
	h264Sequence = 7
	h264Picture  = 8
	h264Filler   = 12

	h264HighestPriority = 3 // The priority of the units that other units need.
)

// extraUnits is a set of the units that a decoder does not need.
type extraUnits int

// These are the units. The numbers are the same as in FFmpeg.
const (
	unitDelimiter  extraUnits = 1 << iota // FFmpeg has this value, but it does not make the unit.
	unitTiming                            // The times for the buffer of the decoder.
	unitIdentifier                        // The name of the encoder.
	unitRecovery                          // A decoder can start at this picture.
	unitCaptions
	allUnits = unitDelimiter | unitTiming | unitIdentifier | unitRecovery | unitCaptions
)

var (
	h264Units = map[string]extraUnits{
		"aud": unitDelimiter, "identifier": unitIdentifier, "timing": unitTiming, "recovery": unitRecovery, "a53_cc": unitCaptions,
	}
	h264EncoderProfiles = map[string]int{"constrained_baseline": 578, "main": 77, "high": 100, "high444p": 244}
	h264LevelNames      = map[string]int{
		"1": 10, "1.1": 11, "1.2": 12, "1.3": 13, "2": 20, "2.1": 21, "2.2": 22, "3": 30, "3.1": 31, "3.2": 32, "4": 40, "4.1": 41, "4.2": 42,
		"5": 50, "5.1": 51, "5.2": 52, "6": 60, "6.1": 61, "6.2": 62,
	}
	entropyCoders = map[string]int{"cabac": 1, "vlc": 0}
)

// h264Identifier is the UUID of the message with the name of the encoder.
var h264Identifier = [16]byte{0x03, 0xfd, 0xf2, 0x0a, 0x5d, 0x4c, 0x05, 0x48, 0x20, 0x98, 0xca, 0x6b, 0x0c, 0x95, 0x30, 0x1c}

func init() {
	registerEncoder("h264", "H.264/AVC", avcodec.H264, []string{"coder"}, usual{1, 1, 0, -1, -1}, func(e *encoder) format {
		return &h264Encoder{encoder: e}
	})
}

// h264Encoder is the [format] for H.264.
type h264Encoder struct {
	*encoder
	profile    int
	units      extraUnits
	limits     vk.VideoEncodeH264CapabilitiesKHR
	quantizers quantizers

	sps  h264.RawSPS
	pps  h264.RawPPS
	keys int // The number of key pictures.
}

// open implements [format].
func (e *h264Encoder) open(o *avutil.Options) (err error) {
	const unknown, largest = -99, 0xFFFF
	profile := o.NamedInt("profile", unknown, unknown, largest, h264EncoderProfiles)
	level := o.NamedInt("level", unknown, unknown, 0xFF, h264LevelNames)
	e.units = avutil.Flags(o, "units", allUnits, h264Units)
	arithmetic := o.NamedInt("coder", 1, 0, 1, entropyCoders) != 0
	if err := o.Err(); err != nil {
		return err
	}
	if info := e.pool.Contents.Descriptor(); info.Components == 1 || info.ChromaShiftX != 1 || info.ChromaShiftY != 1 {
		return fmt.Errorf("H.264 with the pixel format %s: %w", e.pool.Contents, avutil.ErrUnsupported)
	}
	if err := e.selectProfile(profile, profile != unknown); err != nil {
		return err
	}
	if e.quantizers, err = e.selectRate(int(e.limits.MinQp), int(e.limits.MaxQp)); err != nil {
		return err
	}
	if e.constantQuantizer() {
		e.units &^= unitTiming // The times need a bit rate.
	}
	structure := gop.NewStructure(e.groupLimits(), e.settings.group)
	kept, err := e.startSession(structure)
	if err != nil {
		return err
	}
	e.setSequence(structure, kept, level)
	e.setPicture(arithmetic)
	if err := e.useHeaders(); err != nil {
		return err
	}
	e.setRate(e.rateStructures(structure))
	return e.finish(e.profile, e.sps.LevelIDC, e.sequenceHeaders)
}

// selectProfile finds the best profile that the card has.
//
// Parameters:
//   - profile: the profile of the user.
//   - selected: the user selected a profile.
func (e *h264Encoder) selectProfile(profile int, selected bool) (err error) {
	names := []string{"high", "main", "constrained_baseline"}
	if e.pool.Contents.Descriptor().Component[0].Depth > 8 {
		names = []string{"high444p"}
	}
	candidates := []int{profile}
	if !selected {
		candidates = nil
		for _, name := range names {
			candidates = append(candidates, h264EncoderProfiles[name])
		}
	}
	for _, e.profile = range candidates {
		e.limits = vk.VideoEncodeH264CapabilitiesKHR{SType: vk.StructureTypeVideoEncodeH264CapabilitiesKHR}
		e.session, err = e.examine(vulkan.EncodeH264, vk.VideoCodecOperationEncodeH264KHR, unsafe.Pointer(&vk.VideoEncodeH264ProfileInfoKHR{
			SType: vk.StructureTypeVideoEncodeH264ProfileInfoKHR, StdProfileIdc: vk.StdVideoH264ProfileIdc(e.profile & 0xFF),
		}), unsafe.Pointer(&e.limits))
		if err == nil {
			return nil
		}
	}
	return err
}

// groupLimits returns what the encoder can do with references.
func (e *h264Encoder) groupLimits() gop.Limits {
	l := nalLimits(e.limits.MaxPPictureL0ReferenceCount, e.limits.MaxBPictureL0ReferenceCount, e.limits.MaxL1ReferenceCount)
	if e.profile == h264EncoderProfiles["constrained_baseline"] {
		l.Forward = 0
	}
	return l
}

// rateStructures returns the structures for the control of the bit rate.
//
// Parameters:
//   - s: the structure of the groups of pictures.
func (e *h264Encoder) rateStructures(s gop.Structure) (rate, layer unsafe.Pointer) {
	info := &vk.VideoEncodeH264RateControlInfoKHR{
		SType:     vk.StructureTypeVideoEncodeH264RateControlInfoKHR,
		Flags:     vk.VideoEncodeH264RateControlReferencePatternFlatKHR | vk.VideoEncodeH264RateControlRegularGopKHR,
		IdrPeriod: uint32(s.Size), GopFrameCount: uint32(s.Size), ConsecutiveBFrameCount: uint32(s.B),
	}
	if !e.controlsRate() {
		return unsafe.Pointer(info), nil
	}
	info.TemporalLayerCount = 1
	limits := &vk.VideoEncodeH264RateControlLayerInfoKHR{SType: vk.StructureTypeVideoEncodeH264RateControlLayerInfoKHR}
	if q := int32(e.settings.least); q > 0 {
		limits.UseMinQp, limits.MinQp = 1, vk.VideoEncodeH264QpKHR{QpI: q, QpP: q, QpB: q}
	}
	if q := int32(e.settings.most); q > 0 {
		limits.UseMaxQp, limits.MaxQp = 1, vk.VideoEncodeH264QpKHR{QpI: q, QpP: q, QpB: q}
	}
	return unsafe.Pointer(info), unsafe.Pointer(limits)
}

// setSequence makes the sequence parameter set.
//
// Parameters:
//   - s: the structure of the groups of pictures.
//   - kept: the largest number of references that a decoder keeps.
//   - level: the level, or a negative number.
func (e *h264Encoder) setSequence(s gop.Structure, kept, level int) {
	const block = 16
	p, main := &e.parameters, e.profile == h264EncoderProfiles["main"]
	high := e.profile == h264EncoderProfiles["high"]
	columns, rows := (p.Width+block-1)/block, (p.Height+block-1)/block
	depth := e.pool.Contents.Descriptor().Component[0].Depth
	e.sps = h264.RawSPS{
		RawNALUnitHeader: h264.RawNALUnitHeader{NALRefIDC: h264HighestPriority, NALUnitType: h264Sequence},
		ProfileIDC:       e.profile & 0xFF, LevelIDC: level, ChromaFormatIDC: 1, BitDepthLumaMinus8: depth - 8, BitDepthChromaMinus8: depth - 8,
		ConstraintSetFlag:     [6]bool{1: main || e.profile == h264EncoderProfiles["constrained_baseline"], 3: high && s.Size == 1, 4: main || high, 5: (main || high) && s.B == 0},
		Log2MaxFrameNumMinus4: 4, PicOrderCntType: 2, MaxNumRefFrames: kept, PicWidthInMBsMinus1: columns - 1, PicHeightInMapUnitsMinus1: rows - 1,
		FrameMBsOnlyFlag: true, Direct8x8InferenceFlag: true, VUIParametersPresentFlag: true,
	}
	h := &e.sps
	if s.Depth > 0 {
		h.PicOrderCntType, h.Log2MaxPicOrderCntLsbMinus4 = 0, orderBits(s)-4
	}
	if level < 0 {
		rate := 0
		if p.FrameRate.Num > 0 && p.FrameRate.Den > 0 {
			rate = p.FrameRate.Num / p.FrameRate.Den
		}
		if h.LevelIDC = h264.GuessLevel(h.ProfileIDC, e.settings.bitRate, rate, columns, rows, kept); h.LevelIDC == 0 {
			e.warnings("The stream is too large for all levels. The encoder uses level 6.2.")
			h.LevelIDC = h264LevelNames["6.2"]
		}
	}
	h.FrameCrop = h2645.RawWindow{RightOffset: (block*columns - p.Width) / 2, BottomOffset: (block*rows - p.Height) / 2}
	h.FrameCrop.Flag = block*columns != p.Width || block*rows != p.Height

	units, scale, constant := ticks(p)
	h.VUI = h264.RawVUI{
		RawDisplay: display(p), TimingInfoPresentFlag: true, NumUnitsInTick: units, TimeScale: 2 * scale, FixedFrameRateFlag: constant,
		BitstreamRestrictionFlag: true, MotionVectorsOverPicBoundariesFlag: true, Log2MaxMVLengthHorizontal: 15, Log2MaxMVLengthVertical: 15,
		MaxNumReorderFrames: s.Depth, MaxDecFrameBuffering: s.Depth + 1,
	}
	if e.units&unitTiming != 0 {
		h.VUI.NALHRDParametersPresentFlag = true
		h.VUI.NALHRDParameters = h264Buffer(int(e.settings.bitRate), int(e.settings.buffer))
	} else {
		h.VUI.LowDelayHRDFlag = !constant
	}
}

// h264Buffer describes the buffer of the decoder.
//
// Parameters:
//   - rate: the bit rate.
//   - size: the size of the buffer in bits.
func h264Buffer(rate, size int) h264.RawHRD {
	const rateShift, sizeShift, digits, largest = 6, 4, 15, 15
	// scale returns the number of low bits that a value loses, because the headers have only a small number of digits.
	scale := func(value, shift int) int { return min(max(bits.Len(uint(value))-1-digits-shift, 0), largest) }
	h := h264.RawHRD{
		BitRateScale: scale(rate, rateShift), CPBSizeScale: scale(size, sizeShift),
		InitialCPBRemovalDelayLengthMinus1: 23, CPBRemovalDelayLengthMinus1: 23, DPBOutputDelayLengthMinus1: 7,
	}
	h.BitRateValueMinus1[0] = max(rate>>(h.BitRateScale+rateShift)-1, 0)
	h.CPBSizeValueMinus1[0] = max(size>>(h.CPBSizeScale+sizeShift)-1, 0)
	return h
}

// setPicture makes the picture parameter set.
//
// Parameters:
//   - arithmetic: use CABAC and not CAVLC.
func (e *h264Encoder) setPicture(arithmetic bool) {
	const usualQuantizer = 26
	e.pps = h264.RawPPS{
		RawNALUnitHeader:      h264.RawNALUnitHeader{NALRefIDC: h264HighestPriority, NALUnitType: h264Picture},
		EntropyCodingModeFlag: arithmetic && e.profile != h264EncoderProfiles["constrained_baseline"], PicInitQPMinus26: e.quantizers.intra - usualQuantizer,
	}
	if e.sps.ProfileIDC < h264EncoderProfiles["high"] {
		return
	}
	lists := e.limits.StdSyntaxFlags&vk.VideoEncodeH264StdScalingMatrixPresentFlagSetKHR != 0
	e.sps.Scaling.MatrixPresentFlag, e.pps.Scaling.MatrixPresentFlag = lists, lists
	e.pps.MoreData, e.pps.Transform8x8ModeFlag = true, e.limits.StdSyntaxFlags&vk.VideoEncodeH264StdTransform8x8ModeFlagSetKHR != 0
}

// useHeaders gives the parameter sets to the driver. The driver can change the picture parameter set, thus the function reads it
// and gives it to the driver again.
func (e *h264Encoder) useHeaders() error {
	if err := e.setHeaders(e.driverHeaders()); err != nil {
		return err
	}
	units, err := e.driverUnits(unsafe.Pointer(&vk.VideoEncodeH264SessionParametersGetInfoKHR{
		SType: vk.StructureTypeVideoEncodeH264SessionParametersGetInfoKHR, WriteStdSPS: 1, WriteStdPPS: 1,
	}))
	if err != nil {
		return err
	}
	for _, u := range units {
		if pps, ok := u.Content.(*h264.RawPPS); ok {
			e.pps = *pps
			return e.setHeaders(e.driverHeaders())
		}
	}
	return nil
}

// driverHeaders returns the structure with the parameter sets.
func (e *h264Encoder) driverHeaders() unsafe.Pointer {
	return unsafe.Pointer(&vk.VideoEncodeH264SessionParametersCreateInfoKHR{
		SType: vk.StructureTypeVideoEncodeH264SessionParametersCreateInfoKHR, MaxStdSPSCount: 1, MaxStdPPSCount: 1,
		ParametersAddInfo: &vk.VideoEncodeH264SessionParametersAddInfoKHR{
			SType:       vk.StructureTypeVideoEncodeH264SessionParametersAddInfoKHR,
			StdSPSCount: 1, StdSPSs: h264RawSPS(&e.sps), StdPPSCount: 1, StdPPSs: h264RawPPS(&e.pps),
		},
	})
}

// h264RawSPS converts a sequence parameter set.
//
// Parameters:
//   - s: the parameter set.
func h264RawSPS(s *h264.RawSPS) *vk.StdVideoH264SequenceParameterSet {
	p := &vk.StdVideoH264SequenceParameterSet{
		ProfileIdc: vk.StdVideoH264ProfileIdc(s.ProfileIDC), LevelIdc: h264Level(uint8(s.LevelIDC)),
		ChromaFormatIdc:    vk.StdVideoH264ChromaFormatIdc(s.ChromaFormatIDC),
		BitDepthLumaMinus8: uint8(s.BitDepthLumaMinus8), BitDepthChromaMinus8: uint8(s.BitDepthChromaMinus8),
		Log2MaxFrameNumMinus4: uint8(s.Log2MaxFrameNumMinus4), PicOrderCntType: vk.StdVideoH264PocType(s.PicOrderCntType),
		Log2MaxPicOrderCntLsbMinus4: uint8(s.Log2MaxPicOrderCntLsbMinus4), MaxNumRefFrames: uint8(s.MaxNumRefFrames),
		PicWidthInMbsMinus1: uint32(s.PicWidthInMBsMinus1), PicHeightInMapUnitsMinus1: uint32(s.PicHeightInMapUnitsMinus1),
		FrameCropRightOffset: uint32(s.FrameCrop.RightOffset), FrameCropBottomOffset: uint32(s.FrameCrop.BottomOffset),
		SequenceParameterSetVui: h264VUI(&s.VUI), ScalingLists: &vk.StdVideoH264ScalingLists{UseDefaultScalingMatrixMask: 1},
	}
	p.Flags.Bits = flags(
		flag{vk.StdVideoH264SpsFlagsConstraintSet1Flag, s.ConstraintSetFlag[1]},
		flag{vk.StdVideoH264SpsFlagsConstraintSet3Flag, s.ConstraintSetFlag[3]},
		flag{vk.StdVideoH264SpsFlagsConstraintSet4Flag, s.ConstraintSetFlag[4]},
		flag{vk.StdVideoH264SpsFlagsConstraintSet5Flag, s.ConstraintSetFlag[5]},
		flag{vk.StdVideoH264SpsFlagsDirect8x8InferenceFlag, s.Direct8x8InferenceFlag},
		flag{vk.StdVideoH264SpsFlagsFrameMbsOnlyFlag, s.FrameMBsOnlyFlag},
		flag{vk.StdVideoH264SpsFlagsFrameCroppingFlag, s.FrameCrop.Flag},
		flag{vk.StdVideoH264SpsFlagsSeqScalingMatrixPresentFlag, s.Scaling.MatrixPresentFlag},
		flag{vk.StdVideoH264SpsFlagsVuiParametersPresentFlag, s.VUIParametersPresentFlag},
	)
	return p
}

// h264VUI converts the usability information of a sequence.
//
// Parameters:
//   - v: the information.
func h264VUI(v *h264.RawVUI) *vk.StdVideoH264SequenceParameterSetVui {
	h := &v.NALHRDParameters
	buffer := &vk.StdVideoH264HrdParameters{
		BitRateScale: uint8(h.BitRateScale), CpbSizeScale: uint8(h.CPBSizeScale),
		InitialCpbRemovalDelayLengthMinus1: uint32(h.InitialCPBRemovalDelayLengthMinus1),
		CpbRemovalDelayLengthMinus1:        uint32(h.CPBRemovalDelayLengthMinus1), DpbOutputDelayLengthMinus1: uint32(h.DPBOutputDelayLengthMinus1),
	}
	buffer.BitRateValueMinus1[0], buffer.CpbSizeValueMinus1[0] = uint32(h.BitRateValueMinus1[0]), uint32(h.CPBSizeValueMinus1[0])
	p := &vk.StdVideoH264SequenceParameterSetVui{
		AspectRatioIdc: vk.StdVideoH264AspectRatioIdc(v.AspectRatioIDC), SarWidth: uint16(v.SARWidth), SarHeight: uint16(v.SARHeight),
		VideoFormat: uint8(v.VideoFormat), ColourPrimaries: uint8(v.ColourPrimaries), TransferCharacteristics: uint8(v.TransferCharacteristics),
		MatrixCoefficients: uint8(v.MatrixCoefficients), NumUnitsInTick: uint32(v.NumUnitsInTick), TimeScale: uint32(v.TimeScale),
		MaxNumReorderFrames: uint8(v.MaxNumReorderFrames), MaxDecFrameBuffering: uint8(v.MaxDecFrameBuffering),
		ChromaSampleLocTypeTopField: uint8(v.ChromaSampleLocTypeTopField), ChromaSampleLocTypeBottomField: uint8(v.ChromaSampleLocTypeBottomField),
		HrdParameters: buffer,
	}
	p.Flags.Bits = flags(
		flag{vk.StdVideoH264SpsVuiFlagsAspectRatioInfoPresentFlag, v.AspectRatioInfoPresentFlag},
		flag{vk.StdVideoH264SpsVuiFlagsVideoSignalTypePresentFlag, v.VideoSignalTypePresentFlag},
		flag{vk.StdVideoH264SpsVuiFlagsVideoFullRangeFlag, v.VideoFullRangeFlag},
		flag{vk.StdVideoH264SpsVuiFlagsColorDescriptionPresentFlag, v.ColourDescriptionPresentFlag},
		flag{vk.StdVideoH264SpsVuiFlagsChromaLocInfoPresentFlag, v.ChromaLocInfoPresentFlag},
		flag{vk.StdVideoH264SpsVuiFlagsTimingInfoPresentFlag, v.TimingInfoPresentFlag},
		flag{vk.StdVideoH264SpsVuiFlagsFixedFrameRateFlag, v.FixedFrameRateFlag},
		flag{vk.StdVideoH264SpsVuiFlagsBitstreamRestrictionFlag, v.BitstreamRestrictionFlag},
		flag{vk.StdVideoH264SpsVuiFlagsNalHrdParametersPresentFlag, v.NALHRDParametersPresentFlag},
	)
	return p
}

// h264RawPPS converts a picture parameter set.
//
// Parameters:
//   - s: the parameter set.
func h264RawPPS(s *h264.RawPPS) *vk.StdVideoH264PictureParameterSet {
	p := &vk.StdVideoH264PictureParameterSet{
		NumRefIdxL0DefaultActiveMinus1: uint8(s.NumRefIdxDefaultActiveMinus1[0]), NumRefIdxL1DefaultActiveMinus1: uint8(s.NumRefIdxDefaultActiveMinus1[1]),
		WeightedBipredIdc: vk.StdVideoH264WeightedBipredIdc(s.WeightedBipredIDC), PicInitQpMinus26: int8(s.PicInitQPMinus26),
		PicInitQsMinus26: int8(s.PicInitQSMinus26), ChromaQpIndexOffset: int8(s.ChromaQPIndexOffset),
		SecondChromaQpIndexOffset: int8(s.SecondChromaQPIndexOffset), ScalingLists: &vk.StdVideoH264ScalingLists{UseDefaultScalingMatrixMask: 1},
	}
	p.Flags.Bits = flags(
		flag{vk.StdVideoH264PpsFlagsTransform8x8ModeFlag, s.Transform8x8ModeFlag},
		flag{vk.StdVideoH264PpsFlagsRedundantPicCntPresentFlag, s.RedundantPicCntPresentFlag},
		flag{vk.StdVideoH264PpsFlagsConstrainedIntraPredFlag, s.ConstrainedIntraPredFlag},
		flag{vk.StdVideoH264PpsFlagsDeblockingFilterControlPresentFlag, s.DeblockingFilterControlPresentFlag},
		flag{vk.StdVideoH264PpsFlagsWeightedPredFlag, s.WeightedPredFlag},
		flag{vk.StdVideoH264PpsFlagsBottomFieldPicOrderInFramePresentFlag, s.BottomFieldPicOrderInFramePresentFlag},
		flag{vk.StdVideoH264PpsFlagsEntropyCodingModeFlag, s.EntropyCodingModeFlag},
		flag{vk.StdVideoH264PpsFlagsPicScalingMatrixPresentFlag, s.Scaling.MatrixPresentFlag},
	)
	return p
}

// sequenceHeaders returns the units with the parameter sets.
func (e *h264Encoder) sequenceHeaders() ([]byte, error) {
	return e.stream.Write([]cbs.Unit{{Type: h264Sequence, Content: &e.sps}, {Type: h264Picture, Content: &e.pps}})
}

// padding implements [format].
func (e *h264Encoder) padding(size int) ([]byte, error) {
	const headerAndEnd = 6 // The filler has the start code, a header of 1 byte and the last bit.
	return e.stream.Write([]cbs.Unit{{Type: h264Filler, Content: &h264.RawFiller{
		RawNALUnitHeader: h264.RawNALUnitHeader{NALUnitType: h264Filler}, Size: size - headerAndEnd,
	}}})
}

// messages returns the information that a decoder does not need.
//
// Parameters:
//   - p: the picture.
func (e *h264Encoder) messages(p *picture) (list []h2645.Message) {
	add := func(kind int, payload any) { list = append(list, h2645.Message{Type: kind, Payload: payload}) }
	if e.units&unitIdentifier != 0 && p.Order == 0 {
		name := fmt.Sprintf("%s / Vulkan video / %s\x00", avcodec.Version, e.driver.Name)
		add(h2645.MessageUserDataUnregistered, &h2645.RawUserDataUnregistered{UUID: h264Identifier, Data: []byte(name)})
	}
	if e.units&unitTiming != 0 {
		if p.Type == gop.Key {
			const clock = 90000
			period := &h264.RawBufferingPeriod{}
			period.NAL.InitialCPBRemovalDelay[0] = max(int(clock*e.settings.fullness/e.settings.buffer), 1)
			add(h2645.MessageBufferingPeriod, period)
		}
		add(h2645.MessagePictureTiming, &h264.RawPictureTiming{
			CPBRemovalDelay: int(2 * (p.Order - p.Data.keyOrder)), DPBOutputDelay: int(2 * (p.Display - p.Order + int64(e.queue.Depth))),
		})
	}
	if e.units&unitRecovery != 0 && p.Type == gop.Intra {
		add(h2645.MessageRecoveryPoint, &h264.RawRecoveryPoint{ExactMatchFlag: true, BrokenLinkFlag: e.queue.B > 0})
	}
	if e.units&unitCaptions != 0 {
		list = append(list, captions(p)...)
	}
	return list
}

// describe implements [format].
func (e *h264Encoder) describe(p *picture, w *vulkan.EncodePicture) (header []byte, err error) {
	kind, slice, quantizer := vk.StdVideoH264PictureTypeIdr, vk.StdVideoH264SliceTypeI, e.quantizers.intra
	switch p.Type {
	case gop.Intra:
		kind = vk.StdVideoH264PictureTypeI
	case gop.Predicted:
		kind, slice, quantizer = vk.StdVideoH264PictureTypeP, vk.StdVideoH264SliceTypeP, e.quantizers.predicted
	case gop.Bidirectional:
		kind, slice, quantizer = vk.StdVideoH264PictureTypeB, vk.StdVideoH264SliceTypeB, e.quantizers.bidirectional
	}
	if p.Type == gop.Key {
		p.Data.keyOrder = p.Display
		e.keys++
	} else {
		last := p.Previous
		p.Data.keyOrder, p.Data.number = last.Data.keyOrder, last.Data.number
		if last.IsReference {
			p.Data.number++
		}
	}
	p.Data.order = int32(p.Display - p.Data.keyOrder)
	if e.sps.PicOrderCntType == 2 {
		p.Data.order *= 2
	}

	lists := h264Lists(p)
	info := &vk.StdVideoEncodeH264PictureInfo{
		IdrPicId: uint16(e.keys - 1), PrimaryPicType: kind, FrameNum: uint32(p.Data.number), PicOrderCnt: p.Data.order, RefLists: lists,
	}
	info.Flags.Bits = flags(
		flag{vk.StdVideoEncodeH264PictureInfoFlagsIdrPicFlag, p.Type == gop.Key},
		flag{vk.StdVideoEncodeH264PictureInfoFlagsIsReference, p.IsReference},
		flag{vk.StdVideoEncodeH264PictureInfoFlagsAdaptiveRefPicMarkingModeFlag, lists.RefPicMarkingOpCount > 0},
	)
	const usualQuantizer = 26
	if !e.constantQuantizer() {
		quantizer = 0
	}
	contents := &vk.StdVideoEncodeH264SliceHeader{SliceType: slice, SliceQpDelta: int8(quantizer - e.pps.PicInitQPMinus26 - usualQuantizer)}
	contents.Flags.Bits = vk.StdVideoEncodeH264SliceHeaderFlagsDirectSpatialMvPredFlag
	w.Info = unsafe.Pointer(&vk.VideoEncodeH264PictureInfoKHR{
		SType: vk.StructureTypeVideoEncodeH264PictureInfoKHR, StdPictureInfo: info, NaluSliceEntryCount: 1,
		NaluSliceEntries: &vk.VideoEncodeH264NaluSliceInfoKHR{
			SType: vk.StructureTypeVideoEncodeH264NaluSliceInfoKHR, ConstantQp: int32(quantizer), StdSliceHeader: contents,
		},
	})
	w.VideoReference.Info = unsafe.Pointer(&vk.VideoEncodeH264DpbSlotInfoKHR{
		SType:            vk.StructureTypeVideoEncodeH264DpbSlotInfoKHR,
		StdReferenceInfo: &vk.StdVideoEncodeH264ReferenceInfo{PrimaryPicType: kind, FrameNum: info.FrameNum, PicOrderCnt: info.PicOrderCnt},
	})

	if p.Type == gop.Key {
		if header, err = e.sequenceHeaders(); err != nil {
			return nil, err
		}
	}
	return e.appendMessages(header, h264Messages, e.messages(p), func(list h2645.MessageList) any {
		return &h264.RawSEI{RawNALUnitHeader: h264.RawNALUnitHeader{NALUnitType: h264Messages}, MessageList: list}
	})
}

// h264Lists describes the references of a picture and the changes to the memory of the decoder.
//
// Parameters:
//   - p: the picture. Its order and its number are known.
func h264Lists(p *picture) *vk.StdVideoEncodeH264ReferenceListsInfo {
	l := &vk.StdVideoEncodeH264ReferenceListsInfo{}
	setList(l.RefPicList0[:], p.Backward)
	setList(l.RefPicList1[:], p.Forward)
	l.NumRefIdxL0ActiveMinus1, l.NumRefIdxL1ActiveMinus1 = uint8(max(len(p.Backward)-1, 0)), uint8(max(len(p.Forward)-1, 0))
	if p.Type == gop.Key {
		return l
	}

	if p.IsReference {
		var removals []vk.StdVideoEncodeH264RefPicMarkingEntry
		for _, old := range p.Previous.Kept {
			if !slices.Contains(p.Kept, old) {
				removals = append(removals, vk.StdVideoEncodeH264RefPicMarkingEntry{
					MemoryManagementControlOperation: vk.StdVideoH264MemMgmtControlOpUnmarkShortTerm,
					DifferenceOfPicNumsMinus1:        uint16(p.Data.number - old.Data.number - 1),
				})
			}
		}
		if removals != nil {
			removals = append(removals, vk.StdVideoEncodeH264RefPicMarkingEntry{MemoryManagementControlOperation: vk.StdVideoH264MemMgmtControlOpEnd})
			l.RefPicMarkingOperations, l.RefPicMarkingOpCount = &removals[0], uint8(len(removals))
		}
	}
	if p.Type == gop.Intra {
		return l
	}
	usual := h264UsualLists(p)
	if changes := h264Changes(p, p.Backward, usual[0]); changes != nil {
		l.Flags.Bits |= vk.StdVideoEncodeH264ReferenceListsInfoFlagsRefPicListModificationFlagL0
		l.RefList0ModOperations, l.RefList0ModOpCount = &changes[0], uint8(len(changes))
	}
	if changes := h264Changes(p, p.Forward, usual[1]); changes != nil {
		l.Flags.Bits |= vk.StdVideoEncodeH264ReferenceListsInfoFlagsRefPicListModificationFlagL1
		l.RefList1ModOperations, l.RefList1ModOpCount = &changes[0], uint8(len(changes))
	}
	return l
}

// h264UsualLists returns the references in the order that a decoder uses if the stream does not change it. The first list starts
// with the nearest earlier picture, and the second list starts with the nearest later picture.
//
// Parameters:
//   - p: the picture. Its order and its number are known.
func h264UsualLists(p *picture) (lists [2][]*picture) {
	if p.Type == gop.Predicted {
		lists[0] = slices.Clone(p.Previous.Kept)
		slices.SortStableFunc(lists[0], func(a, b *picture) int { return b.Data.number - a.Data.number })
		return lists
	}
	var earlier, later []*picture
	for _, r := range p.Previous.Kept {
		if r.Data.order < p.Data.order {
			earlier = append(earlier, r)
		} else {
			later = append(later, r)
		}
	}
	slices.SortFunc(earlier, func(a, b *picture) int { return int(b.Data.order - a.Data.order) })
	slices.SortFunc(later, func(a, b *picture) int { return int(a.Data.order - b.Data.order) })
	lists[0], lists[1] = slices.Concat(earlier, later), slices.Concat(later, earlier)
	if len(lists[1]) > 1 && slices.Equal(lists[0], lists[1]) {
		lists[1][0], lists[1][1] = lists[1][1], lists[1][0]
	}
	return lists
}

// h264Changes returns the operations that put the references at the start of a list. The last operation is the end marker. The
// result is nil if they are there already.
//
// Parameters:
//   - p: the picture.
//   - references: the references in the necessary order.
//   - usual: the usual list.
func h264Changes(p *picture, references, usual []*picture) (changes []vk.StdVideoEncodeH264RefListModEntry) {
	if slices.Equal(references, usual[:min(len(references), len(usual))]) {
		return nil
	}
	number := p.Data.number
	for _, r := range references {
		change := vk.StdVideoEncodeH264RefListModEntry{
			ModificationOfPicNumsIdc: vk.StdVideoH264ModificationOfPicNumsIdcShortTermSubtract, AbsDiffPicNumMinus1: uint16(number - r.Data.number - 1),
		}
		if r.Data.number > number {
			change = vk.StdVideoEncodeH264RefListModEntry{
				ModificationOfPicNumsIdc: vk.StdVideoH264ModificationOfPicNumsIdcShortTermAdd, AbsDiffPicNumMinus1: uint16(r.Data.number - number - 1),
			}
		}
		changes = append(changes, change)
		number = r.Data.number
	}
	return append(changes, vk.StdVideoEncodeH264RefListModEntry{ModificationOfPicNumsIdc: vk.StdVideoH264ModificationOfPicNumsIdcEnd})
}
