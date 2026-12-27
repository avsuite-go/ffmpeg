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
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/commandtest"
)

// envDevice is the environment variable that selects the Vulkan device for the tests, such as 0 or a part of its name. The
// script scripts/test-vulkan.sh sets it for a device that operates on the processor.
const envDevice = "VULKAN_TEST_DEVICE"

// envSamples is the environment variable with a directory of video files for the test of the decoders.
const envSamples = "VULKAN_TEST_SAMPLES"

// useDevice returns the options that select the device. Without a device, it skips the test.
//
// Parameters:
//   - t: the current test.
func useDevice(t *testing.T) (options string) {
	t.Helper()
	device := os.Getenv(envDevice)
	if device == "" {
		t.Skipf("%s is not set", envDevice)
	}
	return "-init_hw_device vulkan=card:" + device
}

// check does the same work with the card and with the usual filters, and examines the difference.
//
// Parameters:
//   - t: the current test.
//   - format, size: the format and the size of the input.
//   - filters: the filters for the card.
//   - usual: the usual filters.
//   - output: the format of the output.
//   - quality: the smallest correct PSNR.
func check(t *testing.T, format, size, filters, usual, output string, quality float64) {
	t.Helper()
	graph := "testsrc2=size=" + size + ":rate=25,trim=end_frame=3,format=" + format + ",split[a][b];" +
		"[a]hwupload," + filters + ",hwdownload,format=" + output + "[card];[b]" + usual + ",format=" + output + "[usual];" +
		"[card][usual]psnr"
	messages := commandtest.MustConvert(t, useDevice(t)+" -filter_complex "+graph+" -f null -", "", "")
	if got := commandtest.PSNR(t, messages); got < quality {
		t.Errorf("the PSNR is %.2f, but it must be %.2f or more", got, quality)
	}
}

// TestFrames copies frames to the card and back. The pixels must not change.
func TestFrames(t *testing.T) {
	for _, format := range []string{
		"yuv420p", "yuv422p", "yuv444p", "yuva420p", "nv12", "p010le", "yuv420p10le", "yuv444p12le", "gbrp", "gbrap10le", "rgba", "bgra",
	} {
		for _, size := range []string{"64x48", "67x49"} {
			t.Run(format+" "+size, func(t *testing.T) { check(t, format, size, "null", "null", format, math.Inf(1)) })
		}
	}
}

// TestFilters compares the filters for the card with the usual filters.
func TestFilters(t *testing.T) {
	const small, odd = "128x96", "127x95"
	exact := math.Inf(1)
	for _, test := range []struct {
		name, format, size string
		filters, usual     string
		output             string // The format of the output, or empty for the format of the input.
		quality            float64
	}{
		{"horizontal flip", "yuv420p", odd, "hflip_vulkan", "hflip", "", exact},
		{"vertical flip", "nv12", small, "vflip_vulkan", "vflip", "", exact},
		{"two flips", "yuv444p10le", odd, "flip_vulkan", "hflip,vflip", "", exact},
		{"transpose", "yuv420p", odd, "transpose_vulkan=clock", "transpose=clock", "", exact},
		{"transpose and flip", "nv12", small, "transpose_vulkan=cclock_flip", "transpose=cclock_flip", "", exact},
		{"transpose not necessary", "nv12", small, "transpose_vulkan=clock:passthrough=landscape", "null", "", exact},
		{"average", "yuv420p", small, "avgblur_vulkan=sizeX=3:sizeY=2", "avgblur=sizeX=3:sizeY=2", "", 50},
		{"average of one plane", "yuv420p", small, "avgblur_vulkan=sizeX=3:sizeY=2:planes=1", "avgblur=sizeX=3:sizeY=2:planes=1", "", 50},
		{"Gaussian", "yuv420p", small, "gblur_vulkan=sigma=2", "gblur=sigma=2:steps=6", "", 40},
		{"Gaussian of one plane", "yuv444p10le", small, "gblur_vulkan=sigma=2:planes=1", "gblur=sigma=2:steps=6:planes=1", "", 40},
		{"no aberration", "yuv420p", small, "chromaber_vulkan", "null", "", exact},
		{"no change", "yuv420p", small, "scale_vulkan", "null", "", exact},
		{"larger", "yuv420p", small, "scale_vulkan=256:192", "scale=256:192:flags=bilinear", "", 60},
		{"one half", "nv12", small, "scale_vulkan=64:48", "scale=64:48:flags=area", "", 60},
		{"nearest", "yuv444p", small, "scale_vulkan=256:192:scaler=nearest", "scale=256:192:flags=neighbor", "", exact},
		{"crop", "yuv444p", small, "crop=64:48:16:8,scale_vulkan=64:48", "crop=64:48:16:8", "", exact},
		{"crop and format", "yuv444p", small, "crop=64:48:16:8,scale_vulkan=64:48:format=rgba", "crop=64:48:16:8", "rgba", 60},
		{"semi-planar", "yuv420p", odd, "scale_vulkan=format=nv12", "null", "nv12", exact},
		{"planar", "nv12", small, "scale_vulkan=format=yuv420p", "null", "yuv420p", exact},
		{"to 10 bits", "yuv420p", small, "scale_vulkan=format=p010le", "null", "p010le", exact},
		{"from 10 bits", "p010le", small, "scale_vulkan=format=nv12", "null", "nv12", 50},
		{"more chroma", "yuv420p", small, "scale_vulkan=format=yuv444p", "scale=flags=bilinear", "yuv444p", 60},
		{"to RGB", "yuv444p", odd, "scale_vulkan=format=rgba", "null", "rgba", 60},
		{"to BGR", "yuv444p", small, "scale_vulkan=format=bgra", "null", "bgra", 60},
		{"from BGR", "bgra", small, "scale_vulkan=format=yuv444p", "null", "yuv444p", 60},
		{"full range", "rgba", small, "scale_vulkan=format=yuv444p16le:out_range=full", "scale=out_range=full", "yuv444p16le", 60},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.output == "" {
				test.output = test.format
			}
			check(t, test.format, test.size, test.filters, test.usual, test.output, test.quality)
		})
	}
}

// TestErrors examines the messages for work that is not possible.
func TestErrors(t *testing.T) {
	for _, test := range []struct{ filters, message string }{
		{"format=yuv422p,hwupload,transpose_vulkan", "transpose"},
		{"format=gray,hwupload,scale_vulkan=format=yuv420p", "cannot change the format gray"},
		{"format=yuv420p,setrange=limited,hwupload,scale_vulkan=out_range=full", "cannot change the range"},
	} {
		messages, err := commandtest.Convert(useDevice(t)+" -f lavfi -i testsrc2=size=64x48 -frames:v 1 -vf "+test.filters+" -f null -", "", "")
		if err == nil || !strings.Contains(messages, test.message) {
			t.Errorf("%s: the messages do not have the text %q\n%s", test.filters, test.message, messages)
		}
	}
}

// TestDecoders compares the decoders of the card with the usual decoders.
func TestDecoders(t *testing.T) {
	device, samples := useDevice(t), os.Getenv(envSamples)
	if samples == "" {
		t.Skipf("%s is not set", envSamples)
	}
	commandtest.CompareDecoders(t, samples, device+" -hwaccel vulkan -hwaccel_device card", "vulkan", nil)
}

// TestWithoutDecoder makes sure that the usual decoder does the work if the card cannot do it. Vulkan does not have the profile
// for 10 bits.
func TestWithoutDecoder(t *testing.T) {
	const file = "../../../../avcodec/h264/testdata/high10.h264"
	device, want, got := useDevice(t), filepath.Join(t.TempDir(), "want"), filepath.Join(t.TempDir(), "got")
	commandtest.MustConvert(t, "-i IN -f framemd5 OUT", file, want)
	commandtest.MustConvert(t, device+" -hwaccel vulkan -hwaccel_device card -i IN -f framemd5 OUT", file, got)
	commandtest.Compare(t, got, want)
}

// TestEncoders encodes a video with different options, and compares the result of the usual decoder with the input. It keeps the
// files in the directory of the variable VULKAN_TEST_OUTPUT.
func TestEncoders(t *testing.T) {
	const source = "testsrc2=size=322x242:rate=25,trim=end_frame=40,format=yuv420p"
	const tenBits = "10 bits"
	device, folder := useDevice(t), os.Getenv("VULKAN_TEST_OUTPUT")
	if folder == "" {
		folder = t.TempDir()
	}
	for _, test := range []struct {
		name, options string
		quality       float64
	}{
		{"usual", "", 38},
		{"no B-pictures", "-bf 0 -qp 20", 38},
		{"levels", "-bf 7 -b_depth 3 -qp 20", 38},
		{"two levels", "-bf 3 -b_depth 2 -qp 20", 38},
		{"intra", "-g 1 -qp 20", 38},
		{"groups", "-g 7 -idr_interval 2 -bf 2 -qp 20", 38},
		{"closed groups", "-g 7 -idr_interval 1 -bf 2 -qp 20 -flags +cgop", 38},
		{"one job", "-async_depth 1 -qp 20", 38},
		{"many jobs", "-async_depth 8 -qp 20", 38},
		{"factors", "-qp 20 -i_qfactor 0.8 -b_qfactor 1.2 -b_qoffset 1", 36},
		{"variable rate", "-b:v 2M -maxrate 3M -bufsize 4M", 30},
		{"constant rate", "-b:v 2M -rc_mode cbr", 30},
		{"tuning", "-b:v 2M -tune ll -usage stream -content rendered", 30},
		{tenBits, "-qp 20", 38},
	} {
		for _, codec := range []string{"h264", "hevc", "av1"} {
			t.Run(codec+" "+test.name, func(t *testing.T) {
				file := filepath.Join(folder, codec+"-"+strings.ReplaceAll(test.name, " ", "-")+".mkv")
				format := "nv12"
				if test.name == tenBits {
					format = "p010le"
				}
				messages, err := commandtest.Convert(device+" -f lavfi -i "+source+" -vf format="+format+",hwupload -c:v "+codec+"_vulkan "+test.options+" OUT", "", file)
				if strings.Contains(messages, "cannot encode this type of video") ||
					test.name == tenBits && strings.Contains(messages, "does not support the pixel format") {
					t.Skipf("the card cannot encode %s", codec)
				} else if err != nil {
					t.Fatalf("%v\n%s", err, messages)
				}
				messages = commandtest.MustConvert(t, "-i IN -filter_complex "+source+"[a];[0:v][a]psnr -f framecrc OUT", file, file+".txt")
				if got := commandtest.PSNR(t, messages); got < test.quality {
					t.Errorf("the PSNR is %.2f, but it must be %.2f or more", got, test.quality)
				}
				if lines, err := os.ReadFile(file + ".txt"); err != nil || strings.Count(string(lines), "\n0,") != 40 {
					t.Errorf("the number of frames is not 40 (%v)\n%s", err, lines)
				}
			})
		}
	}
}
