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

package render

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/avsuite-go/ffmpeg/atmos/oamd"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// parse returns the channels of a layout and its room.
//
// Parameters:
//   - t: the test.
//   - name: the name of the layout.
func parse(t *testing.T, name string) ([]avutil.Channel, *room) {
	t.Helper()
	if list := layouts[name]; list != "" {
		name = list
	}
	layout, err := avutil.ParseLayout(name)
	if err != nil {
		t.Fatal(err)
	}
	r, err := newRoom(layout.List())
	if err != nil {
		t.Fatal(err)
	}
	return layout.List(), r
}

// TestPoint compares the gains for some positions.
func TestPoint(t *testing.T) {
	half := math.Sqrt(0.5)
	for _, test := range []struct {
		layout   string
		position oamd.Position
		want     map[string]float64
	}{
		{"stereo", oamd.Position{0.5, 1, 1}, map[string]float64{"FL": half, "FR": half}},
		{"5.1", oamd.Position{0.5, 0, 0}, map[string]float64{"FC": 1}},
		{"5.1", oamd.Position{0, 1, 1}, map[string]float64{"BL": 1}},
		{"5.1(side)", oamd.Position{1, 0.75, 0}, map[string]float64{"SR": 1}},
		{"7.1", oamd.Position{1, 0.75, 0}, map[string]float64{"SR": half, "BR": half}},
		{"5.1.2", oamd.Position{0, 0.2, 1}, map[string]float64{"TFL": 1}},
		{"7.1.4", oamd.Position{0, 0, 0.5}, map[string]float64{"FL": half, "TFL": half}},
		{"7.1.4", oamd.Position{0.5, 0.5, 1}, map[string]float64{"TFL": 0.5, "TFR": 0.5, "TBL": 0.5, "TBR": 0.5}},
		{"9.1.6", oamd.Position{0.5, 0.5, 1}, map[string]float64{"TSL": half, "TSR": half}},
	} {
		channels, r := parse(t, test.layout)
		gains := make([]float64, len(channels))
		(&renderer{room: r, rooms: map[limits]*room{}}).place(&oamd.Place{Position: test.position, Elevation: true}, gains)
		for i, c := range channels {
			if want := test.want[c.String()]; math.Abs(gains[i]-want) > 0.0002 {
				t.Errorf("%v in %s: the gain of %v is %f, want %f", test.position, test.layout, c, gains[i], want)
			}
		}
	}
}

// TestPlace examines the gains for random properties of objects.
func TestPlace(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 1))
	for _, name := range []string{"mono", "2.0", "quad", "5.1", "5.1.2", "5.1.4", "7.1.2", "7.1.4", "7.1.6", "9.1", "9.1.2", "9.1.4", "9.1.6"} {
		channels, complete := parse(t, name)
		r := &renderer{room: complete, rooms: map[limits]*room{}}
		gains := make([]float64, len(channels))
		for range 300 {
			p := oamd.Place{Zone: random.IntN(6), Elevation: random.IntN(2) == 0, Snap: random.IntN(4) == 0}
			p.Position = oamd.Position{random.Float64(), random.Float64(), 2*random.Float64() - 1}
			if random.IntN(2) == 0 {
				p.Size = [3]float64{random.Float64(), random.Float64(), random.Float64()}
			}
			r.place(&p, gains)
			power := 0.0
			for i, gain := range gains {
				power += gain * gain
				isTop := places[channels[i]].isTop
				if isWrong := isLow(channels[i]) || isTop && !p.Elevation; gain < 0 || isWrong && gain != 0 {
					t.Fatalf("%+v in %s: the gain of %v is %f", p, name, channels[i], gain)
				}
			}
			if math.Abs(power-1) > 1e-9 {
				t.Fatalf("%+v in %s: the power is %f", p, name, power)
			}
		}
	}
}

// TestLimiter compares the state with the values of the test in OpenJOC.
func TestLimiter(t *testing.T) {
	l := newLimiter(1)
	for _, v := range []float32{0.5, 2, 2, 2, 0.5, 0.5, 0.5, 0.5, 0.5} {
		var block [1][blockSize]float32
		for i := range block[0] {
			block[0][i] = v
		}
		l.run(block[:])
		if v == 2 && math.Abs(float64(l.gain)-0.5) > 1e-6 {
			t.Errorf("the gain is %v during the loud sound, want 0.5", l.gain)
		}
	}
	if got, want := [3]float32{l.gain, l.scale, l.smooth}, [3]float32{0.5307021737098694, 0.9642758369445801, 0.5481625199317932}; got != want {
		t.Errorf("the state is %v, want %v", got, want)
	}
}

// BenchmarkRun measures one second with 15 objects and new positions in each frame.
func BenchmarkRun(b *testing.B) {
	layout, err := avutil.ParseLayout("7.1.4")
	if err != nil {
		b.Fatal(err)
	}
	const objects, blocks = 15, 1500
	from := make([]avutil.Channel, objects)
	for i := range from {
		from[i] = avutil.ChannelUnknown
	}
	src := make([][blockSize]float32, objects)
	for b.Loop() {
		r, err := newRenderer(from, layout.List(), true)
		if err != nil {
			b.Fatal(err)
		}
		for i := range blocks {
			if i%48 == 0 {
				m := &oamd.Metadata{ObjectCount: objects, Program: oamd.Program{Dynamic: objects}, Objects: &oamd.Objects{Updates: []oamd.Update{{Ramp: 1536}}}}
				for j := range objects {
					place := oamd.Place{Position: oamd.Position{float64(i) / blocks, float64(j) / objects, 0.5}, Elevation: true, Size: [3]float64{0.1, 0.1, 0.1}}
					m.Objects.Blocks = append(m.Objects.Blocks, []oamd.Block{{Active: true, Place: place}})
				}
				if err := r.add(&oamd.List{Payloads: []*oamd.Metadata{m}}, i*blockSize); err != nil {
					b.Fatal(err)
				}
			}
			r.run(src)
		}
	}
}
