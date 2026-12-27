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
// Package ladspa has the effect "ladspa", which uses plugins in the LADSPA format. These are libraries of other projects in

//go:build cgo && ffplugins && unix

package ladspa

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/avsuite-go/ffmpeg/sox/effect"
	_ "github.com/avsuite-go/ffmpeg/sox/effect/edit" // The effect "trim".
	"github.com/avsuite-go/ffmpeg/sox/internal/soxtest"
)

// TestMain compiles the libraries with plugins for the tests, and sets the path for the port and for the C version.
func TestMain(m *testing.M) {
	directory, err := os.MkdirTemp("", "ladspa")
	if err == nil {
		err = compile(directory)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Setenv("LADSPA_PATH", directory)
	code := m.Run()
	os.RemoveAll(directory)
	os.Exit(code)
}

// compile makes the libraries. Refer to testdata/plugins.c.
//
// Parameters:
//   - directory: gets the libraries.
func compile(directory string) error {
	compiler, err := exec.Command("go", "env", "CC").Output()
	if err != nil {
		return err
	}
	for name, define := range map[string]string{"plugins": "MANY", "single": "SINGLE", "empty": "EMPTY", "rate": "RATE"} {
		args := append(strings.Fields(string(compiler)), "-O2", "-ffp-contract=off", "-shared", "-fPIC", "-D"+define,
			"-o", filepath.Join(directory, name+".so"), "testdata/plugins.c")
		if text, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			return fmt.Errorf("%w\n%s", err, text)
		}
	}
	return os.WriteFile(filepath.Join(directory, "text.so"), []byte("not a library"), 0o600)
}

// examples has at least one use of each type of plugin.
var examples = []soxtest.Case{
	{Effects: "ladspa -r plugins amplify .5"},
	{Effects: "ladspa -r plugins.so amplify 1.7"}, // The output is too large.
	{Effects: "ladspa plugins amplify -1", Channels: 1},
	{Effects: "ladspa -r single .25", Channels: 3},
	{Effects: "ladspa single amplify .25", Channels: 1},
	{Effects: "ladspa plugins cross"},
	{Effects: "ladspa plugins mix"},
	{Effects: "ladspa -r plugins late 0"},
	{Effects: "ladspa -l -r plugins late"},
	{Effects: "ladspa -lr plugins late , ladspa plugins cross", Rate: 8000},
	{Effects: "ladspa plugins defaults , trim 0 .5"},
	{Effects: "ladspa plugins defaults 1 2 -3 4e2 , trim 0 .5"},
	{Effects: "ladspa plugins saw , trim 0 .5"},
}

// TestReference compares the effect with the C version.
func TestReference(t *testing.T) { soxtest.Compare(t, examples) }

// TestBufferSize checks that the output does not depend on the size of the buffers, also for very short sounds.
func TestBufferSize(t *testing.T) {
	for _, c := range examples {
		for _, c.Frames = range []int{1, 2, 99, 101, 3000} {
			if !strings.Contains(c.Effects, "trim") {
				soxtest.CheckBufferSizes(t, c)
			}
		}
	}
}

// run sends the usual sound through the effects and returns the input and the output.
//
// Parameters:
//   - t: the test.
//   - c: the effects and the sound.
func run(t *testing.T, c soxtest.Case) (in, out []int32) {
	t.Helper()
	in = c.Input()
	out, _ = soxtest.Run(t, c, in)
	return in, out
}

// TestLatency checks that the option -l removes the latency also if the sound is shorter than the latency.
func TestLatency(t *testing.T) {
	for _, frames := range []int{1, 99, 100, 101, 5000} {
		in, out := run(t, soxtest.Case{Effects: "ladspa -l -r plugins late", Frames: frames})
		if len(in) != len(out) {
			t.Fatalf("%d frames: got %d samples, want %d", frames, len(out), len(in))
		}
		for i := range in {
			if d := math.Abs(float64(in[i]) - float64(out[i])); d > 128 { // The plugin gets float32 values.
				t.Fatalf("%d frames: sample %d is %d, want %d", frames, i, out[i], in[i])
			}
		}
	}
}

// TestChannels checks a sound that has fewer channels than the plugin, and a plugin without an input.
func TestChannels(t *testing.T) {
	in, out := run(t, soxtest.Case{Effects: "ladspa plugins cross", Channels: 1, Frames: 5000})
	if len(out) != 2*len(in) {
		t.Fatalf("got %d samples, want %d", len(out), 2*len(in))
	}
	for i, v := range in {
		if d := math.Abs(float64(v) - float64(out[2*i+1])); out[2*i] != 0 || d > 128 {
			t.Fatalf("frame %d is %d, want 0 and %d", i, out[2*i:][:2], v)
		}
	}
	if in, out := run(t, soxtest.Case{Effects: "ladspa plugins saw", Frames: 5000}); len(out) != len(in)/2 {
		t.Errorf("a plugin without an input makes %d samples, want %d", len(out), len(in)/2)
	}
}

// TestSampleRateHint checks a default value that depends on the sample rate.
func TestSampleRateHint(t *testing.T) {
	_, got := run(t, soxtest.Case{Effects: "ladspa rate defaults"})
	_, want := run(t, soxtest.Case{Effects: "ladspa plugins defaults"})
	if !slices.Equal(got, want) {
		t.Error("the output is different")
	}
}

// TestErrors checks arguments and libraries that are not correct.
func TestErrors(t *testing.T) {
	for text, want := range map[string]string{
		"":                             "incorrect arguments",
		"-l":                           "incorrect arguments",
		"-x plugins":                   "-x",
		"missing":                      "LADSPA_PATH",
		"./missing":                    "does not exist",
		"text":                         "cannot open",
		"empty":                        "no plugins",
		"plugins oops":                 "amplify, cross",
		"plugins amplify":              `"a" needs`,
		"plugins amplify x":            "not a number",
		"-r plugins amplify 1 2":       "incorrect arguments",
		"plugins amplify 1":            "-r",
		"plugins fail":                 "1 channel",
		"-r plugins fail":              "does not start",
		"plugins meter":                "no output",
		"plugins two_ways":             "an input and an output",
		"plugins two_types":            "for sound and for control",
		"plugins mix , ladspa missing": "LADSPA_PATH",
	} {
		chain := soxtest.NewChain(t, soxtest.Case{}, effect.UnknownLength)
		var err error
		for _, args := range soxtest.Split("ladspa " + text) {
			if err = chain.Add(args[0], args[1:]...); err != nil {
				break
			}
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ladspa %s: got the error %v, want %q", text, err, want)
		}
	}

	chain := soxtest.NewChain(t, soxtest.Case{Effects: "ladspa -l -r plugins bad_latency"}, 0)
	sound := &soxtest.Buffer{In: make([]int32, 100)}
	if err := chain.Run(sound, sound); err == nil || !strings.Contains(err.Error(), "latency") {
		t.Errorf("got the error %v for an incorrect latency", err)
	}
}

// BenchmarkEffect measures the effect without the work of a plugin.
func BenchmarkEffect(b *testing.B) {
	soxtest.Benchmark(b, []string{"ladspa -r plugins amplify .5", "ladspa plugins cross"})
}
