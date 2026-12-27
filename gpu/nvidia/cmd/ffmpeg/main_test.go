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
	"math"
	"os"
	"path/filepath"
	"slices"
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

// TestFakeEncoder codes pictures with a card that is a part of the program. This card does not compress the pictures, so each
// packet must contain the pixels of a frame.
func TestFakeEncoder(t *testing.T) {
	for _, test := range []struct {
		name, input, filters, encoder string
		pixels                        string // The format of the pixels in the packets.
	}{
		{name: "YV12", filters: "format=yuv420p", encoder: "h264_nvenc", pixels: "yuv420p"},
		{name: "NV12", filters: "format=nv12", encoder: "hevc_nvenc -bf 2", pixels: "nv12"},
		{name: "P010", filters: "format=p010le", encoder: "av1_nvenc -bf 3", pixels: "p010le"},
		{name: "4:2:2", filters: "format=nv16", encoder: "h264_nvenc", pixels: "nv16"},
		{name: "4:4:4", filters: "format=yuv444p", encoder: "hevc_nvenc", pixels: "yuv444p"},
		{name: "RGB", filters: "format=bgra", encoder: "h264_nvenc", pixels: "bgra"},
		{name: "size", filters: "scale=70:50,format=yuv420p", encoder: "h264_nvenc -bf 1", pixels: "yuv420p"},
		{name: "upload", input: "-init_hw_device cuda=card:0 -filter_hw_device card", filters: "format=nv12,hwupload", encoder: "h264_nvenc -bf 2", pixels: "nv12"},
		{name: "upload of YV12", input: "-init_hw_device cuda=card:0 -filter_hw_device card", filters: "scale=70:50,format=yuv420p,hwupload", encoder: "hevc_nvenc", pixels: "yuv420p"},
		{name: "decoder and encoder", input: "-hwaccel cuda -hwaccel_output_format cuda", encoder: "h264_nvenc -preset p7 -b_ref_mode middle", pixels: "nv12"},
	} {
		t.Run(test.name, func(t *testing.T) {
			card := fakedriver.Install()
			dir := t.TempDir()
			file, want, got := filepath.Join(dir, "in.mkv"), filepath.Join(dir, "want"), filepath.Join(dir, "got")
			mustConvert(t, "-f lavfi -i testsrc2=size=64x48:rate=25 -frames:v 40 -pix_fmt yuv420p -c:v mpeg2video OUT", "", file)
			filters := strings.TrimSuffix(test.filters, ",hwupload")
			if filters == "" {
				filters = "null"
			}
			mustConvert(t, "-i IN -vf "+filters+" -pix_fmt "+test.pixels+" -f framemd5 OUT", file, want)
			card.Decoded = 0
			if test.filters != "" {
				test.filters = "-vf " + test.filters
			}
			messages := mustConvert(t, test.input+" -i IN "+test.filters+" -c:v "+test.encoder+" -f framemd5 OUT", file, got)
			if err := card.Leaks(); err != nil {
				t.Error(err)
			}
			if a, b := pictureHashes(t, got), pictureHashes(t, want); !slices.Equal(a, b) {
				t.Errorf("the packets are\n%s\ninstead of\n%s\n%s", strings.Join(a, "\n"), strings.Join(b, "\n"), messages)
			}
		})
	}
}

// scaleTests has the options of the filter scale_cuda for the tests.
var scaleTests = []struct {
	name, format string // The format is the one of the input.
	options      string
	usual        string  // The same work for the usual filters.
	quality      float64 // The smallest correct PSNR in relation to the usual filters.
}{
	{"no change", "yuv420p", "", "null", math.Inf(1)},
	{"copy", "nv12", "passthrough=0", "null", math.Inf(1)},
	{"copy with filters", "p010le", "passthrough=0:use_filters=1:interp_algo=bicubic", "null", math.Inf(1)},
	{"smaller", "yuv420p", "40:30:param=0.6", "scale=40:30", 50},
	{"larger", "nv12", "128:96:param=0.6", "scale=128:96", 50},
	{"only the width", "yuv422p", "40:48:param=0.6", "scale=40:48", 50},
	{"only the height", "yuv444p", "64:30:param=0.6", "scale=64:30", 50},
	{"Lanczos", "yuv420p", "40:30:interp_algo=lanczos", "scale=40:30:flags=lanczos", 50},
	{"bilinear", "yuv420p", "40:30:interp_algo=bilinear", "scale=40:30:flags=bilinear", 48},
	{"nearest", "yuv420p", "128:96:interp_algo=nearest", "scale=128:96:flags=neighbor", math.Inf(1)},
	{"direct bicubic", "yuv420p", "50:36:param=0.6:use_filters=0", "scale=50:36", 25},
	{"direct bilinear", "nv12", "50:36:interp_algo=bilinear:use_filters=0", "scale=50:36:flags=bilinear", 20},
	{"direct Lanczos", "p010le", "50:36:interp_algo=lanczos:use_filters=0", "scale=50:36:flags=lanczos", 25},
	{"aspect", "nv12", "40:40:force_original_aspect_ratio=decrease:force_divisible_by=2:param=0.6", "scale=40:30", 50},
	{"to 10 bits", "nv12", "40:30:param=0.6:format=p010le", "scale=40:30,format=p010le", 45},
	{"from 10 bits", "yuv444p10le", "40:30:param=0.6:format=yuv420p", "scale=40:30,format=yuv420p", 40},
	{"from 16 bits", "p016le", "format=nv12", "format=nv12", 45},
	{"semi-planar", "yuv420p", "format=nv12", "format=nv12", math.Inf(1)},
	{"to RGB", "yuv444p", "format=bgra", "format=bgra", 45},
	{"to RGB with other size", "yuv444p", "40:30:format=rgba:param=0.6", "scale=40:30,format=rgba", 40},
	{"RGB", "bgr0", "40:30:format=rgba:param=0.6", "scale=40:30,format=rgba", 50},
	{"from RGB", "bgra", "format=yuv444p", "format=yuv444p", 45},
	{"from RGB with BT.709", "rgba", "format=yuv444p10le:out_color_matrix=bt709:out_range=full", "scale=out_color_matrix=bt709:out_range=full,format=yuv444p10le", 45},
	{"from RGB with other size", "bgra", "40:30:format=nv12:param=0.6", "scale=40:30:flags=bicubic+full_chroma_inp+accurate_rnd,format=nv12", 38},
	{"crop", "yuv420p", "40:30:param=0.6", "scale=40:30", 50},
}

// scaleFilters returns the filters that change frames in the memory of a card.
//
// Parameters:
//   - format: the format of the input. The output has the same one if the options do not select a format.
//   - options: the options of the filter scale_cuda.
func scaleFilters(format, options string) string {
	output := format
	if _, after, found := strings.Cut(options, "format="); found {
		output, _, _ = strings.Cut(after, ":")
	}
	return "format=" + format + ",hwupload_cuda,scale_cuda=" + options + ",hwdownload,format=" + output
}

// TestFakeScale changes frames with a simulated card, which does the instructions of the programs for the real card. The test
// compares the frames with those of the usual filters.
func TestFakeScale(t *testing.T) {
	for _, test := range scaleTests {
		t.Run(test.name, func(t *testing.T) {
			card := fakedriver.Install()
			filters, usual := scaleFilters(test.format, test.options), "format="+test.format+","+test.usual
			if test.name == "crop" { // The filter crop only marks the visible area of frames in a card.
				filters = strings.Replace(filters, "hwupload_cuda", "hwupload_cuda,crop=48:36:8:6", 1)
				usual = strings.Replace(usual, "scale", "crop=48:36:8:6,scale", 1)
			}
			messages := mustConvert(t, "-f lavfi -i testsrc2=size=64x48:rate=25 -frames:v 2 -lavfi [0:v]"+filters+"[a];[0:v]"+usual+"[b];[a][b]psnr -f null -", "", "")
			if err := card.Leaks(); err != nil {
				t.Error(err)
			}
			if quality := psnr(t, messages); quality < test.quality {
				t.Errorf("%.2f dB instead of %.2f dB\n%s", quality, test.quality, messages)
			}
		})
	}
}

// TestScaleErrors examines the messages for a change that the filter cannot do.
func TestScaleErrors(t *testing.T) {
	for _, test := range []struct{ filters, message string }{
		{"scale_cuda=40:30", "scale_cuda"},
		{"format=yuva420p,hwupload_cuda,scale_cuda=40:30", "does not support the format yuva420p"},
		{"format=bgra,hwupload_cuda,scale_cuda=format=yuv444p16le", "there is no program"},
		{"format=nv12,hwupload_cuda,scale_cuda=40:30:interp_algo=lanczos:param=0.5", "does not have the parameters"},
		{"format=nv12,hwupload_cuda,scale_cuda=format=bgra:out_range=full", "cannot be used with RGB output"},
		{"format=nv12,setrange=limited,hwupload_cuda,scale_cuda=out_range=full", "if the input is RGB"},
		{"format=nv12,hwupload_cuda=device=7", "invalid device ordinal"},
	} {
		card := fakedriver.Install()
		messages, err := convert("-f lavfi -i testsrc2=size=64x48 -frames:v 1 -vf "+test.filters+" -f null -", "", "")
		if err == nil || !strings.Contains(messages, test.message) {
			t.Errorf("%s: the messages do not have the text %q\n%s", test.filters, test.message, messages)
		}
		if err := card.Leaks(); err != nil {
			t.Errorf("%s: %v", test.filters, err)
		}
	}
}

// psnr reads the result of the filter psnr.
//
// Parameters:
//   - t: the current test.
//   - messages: the messages of the program.
func psnr(t *testing.T, messages string) (quality float64) {
	t.Helper()
	_, text, _ := strings.Cut(messages, "average:")
	if _, err := fmt.Sscan(strings.Fields(text + " none")[0], &quality); err != nil {
		t.Fatalf("no result: %v\n%s", err, messages)
	}
	return quality
}

// TestGraphicsScale changes frames with the graphics card of the computer, and compares them with those of the simulated card.
func TestGraphicsScale(t *testing.T) {
	useGraphicsCard(t)
	for _, test := range scaleTests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			got, want := filepath.Join(dir, "got"), filepath.Join(dir, "want")
			command := "-f lavfi -i testsrc2=size=64x48:rate=25 -frames:v 3 -vf " + scaleFilters(test.format, test.options) + " -f framemd5 OUT"
			useGraphicsCard(t)
			start := time.Now()
			mustConvert(t, command, "", got)
			t.Logf("%.3f s", time.Since(start).Seconds())
			fakedriver.Install()
			mustConvert(t, command, "", want)
			if test.name == "direct Lanczos" || test.name == "direct bilinear" {
				t.Log("there is no comparison: the card has a different precision for these instructions")
				return
			}
			compare(t, got, want)
		})
	}
}

// pictureHashes reads the presentation time and the checksum of each picture in a file. The order is the one of the times.
//
// Parameters:
//   - t: the current test.
//   - path: the file with the format framemd5.
func pictureHashes(t *testing.T, path string) (hashes []string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		if columns := strings.Split(line, ","); line[0] != '#' {
			hashes = append(hashes, columns[2]+columns[5][:33])
		}
	}
	slices.Sort(hashes)
	return hashes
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

// useGraphicsCard makes the test use the card of the computer. Without a directory in envSamples, it skips the test.
//
// Parameters:
//   - t: the current test.
func useGraphicsCard(t *testing.T) (samples string) {
	t.Helper()
	samples = os.Getenv(envSamples)
	if samples == "" {
		t.Skipf("%s is not set", envSamples)
	}
	driver.Load = loadDriver
	if _, err := driver.Load(); err != nil {
		t.Fatal(err)
	}
	return samples
}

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
	dir := useGraphicsCard(t)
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

// TestGraphicsEncoder codes pictures with the graphics card of the computer, decodes them with the usual decoder, and compares
// them with the source.
func TestGraphicsEncoder(t *testing.T) {
	const toCard = "-init_hw_device cuda=card:0 -filter_hw_device card"
	for _, test := range []struct {
		name, input, filters, encoder string
		pixels                        string  // The format of the pixels for the comparison.
		quality                       float64 // The smallest correct PSNR.
		usual                         bool    // The encoder does not use the card.
	}{
		{name: "test of the test", encoder: "mpeg4 -b:v 4M", quality: 38, usual: true},
		{name: "H.264", encoder: "h264_nvenc", quality: 35},
		{name: "H.264 with B-pictures", encoder: "h264_nvenc -preset p7 -bf 3 -b_ref_mode middle", quality: 35},
		{name: "H.264 with look-ahead", encoder: "h264_nvenc -preset p6 -bf 2 -rc-lookahead 20 -temporal-aq 1 -spatial-aq 1", quality: 34},
		{name: "H.264 with constant rate", encoder: "h264_nvenc -rc cbr -b:v 3M -maxrate 3M -bufsize 3M -cbr_padding 1", quality: 35},
		{name: "H.264 with constant quantizer", encoder: "h264_nvenc -qp 20", quality: 38},
		{name: "H.264 with quality", encoder: "h264_nvenc -cq 20 -b:v 0", quality: 38},
		{name: "H.264 with intra refresh", encoder: "h264_nvenc -intra-refresh 1 -g 20 -forced-idr 1", quality: 34},
		{name: "H.264 without loss", encoder: "h264_nvenc -tune lossless", quality: math.Inf(1)},
		{name: "H.264 without delay", encoder: "h264_nvenc -preset p1 -tune ull -zerolatency 1 -delay 0", quality: 34},
		{name: "H.264 with slices", encoder: "h264_nvenc -slices 4 -coder cavlc -profile:v main -level 4.1", quality: 34},
		{name: "H.264 from NV12", filters: "format=nv12,", encoder: "h264_nvenc", quality: 35},
		{name: "H.264 from RGB", filters: "format=bgra,", encoder: "h264_nvenc -b:v 6M", quality: 30},
		{name: "H.264 with 4:4:4", filters: "format=yuv444p,", encoder: "h264_nvenc -b:v 4M", pixels: "yuv444p", quality: 35},
		{name: "H.264 with other size", filters: "scale=638:358,", encoder: "h264_nvenc", quality: 35},
		{name: "H.264 from the card", input: toCard, filters: "format=nv12,hwupload,", encoder: "h264_nvenc -bf 2", quality: 35},
		{name: "H.264 from YV12 in the card", input: toCard, filters: "format=yuv420p,hwupload,", encoder: "h264_nvenc", quality: 35},
		{name: "HEVC", encoder: "hevc_nvenc", quality: 35},
		{name: "HEVC with B-pictures", encoder: "hevc_nvenc -preset p7 -bf 3 -b_ref_mode middle -tier high", quality: 35},
		{name: "HEVC with 10 bits", filters: "format=p010le,", encoder: "hevc_nvenc", pixels: "yuv420p10le", quality: 35},
		{name: "HEVC with 10 bits from 8", encoder: "hevc_nvenc -highbitdepth 1", quality: 35},
		{name: "HEVC with 4:4:4", filters: "format=yuv444p,", encoder: "hevc_nvenc -b:v 4M", pixels: "yuv444p", quality: 35},
		{name: "HEVC with 4:4:4 and 10 bits", filters: "format=yuv444p10msble,", encoder: "hevc_nvenc -b:v 4M", pixels: "yuv444p10le", quality: 35},
		{name: "HEVC with 4:2:2", filters: "format=nv16,", encoder: "hevc_nvenc -b:v 4M", pixels: "yuv422p", quality: 35},
		{name: "HEVC with GBR", filters: "format=gbrp,", encoder: "hevc_nvenc -b:v 6M", pixels: "gbrp", quality: 32},
		{name: "HEVC from the card", input: toCard, filters: "format=p010le,hwupload,", encoder: "hevc_nvenc -bf 1", pixels: "yuv420p10le", quality: 35},
		{name: "AV1", encoder: "av1_nvenc", quality: 35},
		{name: "AV1 with B-pictures", encoder: "av1_nvenc -preset p7 -bf 3 -b_ref_mode middle", quality: 35},
		{name: "AV1 with 10 bits", filters: "format=p010le,", encoder: "av1_nvenc", pixels: "yuv420p10le", quality: 35},
		{name: "AV1 with tiles", encoder: "av1_nvenc -tile-columns 2 -tile-rows 1", quality: 34},
		{name: "AV1 from the card", input: toCard, filters: "format=nv12,hwupload,", encoder: "av1_nvenc -bf 2", quality: 35},
	} {
		t.Run(test.name, func(t *testing.T) {
			if !test.usual {
				useGraphicsCard(t)
			}
			const source = " -f lavfi -i testsrc2=size=640x360:rate=25"
			file := filepath.Join(t.TempDir(), "coded.mkv")
			if test.pixels == "" {
				test.pixels = "yuv420p"
			}
			start := time.Now()
			messages, err := convert(fmt.Sprintf("%s%s -vf %snull -frames:v %d -c:v %s OUT", test.input, source, test.filters, cardPictures, test.encoder), "", file)
			if err != nil && strings.Contains(messages, "not support") {
				t.Skipf("the card does not support this\n%s", messages)
			} else if err != nil {
				t.Fatalf("%v\n%s", err, messages)
			}
			spent := time.Since(start)

			// The conversion to the format of the encoder is not a part of the measurement.
			reference := strings.Replace(test.filters, "hwupload,", "", 1)
			messages = mustConvert(t, fmt.Sprintf("-i IN%s -lavfi [1:v]%sformat=%[3]s,trim=end_frame=%[4]d,settb=1/25[b];[0:v]format=%[3]s,settb=1/25[a];[a][b]psnr -f null -",
				source, reference, test.pixels, cardPictures), file, "")
			quality := psnr(t, messages)
			times := pictureHashes(t, mustHash(t, file))
			t.Logf("%.2f dB, %.2f s, %d pictures", quality, spent.Seconds(), len(times))
			if quality < test.quality || len(times) != cardPictures {
				t.Errorf("%.2f dB instead of %.2f dB, and %d pictures instead of %d", quality, test.quality, len(times), cardPictures)
			}
		})
	}
}

// cardPictures is the number of pictures for the tests of the encoders on a graphics card.
const cardPictures = 60

// mustHash decodes a file with the usual decoder and writes the checksums of the frames. The result is the name of their file.
//
// Parameters:
//   - t: the current test.
//   - file: the file.
func mustHash(t *testing.T, file string) string {
	t.Helper()
	hashes := file + ".md5"
	mustConvert(t, "-i IN -fps_mode passthrough -f framemd5 OUT", file, hashes)
	return hashes
}
