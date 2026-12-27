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
	"errors"
	"fmt"
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audiodec"
)

// The channel modes. The numbers from modeStereo on are the positions in the table of the standard.
const (
	modeMono = iota
	modeStereo
	mode30
	mode50
	mode51
	mode70 // 3 channels in front, 4 at the sides and behind.
	mode71
	mode70Wide // 5 channels in front, 2 at the sides.
	mode71Wide
	mode70Top // 3 channels in front, 2 at the sides, 2 on top.
	mode71Top
	mode704
	mode714
	mode904
	mode914
	mode222
	modeCount
)

// Limits for the number of parts. They prevent slow operation with incorrect data.
const (
	mostPresentations = 64
	mostGroups        = 64
	mostSubstreams    = 256
)

// errFeature is the error for a part of the standard that the decoder does not have.
var errFeature = errors.New("the AC-4 decoder does not support this type of stream")

// unsupported returns an error for a missing part of the decoder.
//
// Parameters:
//   - feature: the name of the part.
func unsupported(feature string) error { return fmt.Errorf("%w: %s", errFeature, feature) }

// group describes the sound of a group of substreams. The decoder uses only the first substream.
type group struct {
	isObjects   bool // The sound has objects and not channels.
	mode        int  // The channel mode.
	substream   int  // The index of the substream.
	independent [4]bool
	backs       bool // Refer to [layoutOf]: these are the channels that contain sound.
	centre      bool
	tops        int
	onSides     bool // The parameters for the channels at the sides and on top are relative to the surround channels.
}

// presentation is a selection of substreams.
type presentation struct {
	version  int
	factor   int // The number of codec frames in a frame of the stream.
	fraction int // The number of frames of the stream for a codec frame.
	groups   []int
}

// contents is the table of contents of a frame.
type contents struct {
	version       int // The version of the stream.
	sequence      int
	is48          bool // The sample rate is a multiple of 48000 Hz and not of 44100 Hz.
	rate          int  // The index of the frame rate.
	isIndependent bool
	presentations []presentation
	groups        []group
	sizes         []int // The size of each substream in bytes, or 0 for all data.
	start         int   // The position of the first substream in bytes.
}

// readContents reads the table of contents.
//
// Parameters:
//   - data: the frame.
func readContents(data []byte) (*contents, error) {
	r := newReader(data)
	c := &contents{version: r.extended(2, 2), sequence: r.number(10)}
	if r.Flag() && r.Bits(3) > 0 { // The time to wait before the output. Files do not need it.
		r.Skip(2)
	}
	c.is48, c.rate, c.isIndependent = r.Flag(), r.number(4), r.Flag()
	count := 1
	if !r.Flag() {
		if count = 0; r.Flag() {
			count = r.variable(2) + 2
		}
	}
	if count > mostPresentations {
		return nil, audiodec.ErrPacket
	}
	base := 0
	if r.Flag() {
		if base = r.number(5) + 1; base == 0x20 {
			base += r.variable(3)
		}
	}
	if c.version <= 1 {
		for range count {
			c.presentations = append(c.presentations, c.readOldPresentation(r))
		}
	} else {
		if r.Flag() { // The numbers of the program.
			if r.Skip(16); r.Flag() {
				r.Skip(16 * 8)
			}
		}
		groups := 0
		for range count {
			p := c.readPresentation(r, 0)
			c.presentations = append(c.presentations, p)
			for _, g := range p.groups {
				groups = max(groups, g+1)
			}
		}
		if groups > mostGroups {
			return nil, audiodec.ErrPacket
		}
		for range groups {
			c.readGroup(r)
		}
	}
	if err := c.readSizes(r); err != nil {
		return nil, err
	}
	r.Align()
	c.start = r.Position()/8 + base
	if r.Left() < 0 || c.start > len(data) {
		return nil, audiodec.ErrPacket
	}
	return c, nil
}

// readSizes reads the sizes of the substreams.
//
// Parameters:
//   - r: the reader.
func (c *contents) readSizes(r *reader) error {
	count := r.number(2)
	if count == 0 {
		count = r.variable(2) + 4
	}
	if count > mostSubstreams {
		return audiodec.ErrPacket
	}
	c.sizes = make([]int, count)
	if count == 1 && !r.Flag() {
		return nil
	}
	for i := range c.sizes {
		more := r.Flag()
		if c.sizes[i] = r.number(10); more {
			c.sizes[i] += r.variable(2) << 10
		}
	}
	return nil
}

// substream returns the data of a substream.
//
// Parameters:
//   - data: the frame.
//   - index: the index of the substream.
func (c *contents) substream(data []byte, index int) ([]byte, error) {
	if index >= len(c.sizes) {
		return nil, audiodec.ErrPacket
	}
	start := c.start
	for _, size := range c.sizes[:index] {
		start += size
	}
	end := start + c.sizes[index]
	if c.sizes[index] == 0 {
		end = len(data)
	}
	if start > end || end > len(data) {
		return nil, audiodec.ErrPacket
	}
	return data[start:end], nil
}

// presentationStart reads the first part of a presentation, which the two versions have in common. If the presentation has only
// one part, the configuration is -1.
//
// Parameters:
//   - r: the reader.
//   - hasVersion: the version of the presentation follows.
func (p *presentation) presentationStart(r *reader, hasVersion bool) (config int) {
	if config = -1; !r.Flag() {
		config = r.extended(3, 2)
	}
	if hasVersion {
		p.version = r.Ones(31)
	}
	p.factor, p.fraction = 1, 1
	return config
}

// The configurations of a presentation that do not have a constant number of parts.
const (
	configMany  = 5 // Any number of groups.
	configOther = 6 // No sound.
)

// partCounts is the number of groups for each configuration of a presentation.
var partCounts = [...]int{2, 2, 2, 3, 3}

// readOldPresentation reads a presentation of the first version of the standard. Such a presentation contains the description of its
// substreams.
//
// Parameters:
//   - r: the reader.
func (c *contents) readOldPresentation(r *reader) (p presentation) {
	config := p.presentationStart(r, true)
	hasMore := true
	if config != configOther {
		r.Skip(3) // The compatibility level.
		p.readIdentity(c, r)
		skipDataInfo(r)
		if config < 0 {
			c.addGroup(&p, c.readSubstream(r, &p, true, true))
		} else {
			hasExtension := r.Flag()
			switch {
			case config <= configMany:
				count := 1
				if config < len(partCounts) {
					count = partCounts[config]
				}
				for i := range count {
					c.addGroup(&p, c.readSubstream(r, &p, true, true))
					if i == 0 && hasExtension {
						r.extended(2, 2)
					}
				}
			default:
				c.skipExtension(r, 0, 0)
			}
		}
		r.Skip(1)
		hasMore = r.Flag()
	}
	skipMoreData(r, hasMore)
	return p
}

// readIdentity reads the number of the presentation and the number of codec frames in a frame.
//
// Parameters:
//   - c: the table of contents.
//   - r: the reader.
func (p *presentation) readIdentity(c *contents, r *reader) {
	if r.Flag() {
		r.variable(2)
	}
	switch c.rate {
	case 2, 3, 4:
		if r.Flag() {
			p.factor = 2 << r.Bit()
		}
	case 0, 1, 7, 8, 9:
		p.factor = 1 << r.Bit()
	}
}

// readPresentation reads a presentation of the second version of the standard.
//
// Parameters:
//   - r: the reader.
//   - depth: the number of presentations that contain this one.
func (c *contents) readPresentation(r *reader, depth int) (p presentation) {
	config := p.presentationStart(r, c.version != 1)
	hasMore := true
	if config != configOther {
		if c.version != 1 {
			r.Skip(3)
		}
		p.readIdentity(c, r)
		switch {
		case c.rate >= 5 && c.rate <= 9:
			if p.factor == 1 {
				p.fraction = 1 << r.Bit()
			}
		case c.rate >= 10 && c.rate <= 12:
			if r.Flag() {
				p.fraction = 2 << r.Bit()
			}
		}
		skipDataInfo(r)
		if r.Flag() {
			r.Skip(1)
		}
		if config < 0 {
			c.readGroupIndex(r, &p)
		} else {
			r.Skip(1)
			switch {
			case config <= configMany:
				count := 0
				if config < len(partCounts) {
					count = partCounts[config]
				} else if count = r.number(2) + 2; count == 5 {
					count += r.variable(2)
				}
				for range min(count, mostGroups) {
					c.readGroupIndex(r, &p)
				}
			default:
				c.skipExtension(r, config, depth)
			}
		}
		r.Skip(1)
		hasMore = r.Flag()
		r.Skip(2) // The substream with data for the presentation.
		r.extended(2, 2)
	}
	skipMoreData(r, hasMore)
	return p
}

// addGroup adds a group to the contents and to a presentation.
//
// Parameters:
//   - p: the presentation.
//   - g: the group.
func (c *contents) addGroup(p *presentation, g group) {
	p.groups = append(p.groups, len(c.groups))
	c.groups = append(c.groups, g)
}

// readGroupIndex reads the reference to a group. In version 1 of the stream, the group follows directly.
//
// Parameters:
//   - r: the reader.
//   - p: the presentation, which gets the index.
func (c *contents) readGroupIndex(r *reader, p *presentation) {
	index := len(c.groups)
	if c.version == 1 {
		if index >= mostGroups {
			return
		}
		c.readGroup(r)
	} else {
		index = r.extended(3, 2)
	}
	p.groups = append(p.groups, index)
}

// skipDataInfo skips the description of a substream with other data.
//
// Parameters:
//   - r: the reader.
func skipDataInfo(r *reader) {
	r.extended(2, 2)
	r.extended(3, 3)
	if r.Flag() {
		r.extended(2, 2)
	}
	size := 0
	first, second := r.Bits(2), r.Bits(2)
	for _, code := range [2]uint32{first, second} {
		if code > 0 {
			size += 1 << (2 * (code - 1))
		}
	}
	r.Skip(8 * size)
}

// skipMoreData skips the descriptions at the end of a presentation.
//
// Parameters:
//   - r: the reader.
//   - exists: there are descriptions.
func skipMoreData(r *reader, exists bool) {
	if !exists {
		return
	}
	count := r.number(2)
	if count == 0 {
		count = r.variable(2) + 4
	}
	for range min(count, mostSubstreams) {
		skipDataInfo(r)
	}
}

// skipExtension skips the data of an unknown configuration.
//
// Parameters:
//   - r: the reader.
//   - config: the configuration.
//   - depth: refer to [contents.readPresentation].
func (c *contents) skipExtension(r *reader, config, depth int) {
	size := r.number(5)
	if r.Flag() {
		size += r.variable(2) << 5
	}
	if end := r.Position() + 8*size; c.version == 1 && config == 7 && depth == 0 {
		c.readPresentation(r, depth+1)
		r.SetPosition(max(end, r.Position()))
	} else {
		r.Skip(8 * size)
	}
}

// readGroup reads the description of a group and adds it to the list.
//
// Parameters:
//   - r: the reader.
func (c *contents) readGroup(r *reader) {
	var g group
	hasSubstreams, hasExtension := r.Flag(), r.Flag()
	count := 1
	if !r.Flag() {
		if count = r.number(2) + 2; count == 5 {
			count += r.variable(2)
		}
	}
	isCoded := r.Flag()
	if !isCoded && r.Flag() { // The substream with the positions of the objects.
		if r.Skip(1); hasSubstreams {
			r.extended(2, 2)
		}
	}
	factor := 1
	if len(c.presentations) > 0 {
		factor = c.presentations[0].factor
	}
	p := &presentation{factor: factor}
	for i := range min(count, mostSubstreams) {
		var next group
		if isCoded {
			if c.version == 1 {
				r.Skip(1)
			}
			next = c.readSubstream(r, p, false, hasSubstreams)
		} else {
			next = group{isObjects: true}
			if r.Flag() {
				skipJointObjects(r)
			} else {
				skipObjects(r)
			}
			c.readEnd(r, p, &next, hasSubstreams, false)
		}
		if i == 0 {
			g = next
		}
		if hasExtension && hasSubstreams {
			r.extended(2, 2)
		}
	}
	if r.Flag() {
		skipContentType(r)
	}
	c.groups = append(c.groups, g)
}

// skipContentType skips the type and the language of the sound.
//
// Parameters:
//   - r: the reader.
func skipContentType(r *reader) {
	r.Skip(3)
	if r.Flag() {
		if r.Flag() {
			r.Skip(17)
		} else {
			r.Skip(8 * r.number(6))
		}
	}
}

// readMode reads the channel mode. The codes are longer for more channels.
//
// Parameters:
//   - r: the reader.
func readMode(r *reader) int {
	switch {
	case !r.Flag():
		return modeMono
	case !r.Flag():
		return modeStereo
	}
	if code := r.number(2); code < 3 {
		return mode30 + code
	}
	if code := r.number(3); code < 6 {
		return mode70 + code
	} else if code == 6 {
		return mode704 + r.number(1)
	}
	if code := r.number(2); code < 3 {
		return mode904 + code
	}
	return modeCount + r.variable(2)
}

// readSubstream reads the description of a substream with channels.
//
// Parameters:
//   - r: the reader.
//   - p: the presentation.
//   - isOld: the description has the form of the first version of the standard.
//   - hasIndex: the index of the substream follows.
func (c *contents) readSubstream(r *reader, p *presentation, isOld, hasIndex bool) group {
	g := group{mode: readMode(r), backs: true, centre: true, tops: 3}
	if !isOld && g.mode >= mode704 && g.mode <= mode914 {
		g.backs, g.centre, g.tops = r.Flag(), r.Flag(), r.number(2)
	}
	c.readEnd(r, p, &g, hasIndex, isOld)
	return g
}

// readEnd reads the end of the description, which all substreams have in common.
//
// Parameters:
//   - r, p, hasIndex, isOld: refer to [contents.readSubstream].
//   - g: the group.
func (c *contents) readEnd(r *reader, p *presentation, g *group, hasIndex, isOld bool) {
	if c.is48 && r.Flag() {
		r.Skip(1) // The larger sample rate needs an extension, which the decoder ignores.
	}
	if r.Flag() && r.Bits(3)&1 != 0 { // The code for the bit rate has 3 or 5 bits.
		r.Skip(2)
	}
	if g.mode >= mode70Wide && g.mode <= mode71Top {
		g.onSides = r.Flag()
	}
	if isOld && r.Flag() {
		skipContentType(r)
	}
	for i := range p.factor {
		g.independent[i] = r.Flag()
	}
	if hasIndex {
		g.substream = r.extended(2, 2)
	}
}

// skipBed skips the positions of the channels in a substream with objects.
//
// Parameters:
//   - r: the reader.
func skipBed(r *reader) {
	if r.Flag() {
		r.Skip(17)
	} else {
		r.Skip(10)
	}
}

// skipAssignment skips the relation between signals and objects.
//
// Parameters:
//   - r: the reader.
//   - signals: the number of signals.
func skipAssignment(r *reader, signals int) {
	switch {
	case r.Flag(): // There are only dynamic objects.
	case r.Flag(), r.Flag():
		r.Skip(3)
	case r.Flag():
		skipBed(r)
	default:
		r.Skip(4 * (r.number(bits.Len(uint(signals-1))) + 1))
	}
}

// skipJointObjects skips the description of a substream in which the objects share signals.
//
// Parameters:
//   - r: the reader.
func skipJointObjects(r *reader) {
	r.Skip(1)
	if !r.Flag() {
		skipAssignment(r, r.number(4)+1)
	}
	if r.Flag() { // The data that all objects have in common.
		if !r.Flag() {
			r.Skip(5)
		}
		if r.Skip(1); r.Flag() {
			size := r.number(1) + 1
			if size == 2 {
				size += r.variable(2)
			}
			r.Skip(8 * size)
		}
	}
	signals := r.number(4) + 1
	if signals == 16 {
		signals += r.variable(3)
	}
	skipAssignment(r, signals)
}

// skipObjects skips the description of a substream in which each object has its signal.
//
// Parameters:
//   - r: the reader.
func skipObjects(r *reader) {
	r.Skip(3)
	switch {
	case r.Flag():
		r.Skip(1)
	case r.Flag():
		if r.Flag() {
			if r.Flag() {
				r.Skip(3)
			} else {
				skipBed(r)
			}
		}
	case r.Flag():
		if r.Flag() {
			r.Skip(3)
		}
	default:
		r.Skip(8 * r.number(4))
	}
}

// find returns the presentation with the given index and its first group with sound that the decoder can decode.
//
// Parameters:
//   - index: the index of the presentation. If there are not as many, the last one is used.
func (c *contents) find(index int) (*presentation, *group, error) {
	if len(c.presentations) == 0 {
		return nil, nil, fmt.Errorf("the AC-4 frame has no presentation: %w", avutil.ErrInvalidData)
	}
	p := &c.presentations[min(index, len(c.presentations)-1)]
	for _, i := range p.groups {
		if i >= len(c.groups) || c.groups[i].isObjects {
			continue
		}
		if c.groups[i].mode >= modeCount {
			return nil, nil, unsupported("the channel mode")
		}
		return p, &c.groups[i], nil
	}
	if len(p.groups) > 0 {
		return nil, nil, unsupported("sound objects")
	}
	return nil, nil, fmt.Errorf("the AC-4 presentation has no sound: %w", avutil.ErrInvalidData)
}
