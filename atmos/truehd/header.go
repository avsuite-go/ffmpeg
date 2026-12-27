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

// Ported to Go from truehd/src/structs/sync.rs, truehd/src/structs/channel.rs and truehd/src/process/mod.rs in truehd 0.9.0.

package truehd

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"slices"

	"github.com/avsuite-go/ffmpeg/atmos/oamd"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/avutil/crc"
	"github.com/avsuite-go/ffmpeg/internal/audiodec"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

const (
	syncWord   = 0xF8726FBA // The start of a major header.
	headerSize = 28         // The number of bytes of a major header without its extension.

	// These are flags in a major header.
	flagTopSides  = 0x800  // The channels above the listener are at the sides, not at the front.
	flagEvolution = 0x1000 // The additional data of an access unit is an Evolution frame.
)

// These are the presentations of a stream. Each one is a complete program for a number of channels.
const (
	presentationStereo = iota
	presentationSix
	presentationEight
	presentationObjects // Up to 16 channels, which are a bed and objects.
	presentationCount
)

// headerCheck is the check at the end of a major header.
var headerCheck = crc.New(16, 0x2D)

// header is a major header.
type header struct {
	size       int // The number of bytes.
	sampleRate int
	unitSize   int // The number of samples in an access unit.
	flags      int
	substreams int
	masks      [presentationCount]uint8 // One bit for each substream that a presentation needs.

	six, eight  int // The loudspeakers of the presentations. Each bit is for a group of channels.
	bed         oamd.Bed
	objectCount int // The number of channels that are not in the bed. It is only correct if the stream tells it.
}

// parseHeader reads a major header.
//
// Parameters:
//   - data: the access unit after the first 4 bytes.
func parseHeader(data []byte) (*header, error) {
	if len(data) < headerSize || binary.BigEndian.Uint32(data) != syncWord {
		return nil, audiodec.ErrPacket
	}
	h := &header{size: headerSize}
	hasExtension := data[25]&1 != 0
	if hasExtension {
		h.size += (int(data[26]>>4) + 1) * 2
	}
	if len(data) < h.size || !isIntact(data[:h.size]) {
		return nil, fmt.Errorf("incorrect check of a TrueHD header: %w", avutil.ErrInvalidData)
	}

	r := bitio.NewReader(data[4:h.size])
	rate := int(r.Bits(4))
	if h.sampleRate = 48000; rate&8 != 0 {
		h.sampleRate = 44100
	}
	if rate&7 > 2 {
		return nil, fmt.Errorf("TrueHD sample rate %d: %w", rate, avutil.ErrUnsupported)
	}
	h.sampleRate, h.unitSize = h.sampleRate<<(rate&7), 40<<(rate&7)
	r.Skip(4 + 2 + 2)
	h.six = int(r.Bits(5))
	r.Skip(2)
	h.eight = int(r.Bits(13))
	r.Skip(16)
	h.flags = int(r.Bits(16))
	r.Skip(16 + 16)
	h.substreams = int(r.Bits(4))
	r.Skip(2)
	extended := r.Bits(2)
	info := uint8(r.Bits(8))
	if h.substreams < 1 || h.substreams > presentationCount {
		return nil, fmt.Errorf("TrueHD stream with %d substreams: %w", h.substreams, avutil.ErrUnsupported)
	}

	h.masks = [presentationCount]uint8{1, info >> 2 & 3, info >> 4 & 7}
	if info>>7 != 0 {
		h.masks[presentationObjects] = 1<<presentationObjects | 7&^(7>>extended)
	}
	r.Skip(64)
	if hasExtension && info>>7 != 0 {
		h.readObjects(&r)
	}
	return h, nil
}

// isIntact tells if the check of a major header is correct.
//
// Parameters:
//   - data: the major header.
func isIntact(data []byte) bool {
	end := len(data) - 4
	sum := uint16(headerCheck.Update(0, data[:end]))
	return sum^binary.BigEndian.Uint16(data[end:]) == binary.BigEndian.Uint16(data[end+2:])
}

// readObjects reads the meaning of the channels of the presentation with objects.
//
// Parameters:
//   - r: the major header. The position is at the extension.
func (h *header) readObjects(r *bitio.Reader) {
	r.Skip(4 + 5 + 6) // The size, the level of the dialog and the level of the mix.
	channels := int(r.Bits(5)) + 1
	if r.Flag() { // All channels are objects that can move, but there can be a channel for low frequencies.
		if r.Flag() {
			h.bed = oamd.BedLFE
		}
	} else if contents := r.Bits(4); contents&1 != 0 {
		r.Skip(2)
		if r.Flag() {
			h.bed = oamd.BedLFE
		} else {
			r.Skip(1)
			h.bed = oamd.BedFromGroups(int(r.Bits(10)))
		}
	}
	h.objectCount = max(channels-h.bed.Count(), 0)
}

// choose returns the best presentation that the stream has. The result is not better than a limit.
//
// Parameters:
//   - limit: the limit.
func (h *header) choose(limit int) int {
	available := uint8(1)<<h.substreams - 1
	for p := limit; p > presentationStereo; p-- {
		if m := h.masks[p]; m != 0 && m&^available == 0 {
			return p
		}
	}
	return presentationStereo
}

// These are the channels for each bit of the loudspeakers in a major header.
var (
	channelGroups  = [13][]avutil.Channel{{0, 1}, {2}, {3}, {9, 10}, {12, 14}, {6, 7}, {4, 5}, {8}, {11}, {33, 34}, {31, 32}, {13}, {35}}
	groupsTopSides = [5][]avutil.Channel{{0, 1}, {2}, {3}, {9, 10}, {36, 37}}
)

// channels returns the meaning of the channels of a presentation, in the order of the stream.
//
// Parameters:
//   - presentation: the presentation.
//   - count: the number of channels. The result has this length.
func (h *header) channels(presentation, count int) (list []avutil.Channel) {
	groups, bits := channelGroups[:], 0
	switch presentation {
	case presentationStereo:
		if bits = 1; count == 1 {
			bits = 2
		}
	case presentationSix:
		bits = h.six
	case presentationEight:
		if bits = h.eight; h.flags&flagTopSides != 0 {
			groups = groupsTopSides[:]
		}
	case presentationObjects:
		for s := range h.bed.All() {
			list = append(list, s.Channel())
		}
	}
	for i, group := range groups {
		if bits>>i&1 != 0 {
			list = append(list, group...)
		}
	}
	for len(list) < count {
		list = append(list, avutil.ChannelUnknown)
	}
	return list[:count]
}

// arrange returns the layout of the output and the channel of the stream for each channel of the output. If all channels are for
// loudspeakers, the output has the usual order. If not, the order does not change.
//
// Parameters:
//   - channels: the meaning of the channels in the order of the stream.
func arrange(channels []avutil.Channel) (layout avutil.ChannelLayout, order []int) {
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

// top returns the last substream of a presentation.
//
// Parameters:
//   - presentation: the presentation. It must exist.
func (h *header) top(presentation int) int { return bits.Len8(h.masks[presentation]) - 1 }
