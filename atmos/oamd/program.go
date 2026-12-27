// Copyright 2025-2026 Rainbaby
//
// This file is part of ffmpeg-go.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Ported to Go from src/payload.rs in oamd 0.1.3.

package oamd

import (
	"iter"
	"math/bits"
	"slices"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// Speaker is a loudspeaker of a bed. The values are the positions in a [Bed].
type Speaker int

// These are the values of [Speaker].
const (
	SpeakerL Speaker = iota
	SpeakerR
	SpeakerC
	SpeakerLFE
	SpeakerLss // The left side surround.
	SpeakerRss
	SpeakerLrs // The left rear surround.
	SpeakerRrs
	SpeakerLfh // The left front height.
	SpeakerRfh
	SpeakerLts // The left top side.
	SpeakerRts
	SpeakerLrh // The left rear height.
	SpeakerRrh
	SpeakerLw // The left wide.
	SpeakerRw
	SpeakerLFE2
	speakerCount
)

// speakers has the name, the channel and the position of each [Speaker].
var speakers = [speakerCount]struct {
	name     string
	channel  avutil.Channel
	position Position
}{
	{"L", 0, Position{-1, 1, 0}},
	{"R", 1, Position{1, 1, 0}},
	{"C", 2, Position{0, 1, 0}},
	{"LFE", 3, Position{-1, 1, -1}},
	{"Lss", 9, Position{-1, 0, 0}},
	{"Rss", 10, Position{1, 0, 0}},
	{"Lrs", 4, Position{-1, -1, 0}},
	{"Rrs", 5, Position{1, -1, 0}},
	{"Lfh", 12, Position{-1, 1, 1}},
	{"Rfh", 14, Position{1, 1, 1}},
	{"Lts", 36, Position{-1, 0, 1}},
	{"Rts", 37, Position{1, 0, 1}},
	{"Lrh", 15, Position{-1, -1, 1}},
	{"Rrh", 17, Position{1, -1, 1}},
	{"Lw", 31, Position{-1, 42.0 / 62, 0}},
	{"Rw", 32, Position{1, 42.0 / 62, 0}},
	{"LFE2", 35, Position{1, 1, -1}},
}

// String returns the name of the loudspeaker.
func (s Speaker) String() string { return speakers[s].name }

// Channel returns the channel of the loudspeaker in the layout of a frame.
func (s Speaker) Channel() avutil.Channel { return speakers[s].channel }

// Position returns the position of the loudspeaker in the room. Refer to [Metadata.Positions] for the axes.
func (s Speaker) Position() Position { return speakers[s].position }

// SpeakerFor returns the loudspeaker for a channel. The second result is false if a bed cannot have the channel.
//
// Parameters:
//   - c: the channel.
func SpeakerFor(c avutil.Channel) (Speaker, bool) {
	for s := range speakerCount {
		if speakers[s].channel == c {
			return s, true
		}
	}
	return 0, false
}

// Bed is a set of loudspeakers. Bit n is for the [Speaker] n.
type Bed uint32

// BedLFE is a bed that has only the channel for low frequencies. This is the usual bed.
const BedLFE Bed = 1 << SpeakerLFE

// bedGroups gives the loudspeakers for each bit of a bed in the short form.
var bedGroups = [10]Bed{
	0b11 << SpeakerL, 1 << SpeakerC, BedLFE, 0b11 << SpeakerLss, 0b11 << SpeakerLrs, 0b11 << SpeakerLfh, 0b11 << SpeakerLts,
	0b11 << SpeakerLrh, 0b11 << SpeakerLw, 1 << SpeakerLFE2,
}

// BedFromGroups converts the short form of a bed, which has one bit for each pair of loudspeakers.
//
// Parameters:
//   - groups: the 10 bits.
func BedFromGroups(groups int) (b Bed) {
	for i, group := range bedGroups {
		if groups>>i&1 != 0 {
			b |= group
		}
	}
	return b
}

// Count returns the number of loudspeakers.
func (b Bed) Count() int { return bits.OnesCount32(uint32(b)) }

// All returns the loudspeakers in the order of the channels.
func (b Bed) All() iter.Seq[Speaker] {
	return func(yield func(Speaker) bool) {
		for ; b != 0; b &= b - 1 {
			if !yield(Speaker(bits.TrailingZeros32(uint32(b)))) {
				return
			}
		}
	}
}

// Program gives the meaning of the channels. First are the channels of the beds, then the channels of the intermediate spatial
// format, and then the dynamic objects.
type Program struct {
	Beds []Bed
	// IsDistributed tells that a renderer can use more than one loudspeaker for a channel of the bed.
	IsDistributed bool
	Spatial       int // The number of channels in the intermediate spatial format.
	Dynamic       int // The number of objects that can move.
}

// spatialCounts gives the number of channels for each code of the intermediate spatial format. The last two codes are reserved.
var spatialCounts = [8]int{4, 8, 10, 14, 15, 30}

// BedChannels returns the number of channels of all beds.
func (p *Program) BedChannels() (count int) {
	for _, b := range p.Beds {
		count += b.Count()
	}
	return count
}

// Speakers returns the loudspeaker of each bed channel, in the order of the channels.
func (p *Program) Speakers() (list []Speaker) {
	for _, bed := range p.Beds {
		list = slices.AppendSeq(list, bed.All())
	}
	return list
}

// Channels returns the channel of the core for each channel of the stream. The channels of the intermediate spatial format and the
// objects are unknown channels.
func (p *Program) Channels() (list []avutil.Channel) {
	for _, s := range p.Speakers() {
		list = append(list, s.Channel())
	}
	return append(list, slices.Repeat([]avutil.Channel{avutil.ChannelUnknown}, p.Spatial+p.Dynamic)...)
}

// Anchored returns the number of channels before the first dynamic object.
func (p *Program) Anchored() int { return p.BedChannels() + p.Spatial }

// Arrange returns the layout of the output and the channel of the stream for each channel of the output. If all channels are for
// loudspeakers, the output has the usual order. If not, the order does not change.
//
// Parameters:
//   - channels: the meaning of the channels in the order of the stream.
func Arrange(channels []avutil.Channel) (layout avutil.ChannelLayout, order []int) {
	order = make([]int, len(channels))
	for i := range order {
		order[i] = i
	}
	if slices.Contains(channels, avutil.ChannelUnknown) {
		return avutil.OrderedLayout(channels), order
	}
	slices.SortStableFunc(order, func(a, b int) int { return int(channels[a] - channels[b]) })
	sorted := make([]avutil.Channel, len(channels))
	for i, source := range order {
		sorted[i] = channels[source]
	}
	return avutil.OrderedLayout(sorted), order
}

// readProgram reads the meaning of the channels.
//
// Parameters:
//   - r: the payload.
//   - count: the number of objects in the payload.
func readProgram(r *reader, count int) (p Program) {
	if r.flag() { // All objects can move, but there can be a channel for low frequencies.
		p.Dynamic = count
		if r.flag() {
			p.Beds = []Bed{BedLFE}
			p.Dynamic--
		}
		return p
	}
	contents := r.number(4)
	if contents&1 != 0 {
		p.IsDistributed = r.flag()
		count := 1
		if r.flag() {
			count = r.number(3) + 2
		}
		for range count {
			p.Beds = append(p.Beds, readBed(r))
		}
	}
	if contents&2 != 0 {
		p.Spatial = spatialCounts[r.number(3)]
	}
	if contents&4 != 0 {
		p.Dynamic = r.extended(5, 7) + 1
	}
	if contents&8 != 0 { // This part is reserved.
		r.skip((r.number(4) + 1) * 8)
	}
	return p
}

// readBed reads a bed.
//
// Parameters:
//   - r: the payload.
func readBed(r *reader) Bed {
	switch {
	case r.flag():
		return BedLFE
	case r.flag():
		return BedFromGroups(r.number(10))
	default:
		return Bed(r.number(int(speakerCount)))
	}
}
