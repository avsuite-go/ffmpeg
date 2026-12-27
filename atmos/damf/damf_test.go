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

package damf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/avsuite-go/ffmpeg/atmos/oamd"
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avformat"
	_ "github.com/avsuite-go/ffmpeg/avformat/file"
	"github.com/avsuite-go/ffmpeg/avutil"
)

const testSamples = 4 // The number of samples in each frame.

// testLayout has a channel for low frequencies and two objects.
var testLayout = avutil.OrderedLayout([]avutil.Channel{3, avutil.ChannelUnknown, avutil.ChannelUnknown})

// state makes the metadata of a frame.
//
// Parameters:
//   - update: the time of the update.
//   - x: the position of the last object from left to right, from 0 to 1.
func state(update oamd.Update, x float64) *oamd.Metadata {
	object := func(x float64) []oamd.Block {
		return []oamd.Block{{
			Active: true, Level: oamd.Level{Gain: -3, Priority: 1},
			Place: oamd.Place{Position: oamd.Position{x, 0, 0.5}, Zone: 1, Size: [3]float64{0.5}, DepthFactor: 0.25},
		}}
	}
	return &oamd.Metadata{
		Offset: 2, ObjectCount: 3, Program: oamd.Program{Beds: []oamd.Bed{oamd.BedLFE}, Dynamic: 2},
		Objects: &oamd.Objects{Offset: update.Offset, Updates: []oamd.Update{{Ramp: update.Ramp}}, Blocks: [][]oamd.Block{
			{{Active: true, Anchored: true, Level: oamd.Level{Gain: oamd.MinusInfinity, Priority: 0.5}}}, object(0.25), object(x),
		}},
		Trim: &oamd.Trim{Warp: 1, Mode: 2, List: [oamd.TrimCount]oamd.Levels{
			1: {IsCustom: true, IsDisabled: true}, 4: {IsCustom: true, Center: new(-3.0), ListenerBalance: new(0.5)},
		}},
	}
}

// write makes a master in a temporary directory and returns the contents of its files.
//
// Parameters:
//   - t: the test.
//   - states: the metadata of each frame. It can be nil.
func write(t *testing.T, states ...*oamd.Metadata) (files [3]string, err error) {
	t.Helper()
	address := filepath.Join(t.TempDir(), "A: title.atmos")
	resource, err := avformat.OpenResource(address, true)
	if err != nil {
		t.Fatal(err)
	}
	format, err := avformat.MuxerByName("damf")
	if err != nil {
		t.Fatal(err)
	}
	out := avformat.NewOutput(resource, format)
	out.Address, out.BitExact = address, true
	parameters := avcodec.Parameters{Type: avcodec.Audio, SampleFormat: avutil.SampleS32, SampleRate: 48000, Layout: testLayout}
	encoder, err := newEncoder(&parameters, nil)
	if err != nil {
		t.Fatal(err)
	}
	out.AddStream(*encoder.Parameters(), avutil.Rational{Num: 1, Den: 48000})
	if err := out.WriteHeader(nil); err != nil {
		t.Fatal(err)
	}
	for i, m := range states {
		f := &avutil.Frame{SampleFormat: avutil.SampleS32, SampleRate: 48000, Layout: testLayout, Samples: testSamples, PTS: int64(i * testSamples)}
		f.AllocateAudio()
		for j := range avutil.View[int32](f.Data[0])[:testSamples*testLayout.Channels] {
			avutil.View[int32](f.Data[0])[j] = int32(i*100+j-3) << 8
		}
		if m != nil {
			f.SideData = avutil.SetFrameData(f.SideData, &oamd.List{Payloads: []*oamd.Metadata{m}})
		}
		if err := encoder.Encode(f, out.WritePacket); err != nil {
			t.Fatal(err)
		}
	}
	err = out.Close()
	for i, name := range []string{address, address + ".metadata", address + ".audio"} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		files[i] = string(data)
	}
	return files, err
}

// TestMuxer examines all three files. In the second state, only one object moves. The third state is the same as the second one.
func TestMuxer(t *testing.T) {
	files, err := write(t, state(oamd.Update{Ramp: 64}, 0.5), nil, state(oamd.Update{Offset: 1, Ramp: 64}, 1), state(oamd.Update{}, 1))
	if err != nil {
		t.Fatal(err)
	}
	const wantList = `version: 0.5.1
presentations:
  - type: home
    simplified: false
    metadata: 'A: title.atmos.metadata'
    audio: 'A: title.atmos.audio'
    offset: 0.0
    fps: 24
    scBedConfiguration: [3]
    creationTool: ffmpeg-go
    warpMode: warping
    trimMode:
        SomeSurroundsNoHeights: {}
        SomeSurroundsSomeHeights:
            centerTrim: -3.0
            frontBackBalanceListener: 0.5
    bedInstances:
      - channels:
          - channel: LFE
            ID: 3
    objects:
      - ID: 10
      - ID: 11
`
	const wantEvents = `sampleRate: 48000
events:
  - ID: 3
    samplePos: 2
    active: true
    importance: 0.5
    gain: -inf
    rampLength: 64
    trimBypass: false
    headTrackMode: undefined
    binauralRenderMode: off
  - ID: 10
    samplePos: 2
    active: true
    pos: [-0.5, 1, 0.5]
    snap: false
    elevation: false
    zones: no back
    size: 0.5
    importance: 1.0
    gain: -3
    rampLength: 64
    trimBypass: false
    dialog: -1
    music: -1
    screenFactor: 0.0
    depthFactor: 0.25
    headTrackMode: undefined
    binauralRenderMode: undefined
  - ID: 11
    samplePos: 2
    active: true
    pos: [0, 1, 0.5]
    snap: false
    elevation: false
    zones: no back
    size: 0.5
    importance: 1.0
    gain: -3
    rampLength: 64
    trimBypass: false
    dialog: -1
    music: -1
    screenFactor: 0.0
    depthFactor: 0.25
    headTrackMode: undefined
    binauralRenderMode: undefined
  - ID: 11
    samplePos: 11
    pos: [1, 1, 0.5]
`
	if files[0] != wantList {
		t.Errorf("the list is\n%s", files[0])
	}
	if files[1] != wantEvents {
		t.Errorf("the metadata is\n%s", files[1])
	}
	const headerSize = 68
	audio := files[2]
	if size := 4 * testSamples * 3 * sampleBytes; len(audio) != headerSize+size || audio[headerSize-5] != byte(size+4) {
		t.Errorf("the audio has %d bytes", len(audio))
	}
	if want := "\xff\xff\xfd\xff\xff\xfe\xff\xff\xff\x00\x00\x00"; !strings.HasPrefix(audio[headerSize:], want) {
		t.Errorf("the audio starts with %x, want %x", audio[headerSize:][:len(want)], want)
	}
}

// TestNoObjects makes sure that a stream without objects gives an error.
func TestNoObjects(t *testing.T) {
	if _, err := write(t, nil, nil); err == nil {
		t.Error("the muxer accepts audio without object metadata")
	}
}

// TestSpeakerID examines the numbers of the loudspeakers. The numbers from 0 to 9 are for the usual bed, which is 7.1.2.
func TestSpeakerID(t *testing.T) {
	want := []int{0, 1, 2, 3, 4, 5, 6, 7, 130, 131, 8, 9, 132, 133, 134, 135, 136}
	for i, id := range want {
		if got := speakerID(oamd.Speaker(i)); got != id {
			t.Errorf("the number of %v is %d, want %d", oamd.Speaker(i), got, id)
		}
	}
}
