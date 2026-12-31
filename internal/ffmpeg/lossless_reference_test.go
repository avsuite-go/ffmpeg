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

// ffv1Options has the options for the FFV1 encoder in [TestLosslessEncodersAgainstFFmpeg]. The keys are the extensions of the files.
var ffv1Options = map[string][]string{
	"mkv nut avi mov": {"", "-level 1 -coder range_tab", "-pix_fmt yuv422p10 -slices 24", "-pix_fmt bgra -level 4 -strict -2"},
	"nut": {
		"-coder range_def -context 1", "-coder range_tab -slices 6 -g 2", "-level 0", "-level 2 -strict -2 -coder range_tab",
		"-level 3 -slicecrc 0", "-level 4 -strict -2 -slicecrc 1", "-level 4 -strict -2 -slicecrc 0 -coder range_tab", "-g 1", "-qtable 1",
		"-pix_fmt yuv410p -s 101x67", "-pix_fmt yuva444p10 -coder rice", "-pix_fmt yuv444p16 -bits_per_raw_sample 10", "-pix_fmt gray10",
		"-pix_fmt ya8 -level 4 -strict -2", "-pix_fmt gbrp12 -threads 3", "-pix_fmt gbrap16 -level 4 -strict -2", "-pix_fmt rgb48 -context 1",
		"-pix_fmt gbrpf32 -strict -2", "-pix_fmt gbrpf32 -strict -2 -remap_optimizer 0", "-pix_fmt gbrpf32 -strict -2 -remap_optimizer 5",
		"-s 1280x720", "-s 2x2 -pix_fmt yuv444p", "-vf setfield=bff,setsar=4/3",
	},
}

// alacOptions has the options for the ALAC encoder in [TestLosslessEncodersAgainstFFmpeg].
var alacOptions = map[string][]string{
	"m4a caf mov mkv": {"", "-sample_fmt s16p", "-compression_level 0"},
	"caf": {
		"-compression_level 1", "-sample_fmt s16p -compression_level 1", "-max_prediction_order 30", "-min_prediction_order 1 -max_prediction_order 1",
		"-ac 1", "-af volume=0.0001", "-af volume=100 -sample_fmt s16p", "-af pan=5.1|c0=c0|c1=c1|c2=c0|c3=c1|c4=0.5*c0|c5=c1",
		"-af pan=7.1(wide)|c0=c0|c1=c1|c2=c0|c3=c1|c4=0.5*c0|c5=c1|c6=c1|c7=0.2*c0", "-af pan=6.1(back)|c0=c0|c1=c1|c2=c0|c3=c1|c4=0.5*c0|c5=c1|c6=c1",
	},
}

// TestLosslessEncodersAgainstFFmpeg compares the files from the encoders that keep all samples.
func TestLosslessEncodersAgainstFFmpeg(t *testing.T) {
	var all []comparison
	add := func(input string, options map[string][]string) {
		for extensions, list := range options {
			for _, extension := range strings.Fields(extensions) {
				for _, o := range list {
					out := "out." + extension
					all = append(all, comparison{args: "-f lavfi -i " + input + " " + o + " OUT/" + out, out: out})
				}
			}
		}
	}
	add("testsrc2=s=354x202:r=5:d=0.8 -sws_flags accurate_rnd+bitexact -bitexact -c:v ffv1", ffv1Options)
	add("aevalsrc=0.3*sin(2*PI*440*t)+0.02*random(0)|0.4*sin(2*PI*450*t)+0.1*sin(9000*t):s=44100:d=0.4 -bitexact -c:a alac", alacOptions)
	compareAll(t, t.TempDir(), all)
}
