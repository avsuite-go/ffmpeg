// AV1 video on a graphics card: the encoder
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
// Ported to Go from libavcodec/vulkan_encode_av1.c in FFmpeg 9.1.

package vulkancodec

import (
	"fmt"
	"math"
	"math/bits"
	"slices"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/av1"
	"github.com/avsuite-go/ffmpeg/avcodec/cbs"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/vulkan"
	"github.com/avsuite-go/ffmpeg/internal/gop"
)

// These are the units that a decoder does not need. The numbers are the same as in FFmpeg.
const (
	av1Display extraUnits = 1 << iota
	av1Light
	allAV1Units = av1Display | av1Light
)

const (
	av1References = len(vk.StdVideoEncodeAV1PictureInfo{}.RefFrameIdx) // The number of names for the references of a picture.
	av1Forward    = 4                                                  // The first name for a later reference.
	av1Golden     = 3
	av1NoPrimary  = 7 // The picture does not use the state of a different picture.
)

var (
	av1Units           = map[string]extraUnits{"hdr": allAV1Units}
	av1EncoderProfiles = map[string]int{"main": 0, "high": 1, "professional": 2}
	av1Tiers           = map[string]int{"main": 0, "high": 1}
	av1LevelNames      = map[string]int{
		"20": 0, "21": 1, "22": 2, "23": 3, "30": 4, "31": 5, "32": 6, "33": 7, "40": 8, "41": 9, "42": 10, "43": 11, "50": 12, "51": 13, "52": 14,
		"53": 15, "60": 16, "61": 17, "62": 18, "63": 19, "70": 20, "71": 21, "72": 22, "73": 23,
	}
)

func init() {
	registerEncoder("av1", "AV1", avcodec.AV1, []string{"tier"}, usual{0.8, 1.25, 1.25, 1, math.MaxUint8}, func(e *encoder) format {
		return &av1Encoder{encoder: e}
	})
}

// av1Encoder is the [format] for AV1. The slot of a picture in the memory of the card is also its number in the memory of the
// decoder.
type av1Encoder struct {
	*encoder
	units      extraUnits
	limits     vk.VideoEncodeAV1CapabilitiesKHR
	quantizers quantizers
	sequence   av1.RawSequenceHeader

	orders  [8]uint8   // The order of each picture in the memory of the decoder.
	shown   int64      // The number of pictures that the decoder shows until now.
	waiting []*picture // The hidden pictures.
	kept    []byte     // The data of the hidden pictures. It is in the packet of the next picture that the decoder shows.
}

// open implements [format].
func (e *av1Encoder) open(o *avutil.Options) (err error) {
	const unknown, largest = -99, 0xFFFF
	profile := o.NamedInt("profile", unknown, unknown, largest, av1EncoderProfiles)
	level := o.NamedInt("level", unknown, unknown, 0xFF, av1LevelNames)
	tier := o.NamedInt("tier", 0, 0, 1, av1Tiers)
	e.units = avutil.Flags(o, "units", allAV1Units, av1Units)
	if err := o.Err(); err != nil {
		return err
	}
	if profile == unknown {
		profile = av1UsualProfile(e.pool.Contents.Descriptor())
	}
	e.limits.SType = vk.StructureTypeVideoEncodeAV1CapabilitiesKHR
	e.session, err = e.examine(vulkan.EncodeAV1, vk.VideoCodecOperationEncodeAV1KHR, unsafe.Pointer(&vk.VideoEncodeAV1ProfileInfoKHR{
		SType: vk.StructureTypeVideoEncodeAV1ProfileInfoKHR, StdProfile: vk.StdVideoAV1Profile(profile),
	}), unsafe.Pointer(&e.limits))
	if err != nil {
		return err
	}
	e.settings.intraFactor, e.settings.bFactor = math.Abs(e.settings.intraFactor), math.Abs(e.settings.bFactor)
	if e.quantizers, err = e.selectRate(int(e.limits.MinQIndex), int(e.limits.MaxQIndex)); err != nil {
		return err
	}
	if !e.constantQuantizer() {
		const middle = 128
		e.quantizers = quantizers{middle, middle, middle}
	}
	structure := gop.NewStructure(e.groupLimits(), e.settings.group)
	if _, err := e.startSession(structure); err != nil {
		return err
	}
	if e.session.Slots > len(e.orders) {
		return fmt.Errorf("%d levels of bidirectional pictures in AV1: %w", structure.Depth, avutil.ErrUnsupported)
	}
	e.parameters.VideoDelay = 0 // The packets are in the order of the display.
	e.setSequence(profile, level, tier != 0)
	if err := e.useHeaders(); err != nil {
		return err
	}
	e.setRate(e.rateStructures(structure))
	return e.finish(profile, e.sequence.SeqLevelIdx[0], e.sequenceHeader)
}

// av1UsualProfile returns the profile for a format of the frames.
//
// Parameters:
//   - format: the format.
func av1UsualProfile(format *avutil.PixelDescriptor) int {
	switch {
	case format.Component[0].Depth > 10 || format.ChromaShiftX != 0 && format.ChromaShiftY == 0:
		return av1EncoderProfiles["professional"]
	case format.Components > 1 && format.ChromaShiftX == 0:
		return av1EncoderProfiles["high"]
	}
	return av1EncoderProfiles["main"]
}

// groupLimits returns what the encoder can do with references.
func (e *av1Encoder) groupLimits() gop.Limits {
	l := gop.Limits{Backward: 1, Forward: int(e.limits.MaxBidirectionalCompoundReferenceCount), KeepsB: true, ManyBackwards: true}
	if e.limits.MaxSingleReferenceCount == 0 {
		l.Backward = 0
	} else if e.limits.MaxSingleReferenceCount > 1 || e.limits.MaxUnidirectionalCompoundReferenceCount > 0 {
		l.Backward = 2
	}
	return l
}

// rateStructures returns the structures for the control of the bit rate.
//
// Parameters:
//   - s: the structure of the groups of pictures.
func (e *av1Encoder) rateStructures(s gop.Structure) (rate, layer unsafe.Pointer) {
	info := &vk.VideoEncodeAV1RateControlInfoKHR{
		SType:          vk.StructureTypeVideoEncodeAV1RateControlInfoKHR,
		Flags:          vk.VideoEncodeAV1RateControlReferencePatternFlatKHR | vk.VideoEncodeAV1RateControlRegularGopKHR,
		KeyFramePeriod: uint32(s.Size), GopFrameCount: uint32(s.Size), ConsecutiveBipredictiveFrameCount: uint32(s.B),
	}
	if !e.controlsRate() {
		return unsafe.Pointer(info), nil
	}
	info.TemporalLayerCount = 1
	limits := &vk.VideoEncodeAV1RateControlLayerInfoKHR{SType: vk.StructureTypeVideoEncodeAV1RateControlLayerInfoKHR}
	if q := uint32(max(e.settings.least, 0)); q > 0 {
		limits.UseMinQIndex, limits.MinQIndex = 1, vk.VideoEncodeAV1QIndexKHR{IntraQIndex: q, PredictiveQIndex: q, BipredictiveQIndex: q}
	}
	if q := uint32(max(e.settings.most, 0)); q > 0 {
		limits.UseMaxQIndex, limits.MaxQIndex = 1, vk.VideoEncodeAV1QIndexKHR{IntraQIndex: q, PredictiveQIndex: q, BipredictiveQIndex: q}
	}
	return unsafe.Pointer(info), unsafe.Pointer(limits)
}

// setSequence makes the sequence header.
//
// Parameters:
//   - profile, level: the profile and the level. A negative level selects the lowest sufficient one.
//   - highTier: the stream can have the higher bit rates of the level.
func (e *av1Encoder) setSequence(profile, level int, highTier bool) {
	const orderBits, driverSelects, vertical, colocated = 8, 2, 1, 2
	p, format := &e.parameters, e.pool.Contents.Descriptor()
	if level < 0 {
		demand := av1.Demand{Width: p.Width, Height: p.Height, BitRate: e.settings.bitRate, HighTier: highTier}
		if p.FrameRate.Num > 0 && p.FrameRate.Den > 0 {
			demand.FrameRate = p.FrameRate.Float()
		}
		if level = av1.GuessLevel(demand); level < 0 {
			e.warnings("The stream is too large for all levels. The encoder uses level 7.3.")
			level, highTier = av1LevelNames["73"], true
		}
	}
	depth := format.Component[0].Depth
	e.sequence = av1.RawSequenceHeader{
		SeqProfile: profile, FrameWidthBitsMinus1: bits.Len(uint(p.Width)) - 1, FrameHeightBitsMinus1: bits.Len(uint(p.Height)) - 1,
		MaxFrameWidthMinus1: p.Width - 1, MaxFrameHeightMinus1: p.Height - 1, EnableOrderHint: true, OrderHintBitsMinus1: orderBits - 1,
		Use128x128Superblock: e.limits.SuperblockSizes&vk.VideoEncodeAV1SuperblockSize128KHR != 0, SeqForceIntegerMV: driverSelects,
		ColorConfig: av1.RawColorConfig{
			HighBitdepth: depth > 8, TwelveBit: depth > 10, MonoChrome: format.Components == 1,
			ColorPrimaries: avutil.ColorCode(p.Color.Primaries), TransferCharacteristics: avutil.ColorCode(p.Color.Transfer),
			MatrixCoefficients: avutil.ColorCode(p.Color.Space), ColorRange: p.Color.Range == avutil.RangeFull,
			ColorDescriptionPresentFlag: p.Color.Primaries != avutil.PrimariesUnspecified || p.Color.Transfer != avutil.TransferUnspecified ||
				p.Color.Space != avutil.SpaceUnspecified,
			SubsamplingX: format.ChromaShiftX != 0 || format.Components == 1, SubsamplingY: format.ChromaShiftY != 0 || format.Components == 1,
		},
	}
	switch p.Color.Location {
	case avutil.ChromaLeft:
		e.sequence.ColorConfig.ChromaSamplePosition = vertical
	case avutil.ChromaTopleft:
		e.sequence.ColorConfig.ChromaSamplePosition = colocated
	}
	e.sequence.SeqLevelIdx[0], e.sequence.SeqTier[0] = level, highTier && level >= av1LevelNames["40"]
}

// useHeaders gives the sequence header to the driver. The driver can change some elements, thus the function reads them and gives
// them to the driver again.
func (e *av1Encoder) useHeaders() error {
	if err := e.setHeaders(e.driverHeaders()); err != nil {
		return err
	}
	units, err := e.driverUnits(nil)
	if err != nil {
		return err
	}
	for _, u := range units {
		unit, ok := u.Content.(*av1.OBU)
		if !ok || unit.SequenceHeader == nil {
			continue
		}
		s, h := &e.sequence, unit.SequenceHeader
		s.FrameWidthBitsMinus1, s.FrameHeightBitsMinus1 = h.FrameWidthBitsMinus1, h.FrameHeightBitsMinus1
		s.MaxFrameWidthMinus1, s.MaxFrameHeightMinus1 = h.MaxFrameWidthMinus1, h.MaxFrameHeightMinus1
		s.SeqChooseScreenContentTools, s.SeqForceScreenContentTools = h.SeqChooseScreenContentTools, h.SeqForceScreenContentTools
		s.SeqChooseIntegerMV, s.SeqForceIntegerMV = h.SeqChooseIntegerMV, h.SeqForceIntegerMV
	}
	return e.setHeaders(e.driverHeaders())
}

// driverHeaders returns the structure with the sequence header.
func (e *av1Encoder) driverHeaders() unsafe.Pointer {
	return unsafe.Pointer(&vk.VideoEncodeAV1SessionParametersCreateInfoKHR{
		SType: vk.StructureTypeVideoEncodeAV1SessionParametersCreateInfoKHR, StdSequenceHeader: av1Sequence(&e.sequence),
		StdDecoderModelInfo: &vk.StdVideoEncodeAV1DecoderModelInfo{}, StdOperatingPointCount: 1,
		StdOperatingPoints: &vk.StdVideoEncodeAV1OperatingPointInfo{
			SeqLevelIdx: uint8(e.sequence.SeqLevelIdx[0]), SeqTier: uint8(vk.Bool(e.sequence.SeqTier[0])),
		},
	})
}

// sequenceHeader returns the unit with the sequence header.
func (e *av1Encoder) sequenceHeader() ([]byte, error) {
	return e.write(av1.SequenceHeader, &av1.OBU{SequenceHeader: &e.sequence})
}

// write makes the data of a unit.
//
// Parameters:
//   - kind: the type of the unit.
//   - unit: the elements of the unit. The function sets the type in its header.
func (e *av1Encoder) write(kind av1.UnitType, unit *av1.OBU) ([]byte, error) {
	unit.Header.Type = int(kind)
	return e.stream.Write([]cbs.Unit{{Type: int(kind), Content: unit}})
}

// av1UnitHeader returns the first byte of a unit that has a size field.
//
// Parameters:
//   - kind: the type of the unit.
func av1UnitHeader(kind av1.UnitType) byte { return byte(kind)<<3 | 1<<1 }

// padding implements [format]. The size field always has two bytes.
func (e *av1Encoder) padding(size int) ([]byte, error) {
	const header, lastBit, filler = 3, 0x80, 0xAA
	content := size - header
	unit := append(make([]byte, 0, size), av1UnitHeader(av1.Padding), byte(content)|0x80, byte(content>>7))
	unit = append(unit, slices.Repeat([]byte{filler}, content-1)...)
	return append(unit, lastBit), nil
}

// metadata returns the units with the properties of the display and the light level.
//
// Parameters:
//   - p: the picture.
func (e *av1Encoder) metadata(p *picture) (data []byte, err error) {
	const lightLevel, display = 1, 2 // These are the types of the metadata.
	add := func(m *av1.RawMetadata) {
		unit, failure := e.write(av1.Metadata, &av1.OBU{Metadata: m})
		data = append(data, unit...)
		if failure != nil {
			err = failure
		}
	}
	if d, found := avutil.FindFrameData[avcodec.FrameMasteringDisplay](p.Frame.SideData); found && e.units&av1Display != 0 &&
		d.HasPrimaries != 0 && d.HasLuminance != 0 {
		const positionUnit, mostUnit, leastUnit = 1 << 16, 1 << 8, 1 << 14
		scale := func(r avcodec.SideRational, unit, most int64) int {
			return int(min(avutil.Rescale(int64(r.Num), unit, int64(r.Den), avutil.RoundNearest), most))
		}
		position := func(r avcodec.SideRational) int { return scale(r, positionUnit, math.MaxUint16) }
		m := &av1.RawMetadataHDRMDCV{
			WhitePointChromaticityX: position(d.WhitePoint[0]), WhitePointChromaticityY: position(d.WhitePoint[1]),
			LuminanceMax: scale(d.MaxLuminance, mostUnit, math.MaxUint32), LuminanceMin: scale(d.MinLuminance, leastUnit, math.MaxUint32),
		}
		for i, color := range d.Primaries {
			m.PrimaryChromaticityX[i], m.PrimaryChromaticityY[i] = position(color[0]), position(color[1])
		}
		add(&av1.RawMetadata{Type: display, HDRMDCV: m})
	}
	if l, found := avutil.FindFrameData[avcodec.FrameContentLight](p.Frame.SideData); found && e.units&av1Light != 0 {
		add(&av1.RawMetadata{Type: lightLevel, HDRCLL: &av1.RawMetadataHDRCLL{
			MaxCll: int(min(l.Max, math.MaxUint16)), MaxFall: int(min(l.MaxAverage, math.MaxUint16)),
		}})
	}
	return data, err
}

// av1Prediction tells the driver how a picture uses its references.
type av1Prediction struct {
	mode    vk.VideoEncodeAV1PredictionModeKHR
	slots   [av1References]int32 // The slot of the reference with each name, or -1.
	indexes [av1References]int8  // The number of the reference with each name in the memory of the decoder.
	primary uint8                // The name of the reference that gives its state.
}

// use gives a name to a reference. The result is false if the driver has no name for it.
//
// Parameters:
//   - r: the reference.
//   - first, end: the range of the names.
//   - mask: the names that the driver permits.
func (a *av1Prediction) use(r *picture, first, end int, mask uint32) (name int, ok bool) {
	for name = first; name < end; name++ {
		if a.slots[name] < 0 && mask>>name&1 != 0 {
			a.slots[name], a.indexes[name] = int32(r.Data.reference.Slot), int8(r.Data.reference.Slot)
			return name, true
		}
	}
	return 0, false
}

// predict selects the names of the references.
//
// Parameters:
//   - p: the picture.
func (e *av1Encoder) predict(p *picture) (a av1Prediction, err error) {
	a.primary = av1NoPrimary
	for i := range a.slots {
		a.slots[i] = -1
	}
	if p.Type != gop.Predicted && p.Type != gop.Bidirectional {
		a.mode = vk.VideoEncodeAV1PredictionModeIntraOnlyKHR
		return a, nil
	}
	nearest := p.Backward[len(p.Backward)-1]
	for i := range a.indexes { // Each name must have a picture, also if the driver does not use it.
		a.indexes[i] = int8(nearest.Data.reference.Slot)
	}
	mask, end := e.limits.SingleReferenceNameMask, av1References
	a.mode = vk.VideoEncodeAV1PredictionModeSingleReferenceKHR
	if p.Type == gop.Bidirectional {
		a.mode, mask, end = vk.VideoEncodeAV1PredictionModeBidirectionalCompoundKHR, e.limits.BidirectionalCompoundReferenceNameMask, av1Forward
	} else if len(p.Backward) > 1 && e.limits.MaxUnidirectionalCompoundReferenceCount > 0 {
		a.mode, mask = vk.VideoEncodeAV1PredictionModeUnidirectionalCompoundKHR, e.limits.UnidirectionalCompoundReferenceNameMask
	}
	primary, ok := a.use(nearest, 0, end, mask)
	a.primary = uint8(primary)
	if p.Type == gop.Bidirectional {
		next := p.Forward[len(p.Forward)-1]
		for i := av1Forward; i < av1References; i++ {
			a.indexes[i] = int8(next.Data.reference.Slot)
		}
		_, hasNext := a.use(next, av1Forward, av1References, mask)
		ok = ok && hasNext
	} else if len(p.Backward) > 1 {
		second := p.Backward[len(p.Backward)-2]
		a.indexes[av1Golden] = int8(second.Data.reference.Slot)
		a.use(second, primary+1, av1References, mask)
	}
	if !ok {
		return a, fmt.Errorf("the graphics card has no name for the references of a picture: %w", avutil.ErrUnsupported)
	}
	return a, nil
}

// showLater finds the pictures that the decoder shows after a picture.
//
// Parameters:
//   - p: the picture.
func (e *av1Encoder) showLater(p *picture) {
	if p.Data.hidden = p.Display > e.shown; p.Data.hidden {
		e.waiting = append(e.waiting, p)
		return
	}
	e.shown++
	for {
		i := slices.IndexFunc(e.waiting, func(w *picture) bool { return w.Display == e.shown })
		if i < 0 {
			return
		}
		p.Data.shows = append(p.Data.shows, e.waiting[i])
		e.waiting = slices.Delete(e.waiting, i, i+1)
		e.shown++
	}
}

// arrange implements [format]. Each packet has one picture that the decoder shows.
func (e *av1Encoder) arrange(p *picture, data []byte) []finished {
	if p.Data.hidden {
		e.kept = append(e.kept, data...)
		return nil
	}
	packets := []finished{{p, append(e.kept, data...), p.PTS}}
	e.kept = nil
	for _, w := range p.Data.shows {
		// The unit has the flag show_existing_frame, the number of the picture in the memory of the decoder, and the last bit.
		show := []byte{av1UnitHeader(av1.FrameHeader), 1, byte(0x80 | w.Data.reference.Slot<<4 | 0x08)}
		packets = append(packets, finished{w, show, w.PTS})
	}
	return packets
}

// describe implements [format].
func (e *av1Encoder) describe(p *picture, w *vulkan.EncodePicture) (header []byte, err error) {
	e.showLater(p)
	kind, group, quantizer := vk.StdVideoAV1FrameTypeInter, vk.VideoEncodeAV1RateControlGroupIntraKHR, e.quantizers.intra
	switch p.Type {
	case gop.Predicted:
		group, quantizer = vk.VideoEncodeAV1RateControlGroupPredictiveKHR, e.quantizers.predicted
	case gop.Bidirectional:
		group, quantizer = vk.VideoEncodeAV1RateControlGroupBipredictiveKHR, e.quantizers.bidirectional
	default:
		kind = vk.StdVideoAV1FrameTypeKey
	}
	p.Data.keyOrder = p.Display
	if p.Type != gop.Key {
		p.Data.keyOrder = p.Previous.Data.keyOrder
	}
	p.Data.order = int32(p.Display - p.Data.keyOrder)
	prediction, err := e.predict(p)
	if err != nil {
		return nil, err
	}

	order, slot := uint8(p.Data.order), w.VideoReference.Slot
	var refresh uint8 // The places in the memory of the decoder that get the picture.
	if p.Type == gop.Key {
		refresh = 0xFF
	} else if p.IsReference {
		refresh = 1 << slot
	}
	info := &vk.StdVideoEncodeAV1PictureInfo{
		FrameType: kind, CurrentFrameId: uint32(slot), OrderHint: order, PrimaryRefFrame: prediction.primary, RefreshFrameFlags: refresh,
		RenderWidthMinus1: uint16(e.parameters.Width - 1), RenderHeightMinus1: uint16(e.parameters.Height - 1),
		TxMode: vk.StdVideoAV1TxModeSelect, RefOrderHint: e.orders, RefFrameIdx: prediction.indexes,
		Quantization: &vk.StdVideoAV1Quantization{BaseQIdx: uint8(quantizer)}, Segmentation: &vk.StdVideoAV1Segmentation{},
		LoopFilter:      &vk.StdVideoAV1LoopFilter{UpdateModeDelta: 1, LoopFilterRefDeltas: [...]int8{1, 0, 0, 0, -1, 0, -1, -1}},
		CDEF:            &vk.StdVideoAV1CDEF{},
		LoopRestoration: &vk.StdVideoAV1LoopRestoration{LoopRestorationSize: [...]uint16{1, 1, 1}},
		GlobalMotion:    &vk.StdVideoAV1GlobalMotion{}, ExtensionHeader: &vk.StdVideoEncodeAV1ExtensionHeader{},
	}
	info.Flags.Bits = flags(
		flag{vk.StdVideoEncodeAV1PictureInfoFlagsErrorResilientMode, p.Type == gop.Key},
		flag{vk.StdVideoEncodeAV1PictureInfoFlagsRenderAndFrameSizeDifferent,
			e.sequence.MaxFrameWidthMinus1 != e.parameters.Width-1 || e.sequence.MaxFrameHeightMinus1 != e.parameters.Height-1},
		flag{vk.StdVideoEncodeAV1PictureInfoFlagsShowFrame, !p.Data.hidden},
		flag{vk.StdVideoEncodeAV1PictureInfoFlagsShowableFrame, p.Type != gop.Key},
	)
	for i := range e.orders {
		if refresh>>i&1 != 0 {
			e.orders[i] = order
		}
	}
	if !e.constantQuantizer() {
		quantizer = 0
	}
	w.Info = unsafe.Pointer(&vk.VideoEncodeAV1PictureInfoKHR{
		SType: vk.StructureTypeVideoEncodeAV1PictureInfoKHR, PredictionMode: prediction.mode, RateControlGroup: group,
		ConstantQIndex: uint32(quantizer), StdPictureInfo: info, ReferenceNameSlotIndices: prediction.slots,
	})
	w.VideoReference.Info = unsafe.Pointer(&vk.VideoEncodeAV1DpbSlotInfoKHR{
		SType: vk.StructureTypeVideoEncodeAV1DpbSlotInfoKHR,
		StdReferenceInfo: &vk.StdVideoEncodeAV1ReferenceInfo{
			RefFrameId: uint32(slot), FrameType: kind, OrderHint: order, ExtensionHeader: info.ExtensionHeader,
		},
	})
	if p.Type != gop.Key {
		return nil, nil
	}
	if header, err = e.sequenceHeader(); err != nil {
		return nil, err
	}
	metadata, err := e.metadata(p)
	return append(header, metadata...), err
}
