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
	"strings"
	"testing"
)

// editingEncoders has the options for the encoders in [TestEditingEncodersAgainstFFmpeg]. The keys are the extensions of the files.
// FFmpeg needs "-dct int" to use the same transform for DNxHD on all computers.
// FFmpeg can stop with a memory error if a DNxHD picture has 10 bits and a size that is not a multiple of 16.
var editingEncoders = map[string][]string{
	"mov mxf": {
		"-c:v prores", "-c:v prores -profile:v 0", "-c:v prores_aw -profile:v 3 -flags +ildct -vf setfield=bff",
		"-c:v prores_aw -pix_fmt yuva444p10 -profile:v 5", "-c:v prores_aw -color_primaries bt2020 -color_trc smpte2084 -colorspace bt2020nc -vendor apl0",
		"-c:v prores_ks", "-c:v prores_ks -profile:v proxy", "-c:v prores_ks -profile:v lt -bits_per_mb 200",
		"-c:v prores_ks -profile:v standard -q:v 5", "-c:v prores_ks -profile:v 4444 -pix_fmt yuva444p10",
		"-c:v prores_ks -profile:v 4444xq -pix_fmt yuva444p10 -alpha_bits 8", "-c:v prores_ks -pix_fmt yuv444p10 -quant_mat default",
		"-c:v prores_ks -flags +ildct -vf setfield=tff -mbs_per_slice 2", "-c:v prores_ks -s 17x33 -flags +ildct -pix_fmt yuv422p10",
		"-c:v dnxhd -dct int -profile:v dnxhr_sq -pix_fmt yuv422p", "-c:v dnxhd -dct int -profile:v dnxhr_hqx -s 352x208 -pix_fmt yuv422p10",
		"-c:v dnxhd -dct int -s hd720 -b:v 90M -pix_fmt yuv422p -qmax 8", "-c:v dnxhd -dct int -s hd720 -b:v 90M -pix_fmt yuv422p10 -threads 3",
		"-c:v dnxhd -dct int -s hd1080 -b:v 120M -flags +ildct -pix_fmt yuv422p",
	},
	"mov": {
		"-c:v prores_ks -tag:v ap4h -pix_fmt yuv444p10", "-c:v dnxhd -dct int -profile:v dnxhr_444 -s 352x208 -pix_fmt yuv444p10",
		"-c:v dnxhd -dct int -profile:v dnxhr_444 -s 352x208 -pix_fmt gbrp10", "-c:v dnxhd -dct int -s hd1080 -b:v 185M -flags +ildct -pix_fmt yuv422p10 -vf setfield=bff",
		"-c:v dnxhd -dct int -s 1440x1080 -b:v 80M -flags +ildct -pix_fmt yuv422p -strict experimental",
		"-c:v dnxhd -dct int -s hd720 -b:v 90M -pix_fmt yuv422p -mbd rd -qmax 8", "-c:v cfhd -s 640x360 -pix_fmt gbrp12", "-c:v cfhd -s 640x360 -quality low",
	},
	"mkv nut avi": {
		"-c:v prores_ks", "-c:v dnxhd -dct int -profile:v dnxhr_hq -pix_fmt yuv422p", "-c:v cfhd -s 352x200",
		"-c:v cfhd -s 352x200 -quality high -pix_fmt gbrap12 -threads 3",
	},
	"dnxhd": {"-dct int -s 960x720 -b:v 42M -pix_fmt yuv422p"},
}

// TestEditingEncodersAgainstFFmpeg compares the files from the encoders for video editing.
func TestEditingEncodersAgainstFFmpeg(t *testing.T) {
	var all []comparison
	for extensions, list := range editingEncoders {
		for _, extension := range strings.Fields(extensions) {
			for _, options := range list {
				out := "out." + extension
				all = append(all, comparison{
					args: "-f lavfi -i testsrc2=s=354x202:r=25:d=0.12 -sws_flags accurate_rnd+bitexact -bitexact " + options + " OUT/" + out, out: out,
				})
			}
		}
	}
	compareAll(t, t.TempDir(), all)
}
