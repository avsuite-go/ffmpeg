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

// libraryPictures has the options for the encoders and filters in [TestLibraryPicturesAgainstFFmpeg]. The keys are the names of the
// files. FFmpeg uses libraries in C for them, and this program uses their ports. The filter sidedata removes the profile, because it
// contains the time at which the program made it. The program then writes the color properties to the file.
var libraryPictures = map[string][]string{
	"out.webp": {
		"-frames:v 1 -c:v libwebp", "-frames:v 1 -c:v libwebp -pix_fmt bgra -preset drawing", "-frames:v 1 -c:v libwebp -lossless 1 -pix_fmt bgra",
		"", "-lossless 1", "-pix_fmt bgra -q:v 20", "-pix_fmt yuva420p -vf format=rgba,geq=r=X:g=Y:b=X+N*9:a=clip((X-30)*4\\,0\\,255)",
		"-cr_threshold 5000 -cr_size 8", "-cr_threshold 500 -lossless 1", "-loop 3 -r 7",
	},
	"%d.jp2": {
		"-c:v libopenjpeg", "-c:v libopenjpeg -pix_fmt rgba -format j2k", "-c:v libopenjpeg -compression_level 10 -irreversible 1",
		"-c:v libopenjpeg -cinema_mode 2k_48 -pix_fmt xyz12le",
	},
	"%d.png": {
		"-vf iccgen=color_primaries=bt470bg:color_trc=smpte240m,iccdetect,sidedata=mode=delete:type=ICC_PROFILE",
		"-vf iccgen=color_primaries=film:color_trc=linear,setparams=color_primaries=bt709:color_trc=bt709,iccdetect,sidedata=mode=delete:type=ICC_PROFILE",
	},
}

// TestLibraryPicturesAgainstFFmpeg compares the files from the encoders and filters that use a library.
func TestLibraryPicturesAgainstFFmpeg(t *testing.T) {
	var all []comparison
	for out, list := range libraryPictures {
		for _, options := range list {
			all = append(all, comparison{
				args: "-f lavfi -i testsrc2=s=354x202:r=25:d=0.2 -sws_flags accurate_rnd+bitexact -bitexact -flags +bitexact " + options + " OUT/" + out,
				out:  strings.Replace(out, "%d", "2", 1),
			})
		}
	}
	compareAll(t, t.TempDir(), all)
}
