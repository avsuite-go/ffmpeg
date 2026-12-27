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

// Ported to Go from the tests in src/payload.rs in oamd 0.1.3.

package oamd

import (
	"encoding/hex"
	"errors"
	"reflect"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// samples are complete payloads.
var samples = map[string]string{
	"objects": "1f884b8000a270008040e0010081c0020103800402070008040e0010081c0020103800402070008040e0010081c0020103800402070008040e0010081c" +
		"0020100240243333f800",
	"trim": "1f884b8000a270008040e40b4081df02010380fc0207d45a040ff010081c0fa01038007c207f9f8040ff7d0081fe03e10381f7c207fbef840e0010081c" +
		"00201002b220cce6abef0ced0d29868580",
	"no trim": "1f884b8000a270008040e40b4081df02010380fc0207d45a040ff010081c0fa01038007c207f9f8040ff7d0081fe03e10381f7c207fbef840e0010" +
		"081c002010023020ccffe0",
	"bed":        "12112bc430000ff108421084210862228b3200",
	"gain":       "03845870339df3ea5c00",
	"divergence": "030854b05187b17280a27bf0",
}

// sample returns the bytes of a payload.
//
// Parameters:
//   - t: the test.
//   - name: the name in samples.
func sample(t testing.TB, name string) []byte {
	t.Helper()
	data, err := hex.DecodeString(samples[name])
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// parse reads a correct payload.
//
// Parameters:
//   - t: the test.
//   - data: the payload.
func parse(t *testing.T, data []byte) *Metadata {
	t.Helper()
	m, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// field is a number in a payload.
type field struct {
	size  int
	value uint32
}

// payload makes a payload with one element for objects without a bed.
//
// Parameters:
//   - objects: the number of objects.
//   - kind: the type of the element.
//   - fields: the contents of the element.
func payload(objects, kind int, fields ...field) []byte {
	size := 1 // The flag before the contents.
	for _, f := range fields {
		size += f.size
	}
	w := bitio.NewWriter(nil)
	header := []field{{2, 0}, {5, uint32(objects - 1)}, {1, 1}, {1, 0}, {1, 0}, {4, 1}, {4, uint32(kind)}, {4, uint32((size+7)/8 - 1)}, {1, 0}, {1, 0}}
	for _, f := range append(header, fields...) {
		w.Bits(f.size, f.value)
	}
	w.Align()
	return w.Bytes()
}

// TestParse examines the result for a payload of each type.
func TestParse(t *testing.T) {
	m := parse(t, sample(t, "objects"))
	if m.ObjectCount != 16 || len(m.Program.Beds) != 1 || m.Program.Dynamic != 15 || len(m.Objects.Blocks) != 16 {
		t.Errorf("the program is %+v with %d objects", m.Program, m.ObjectCount)
	}
	if m = parse(t, sample(t, "trim")); m.Trim == nil || m.Trim.IsTrimDisabled(0) {
		t.Errorf("the levels are %+v", m.Trim)
	}
	if parse(t, sample(t, "no trim")).Objects == nil {
		t.Error("the payload has no objects")
	}
}

// TestBedDownmix examines the routes. An incomplete element must not prevent the use of the other elements.
func TestBedDownmix(t *testing.T) {
	data := sample(t, "bed")
	d := parse(t, data).BedDownmix
	if d == nil || !d.IsChannels || !d.IsCustom || d.LoRo != nil {
		t.Fatalf("the downmix is %+v", d)
	}
	if d.Top4ToTop2 == nil || *d.Top4ToTop2 != 1 || !reflect.DeepEqual(d.To5[1:], []*Route{{1, 1}, {0, 1}}) {
		t.Errorf("the routes are %v %v", d.To5[1], d.To5[2])
	}
	for size := 16; size < len(data); size++ {
		if parse(t, data[:size]).BedDownmix != nil {
			t.Errorf("a payload with %d bytes has a downmix", size)
		}
	}
}

// TestHeadphones examines each rendering mode.
func TestHeadphones(t *testing.T) {
	for _, test := range []struct {
		fields []field
		want   [][]HeadphoneState
	}{
		{[]field{{3, 0}, {3, 0}}, [][]HeadphoneState{{{0, true}}}},
		{[]field{{3, 1}, {3, 1}, {1, 0}}, [][]HeadphoneState{{{1, false}, {1, false}}}},
		{[]field{{3, 3}, {3, 1}, {2, 2}, {1, 1}, {2, 3}, {1, 0}}, [][]HeadphoneState{{{2, true}, {2, false}}}},
		{[]field{{3, 7}, {3, 0}}, nil},
	} {
		h := parse(t, payload(1, elementHeadphones, test.fields...)).Headphones
		if h == nil || !reflect.DeepEqual(h.List, test.want) {
			t.Errorf("%v gives %+v, want %v", test.fields, h, test.want)
		}
	}
}

// TestDialog examines each code for speech.
func TestDialog(t *testing.T) {
	for _, test := range []struct {
		fields []field
		want   [][]int
	}{
		{[]field{{3, 0}, {1, 1}, {2, 0}, {1, 1}}, [][]int{{1}}},
		{[]field{{3, 1}, {1, 1}, {2, 1}, {1, 1}, {2, 2}, {5, 0x15}, {2, 3}}, [][]int{{3, 0}}},
		{[]field{{3, 0}, {1, 0}}, nil},
	} {
		d := parse(t, payload(1, elementDialog, test.fields...)).Dialog
		if d == nil || !reflect.DeepEqual(d.List, test.want) {
			t.Errorf("%v gives %+v, want %v", test.fields, d, test.want)
		}
	}
}

// TestReserved makes sure that a reserved code gives an error or has no effect.
func TestReserved(t *testing.T) {
	if _, err := Parse(payload(1, elementObjects, field{2, 3}, field{3, 0})); !errors.Is(err, avutil.ErrInvalidData) {
		t.Errorf("the error for a reserved time is %v", err)
	}
	if e := parse(t, sample(t, "divergence")).Extended; e == nil || e.Divergence[0][1] != 0 {
		t.Errorf("the element is %+v", e)
	}
}

// objectBlock returns the first block of an active object.
//
// Parameters:
//   - x: the code for the position from left to right, from 0 to 62.
//   - gain: the fields for the gain.
//   - screen: the fields for the screen.
func objectBlock(x uint32, gain, screen []field) []field {
	block := append([]field{{1, 0}}, gain...)
	block = append(block, field{1, 1}, field{6, x}, field{6, 31}, field{1, 1}, field{4, 15}, field{1, 0}, field{4, 0}, field{2, 0})
	return append(append(block, screen...), field{1, 0}, field{1, 0})
}

// objectPayload makes a payload with the state of some objects.
//
// Parameters:
//   - blocks: the blocks of the objects.
func objectPayload(blocks ...[]field) []byte {
	fields := []field{{2, 0}, {3, 0}, {6, 0}, {2, 0}, {1, 1}}
	for _, b := range blocks {
		fields = append(fields, b...)
	}
	return payload(len(blocks), elementObjects, fields...)
}

// TestGain examines the code for the gain of the object before. The gain of an object that is not active is minus infinity.
func TestGain(t *testing.T) {
	room := []field{{1, 0}}
	loud, same := []field{{2, 2}, {6, 9}}, []field{{2, 3}}
	inactive := []field{{1, 1}, {1, 0}}
	for _, test := range []struct {
		data []byte
		want []int
	}{
		{objectPayload(objectBlock(0, loud, room), objectBlock(0, same, room)), []int{6, 6}},
		{objectPayload(objectBlock(0, loud, room), inactive, objectBlock(0, same, room)), []int{6, MinusInfinity, MinusInfinity}},
		{sample(t, "gain"), []int{MinusInfinity, MinusInfinity}},
	} {
		m := parse(t, test.data)
		for i, want := range test.want {
			if got := m.Objects.Blocks[i][0].Gain; got != want {
				t.Errorf("the gain of object %d is %d, want %d", i, got, want)
			}
		}
	}
}

// TestPlace examines the position and the effect of the screen.
func TestPlace(t *testing.T) {
	for code, want := range []float64{0.25, 0.5, 1, 2} {
		m := parse(t, objectPayload(objectBlock(62, []field{{2, 0}}, []field{{1, 1}, {3, 7}, {2, uint32(code)}})))
		if b := m.Objects.Blocks[0][0]; !b.UsesScreen || b.ScreenFactor != 1 || b.DepthFactor != want {
			t.Errorf("code %d gives %+v, want the depth factor %v", code, b, want)
		}
		if got := m.Positions(0); !reflect.DeepEqual(got, []Position{{1, 0, 1}}) {
			t.Errorf("the position is %v", got)
		}
	}
}

// FuzzParse gives incorrect payloads to the parser. It must not stop the program, and the methods must accept each result.
func FuzzParse(f *testing.F) {
	for name := range samples {
		f.Add(sample(f, name))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := Parse(data)
		if err != nil || m.Objects == nil {
			return
		}
		m.Program.Speakers()
		for i := range m.ObjectCount {
			m.Positions(i)
			m.Trim.IsTrimDisabled(i)
		}
	})
}

// BenchmarkParse measures the time for a payload with 16 objects.
func BenchmarkParse(b *testing.B) {
	data := sample(b, "trim")
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Parse(data); err != nil {
			b.Fatal(err)
		}
	}
}
