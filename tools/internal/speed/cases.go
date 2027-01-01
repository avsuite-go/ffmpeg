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

// Package speed holds the work that the speed dashboard measures, the results, and the text of the dashboard.
package speed

import (
	"fmt"
	"strings"
)

// Mode is the hardware that a measurement can use.
type Mode string

// The modes, in the sequence of the dashboard.
const (
	OneCore  Mode = "one-core"
	AllCores Mode = "all-cores"
	Graphics Mode = "gpu"
)

// Case is one command that the original and the port do with the same arguments.
type Case struct {
	ID    string // The name in the results file and on the command line.
	Name  string // The name in the dashboard.
	Group string // The heading of the table in the dashboard.
	Args  string // The arguments, with spaces between them. "{out}" is a temporary directory.
	Units int    // The number of frames, pictures or seconds of sound that the command processes.
}

// Group is a table of the dashboard: cases of the same type.
type Group struct {
	Name     string // The heading.
	Original string // The name of the original program.
	Program  string // The program: "ffmpeg" or "magick".
	Unit     string // The heading of the speed columns.
	Modes    []Mode
}

const (
	fromFile = "-v error -nostdin -i "
	toNull   = " -f null -"
	// The filters get frames without compression, so that the decoder does not change the result.
	fromSource = fromFile + "source.y4m "

	clipFrames    = 240 // The frames in each video from make-speed-clips.sh.
	soundSeconds  = 600
	graphicsCount = 1800 // The frames in each video for the graphics card.
)

var processor = []Mode{OneCore, AllCores}

// Groups are the tables of the dashboard, in their sequence.
var Groups = []Group{
	{"Read video", "FFmpeg", "ffmpeg", "frames/s", processor},
	{"Write video", "FFmpeg", "ffmpeg", "frames/s", processor},
	{"Change video", "FFmpeg", "ffmpeg", "frames/s", processor},
	{"Sound", "FFmpeg", "ffmpeg", "× real time", processor},
	{"Pictures", "ImageMagick", "magick", "pictures/s", processor},
	{"NVIDIA interface", "FFmpeg", "ffmpeg", "frames/s", []Mode{Graphics}},
	{"Vulkan interface", "FFmpeg", "ffmpeg", "frames/s", []Mode{Graphics}},
}

// Cases is all work that the dashboard measures.
var Cases = buildCases()

// buildCases makes the list of cases.
func buildCases() []Case {
	var cases []Case
	add := func(group, id, name string, units int, args string) {
		cases = append(cases, Case{ID: id, Name: name, Group: group, Args: args, Units: units})
	}

	for _, input := range []struct{ id, name, file string }{
		{"h264", "H.264", "h264.mp4"}, {"hevc", "HEVC", "hevc.mp4"}, {"av1", "AV1", "av1.mp4"}, {"vp9", "VP9", "vp9.webm"},
		{"mpeg2", "MPEG-2", "mpeg2.ts"},
	} {
		add("Read video", "decode-"+input.id, input.name, clipFrames, fromFile+input.file+toNull)
	}
	add("Read video", "decode-vvc", "VVC, 10 bits", 32, fromFile+"vvc.bit"+toNull)

	add("Write video", "encode-h264", "H.264 (`libx264`, preset `medium`)", 48, fromSource+"-frames:v 48 -c:v libx264 -b:v 8M"+toNull)
	add("Write video", "encode-h264-fast", "H.264 (`libx264`, preset `veryfast`)", 120,
		fromSource+"-frames:v 120 -c:v libx264 -preset veryfast -b:v 8M"+toNull)
	add("Write video", "encode-hevc", "HEVC (`libx265`, preset `medium`)", 24, fromSource+"-frames:v 24 -c:v libx265 -b:v 4M"+toNull)
	add("Write video", "encode-hevc-fast", "HEVC (`libx265`, preset `veryfast`)", 24,
		fromSource+"-frames:v 24 -c:v libx265 -preset veryfast -b:v 4M"+toNull)
	add("Write video", "encode-mpeg4", "MPEG-4", 120, fromSource+"-frames:v 120 -c:v mpeg4 -bf 2 -b:v 8M"+toNull)
	add("Write video", "encode-mpeg2", "MPEG-2", 120, fromSource+"-frames:v 120 -c:v mpeg2video -bf 2 -b:v 20M"+toNull)
	add("Write video", "encode-mjpeg", "Motion JPEG", 120, fromSource+"-frames:v 120 -c:v mjpeg -q:v 4 -pix_fmt yuvj420p"+toNull)

	add("Change video", "scale", "Make smaller, to 1280x720", clipFrames, fromSource+"-vf scale=1280:720"+toNull)
	add("Change video", "rgb", "Change to RGB", clipFrames, fromSource+"-pix_fmt rgb24"+toNull)
	add("Change video", "blur", "Blur (`gblur`)", 120, fromSource+"-frames:v 120 -vf gblur=sigma=5"+toNull)
	add("Change video", "deinterlace", "Deinterlace (`yadif`)", 120, fromSource+"-frames:v 120 -vf yadif"+toNull)
	add("Change video", "convert", "Full job: H.264 to smaller H.264", clipFrames,
		fromFile+"h264.mp4 -vf scale=1280:720 -c:v libx264 -preset veryfast -b:v 4M"+toNull)

	add("Sound", "decode-aac", "Read AAC", soundSeconds, fromFile+"sound.m4a"+toNull)
	add("Sound", "decode-mp3", "Read MP3", soundSeconds, fromFile+"sound.mp3"+toNull)
	add("Sound", "decode-flac", "Read FLAC", soundSeconds, fromFile+"sound.flac"+toNull)
	add("Sound", "encode-aac", "Write AAC", soundSeconds, fromFile+"sound.wav -c:a aac -b:a 192k"+toNull)
	add("Sound", "encode-flac", "Write FLAC", soundSeconds, fromFile+"sound.wav -c:a flac"+toNull)
	add("Sound", "resample", "Change the sample rate", soundSeconds, fromFile+"sound.wav -ar 44100"+toNull)

	addPictures(add)
	addGraphics(add)
	return cases
}

// addPictures adds the cases for ImageMagick. Each command processes many copies of one picture, because the time for one
// picture is too short to measure.
//
// Parameters:
//   - add: adds one case.
func addPictures(add func(group, id, name string, units int, args string)) {
	for _, work := range []struct {
		id, name, file string
		copies         int
		args           string
	}{
		{"picture-jpeg-read", "Read JPEG", "photo.jpg", 30, "null:"},
		{"picture-png-read", "Read PNG", "photo.png", 20, "null:"},
		{"picture-jpeg-write", "Write JPEG", "photo.ppm", 10, "-quality 90 {out}/x.jpg"},
		{"picture-png-write", "Write PNG", "photo.ppm", 2, "{out}/x.png"},
		{"picture-webp-write", "Write WebP", "photo.ppm", 4, "-quality 80 {out}/x.webp"},
		{"picture-resize", "Make smaller, to 50%", "photo.ppm", 20, "-resize 50% null:"},
		{"picture-blur", "Blur", "photo.ppm", 10, "-blur 0x3 null:"},
		{"picture-sharpen", "Sharpen (`-unsharp`)", "photo.ppm", 10, "-unsharp 0x1 null:"},
		{"picture-rotate", "Turn by 5 degrees", "photo.ppm", 10, "-rotate 5 null:"},
		{"picture-modulate", "Change brightness and saturation", "photo.ppm", 10, "-modulate 110,120 null:"},
		{"picture-lab", "Change to the Lab color space", "photo.ppm", 5, "-colorspace Lab null:"},
	} {
		add("Pictures", work.id, work.name, work.copies, strings.Repeat(work.file+" ", work.copies)+work.args)
	}
}

// addGraphics adds the cases for the graphics card. In all of them, the frames stay in the memory of the card.
//
// Parameters:
//   - add: adds one case.
func addGraphics(add func(group, id, name string, units int, args string)) {
	for _, driver := range []struct{ group, id, device, scale, encoder string }{
		{"NVIDIA interface", "nvidia", "cuda", "scale_cuda", "nvenc"},
		{"Vulkan interface", "vulkan", "vulkan", "scale_vulkan", "vulkan"},
	} {
		source := func(file string) string {
			return fmt.Sprintf("-v error -nostdin -hwaccel %s -hwaccel_output_format %[1]s -i %s", driver.device, file)
		}
		h264 := source("gpu-h264.mp4")
		add(driver.group, driver.id+"-decode-h264", "Read H.264", graphicsCount, h264+toNull)
		add(driver.group, driver.id+"-decode-hevc", "Read HEVC", graphicsCount, source("gpu-hevc.mp4")+toNull)
		add(driver.group, driver.id+"-decode-av1", "Read AV1", graphicsCount, source("gpu-av1.mp4")+toNull)
		add(driver.group, driver.id+"-scale", "Read H.264 and make it smaller", graphicsCount, h264+" -vf "+driver.scale+"=1280:720"+toNull)
		for _, codec := range []struct{ id, name string }{{"h264", "H.264"}, {"hevc", "HEVC"}, {"av1", "AV1"}} {
			add(driver.group, driver.id+"-encode-"+codec.id, "Read H.264 and write "+codec.name, graphicsCount,
				h264+" -c:v "+codec.id+"_"+driver.encoder+" -b:v 12M"+toNull)
		}
	}
}

// FindGroup gives the group with a name.
//
// Parameters:
//   - name: the name of the group.
func FindGroup(name string) Group {
	for _, group := range Groups {
		if group.Name == name {
			return group
		}
	}
	panic("speed: no group " + name)
}
