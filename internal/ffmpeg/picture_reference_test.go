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

package ffmpeg

import (
	"slices"
	"strings"
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/reftest"
)

// pictureEncoders has the options for the encoders in [TestPictureEncodersAgainstFFmpeg]. The first word is the extension of the
// file.
var pictureEncoders = map[string][]string{
	"png apng": {
		"", "-pix_fmt rgba", "-pix_fmt rgb48be", "-pix_fmt rgba64be -pred up", "-pix_fmt pal8", "-pix_fmt gray", "-pix_fmt ya8", "-pix_fmt gray16",
		"-pix_fmt ya16be", "-pix_fmt monob", "-pix_fmt yuv444p", "-compression_level 0", "-compression_level 1 -pred sub",
		"-compression_level 100 -pred avg", "-pred none", "-pred mixed", "-pred mixed -flags +ildct", "-pix_fmt rgba -flags +ildct -compression_level 0",
		"-dpi 300", "-dpm 3000", "-aspect 4:3", "-color_primaries bt709 -color_trc iec61966-2-1", "-color_primaries bt2020 -color_trc smpte2084",
		"-color_primaries bt470bg -color_trc gamma28", "-color_primaries film -color_range tv -color_trc linear", "-bits_per_raw_sample 5",
		"-bits_per_raw_sample 5 -pix_fmt pal8", "-vf format=rgba,colorkey=red:0.3:0.5", "-pix_fmt pal8 -vf format=rgba,colorkey=red:0.3:0.5",
	},
	"gif": {
		"", "-pix_fmt rgb8", "-pix_fmt rgb8 -gifflags 0", "-pix_fmt rgb4_byte", "-pix_fmt bgr4_byte -gifflags -transdiff", "-pix_fmt gray",
		"-pix_fmt gray -gifflags -offsetting", "-pix_fmt gray -global_palette 0 -gifflags 0", "-pix_fmt pal8", "-pix_fmt pal8 -gifflags 0",
		"-pix_fmt pal8 -gifimage 1", "-aspect 4:3",
		"-lavfi sws_flags=accurate_rnd+bitexact;split[a][b];[a]palettegen[p];[b][p]paletteuse",
		"-lavfi sws_flags=accurate_rnd+bitexact;split[a][b];[a]palettegen=stats_mode=single[p];[b][p]paletteuse=new=1",
	},
	"tif": {
		"", "-compression_algo raw", "-compression_algo lzw -pix_fmt rgb48", "-compression_algo deflate -pix_fmt rgba", "-pix_fmt pal8", "-pix_fmt gray",
		"-pix_fmt gray16 -dpi 300", "-pix_fmt ya8", "-pix_fmt monob", "-pix_fmt yuv420p -aspect 4:3", "-pix_fmt yuv411p -compression_algo lzw",
		"-pix_fmt yuv422p -chroma_sample_location topleft",
	},
	"jp2 j2k": {
		"", "-pred 1", "-q:v 5", "-pix_fmt pal8", "-pix_fmt gray16 -pred dwt53", "-pix_fmt rgba64 -q:v 2", "-pix_fmt yuv420p -layer_rates 40,10 -prog rpcl",
		"-format j2k -pix_fmt yuv422p10 -sop 1 -eph 1", "-pix_fmt yuv444p -tile_width 100 -tile_height 90 -pred 1",
	},
	"alias.pix qoi y.ras xbm xwd": {"", "-pix_fmt gray"},
	"bmp pcx":                     {"", "-pix_fmt pal8", "-pix_fmt monob", "-pix_fmt rgb8", "-aspect 4:3"},
	"dpx": {
		"", "-pix_fmt gbrp10le -color_trc bt709", "-pix_fmt gbrp12be -color_primaries smpte170m", "-pix_fmt rgb48be -bits_per_raw_sample 10",
		"-pix_fmt abgr -aspect 4:3",
	},
	"exr": {
		"", "-pix_fmt gbrapf32le -vf format=rgba,colorkey=red:0.3:0.5", "-compression rle -aspect 4:3", "-compression zip1 -format half -gamma 2.2",
		"-compression zip16 -pix_fmt grayf32le",
	},
	"fits":     {"", "-pix_fmt gray", "-pix_fmt gbrap16be"},
	"hdr":      {"", "-aspect 4:3"},
	"pam":      {"", "-pix_fmt rgba64be", "-pix_fmt ya8", "-pix_fmt monob"},
	"pbm wbmp": {""},
	"pfm phm":  {"", "-pix_fmt grayf32le"},
	"pgm ppm":  {"", "-pix_fmt gray16be", "-pix_fmt rgb48be"},
	"pgmyuv":   {"", "-pix_fmt yuv420p16be"},
	"sgi":      {"", "-pix_fmt rgba", "-pix_fmt gray16le", "-pix_fmt rgb48be -rle 0"},
	"tga":      {"", "-pix_fmt bgra", "-pix_fmt pal8", "-pix_fmt rgb555le -rle 0", "-pix_fmt pal8 -vf format=rgba,colorkey=red:0.3:0.5"},
	"xface":    {"-s 48x48"},
	"avi": {"-c:v bmp", "-c:v bmp -pix_fmt pal8", "-c:v png", "-c:v gif", "-c:v jpeg2000 -format j2k", "-c:v tiff",
		"-c:v huffyuv", "-c:v huffyuv -pix_fmt rgb24 -pred plane", "-c:v ffvhuff -pred median -flags +ilme", "-c:v ffvhuff -pix_fmt yuv444p10 -context 1",
		"-c:v utvideo", "-c:v utvideo -pix_fmt gbrap -pred median -slices 9", "-c:v utvideo -pix_fmt yuv422p -vf setparams=colorspace=bt709",
		"-c:v magicyuv", "-c:v magicyuv -pix_fmt yuva444p -pred gradient -slices 4", "-c:v v210", "-c:v r210", "-c:v y41p -s 352x200",
		"-c:v dvvideo -dct int -r 25 -s 720x576 -pix_fmt yuv420p -aspect 16:9",
	},
	"mov": {"-c:v png", "-c:v png -pix_fmt gray", "-c:v jpeg2000 -q:v 3", "-c:v tiff -threads 3", "-c:v tiff -pix_fmt gray", "-c:v targa", "-c:v sgi", "-c:v exr",
		"-c:v qtrle", "-c:v qtrle -pix_fmt argb -g 2", "-c:v qtrle -pix_fmt gray -s 352x200", "-c:v v210", "-c:v r10k", "-c:v avrp", "-c:v yuv4",
		"-c:v avui -strict experimental -s 720x486", "-c:v dvvideo -dct int -r 30000/1001 -s 720x480 -pix_fmt yuv411p",
		"-c:v dvvideo -dct int -r 25 -s 1440x1080 -pix_fmt yuv422p -flags +ildct -vf setfield=tff",
	},
	"mkv": {"-c:v png -pix_fmt pal8", "-c:v tiff -pix_fmt yuv420p", "-c:v jpeg2000 -threads 3", "-c:v ffvhuff", "-c:v utvideo -pred none", "-c:v v210"},
	"nut": {"-c:v png -pix_fmt rgba", "-c:v png -threads 3", "-c:v targa -pix_fmt pal8", "-c:v dpx", "-c:v magicyuv -pred median"},
	"dv":  {"-dct int -r 25 -s 720x576 -pix_fmt yuv420p", "-dct int -r 60000/1001 -s 960x720 -pix_fmt yuv422p -threads 1"},
	"jls": {"", "-pix_fmt gray", "-pix_fmt gray16le -pred plane"},
}

// TestPictureEncodersAgainstFFmpeg compares the files from the encoders for pictures.
func TestPictureEncodersAgainstFFmpeg(t *testing.T) {
	var all []comparison
	for extensions, list := range pictureEncoders {
		for _, extension := range strings.Fields(extensions) {
			for _, options := range list {
				if reftest.RoundsHalfFloats() && (extension == "phm" || strings.Contains(options, "-format half")) {
					continue
				}
				if !slices.Contains([]string{"apng", "gif", "fits", "avi", "mov", "mkv", "nut", "dv"}, extension) {
					options += " -update 1 -frames:v 1"
				}
				out := "out." + extension
				all = append(all, comparison{
					args: "-f lavfi -i testsrc2=s=354x200:r=5:d=1.2 -sws_flags accurate_rnd+bitexact -bitexact " + options + " OUT/" + out, out: out,
				})
			}
		}
	}
	all = append(all, comparison{args: "-f lavfi -i testsrc=s=101x67:r=5:d=1 -bitexact OUT/%02d.png", out: "."})
	compareAll(t, t.TempDir(), all)
}
