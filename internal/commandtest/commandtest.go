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

// Package commandtest helps tests to run the ffmpeg command in the test program.
package commandtest

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/avsuite-go/ffmpeg/internal/components"
	"github.com/avsuite-go/ffmpeg/internal/ffmpeg"
)

// Convert runs the ffmpeg command. The results are its messages and an error if the exit code is not zero.
//
// Parameters:
//   - arguments: the arguments with a space between them. IN and OUT are the names of the files.
//   - in, out: the files.
func Convert(arguments, in, out string) (messages string, err error) {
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

// MustConvert is [Convert] for a command that must have no error.
//
// Parameters:
//   - t: the current test.
//   - arguments, in, out: refer to [Convert].
func MustConvert(t *testing.T, arguments, in, out string) (messages string) {
	t.Helper()
	messages, err := Convert(arguments, in, out)
	if err != nil {
		t.Fatalf("%s: %v\n%s", arguments, err, messages)
	}
	return messages
}

// PSNR reads the result of the filter psnr.
//
// Parameters:
//   - t: the current test.
//   - messages: the messages of the program.
func PSNR(t *testing.T, messages string) (quality float64) {
	t.Helper()
	_, text, _ := strings.Cut(messages, "average:")
	if _, err := fmt.Sscan(strings.Fields(text + " none")[0], &quality); err != nil {
		t.Fatalf("no result: %v\n%s", err, messages)
	}
	return quality
}

// Compare compares two files.
//
// Parameters:
//   - t: the current test.
//   - got, want: the files.
func Compare(t *testing.T, got, want string) {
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

// CompareDecoders decodes all files in a directory with a device, and compares the pictures with the usual decoder. Each
// picture must be the same. It skips the files that the device does not support.
//
// Parameters:
//   - t: the current test.
//   - directory: the directory.
//   - device: the options that select the device.
//   - format: the name of the pixel format for frames in the device.
//   - different: the files for which the pictures can be different. The value is the reason.
func CompareDecoders(t *testing.T, directory, device, format string, different map[string]string) {
	files, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		t.Run(file.Name(), func(t *testing.T) {
			in := filepath.Join(directory, file.Name())
			out := t.TempDir()
			got, want := filepath.Join(out, "got"), filepath.Join(out, "want")
			// The formats of a device have the same samples as these planar formats.
			const output = "-i IN -map 0:v:0 -fps_mode passthrough -vf format=yuv420p|yuv420p10le|yuv420p12le|yuv444p|yuv444p10le|yuv444p12le -f framemd5 OUT"
			start := time.Now()
			messages := MustConvert(t, device+" -hwaccel_output_format "+format+" -i IN -map 0:v:0 -fps_mode passthrough -c:v wrapped_avframe -f null -", in, "")
			inDevice := time.Since(start)
			if strings.Contains(messages, "in this program does it") {
				t.Skipf("the device does not support this stream\n%s", messages)
			}
			MustConvert(t, device+" "+output, in, got)
			start = time.Now()
			MustConvert(t, output, in, want)
			t.Logf("%.2f s with the device, %.2f s with the usual decoder and the checksums", inDevice.Seconds(), time.Since(start).Seconds())
			if reason := different[file.Name()]; reason != "" {
				t.Logf("there is no comparison: %s", reason)
				return
			}
			Compare(t, got, want)
		})
	}
}
