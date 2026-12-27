// Copyright 2026 chyinan and the contributors of OpenJOC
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

package joc_test

import (
	"encoding/binary"
	"flag"
	"hash/crc32"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"testing"

	_ "github.com/avsuite-go/ffmpeg/atmos/eac3"
	"github.com/avsuite-go/ffmpeg/atmos/emdf"
	"github.com/avsuite-go/ffmpeg/atmos/joc"
	"github.com/avsuite-go/ffmpeg/atmos/oamd"
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/ac3"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/avutil/crc"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

var (
	streamFile = flag.String("stream", "", "write a test stream to this file")
	streamKind = flag.Int("kind", 0, "the arrangement of the channels in the test stream, from 0 to 4")
)

// stream makes E-AC-3 packets with Dolby Atmos. The encoder of the core makes the channels.
type stream struct {
	random   *rand.Rand
	downmix  int // Refer to [joc.Frame].
	objects  int
	usesFlag bool // Refer to [emdf.Payload].
	usesSkip bool // The containers are in the skip fields. If not, they are in the auxiliary data at the end of a frame.
}

// newStream makes a stream whose parameters depend only on the arrangement of the channels.
//
// Parameters:
//   - downmix: refer to [joc.Frame].
func newStream(downmix int) *stream {
	random := rand.New(rand.NewPCG(uint64(downmix), 1))
	return &stream{random, downmix, 3 + 3*downmix, downmix < 2, downmix%2 != 0}
}

// packets makes the packets.
//
// Parameters:
//   - t: the test.
//   - count: the number of packets.
func (s *stream) packets(t testing.TB, count int) (packets [][]byte) {
	const (
		rate      = 640000
		skipLimit = 511 // The largest size of a skip field.
	)
	containers := make([][]byte, count)
	for i := range containers {
		containers[i] = s.container(i % (count / 2)) // A different program starts in the middle.
	}
	skipField := func(frame, block int) []byte {
		data := containers[frame]
		return data[min(block*skipLimit, len(data)):min((block+1)*skipLimit, len(data))]
	}
	// finish adds the auxiliary data and the number of objects.
	finish := func(frames [][]byte) {
		for i := range frames {
			extra := containers[i]
			if s.usesSkip {
				extra = nil
			}
			frames[i] = addMetadata(t, frames[i], extra, s.objects+1)
		}
	}
	if !s.usesSkip {
		skipField = nil
	}
	if s.downmix == 0 || s.downmix == 3 {
		packets = encode(t, s.random, "5.1(side)", rate, count, 0, skipField)
		finish(packets)
		return packets
	}
	packets = encode(t, s.random, "5.1(side)", rate, count, 0, nil)
	// Bit 15 of the map is for the left channel.
	layout, channelMap := "stereo", uint16(1<<(15-11)) // The front heights.
	if s.downmix == 1 {
		layout, channelMap = "quad(side)", 1<<(15-3)|1<<(15-4)|1<<(15-6) // The sides and the rear.
	}
	dependent := encode(t, s.random, layout, rate, count, channelMap, skipField)
	finish(dependent)
	for i := range packets {
		packets[i] = append(packets[i], dependent[i]...)
	}
	return packets
}

// encode makes E-AC-3 frames with some sine waves.
//
// Parameters:
//   - t: the test.
//   - random: the source of the frequencies.
//   - layout: the channels.
//   - rate: the bit rate.
//   - count: the number of frames.
//   - channelMap: refer to [ac3.NewEncoderWithMetadata].
//   - skipField: returns the skip field for a frame and a block. It can be nil.
func encode(t testing.TB, random *rand.Rand, layout string, rate int64, count int, channelMap uint16, skipField func(frame, block int) []byte) (frames [][]byte) {
	t.Helper()
	channels, err := avutil.ParseLayout(layout)
	if err != nil {
		t.Fatal(err)
	}
	const sampleRate = 48000
	var onBlock func(block int) []byte
	if skipField != nil {
		onBlock = func(block int) []byte { return skipField(len(frames), block) }
	}
	e, err := ac3.NewEncoderWithMetadata(&avcodec.Parameters{
		Type: avcodec.Audio, SampleFormat: avutil.SampleFloatPlanar, SampleRate: sampleRate, Layout: channels, BitRate: rate,
	}, avutil.NewOptions(nil), channelMap, onBlock)
	if err != nil {
		t.Fatal(err)
	}
	emit := func(p *avcodec.Packet) error {
		frames = append(frames, slices.Clone(p.Data))
		return nil
	}
	const waves = 6
	steps := make([][waves]float64, channels.Channels)
	for i := range steps {
		for j := range steps[i] {
			steps[i][j] = 2 * math.Pi * math.Pow(2, 6+7.5*random.Float64()) / sampleRate
			if channels.List()[i] == 3 {
				steps[i][j] /= 200
			}
			steps[i][j] = float64(float32(steps[i][j])) // Thus the last bits do not depend on the processor.
		}
	}
	for i := range count {
		f := &avutil.Frame{SampleFormat: avutil.SampleFloatPlanar, SampleRate: sampleRate, Layout: channels, Samples: joc.FrameSize}
		f.AllocateAudio()
		for c := range steps {
			for k, plane := 0, avutil.View[float32](f.Data[c]); k < f.Samples; k++ {
				v := 0.0
				for _, step := range steps[c] {
					v += math.Sin(step * float64(i*joc.FrameSize+k))
				}
				plane[k] = float32(math.Round(v*(1<<20)*0.01) / (1 << 20))
			}
		}
		if err := e.Encode(f, emit); err != nil {
			t.Fatal(err)
		}
	}
	return frames
}

// container makes the container with the metadata.
//
// Parameters:
//   - sequence: refer to [joc.Frame].
func (s *stream) container(sequence int) []byte {
	const limit = 1200
	positions := s.positions()
	var data []byte
	for part := 1.0; ; part *= 0.8 {
		if data = joc.Payload(s.random, s.downmix, s.objects, sequence, part); len(data)+len(positions) < limit-100 {
			break
		}
	}
	var w bitio.Writer
	w.Bits(2+3, 0) // The version and the key.
	for _, p := range []emdf.Payload{{ID: emdf.ObjectMetadata, Data: positions}, {ID: emdf.JointCoding, Data: data}} {
		w.Bits(5, uint32(p.ID))
		w.Bits(2, 0) // There is no time and no duration.
		w.Bits(4, 8) // The group 0.
		if w.Flag(s.usesFlag); s.usesFlag {
			w.Bits(8, 0)
		}
		w.Bits(1, 0)
		isAligned := s.usesFlag || p.ID == emdf.JointCoding
		if w.Flag(isAligned); isAligned {
			w.Bits(2+5+2, 0)
		}
		if size := len(p.Data); size < 256 {
			w.Bits(9, uint32(size)<<1)
		} else { // The first group has the upper bits.
			w.Bits(9, uint32(size>>8-1)<<1|1)
			w.Bits(9, uint32(size&0xFF)<<1)
		}
		for _, b := range p.Data {
			w.Bits(8, uint32(b))
		}
	}
	w.Bits(5, 0)
	w.Bits(4, 4) // The protection has 8 bits.
	w.Bits(8, 0)
	w.Align()
	body := w.Bytes()
	return append(binary.BigEndian.AppendUint16([]byte{0x58, 0x38}, uint16(len(body))), body...)
}

// positions makes the payload with the positions of the objects.
func (s *stream) positions() []byte {
	var body bitio.Writer
	body.Bits(1+2+3, 0) // One update.
	body.Bits(6, s.random.Uint32N(48))
	body.Bits(2, 1) // It needs 512 samples.
	body.Bits(1, 1)
	body.Bits(1+2+1+1, 0b00010) // The channel for low frequencies: active, 0 decibels, and the largest priority.
	for range s.objects {
		body.Bits(1+2+1, 0b0001)
		body.Bits(6, s.random.Uint32N(63))
		body.Bits(6, s.random.Uint32N(63))
		body.Bits(1, 1)
		body.Bits(4, s.random.Uint32N(16))
		body.Bits(1+4+2+1+1+1, 0)
	}
	body.Align()
	var w bitio.Writer
	w.Bits(2, 0)
	w.Bits(5, uint32(s.objects))
	w.Bits(2+1, 0b110) // All objects are dynamic, but there is a channel for low frequencies.
	w.Bits(4, 1)
	w.Bits(4, 1)
	size := uint32((body.Len()+7)/8 - 1)
	if size < 16 {
		w.Bits(5, size<<1)
	} else {
		w.Bits(5, (size>>4-1)<<1|1)
		w.Bits(5, size&15<<1)
	}
	w.Join(&body)
	w.Align()
	return w.Bytes()
}

// addMetadata adds data to a frame of the encoder.
//
// Parameters:
//   - t: the test.
//   - frame: the frame. It must have the usual parameters of the encoder.
//   - extra: the auxiliary data, or nil.
//   - complexity: the number of objects for the header.
func addMetadata(t testing.TB, frame, extra []byte, complexity int) []byte {
	t.Helper()
	r := bitio.NewReader(frame)
	var w bitio.Writer
	// move copies bits. It returns the last ones.
	move := func(n int) (v uint32) {
		for ; n > 0; n -= min(n, 16) {
			v = r.Bits(min(n, 16))
			w.Bits(min(n, 16), v)
		}
		return v
	}
	move(16)
	isDependent := move(2) == uint32(ac3.Dependent)
	move(3 + 11 + 2 + 2 + 3 + 1 + 5 + 5 + 1)
	if isDependent {
		move(1 + 16) // The channels.
	}
	if move(1+1) != 0 || r.Flag() {
		t.Fatal("the encoder makes other headers than before")
	}
	w.Bits(1, 1)
	w.Bits(6, 1)
	w.Bits(8, 1)
	w.Bits(8, uint32(complexity))
	const endSize = 1 + 1 + 16 // The flag for auxiliary data, a flag for the check, and the check.
	move(r.Left() - endSize)

	extraSize := len(extra)*8 + 14
	if extra == nil {
		extraSize = 0
	}
	w.Bits(-(w.Len()+extraSize+endSize)&15, 0)
	for _, b := range extra {
		w.Bits(8, uint32(b))
	}
	if extra != nil {
		w.Bits(14, uint32(len(extra)*8))
	}
	w.Flag(extra != nil)
	w.Bits(1, 0)
	data := w.Bytes()
	words := uint16(len(data)/2 + 1)
	data[2] = data[2]&^7 | byte((words-1)>>8)
	data[3] = byte(words - 1)
	return binary.BigEndian.AppendUint16(data, uint16(crc.ANSI16.Update(0, data[2:])))
}

// open makes the decoder.
//
// Parameters:
//   - t: the test.
//   - name: the name of the decoder.
func open(t testing.TB, name string) avcodec.Decoder {
	t.Helper()
	descriptor, err := avcodec.DecoderByName(name)
	if err != nil {
		t.Fatal(err)
	}
	d, err := descriptor.New(new(avcodec.Parameters), avutil.NewOptions(nil))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// decode decodes packets and the end of the stream.
//
// Parameters:
//   - t: the test.
//   - d: the decoder.
//   - packets: the packets.
//   - use: gets each frame.
func decode(t testing.TB, d avcodec.Decoder, packets [][]byte, use func(f *avutil.Frame)) {
	t.Helper()
	emit := func(f *avutil.Frame) error {
		use(f)
		return nil
	}
	for i, data := range packets {
		if err := d.Decode(&avcodec.Packet{Data: data, PTS: int64(i)}, emit); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Decode(nil, emit); err != nil {
		t.Fatal(err)
	}
}

// TestStreamFile writes a test stream to a file.
func TestStreamFile(t *testing.T) {
	if *streamFile == "" {
		t.Skip("this test needs the flag -stream")
	}
	if err := os.WriteFile(*streamFile, slices.Concat(newStream(*streamKind).packets(t, testCount)...), 0o644); err != nil {
		t.Fatal(err)
	}
}

// streamSums has the checksum of the decoded samples for each arrangement of the channels. The samples of these streams agree with
// the output of OpenJOC. DETAILS.md tells how to compare them again.
var streamSums = [5]uint32{0xE16B2865, 0x0AF67178, 0xC5ADD6D8, 0x1951DB91, 0xA0F7311C}

// testCount is the number of packets in the streams of the tests. There is a different program in the second half.
const testCount = 12

// checksum decodes packets and the end of the stream. It also examines the frames.
//
// Parameters:
//   - t: the test.
//   - d: the decoder.
//   - packets: the packets.
//   - objects: the correct number of objects.
func checksum(t *testing.T, d avcodec.Decoder, packets [][]byte, objects int) (sum uint32) {
	t.Helper()
	count := 0
	decode(t, d, packets, func(f *avutil.Frame) {
		list, _ := avutil.FindFrameData[*oamd.List](f.SideData)
		if f.Samples != joc.FrameSize || f.Layout.Channels != objects+1 || f.PTS != int64(count) || list == nil {
			t.Fatalf("frame %d: %d samples in %v, time %d, metadata %v", count, f.Samples, f.Layout, f.PTS, list)
		}
		for i := range f.Layout.Channels {
			for _, v := range avutil.View[float32](f.Data[i])[:f.Samples] {
				sum = crc32.Update(sum, crc32.IEEETable, binary.LittleEndian.AppendUint32(nil, math.Float32bits(v)))
			}
		}
		count++
	})
	if count != len(packets) {
		t.Fatalf("%d frames from %d packets", count, len(packets))
	}
	return sum
}

// TestStream compares the samples with checksums. It also examines that a decoder gives the same samples after a flush.
func TestStream(t *testing.T) {
	for downmix, want := range streamSums {
		s := newStream(downmix)
		packets := s.packets(t, testCount)
		d := open(t, "eac3_atmos")
		if got := checksum(t, d, packets, s.objects); got != want {
			t.Errorf("arrangement %d: got %#08x, want %#08x", downmix, got, want)
		}
		for range 2 { // The second flush is in the middle of a stream.
			d.(avcodec.Flusher).Flush()
			if err := d.Decode(&avcodec.Packet{Data: packets[0]}, func(*avutil.Frame) error { return nil }); err != nil {
				t.Fatal(err)
			}
		}
		d.(avcodec.Flusher).Flush()
		if got := checksum(t, d, packets, s.objects); got != want {
			t.Errorf("arrangement %d after a flush: got %#08x, want %#08x", downmix, got, want)
		}
	}
}

// TestWithoutObjects examines that the channels of a usual stream do not change.
func TestWithoutObjects(t *testing.T) {
	packets := encode(t, rand.New(rand.NewPCG(1, 1)), "5.1(side)", 384000, 3, 0, nil)
	var results [2][]float32
	for i, name := range []string{"eac3", "eac3_atmos"} {
		d := open(t, name)
		decode(t, d, packets, func(f *avutil.Frame) {
			for c := range f.Layout.Channels {
				results[i] = append(results[i], avutil.View[float32](f.Data[c])[:f.Samples]...)
			}
		})
	}
	if len(results[0]) != 3*6*joc.FrameSize || !slices.Equal(results[0], results[1]) {
		t.Errorf("the samples are different: %d and %d samples", len(results[0]), len(results[1]))
	}
}

// FuzzDecode examines that the decoder continues after incorrect data.
func FuzzDecode(f *testing.F) {
	for downmix := range streamSums {
		f.Add(uint8(downmix), uint32(1000), uint8(0x55), true)
		f.Add(uint8(downmix), uint32(20), uint8(1), false)
	}
	var streams [len(streamSums)][][]byte
	for i := range streams {
		streams[i] = newStream(i).packets(f, 4)
	}
	f.Fuzz(func(t *testing.T, downmix uint8, position uint32, change uint8, isFixed bool) {
		d := open(t, "eac3_atmos")
		for i, data := range streams[int(downmix)%len(streams)] {
			if i == 2 {
				data = slices.Clone(data)
				for at := int(position) % len(data); at < len(data); at += 1 + int(position>>8) {
					data[at] ^= change
				}
				if isFixed {
					fixChecks(data)
				}
			}
			// An error is correct here, but a panic is not.
			_ = d.Decode(&avcodec.Packet{Data: data}, func(*avutil.Frame) error { return nil })
		}
	})
}

// fixChecks calculates the checks of the frames in a packet again.
//
// Parameters:
//   - data: the packet.
func fixChecks(data []byte) {
	for len(data) > 6 {
		size := 2 * (int(binary.BigEndian.Uint16(data[2:])&0x7FF) + 1)
		if size < 6 || size > len(data) {
			return
		}
		binary.BigEndian.PutUint16(data[size-2:], uint16(crc.ANSI16.Update(0, data[2:size-2])))
		data = data[size:]
	}
}

// BenchmarkDecode measures the decoder with 15 objects. The result of the core decoder is there to compare.
func BenchmarkDecode(b *testing.B) {
	packets := newStream(4).packets(b, testCount)
	for _, name := range []string{"eac3", "eac3_atmos"} {
		b.Run(name, func(b *testing.B) {
			d := open(b, name)
			b.ReportAllocs()
			for i := 0; b.Loop(); i++ {
				if err := d.Decode(&avcodec.Packet{Data: packets[i%len(packets)]}, func(*avutil.Frame) error { return nil }); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
