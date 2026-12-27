// Tests for the decoder of MIDI messages
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or
// modify it under the terms of the GNU Lesser General Public
// License as published by the Free Software Foundation; either
// version 2.1 of the License, or (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the GNU
// Lesser General Public License for more details.

package midi

import (
	"encoding/binary"
	"errors"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	_ "github.com/avsuite-go/ffmpeg/avcodec/vorbis"
	"github.com/avsuite-go/ffmpeg/avformat"
	_ "github.com/avsuite-go/ffmpeg/avformat/ogg"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
	"github.com/avsuite-go/ffmpeg/internal/formattest"
	"github.com/avsuite-go/ffmpeg/internal/midisynth"
	"github.com/avsuite-go/ffmpeg/internal/soundfont"
	"github.com/avsuite-go/ffmpeg/internal/soundfonttest"
)

// open opens the decoder.
//
// Parameters:
//   - base: the time base of the packets.
//   - options: the options.
func open(base avutil.Rational, options map[string]string) (avcodec.Decoder, error) {
	d, err := avcodec.FindDecoder("midi")
	if err != nil {
		return nil, err
	}
	stream := &avcodec.Parameters{Type: avcodec.Audio, ID: "midi"}
	return avcodec.OpenDecoder(d, stream, base, avutil.NewOptions(options))
}

// play gives messages to a decoder and returns the samples. It checks the times of the frames.
//
// Parameters:
//   - t: the test.
//   - decoder: the decoder with a time base of 1 ms.
//   - messages: the messages. The key is the time.
func play(t *testing.T, decoder avcodec.Decoder, messages map[int64][]byte) (samples []float32) {
	t.Helper()
	next := int64(avutil.NoTimestamp)
	for _, time := range slices.Sorted(maps.Keys(messages)) {
		if next == avutil.NoTimestamp {
			next = time
		}
		err := decoder.Decode(&avcodec.Packet{Data: messages[time], PTS: time}, func(f *avutil.Frame) error {
			if f.PTS != next || f.PTS+f.Duration != time {
				t.Errorf("a frame starts at %d with the duration %d, want %d to %d", f.PTS, f.Duration, next, time)
			}
			next = time
			samples = append(samples, avutil.View[float32](f.Data[0])[:2*f.Samples]...)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return samples
}

// writeFont writes a file in a directory for the test. It returns the name.
//
// Parameters:
//   - t: the test.
//   - name: the name, which can contain directories.
//   - data: the contents.
func writeFont(t *testing.T, name string, data []byte) string {
	t.Helper()
	name = filepath.Join(t.TempDir(), name)
	if err := errors.Join(os.MkdirAll(filepath.Dir(name), 0o777), os.WriteFile(name, data, 0o666)); err != nil {
		t.Fatal(err)
	}
	return name
}

var milliseconds = avutil.Rational{Num: 1, Den: 1000}

// TestDecoder compares the samples with those of the synthesizer.
func TestDecoder(t *testing.T) {
	data := soundfonttest.Font(5)
	decoder, err := open(milliseconds, map[string]string{
		"soundfont": writeFont(t, "a.sf2", data), "synth_sample_rate": "48000", "synth_gain": "1", "synth_chorus": "0", "synth_reverb": "0",
		"synth_polyphony": "8",
	})
	if err != nil {
		t.Fatal(err)
	}
	font, err := soundfont.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	messages := map[int64][]byte{10: {0xC0, 3}, 20: {0x90, 60, 100}, 150: {0x90, 67, 100}, 500: {0x80, 60, 0}, 1000: {0xF9}}
	got := play(t, decoder, messages)
	synth := midisynth.New(font, midisynth.Config{Rate: 48000, Gain: 1, Polyphony: 8})
	want, last := []float32(nil), int64(10)
	for _, time := range slices.Sorted(maps.Keys(messages)) {
		synth.Send(messages[time])
		part := make([]float32, 2*48*(time-last))
		synth.Render(part)
		want, last = append(want, part...), time
	}
	if !slices.Equal(got, want) || !slices.ContainsFunc(got, func(v float32) bool { return v != 0 }) {
		t.Errorf("the %d samples are not those of the synthesizer, which gives %d samples", len(got), len(want))
	}
	if p := decoder.(interface{ Parameters() *avcodec.Parameters }).Parameters(); p.SampleRate != 48000 || p.Layout.Channels != 2 {
		t.Errorf("the output has %d Hz and %d channels", p.SampleRate, p.Layout.Channels)
	}

	// After a seek, the decoder starts at the new time and the notes stop.
	flusher, _ := avcodec.DecoderAs[avcodec.Flusher](decoder)
	flusher.Flush()
	samples := play(t, decoder, map[int64][]byte{100: {0xF9}, 5000: {0xF9}, 5100: {0xF9}})
	if len(samples) != 2*48*5000 || slices.ContainsFunc(samples[len(samples)-100:], func(v float32) bool { return v != 0 }) {
		t.Errorf("after a seek, the decoder gives %d samples, which must be silent at the end", len(samples)/2)
	}
	if decoder.Decode(&avcodec.Packet{Data: []byte{0xF9}, PTS: 10}, nil) == nil {
		t.Error("the decoder accepts a message for a time in the past")
	}
}

// TestCompressed compares a file with Vorbis samples and a file with the same samples that are not compressed.
func TestCompressed(t *testing.T) {
	const count, period = 44100, 100
	var plain, plane []byte
	for i := range count {
		v := 0.5 * math.Sin(2*math.Pi*float64(i)/period)
		plain = binary.LittleEndian.AppendUint16(plain, uint16(int16(math.Round(v*32768))))
		plane = binary.LittleEndian.AppendUint32(plane, math.Float32bits(float32(v)))
	}
	format := &avcodec.Parameters{
		Type: avcodec.Audio, SampleFormat: avutil.SampleFloatPlanar, SampleRate: 44100, Layout: avutil.DefaultLayout(2),
	}
	packets := codectest.Encode(t, "vorbis", format, map[string]string{"strict": "experimental", "q": "10"}, plane, plane)
	file := formattest.Write(t, "ogg", formattest.File{Packets: packets, Setup: func(out *avformat.Output) {
		out.AddStream(*format, avutil.Rational{Num: 1, Den: 44100})
	}})
	var results [2][]float32
	for i, font := range [][]byte{soundfonttest.Single(plain, count, false), soundfonttest.Single(file, count, true)} {
		decoder, err := open(milliseconds, map[string]string{"soundfont": writeFont(t, "a.sf3", font)})
		if err != nil {
			t.Fatal(err)
		}
		results[i] = play(t, decoder, map[int64][]byte{0: {0x90, 60, 127}, 900: {0xF9}})
	}
	signal, difference := 0., 0.
	for i, v := range results[0] {
		signal += float64(v) * float64(v)
		difference += math.Pow(float64(v-results[1][i]), 2)
	}
	if signal == 0 || difference > signal/100 {
		t.Errorf("the energy is %g, and the energy of the difference is %g", signal, difference)
	}
}

// TestSearch finds a file in the directory of the user.
func TestSearch(t *testing.T) {
	name := writeFont(t, filepath.Join("soundfonts", "sf2", "a.sf2"), soundfonttest.Font(1))
	t.Setenv("XDG_DATA_HOME", filepath.Join(filepath.Dir(name), "..", ".."))
	if _, err := open(milliseconds, nil); err != nil {
		t.Error(err)
	}
	if _, err := open(milliseconds, map[string]string{"soundfont": name + "x"}); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file that is missing gives the error %v", err)
	}
	if _, err := open(milliseconds, map[string]string{"soundfont": writeFont(t, "b.sf2", []byte("RIFF"))}); !errors.Is(err, avutil.ErrInvalidData) {
		t.Errorf("an incorrect file gives the error %v", err)
	}
}
