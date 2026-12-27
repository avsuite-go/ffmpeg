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

package truehd

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"flag"
	"os"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/avsuite-go/ffmpeg/atmos/oamd"
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// With these flags, a person can compare the result for a stream with a different decoder.
var (
	streamFile = flag.String("stream", "", "write the test stream to this file")
	streamSeed = flag.Uint64("seed", 1, "the number that selects the test stream for -stream")
)

// testStream makes the access units of a stream.
//
// Parameters:
//   - seed: a number that selects the stream.
//   - count: the number of access units.
func testStream(seed uint64, count int) (units [][]byte) {
	w := newStreamWriter(seed)
	for range count {
		units = append(units, w.makeUnit())
	}
	return units
}

// open makes a decoder.
//
// Parameters:
//   - t: the test.
//   - presentation: the presentation to decode.
func open(t testing.TB, presentation int) avcodec.Decoder {
	t.Helper()
	d, err := newDecoder(&avcodec.Parameters{ID: avcodec.TrueHD}, avutil.NewOptions(map[string]string{"presentation": strconv.Itoa(presentation)}))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// TestDecoder decodes each presentation of a stream with random parameters. The sums are from streams for which truehdd 0.8.0 gives
// the same samples.
func TestDecoder(t *testing.T) {
	units := testStream(1, 60)
	for presentation, want := range [presentationCount]struct {
		channels int
		sum      string
	}{{2, "acd5eafd2038ef99"}, {6, "8641e8cf4cb3f12a"}, {8, "2691eef4db4b127a"}, {testObjects, "cfa15cd3ad368b30"}} {
		d, sum, metadata := open(t, presentation), sha256.New(), 0
		for i, unit := range units {
			err := d.Decode(&avcodec.Packet{Data: unit}, func(f *avutil.Frame) error {
				if f.Samples != testUnitSize || f.Layout.Channels != want.channels || f.Key != (i%testInterval == 0) {
					t.Errorf("presentation %d: frame %d has %d samples and %v", presentation, i, f.Samples, f.Layout)
				}
				binary.Write(sum, binary.LittleEndian, avutil.View[int32](f.Data[0])[:f.Samples*want.channels])
				if list, found := avutil.FindFrameData[*oamd.List](f.SideData); found {
					metadata++
					if m := list.Payloads[0]; m.ObjectCount != want.channels || m.Objects.Updates[0] != (oamd.Update{Offset: 64, Ramp: 512}) {
						t.Errorf("frame %d has the metadata %+v", i, m)
					}
				}
				return nil
			})
			if err != nil {
				t.Fatalf("presentation %d: access unit %d: %v", presentation, i, err)
			}
		}
		if got := hex.EncodeToString(sum.Sum(nil)[:8]); got != want.sum {
			t.Errorf("presentation %d has the sum %s, want %s", presentation, got, want.sum)
		}
		if hasObjects := presentation == presentationObjects; hasObjects && metadata != len(units)/testInterval || !hasObjects && metadata != 0 {
			t.Errorf("presentation %d has metadata in %d frames", presentation, metadata)
		}
	}
}

// decode decodes some access units and returns the samples of each frame.
//
// Parameters:
//   - t: the test.
//   - d: the decoder.
//   - units: the access units.
//
// The second result is the number of access units with an error.
func decode(t testing.TB, d avcodec.Decoder, units ...[]byte) (frames [][]int32, failed int) {
	t.Helper()
	for _, unit := range units {
		if err := d.Decode(&avcodec.Packet{Data: unit}, func(f *avutil.Frame) error {
			frames = append(frames, slices.Clone(avutil.View[int32](f.Data[0])[:f.Samples*f.Layout.Channels]))
			return nil
		}); err != nil {
			failed++
		}
	}
	return frames, failed
}

// TestRepeated makes sure that the decoder ignores an access unit that occurs two times.
func TestRepeated(t *testing.T) {
	units := testStream(2, 2*testInterval)
	want, _ := decode(t, open(t, presentationObjects), units...)
	repeated := slices.Insert(slices.Clone(units), testInterval, units[testInterval])
	if got, failed := decode(t, open(t, presentationObjects), repeated...); failed != 0 || !reflect.DeepEqual(got, want) {
		t.Errorf("the result has %d frames and %d errors, want %d frames", len(got), failed, len(want))
	}
}

// TestDamage makes sure that the decoder continues at the next major header after an error, and after a jump.
func TestDamage(t *testing.T) {
	units := testStream(3, 2*testInterval)
	want, _ := decode(t, open(t, presentationObjects), units...)

	damaged := slices.Clone(units)
	damaged[1] = damaged[1][:len(damaged[1])-2]
	d := open(t, presentationObjects)
	got, failed := decode(t, d, damaged...)
	if failed != 1 || !reflect.DeepEqual(got, slices.Concat(want[:1], want[testInterval:])) {
		t.Errorf("the result has %d frames and %d errors", len(got), failed)
	}
	d.(avcodec.Flusher).Flush()
	if got, failed = decode(t, d, units[testInterval-1:]...); failed != 0 || !reflect.DeepEqual(got, want[testInterval:]) {
		t.Errorf("after a jump, the result has %d frames and %d errors", len(got), failed)
	}
}

// TestLayout examines the channels for the loudspeakers of each presentation.
func TestLayout(t *testing.T) {
	h := &header{six: 0xF, eight: 0x1F, flags: flagTopSides, bed: oamd.BedFromGroups(0b11001)}
	for _, test := range []struct {
		presentation, count int
		order               []int
	}{
		{presentationStereo, 2, []int{0, 1}},
		{presentationStereo, 1, []int{0}},
		{presentationSix, 6, []int{0, 1, 2, 3, 4, 5}},
		{presentationEight, 8, []int{0, 1, 2, 3, 4, 5, 6, 7}},
		{presentationObjects, 6, []int{0, 1, 4, 5, 2, 3}},
	} {
		_, order := oamd.Arrange(h.channels(test.presentation, test.count))
		if !slices.Equal(order, test.order) {
			t.Errorf("presentation %d has the order %v, want %v", test.presentation, order, test.order)
		}
	}
}

// TestStreamFile writes a test stream to a file.
func TestStreamFile(t *testing.T) {
	if *streamFile == "" {
		t.Skip("this test needs the flag -stream")
	}
	if err := os.WriteFile(*streamFile, slices.Concat(testStream(*streamSeed, 500)...), 0o644); err != nil {
		t.Fatal(err)
	}
}

// FuzzDecoder gives changed access units to the decoder. It must not stop the program.
func FuzzDecoder(f *testing.F) {
	units := testStream(4, 3)
	f.Add(uint(0), byte(0))
	f.Fuzz(func(t *testing.T, position uint, change byte) {
		d := open(t, presentationObjects)
		for _, unit := range units {
			damaged := slices.Clone(unit)
			damaged[position%uint(len(unit))] ^= change
			decode(t, d, damaged, unit)
		}
	})
}

// BenchmarkDecoder measures the time for an access unit of 40 samples.
func BenchmarkDecoder(b *testing.B) {
	units := testStream(5, 20*testInterval)
	for presentation, channels := range []int{2, 6, 8, testObjects} {
		b.Run(strconv.Itoa(channels), func(b *testing.B) {
			d := open(b, presentation)
			b.ReportAllocs()
			for i := 0; b.Loop(); i = (i + 1) % len(units) {
				packet := avcodec.Packet{Data: units[i]}
				if err := d.Decode(&packet, func(*avutil.Frame) error { return nil }); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
