// AC-4 decoder
// Copyright (c) 2019 Paul B Mahol
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 3 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from libavcodec/ac4dec.c in librempeg, and changed to agree with the standard ETSI TS 103 190.

package ac4

import (
	"math"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audiodec"
)

// The slots for the tracks of a frame. The names are the ones of the standard.
const (
	slotA      = iota // Usually left.
	slotB             // Usually right.
	slotC             // Usually centre.
	slotD             // Usually surround left.
	slotE             // Usually surround right.
	slotF             // The additional channels.
	slotG             //
	slotH             //
	slotI             //
	slotJ             //
	slotK             //
	slotL             //
	slotM             //
	slotLow    = 22   // The channel for low frequencies.
	slotLowTwo = 23
	slotCount  = 24
)

// frameInfo contains the parameters that all channels of a frame have in common.
type frameInfo struct {
	base          int // The number of samples of a channel in a frame.
	slots         int // The number of time slots of the filter bank.
	slotSize      int // The number of these time slots for one time slot of an extension.
	is48          bool
	isIndependent bool // The decoder can decode the frame without the one before it.
	sequence      int
}

// newFrameInfo calculates the parameters.
//
// Parameters:
//   - base: the length of a frame.
func newFrameInfo(base int) frameInfo {
	f := frameInfo{base: base, slots: base / bandCount, slotSize: 1}
	if base >= halvedFrame {
		f.slotSize = 2
	}
	return f
}

// expander tells which channels have a smaller dynamic range in the stream than in the output.
type expander struct {
	slots    []int
	isOn     [5]bool
	isShared bool // The channels have the same gains.
	isMean   bool // The gains are constant in a channel for which isOn is false.
	first    int  // The first subband.
}

// frame contains the parameters for the tools that operate on the filter bank.
type frame struct {
	used       [slotCount]bool // The slots that contain sound.
	extensions [slotCount]*extension
	expander   expander
	sums       [][2]int // The pairs of slots that contain the sum and the difference of two channels.
	mixing     mixing
}

// The codec modes. Not all channel elements use the same numbers.
const (
	codecSimple     = iota // The tracks contain the full bandwidth.
	codecExtension         // The decoder makes the high frequencies.
	codecPairs             // Parameters make two channels from a track. A second track contains low frequencies.
	codecParameters        // Parameters make two channels from each track.
	codecMatrix            // Parameters make five channels from two tracks.
	codecSums              // The tracks are sums and differences of two channels. There is an extension.
	codecSimpleSums        // The same, but without an extension.
	codecJoint             // Parameters make all channels from five tracks.
)

// parser reads the channel elements. It keeps the data that the next frame needs.
type parser struct {
	info       frameInfo
	extension  extensionConfig
	coupling   couplingConfig
	channels   [slotCount]extensionReader
	parameters parameters
	joint      jointState
	tracks     [slotCount]track
	spectrum   spectrumReader
	rotations  [5]rotation

	// The data of the present call.
	*reader
	frame *frame
	err   error
}

// parse reads the channel element of a group. The tracks of the parser contain the spectral lines after the call.
//
// Parameters:
//   - r: the reader.
//   - g: the group.
func (p *parser) parse(r *reader, g *group) (*frame, error) {
	p.reader, p.frame, p.err = r, &frame{}, nil
	switch {
	case g.mode == modeMono:
		p.single()
	case g.mode == modeStereo:
		p.pair()
	case g.mode == mode30:
		p.three()
	case g.mode <= mode51:
		p.five(g)
	case g.mode <= mode71Top:
		p.seven(g)
	case g.mode <= mode914:
		p.immersive(g)
	default:
		p.twentyFour()
	}
	if p.err == nil && r.Left() < 0 {
		p.err = audiodec.ErrPacket
	}
	return p.frame, p.err
}

// check keeps the first error.
//
// Parameters:
//   - err: the new error, or nil.
func (p *parser) check(err error) {
	if p.err == nil {
		p.err = err
	}
}

// require reports an error in the data if the condition is false.
//
// Parameters:
//   - isValid: the condition.
func (p *parser) require(isValid bool) {
	if !isValid {
		p.check(audiodec.ErrPacket)
	}
}

// frame1 reads the framing of a track.
//
// Parameters:
//   - slot: the slot of the track.
//   - kind: the type of the channel.
//   - hasFrontend: the stream can contain speech, which has a different form.
func (p *parser) readFraming(slot int, kind channelKind, hasFrontend bool) {
	if p.err != nil {
		return
	}
	if hasFrontend && p.Flag() {
		p.check(unsupported("the speech spectral frontend"))
		return
	}
	f, err := readFraming(p.reader, p.info.base, kind)
	p.tracks[slot].framing = f
	p.check(err)
}

// lines reads the spectral lines of tracks. Their framing is known.
//
// Parameters:
//   - slots: the slots of the tracks.
func (p *parser) lines(slots ...int) {
	for _, slot := range slots {
		if p.err == nil {
			p.check(p.spectrum.read(p.reader, &p.tracks[slot], p.info.sequence))
		}
		p.frame.used[slot] = true
	}
}

// mono reads one track.
//
// Parameters:
//   - slot: the slot of the track.
func (p *parser) mono(slot int) {
	p.readFraming(slot, mainChannel, true)
	p.lines(slot)
}

// low reads the track for low frequencies.
//
// Parameters:
//   - slot: the slot of the track.
func (p *parser) low(slot int) {
	p.tracks[slot].framing = readLowFraming(p.reader, p.info.base)
	p.lines(slot)
}

// two reads a pair of tracks.
//
// Parameters:
//   - x, y: the slots.
//   - hasFrontend: refer to [parser.readFraming].
func (p *parser) two(x, y int, hasFrontend bool) {
	if !p.Flag() {
		p.readFraming(x, mainChannel, hasFrontend)
		p.readFraming(y, mainChannel, hasFrontend)
		p.lines(x, y)
		return
	}
	p.sharedPair(x, y, mainChannel)
	p.lines(x, y)
	p.rotate(0, x, y)
}

// sharedPair reads the framing and the matrices of a pair of tracks with the same transforms.
//
// Parameters:
//   - x, y: the slots.
//   - kind: the type of the first channel. If it is pairChannel, the bandwidths can be different.
func (p *parser) sharedPair(x, y int, kind channelKind) {
	p.readFraming(x, kind, false)
	p.tracks[y].framing = p.tracks[x].framing
	p.tracks[y].useSide = kind == pairChannel
	p.readMatrices(0, x)
}

// readMatrices reads the matrices for a pair of tracks.
//
// Parameters:
//   - index: the index in rotations.
//   - slot: the first track. Its framing is known.
func (p *parser) readMatrices(index, slot int) {
	if p.err == nil {
		p.rotations[index].read(p.reader, &p.tracks[slot].framing)
	}
}

// rotate applies the matrices to a pair of tracks.
//
// Parameters:
//   - index: the index in rotations.
//   - x, y: the slots.
func (p *parser) rotate(index, x, y int) {
	if p.err == nil {
		p.rotations[index].apply(&p.tracks[x].framing, &p.tracks[x], &p.tracks[y])
	}
}

// many reads three or more tracks with the same transforms.
//
// Parameters:
//   - hasSelection: the stream contains the pairs for the first two matrices.
//   - steps: the indexes in slots of the pairs for the other matrices.
//   - slots: the slots of the tracks.
func (p *parser) many(hasSelection bool, steps [][2]int, slots ...int) {
	p.readFraming(slots[0], mainChannel, false)
	for _, slot := range slots[1:] {
		p.tracks[slot].framing = p.tracks[slots[0]].framing
	}
	if hasSelection {
		n := p.number(4)
		p.require(n < tripleCount)
		first := tripleSteps[n]
		steps = append(first[:], steps...)
	}
	for i := range steps {
		p.readMatrices(i, slots[0])
	}
	p.lines(slots...)
	for i, pair := range steps {
		p.rotate(i, slots[pair[0]], slots[pair[1]])
	}
}

// core reads the tracks A to E. The result is true if the stream contains track C as the next mono track.
func (p *parser) core() (isCentreNext bool) {
	switch p.Bits(2) {
	case 0:
		if p.Flag() {
			p.two(slotA, slotD, false)
			p.two(slotB, slotE, false)
		} else {
			p.two(slotA, slotB, false)
			p.two(slotD, slotE, false)
		}
		return true
	case 1:
		p.many(true, nil, slotA, slotB, slotC)
		p.two(slotD, slotE, false)
	case 2:
		p.many(false, quadSteps, slotA, slotB, slotD, slotE)
		return true
	case 3:
		p.many(true, fiveExtras, slotA, slotB, slotC, slotD, slotE)
	}
	return false
}

// lowPair reads two tracks that contain only low frequencies. They belong to two other tracks.
//
// Parameters:
//   - x, y: the slots of the new tracks.
//   - first, second: the slots of the tracks to which they belong.
func (p *parser) lowPair(x, y, first, second int) {
	longest := 0
	for _, slot := range []int{first, second} {
		longest = max(longest, p.tracks[slot].lengths[0], p.tracks[slot].lengths[1])
	}
	if p.err != nil {
		return
	}
	bands := p.number(bandBits(longest, true))
	for _, pair := range [][2]int{{x, first}, {y, second}} {
		f, err := p.tracks[pair[1]].limited(longest, bands)
		p.tracks[pair[0]].framing = f
		p.check(err)
	}
	p.readMatrices(0, x)
	p.readMatrices(1, y)
	p.lines(x, y)
	if p.err == nil {
		p.rotations[0].apply(&p.tracks[x].framing, &p.tracks[first], &p.tracks[x])
		p.rotations[1].apply(&p.tracks[y].framing, &p.tracks[second], &p.tracks[y])
	}
}

// additional reads two additional tracks that can have matrices with other tracks.
//
// Parameters:
//   - x, y, first, second: refer to [parser.lowPair].
func (p *parser) additional(x, y, first, second int) {
	hasMatrices := p.Flag()
	if hasMatrices {
		p.readMatrices(3, first)
		p.readMatrices(4, second)
	}
	p.two(x, y, false)
	if hasMatrices {
		p.rotate(3, first, x)
		p.rotate(4, second, y)
	}
}

// configure reads the parameters of the tools. Only independent frames contain them.
//
// Parameters:
//   - mode: the codec mode.
func (p *parser) configure(mode int) {
	if !p.info.isIndependent || mode == codecSimple || mode == codecSimpleSums {
		return
	}
	p.extension = readExtensionConfig(p.reader)
	switch mode {
	case codecPairs, codecParameters:
		p.coupling = readCouplingConfig(p.reader, mode == codecPairs)
	case codecMatrix:
		p.coupling = readCouplingConfig(p.reader, false)
		p.coupling.isCoarseMix = p.Flag()
	}
}

// expand reads the control data for the dynamic range.
//
// Parameters:
//   - mode: the codec mode.
//   - slots: the slots of the channels.
func (p *parser) expand(mode int, slots ...int) {
	e := expander{slots: slots, isShared: len(slots) > 1 && p.Flag()}
	if mode == codecPairs {
		e.first = p.coupling.subband
	}
	hasOff := false
	for i := range slots {
		if i == 0 || !e.isShared {
			e.isOn[i] = p.Flag()
		} else {
			e.isOn[i] = e.isOn[0]
		}
		hasOff = hasOff || !e.isOn[i]
	}
	e.isMean = hasOff && p.Flag()
	p.frame.expander = e
}

// extend reads the data for the high frequencies of one channel or of a pair of channels.
//
// Parameters:
//   - slots: the slots of the channels.
func (p *parser) extend(slots ...int) {
	if p.err != nil {
		return
	}
	readers := make([]*extensionReader, len(slots))
	for i, slot := range slots {
		readers[i] = &p.channels[slot]
	}
	result, err := readExtension(p.reader, &p.extension, readers, &p.info)
	p.check(err)
	for i, e := range result {
		p.frame.extensions[slots[i]] = e
	}
}

// pairParameters reads the parameters of a pair of channels and adds the tool that uses them.
//
// Parameters:
//   - index: the index of the pair in the channel element.
//   - s: the slots and channels of the tool.
func (p *parser) pairParameters(index int, s split) {
	if p.err != nil {
		return
	}
	v, isValid := p.parameters.readPair(p.reader, &p.coupling, index)
	p.require(isValid)
	p.frame.mixing.addSplit(s, v, &p.coupling)
}

// placed is a slot that contains a channel.
type placed struct {
	slot    int
	channel avutil.Channel
}

// place adds the slots that contain channels.
//
// Parameters:
//   - gain: the gain of the channels.
//   - channels: the slots and their channels.
func (p *parser) place(gain float32, channels ...placed) {
	for _, c := range channels {
		p.frame.mixing.add(c.slot, c.channel, gain)
	}
}

// single reads a channel element with one channel.
func (p *parser) single() {
	mode := p.number(1)
	p.configure(mode)
	if mode == codecExtension {
		p.expand(mode, slotA)
	}
	p.mono(slotA)
	if mode == codecExtension {
		p.extend(slotA)
	}
	p.place(1, placed{slotA, frontCentre})
}

// pair reads a channel element with two channels.
func (p *parser) pair() {
	mode := p.number(2)
	p.frame.mixing.shape = mode
	p.configure(mode)
	switch mode {
	case codecSimple:
		p.two(slotA, slotB, true)
	case codecExtension:
		p.expand(mode, slotA, slotB)
		p.two(slotA, slotB, true)
		p.extend(slotA, slotB)
	case codecPairs:
		p.expand(mode, slotA)
		if p.Flag() {
			p.sharedPair(slotA, slotB, pairChannel)
			p.lines(slotA, slotB)
			p.rotate(0, slotA, slotB)
		} else {
			p.readFraming(slotA, mainChannel, true)
			p.readFraming(slotB, sideChannel, true)
			p.lines(slotA, slotB)
		}
		p.extend(slotA)
	case codecParameters:
		p.expand(mode, slotA)
		p.mono(slotA)
		p.extend(slotA)
	}
	if mode >= codecPairs {
		p.pairParameters(0, split{slotA, slotB, 0, [2]avutil.Channel{frontLeft, frontRight}, [2]float32{1, 1}})
		return
	}
	p.place(1, placed{slotA, frontLeft}, placed{slotB, frontRight})
}

// three reads a channel element with three channels.
func (p *parser) three() {
	mode := p.number(1)
	p.configure(mode)
	if mode == codecExtension {
		p.expand(mode, slotA, slotB, slotC)
	}
	if p.Flag() {
		p.many(true, nil, slotA, slotB, slotC)
	} else {
		p.two(slotA, slotB, true)
		p.mono(slotC)
	}
	if mode == codecExtension {
		p.extend(slotA, slotB)
		p.extend(slotC)
	}
	p.place(1, placed{slotA, frontLeft}, placed{slotB, frontRight}, placed{slotC, frontCentre})
}

// lowChannel reads the channel for low frequencies if the mode has one.
//
// Parameters:
//   - g: the group.
//   - gain: the gain of the channel.
func (p *parser) lowChannel(g *group) {
	if hasLow(g.mode) {
		p.low(slotLow)
		p.place(1, placed{slotLow, lowFrequency})
	}
}

// five reads a channel element with five channels.
//
// Parameters:
//   - g: the group.
func (p *parser) five(g *group) {
	mode := p.number(3)
	if mode > codecMatrix {
		p.check(audiodec.ErrPacket)
		return
	}
	p.frame.mixing.shape = mode
	p.configure(mode)
	p.lowChannel(g)
	switch mode {
	case codecSimple, codecExtension:
		if mode == codecExtension {
			p.expand(mode, slotA, slotB, slotC, slotD, slotE)
		}
		if p.core() {
			p.mono(slotC)
		}
		if mode == codecExtension {
			p.extend(slotA, slotB)
			p.extend(slotD, slotE)
			p.extend(slotC)
		}
		p.place(1, placed{slotA, frontLeft}, placed{slotB, frontRight}, placed{slotC, frontCentre}, placed{slotD, sideLeft},
			placed{slotE, sideRight})
	case codecPairs, codecParameters:
		p.expand(mode, slotA, slotB, slotC)
		hasCentre := p.Flag()
		if hasCentre {
			p.many(true, nil, slotA, slotB, slotC)
		} else {
			p.two(slotA, slotB, false)
		}
		if mode == codecPairs {
			p.lowPair(slotD, slotE, slotA, slotB)
		}
		if !hasCentre {
			p.mono(slotC)
		}
		p.extend(slotA, slotB)
		p.extend(slotC)
		p.place(1, placed{slotC, frontCentre})
		p.pairParameters(0, split{slotA, slotD, 0, [2]avutil.Channel{frontLeft, sideLeft}, [2]float32{1, math.Sqrt2}})
		p.pairParameters(1, split{slotB, slotE, 1, [2]avutil.Channel{frontRight, sideRight}, [2]float32{1, math.Sqrt2}})
	case codecMatrix:
		p.expand(mode, slotA, slotB)
		p.two(slotA, slotB, true)
		p.extend(slotA, slotB)
		if p.err == nil {
			p.require(p.parameters.readMatrix(p.reader, &p.coupling, &p.frame.mixing))
		}
	}
}

// seven reads a channel element with seven channels.
//
// Parameters:
//   - g: the group.
func (p *parser) seven(g *group) {
	mode := p.number(2)
	p.frame.mixing.shape = mode
	p.configure(mode)
	p.lowChannel(g)
	hasParameters := mode == codecPairs || mode == codecParameters
	if hasParameters {
		p.expand(mode, slotA, slotB, slotC, slotD, slotE)
	}

	// The additional channels belong to the channels in front or to the surround channels.
	added := [2]avutil.Channel{backLeft, backRight}
	onSides := g.mode <= mode71 || hasParameters && g.onSides
	switch g.mode {
	case mode70Wide, mode71Wide:
		added = [2]avutil.Channel{wideLeft, wideRight}
	case mode70Top, mode71Top:
		added = [2]avutil.Channel{topFrontLeft, topFrontRight}
	}
	first, second := slotA, slotB
	if onSides {
		first, second = slotD, slotE
	}
	isCentreNext := p.core()
	switch mode {
	case codecSimple, codecExtension:
		p.additional(slotF, slotG, first, second)
	case codecPairs:
		p.lowPair(slotF, slotG, first, second)
	}
	if isCentreNext {
		p.mono(slotC)
	}
	if mode != codecSimple {
		p.extend(slotA, slotB)
		p.extend(slotD, slotE)
		p.extend(slotC)
	}
	if mode == codecExtension {
		p.extend(slotF, slotG)
	}

	p.place(1, placed{slotC, frontCentre})
	fronts, sides := [2]avutil.Channel{frontLeft, frontRight}, [2]avutil.Channel{sideLeft, sideRight}
	if !hasParameters {
		p.place(1, placed{slotA, fronts[0]}, placed{slotB, fronts[1]}, placed{slotD, sides[0]}, placed{slotE, sides[1]},
			placed{slotF, added[0]}, placed{slotG, added[1]})
		return
	}
	base, gains := fronts, [2]float32{1, math.Sqrt2}
	if onSides {
		base, gains[0] = sides, math.Sqrt2
		p.place(1, placed{slotA, fronts[0]}, placed{slotB, fronts[1]})
	} else {
		p.place(math.Sqrt2, placed{slotD, sides[0]}, placed{slotE, sides[1]})
	}
	p.pairParameters(0, split{first, slotF, 0, [2]avutil.Channel{base[0], added[0]}, gains})
	p.pairParameters(1, split{second, slotG, 1, [2]avutil.Channel{base[1], added[1]}, gains})
}

// immersiveCodes contains the codec mode for each code in the stream.
var immersiveCodes = [4]int{codecSimpleSums, codecSums, codecPairs, codecParameters}

// aboveSplits contains the pairs of channels at the sides and on top.
var aboveSplits = [4]split{
	{slotD, slotH, 0, [2]avutil.Channel{sideLeft, backLeft}, [2]float32{math.Sqrt2, math.Sqrt2}},
	{slotE, slotI, 0, [2]avutil.Channel{sideRight, backRight}, [2]float32{math.Sqrt2, math.Sqrt2}},
	{slotF, slotJ, 1, [2]avutil.Channel{topFrontLeft, topBackLeft}, [2]float32{math.Sqrt2, math.Sqrt2}},
	{slotG, slotK, 1, [2]avutil.Channel{topFrontRight, topBackRight}, [2]float32{math.Sqrt2, math.Sqrt2}},
}

// frontSplits contains the pairs of channels in front. Only modes with five of these channels have them.
var frontSplits = [2]split{
	{slotA, slotL, 2, [2]avutil.Channel{frontLeft, innerLeft}, [2]float32{1, 1}},
	{slotB, slotM, 2, [2]avutil.Channel{frontRight, innerRight}, [2]float32{1, 1}},
}

// immersive reads a channel element with channels on top.
//
// Parameters:
//   - g: the group.
func (p *parser) immersive(g *group) {
	mode := codecJoint
	if !p.Flag() {
		mode = immersiveCodes[p.Bits(2)]
	}
	p.frame.mixing.shape = mode
	p.configure(mode)
	p.lowChannel(g)
	if mode == codecJoint {
		p.expand(mode, slotA, slotB, slotC, slotD, slotE)
	}
	if p.core() {
		p.mono(slotC)
	}
	hasFive := g.mode >= mode904
	if mode != codecJoint {
		p.additional(slotF, slotG, slotD, slotE)
	}

	// The extensions of sums are for the channels and not for the sums.
	switch mode {
	case codecSums:
		if hasFive {
			p.extend(slotA, slotL)
			p.extend(slotB, slotM)
		} else {
			p.extend(slotA, slotB)
			p.extend(slotD, slotH)
		}
		p.extend(slotC)
		if hasFive {
			p.extend(slotD, slotH)
		}
		for _, s := range aboveSplits[1:] {
			p.extend(s.first, s.second)
		}
	case codecPairs, codecParameters:
		p.extend(slotA, slotB)
		p.extend(slotD, slotE)
		p.extend(slotF, slotG)
		p.extend(slotC)
	case codecJoint:
		p.extend(slotA, slotB)
		p.extend(slotD, slotE)
		p.extend(slotC)
		if p.err == nil {
			p.require(p.joint.read(p.reader, hasFive, &p.frame.mixing))
		}
		return
	}

	splits := aboveSplits[:]
	if hasFive {
		splits = append(splits[:len(splits):len(splits)], frontSplits[:]...)
	}
	if mode != codecParameters {
		p.differences(hasFive)
	}
	if mode == codecSimpleSums || mode == codecSums {
		for _, s := range splits {
			p.frame.sums = append(p.frame.sums, [2]int{s.first, s.second})
			p.place(s.gains[0], placed{s.first, s.channels[0]}, placed{s.second, s.channels[1]})
		}
	} else {
		for i, s := range splits {
			p.pairParameters(i, s)
		}
	}
	p.place(2, placed{slotC, frontCentre})
	if !hasFive {
		p.place(2, placed{slotA, frontLeft}, placed{slotB, frontRight})
	}
}

// differences reads the tracks with the differences of two channels. The stream contains only a part that the sum does not predict.
//
// Parameters:
//   - hasFive: there are five channels in front.
func (p *parser) differences(hasFive bool) {
	predict := func(pairs [][2]int) {
		for i, pair := range pairs {
			p.readMatrices(i, pair[0])
		}
		for i, pair := range pairs {
			if p.err == nil && p.rotations[i].mode == pairPredicted {
				p.rotations[i].predict(&p.tracks[pair[0]], &p.tracks[pair[1]])
			}
		}
	}
	p.two(slotH, slotI, false)
	p.two(slotJ, slotK, false)
	predict([][2]int{{slotD, slotH}, {slotE, slotI}, {slotF, slotJ}, {slotG, slotK}})
	if hasFive {
		p.two(slotL, slotM, false)
		predict([][2]int{{slotA, slotL}, {slotB, slotM}})
	}
}

// pairs222 contains the slots of the channels in the mode with 24 channels.
var pairs222 = [][2]avutil.Channel{
	{innerLeft, innerRight}, {frontCentre, topCentre}, {sideLeft, sideRight}, {backLeft, backRight}, {topFrontLeft, topFrontRight},
	{topBackLeft, topBackRight}, {topSideLeft, topSideRight}, {topFrontCentre, topBackCentre}, {bottomFrontLeft, bottomFrontRight},
	{bottomFrontCentre, backCentre}, {frontLeft, frontRight},
}

// twentyFour reads a channel element with 24 channels.
func (p *parser) twentyFour() {
	mode := p.number(1)
	p.configure(mode)
	p.low(slotLow)
	p.low(slotLowTwo)
	p.place(1, placed{slotLow, lowFrequency}, placed{slotLowTwo, secondLow})
	for i, channels := range pairs222 {
		p.two(2*i, 2*i+1, false)
		p.place(1, placed{2 * i, channels[0]}, placed{2*i + 1, channels[1]})
	}
	if mode == codecExtension {
		for i := range pairs222 {
			p.extend(2*i, 2*i+1)
		}
	}
}
