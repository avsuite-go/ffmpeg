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

// olderEncoders has the options for the encoders in [TestOlderEncodersAgainstFFmpeg]. The keys are the extensions of the files.
// FFmpeg needs "-dct int" to use the same transform for the ASUS formats on all computers. The other sizes and colors prevent the
// differences that DETAILS.md describes.
var olderEncoders = map[string][]string{
	"avi": {
		"-c:v zlib -s 352x200", "-c:v zmbv -pix_fmt bgr0", "-c:v zmbv -pix_fmt rgb565 -g 2", "-c:v asv1 -dct int", "-c:v asv2 -dct int -q:v 3",
		"-c:v cinepak -s 160x120 -g 0", "-c:v msvideo1 -s 352x200", "-c:v cljr -s 352x200 -strict -1", "-c:v snow -s 352x208 -q:v 4",
	},
	"mov": {
		"-c:v svq1 -vf lutyuv=60+val/2:60+val/2:60+val/2", "-c:v svq1 -q:v 4 -g 2 -s 352x208 -vf lutyuv=60+val/2:60+val/2:60+val/2", "-c:v smc -s 352x200 -pix_fmt pal8 -vf format=gray",
		"-c:v dxv -s 352x208", "-c:v cinepak -s 160x120 -g 0",
	},
	"flv": {"-c:v flashsv", "-c:v flashsv2 -g 2"},
	"raw": {"-c:v rpza -s 176x100 -vf hue=s=0 -f rawvideo"},
	"roq": {"-r 30 -s 352x208 -c:v roqvideo", "-r 30 -s 128x64 -c:v roqvideo -q:v 1"},
	"vbn": {"-s 352x200 -frames:v 1 -pix_fmt rgba", "-s 352x200 -frames:v 1 -pix_fmt rgba -format dxt1", "-s 352x200 -frames:v 1 -format raw"},
	"vc2": {"-s 352x208", "-s 352x208 -pix_fmt yuv422p10 -b:v 5M -wavelet_type 5_3", "-s 720x576 -vf setfield=tff -pix_fmt yuv422p10 -b:v 20M"},
	"nut mkv": {
		"-c:v snow -s 352x208", "-c:v snow -s 352x208 -flags +mv4+qpel -refs 2 -b:v 300k", "-c:v snow -q:v 0 -pred dwt53 -pix_fmt yuv444p",
		"-c:v snow -s 176x144 -q:v 9 -motion_est iter",
	},
}

// TestOlderEncodersAgainstFFmpeg compares the files from the encoders for older formats.
func TestOlderEncodersAgainstFFmpeg(t *testing.T) {
	var all []comparison
	for extensions, list := range olderEncoders {
		for _, extension := range strings.Fields(extensions) {
			for _, options := range list {
				out := "out." + extension
				all = append(all, comparison{
					args: "-f lavfi -i testsrc2=s=354x202:r=25:d=0.2 -sws_flags accurate_rnd+bitexact -bitexact -flags +bitexact " + options + " OUT/" + out,
					out:  out,
				})
			}
		}
	}
	compareAll(t, t.TempDir(), all)
}
