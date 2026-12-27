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

// Ported to Go from src/damf.rs, src/caf.rs and src/cli/decode/handler.rs in truehdd 0.8.0.

// Package damf writes Dolby Atmos master files. Such a master has three files. The file .atmos lists the channels and the objects.
// The file .atmos.metadata has the changes of the objects, such as their positions. The file .atmos.audio has the samples of all
// channels and objects.
package damf

import (
	"errors"
	"fmt"
	"math"
	"path"
	"strings"

	"github.com/avsuite-go/ffmpeg/atmos/oamd"
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avformat"
	"github.com/avsuite-go/ffmpeg/avutil"
)

const (
	extension   = "atmos"
	sampleBytes = 3 // The number of bytes of a sample in the file with the audio.
)

func init() {
	avformat.RegisterMuxer(&avformat.MuxerDescriptor{
		Descriptor: avformat.Descriptor{Name: "damf", LongName: "Dolby Atmos master", Extensions: []string{extension}},
		AudioCodec: codecID, OnlyUsualCodecs: true, OneStreamPerType: true, NoTimestamps: true, New: newMuxer,
	})
}

// muxer writes a master.
type muxer struct {
	out       *avformat.Output
	stream    *avformat.Stream
	name      string // The name of the first file without the extension.
	frameRate string

	audio, metadata *avformat.Writer
	events          eventWriter

	hasHeader bool
	samples   int64 // The number of samples in the file with the audio.
	order     []int // The channel of the frame for each channel of the file.
	block     []byte
}

// newMuxer makes a muxer.
//
// Parameters:
//   - out: the output.
//   - options: the private options. The option fps is the frame rate of the program, which other programs show with the times.
func newMuxer(out *avformat.Output, options *avutil.Options) (avformat.Muxer, error) {
	address := strings.TrimSuffix(out.Address, "."+extension)
	m := &muxer{out: out, stream: out.Streams[0], name: path.Base(strings.ReplaceAll(address, `\`, "/"))}
	switch m.frameRate = options.String("fps", "24"); m.frameRate {
	case "23.976", "24", "25", "29.97", "29.97df", "30":
	default:
		return nil, fmt.Errorf("damf: the frame rate %s is not possible", m.frameRate)
	}
	if out.Address == "" {
		return nil, errors.New("damf: the output needs a file name, because the format has three files")
	}
	for _, file := range []struct {
		writer    **avformat.Writer
		extension string
	}{{&m.audio, audioExtension}, {&m.metadata, metadataExtension}} {
		resource, err := out.Access.Open(address + file.extension)
		if err != nil {
			return nil, errors.Join(err, m.close())
		}
		*file.writer = avformat.NewWriter(resource)
	}
	m.events = eventWriter{writer: m.metadata, sampleRate: m.stream.SampleRate}
	return m, nil
}

// close closes the files that the muxer opened.
func (m *muxer) close() (err error) {
	for _, w := range []*avformat.Writer{m.audio, m.metadata} {
		if w != nil {
			err = errors.Join(err, w.Flush(), w.Resource().Close())
		}
	}
	return err
}

// WriteHeader writes the header of the file with the audio. It is a CAF file. The muxer writes the first file when it knows the
// objects.
func (m *muxer) WriteHeader() error {
	const (
		descriptionSize = 32
		unknownSize     = math.MaxUint64
	)
	w, channels := m.audio, uint32(m.stream.Layout.Channels)
	w.WriteString("caff")
	w.Big16(1) // The version.
	w.Big16(0) // The flags.

	w.WriteString("desc")
	w.Big64(descriptionSize)
	w.Big64(math.Float64bits(float64(m.stream.SampleRate)))
	w.WriteString("lpcm")
	w.Big32(0) // The samples are integers, with the most important byte first.
	w.Big32(channels * sampleBytes)
	w.Big32(1) // The number of samples in a packet.
	w.Big32(channels)
	w.Big32(sampleBytes * 8)

	w.WriteString("data")
	w.Big64(unknownSize) // WriteTrailer writes the correct size.
	w.Big32(0)           // The number of the edit.
	return w.Err()
}

// WritePacket writes the samples and the metadata of a frame.
func (m *muxer) WritePacket(p *avcodec.Packet) error {
	f := p.Frame
	if f == nil {
		return fmt.Errorf("damf: the packet has no frame: %w", avutil.ErrInvalidData)
	}
	if f.Layout.Channels != m.stream.Layout.Channels {
		return errors.New("damf: the number of channels must not change")
	}
	if list, found := avutil.FindFrameData[*oamd.List](f.SideData); found {
		for _, metadata := range list.Payloads {
			if err := m.writeMetadata(metadata, f.Layout); err != nil {
				return err
			}
		}
	}
	m.writeSamples(f)
	m.samples += int64(f.Samples)
	return errors.Join(m.audio.Err(), m.metadata.Err())
}

// writeMetadata writes the changes of the objects.
//
// Parameters:
//   - metadata: the state of all objects.
//   - layout: the channel layout of the frame.
func (m *muxer) writeMetadata(metadata *oamd.Metadata, layout avutil.ChannelLayout) error {
	switch program := &metadata.Program; {
	case metadata.Objects == nil:
		return nil
	case len(program.Beds) > 1, program.Spatial != 0:
		return fmt.Errorf("damf: metadata with more than one bed or with the intermediate spatial format: %w", avutil.ErrUnsupported)
	case metadata.ObjectCount != layout.Channels:
		return fmt.Errorf("damf: the audio has %d channels, but the metadata has %d objects", layout.Channels, metadata.ObjectCount)
	}
	if !m.hasHeader {
		m.hasHeader = true
		m.order = channelOrder(metadata.Program.Speakers(), layout)
		m.out.Writer.WriteString(m.describe(metadata))
	}
	m.events.write(metadata, m.samples)
	return nil
}

// channelOrder returns the channel of a frame for each channel of the metadata.
//
// Parameters:
//   - bed: the loudspeakers. They are the first channels of the metadata, and the objects follow them.
//   - layout: the layout of the frame.
func channelOrder(bed []oamd.Speaker, layout avutil.ChannelLayout) []int {
	channels := layout.List()
	order := make([]int, len(channels))
	for i := range order {
		order[i] = i
		if i >= len(bed) {
			continue
		}
		for position, channel := range channels {
			if channel == bed[i].Channel() {
				order[i] = position
			}
		}
	}
	return order
}

// writeSamples writes the samples of a frame.
//
// Parameters:
//   - f: the frame.
func (m *muxer) writeSamples(f *avutil.Frame) {
	channels := f.Layout.Channels
	samples := avutil.View[uint32](f.Data[0])[:f.Samples*channels]
	if size := len(samples) * sampleBytes; cap(m.block) < size {
		m.block = make([]byte, size)
	}
	block := m.block[:len(samples)*sampleBytes]
	for ch := range channels {
		source := ch
		if m.order != nil {
			source = m.order[ch]
		}
		for i := range f.Samples {
			v, dst := samples[i*channels+source], block[(i*channels+ch)*sampleBytes:][:sampleBytes]
			dst[0], dst[1], dst[2] = byte(v>>24), byte(v>>16), byte(v>>8)
		}
	}
	m.audio.Write(block)
}

// WriteTrailer writes the size of the audio and closes the two other files.
func (m *muxer) WriteTrailer() error {
	const sizePosition = 56 // The position of the size of the data in the file with the audio.
	if w := m.audio; w.Seekable() {
		end := w.Tell()
		w.SeekTo(sizePosition)
		w.Big64(uint64(end - sizePosition - 8))
		w.SeekTo(end)
	}
	err := m.close()
	if !m.hasHeader {
		err = errors.Join(err, errors.New("damf: the audio has no object metadata. Use the decoder truehd_atmos for a stream with Dolby Atmos"))
	}
	return err
}
