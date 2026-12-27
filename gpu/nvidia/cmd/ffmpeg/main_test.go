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

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/driver"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/fakedriver"
	"github.com/avsuite-go/ffmpeg/internal/ffmpeg"
)

// envSamples is the environment variable with a directory of video files for the test on a graphics card.
const envSamples = "NVIDIA_TEST_SAMPLES"

// convert runs the ffmpeg command. The results are its messages and an error if the exit code is not zero.
//
// Parameters:
//   - arguments: the arguments with a space between them. IN and OUT are the names of the files.
//   - in, out: the files.
func convert(arguments, in, out string) (messages string, err error) {
	words := []string{"-y"}
	for _, word := range strings.Fields(arguments) {
		switch word {
		case "IN":
			word = in
		case "OUT":
			word = out
		}
		words = append(words, word)
	}
	var text bytes.Buffer
	if code := ffmpeg.Run(words, &text, &text); code != 0 {
		err = fmt.Errorf("the exit code is %d", code)
	}
	return text.String(), err
}

// mustConvert is convert for a command that must have no error.
//
// Parameters:
//   - t: the current test.
//   - arguments, in, out: refer to convert.
func mustConvert(t *testing.T, arguments, in, out string) (messages string) {
	t.Helper()
	messages, err := convert(arguments, in, out)
	if err != nil {
		t.Fatalf("%s: %v\n%s", arguments, err, messages)
	}
	return messages
}

// pictures is the number of pictures in the streams of the tests.
const pictures = 12

// TestFakeCard decodes streams with a card that is a part of the program, and compares the pictures with the usual decoder.
func TestFakeCard(t *testing.T) {
	for _, test := range []struct {
		name, encoder string // The options for the encoder.
		size          string // The size of the pictures, or empty for 64x48.
		input, output string // The options for the card.
		reference     string // The options for the usual decoder.
		unsupported   bool   // The card supports no streams.
		usual         bool   // The usual decoder decodes the stream.
		message       string // A part of the messages, or empty.
	}{
		{name: "MPEG-2", encoder: "-c:v mpeg2video -bf 2", input: "-hwaccel cuda"},
		{name: "MPEG-2 with other name", encoder: "-c:v mpeg2video -bf 2", input: "-hwaccel nvdec"},
		{name: "MPEG-1", encoder: "-c:v mpeg1video", input: "-hwaccel cuda"},
		{name: "MPEG-4", encoder: "-c:v mpeg4 -bf 1", input: "-hwaccel cuda"},
		{name: "JPEG", encoder: "-c:v mjpeg", input: "-hwaccel cuda"},
		{name: "size with padding", encoder: "-c:v mpeg4", size: "70x50", input: "-hwaccel cuda"},
		{name: "frames in the card", encoder: "-c:v mpeg2video", input: "-hwaccel cuda -hwaccel_output_format cuda", output: "-vf hwdownload,format=nv12"},
		{name: "decoder by name", encoder: "-c:v mpeg4", input: "-c:v mpeg4_cuvid"},
		{name: "decoder and device", encoder: "-c:v mpeg4", input: "-init_hw_device cuda=card:0 -c:v mpeg4_cuvid"},
		{name: "decoder and frames in the card", encoder: "-c:v mpeg4", input: "-hwaccel cuvid -c:v mpeg4_cuvid", output: "-vf hwdownload,format=nv12"},
		{name: "crop", encoder: "-c:v mpeg4", input: "-c:v mpeg4_cuvid -crop 2x4x8x16", reference: "-vf crop=40:42:8:2"},
		{name: "upload", encoder: "-c:v mpeg4", input: "-init_hw_device cuda", output: "-vf hwupload,hwdownload,format=yuv420p", usual: true},
		{name: "automatic", encoder: "-c:v mpeg4", input: "-hwaccel auto", message: "Using auto hwaccel type cuda"},
		{name: "loop", encoder: "-c:v mpeg4", input: "-hwaccel cuda -stream_loop 1", reference: "-stream_loop 1"},
		{name: "unsupported", encoder: "-c:v mpeg4", input: "-hwaccel cuda", unsupported: true, usual: true, message: "in this program does it"},
		{name: "usual decoder", encoder: "-c:v mpeg1video", usual: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			card := fakedriver.Install()
			card.Unsupported = test.unsupported
			dir := t.TempDir()
			file, want, got := filepath.Join(dir, "in.mkv"), filepath.Join(dir, "want"), filepath.Join(dir, "got")
			size := test.size
			if size == "" {
				size = "64x48"
			}
			mustConvert(t, fmt.Sprintf("-f lavfi -i testsrc2=size=%s:rate=25 -frames:v %d -pix_fmt yuv420p %s OUT", size, pictures, test.encoder), "", file)

			before, after := "", test.reference
			if strings.HasPrefix(after, "-stream_loop") {
				before, after = after, ""
			}
			mustConvert(t, before+" -i IN "+after+" -pix_fmt yuv420p -f framemd5 OUT", file, want)
			messages := mustConvert(t, test.input+" -i IN "+test.output+" -pix_fmt yuv420p -f framemd5 OUT", file, got)
			if err := card.Leaks(); err != nil {
				t.Error(err)
			}
			if test.usual != (card.Decoded == 0) {
				t.Errorf("the card decoded %d pictures\n%s", card.Decoded, messages)
			}
			if !strings.Contains(messages, test.message) {
				t.Errorf("the messages do not have the text %q\n%s", test.message, messages)
			}
			compare(t, got, want)
		})
	}
}

// compare compares two files.
//
// Parameters:
//   - t: the current test.
//   - got, want: the files.
func compare(t *testing.T, got, want string) {
	t.Helper()
	texts := [2]string{}
	for i, path := range []string{got, want} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		texts[i] = string(data)
	}
	if texts[0] == texts[1] {
		return
	}
	a, b := strings.Split(texts[0], "\n"), strings.Split(texts[1], "\n")
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			t.Fatalf("%d lines instead of %d, and line %d is\n%s\ninstead of\n%s", len(a), len(b), i+1, a[i], b[i])
		}
	}
	t.Fatalf("%d lines instead of %d", len(a), len(b))
}

// TestErrors examines the messages for incorrect options.
func TestErrors(t *testing.T) {
	for _, test := range []struct{ arguments, message string }{
		{"-init_hw_device cuda:x", "is not the number of a graphics card"},
		{"-init_hw_device cuda:7", "invalid device ordinal"},
		{"-init_hw_device cuda:0,primary_ctx=1", "the option primary_ctx"},
		{"-c:v mpeg4_cuvid -crop 1x2", "does not have the form (top)x(bottom)x(left)x(right)"},
		{"-c:v mpeg4_cuvid -crop 40x40x0x0", "removes the full picture"},
	} {
		card := fakedriver.Install()
		dir := t.TempDir()
		file := filepath.Join(dir, "in.mkv")
		mustConvert(t, "-f lavfi -i testsrc2=size=64x48 -frames:v 1 -pix_fmt yuv420p -c:v mpeg4 OUT", "", file)
		messages, _ := convert(test.arguments+" -i IN -f framemd5 OUT", file, filepath.Join(dir, "out"))
		if !strings.Contains(messages, test.message) {
			t.Errorf("%s: the messages do not have the text %q\n%s", test.arguments, test.message, messages)
		}
		if err := card.Leaks(); err != nil {
			t.Errorf("%s: %v", test.arguments, err)
		}
	}
}

// loadDriver is the function for the driver of the computer. The other tests replace it.
var loadDriver = driver.Load

// different has the files for which the pictures of the card are not the same as those of the usual decoder. FFmpeg with the
// card has the same differences.
var different = map[string]string{
	"hevc-window.bit":  "the parser of the driver ignores the default display window",
	"mpeg2-ct3.m2v":    "the standard permits different transforms",
	"mpeg2-field.ts":   "the standard permits different transforms",
	"mpeg2-single.vob": "the standard permits different transforms",
	"mpeg4-packed.avi": "the standard permits different transforms, and the card also decodes the last picture",
	"vp9-resize.ivf":   "the card repeats pictures when the size changes",
}

// TestGraphicsCard decodes all files in the directory of envSamples with the graphics card of the computer, and compares the
// pictures with the usual decoder. Each picture must be the same, but not for the files in the list different.
func TestGraphicsCard(t *testing.T) {
	dir := os.Getenv(envSamples)
	if dir == "" {
		t.Skipf("%s is not set", envSamples)
	}
	driver.Load = loadDriver
	if _, err := driver.Load(); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		t.Run(file.Name(), func(t *testing.T) {
			in := filepath.Join(dir, file.Name())
			out := t.TempDir()
			got, want := filepath.Join(out, "got"), filepath.Join(out, "want")
			// The formats of the card have the same samples as these planar formats.
			const output = " -i IN -map 0:v:0 -fps_mode passthrough -vf format=yuv420p|yuv420p10le|yuv420p12le|yuv444p|yuv444p10le|yuv444p12le -f framemd5 OUT"
			start := time.Now()
			messages := mustConvert(t, "-hwaccel cuda -hwaccel_output_format cuda -i IN -map 0:v:0 -fps_mode passthrough -c:v wrapped_avframe -f null -", in, "")
			inCard := time.Since(start)
			if strings.Contains(messages, "in this program does it") {
				t.Skipf("the card does not support this stream\n%s", messages)
			}
			mustConvert(t, "-hwaccel cuda"+output, in, got)
			start = time.Now()
			mustConvert(t, strings.TrimSpace(output), in, want)
			t.Logf("%.2f s with the card, %.2f s with the usual decoder and the checksums", inCard.Seconds(), time.Since(start).Seconds())
			if reason := different[file.Name()]; reason != "" {
				t.Logf("there is no comparison: %s", reason)
				return
			}
			compare(t, got, want)
		})
	}
}
