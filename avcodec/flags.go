// Flags that all codecs have
// Copyright (c) 2000, 2001, 2002 Fabrice Bellard
//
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

// Ported to Go from libavcodec/options_table.h in FFmpeg 9.1.

package avcodec

import (
	"math"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// Flags has the bits of the option "flags". All codecs accept all names. A codec ignores the bits that it does not use.
type Flags int

const (
	FlagUnaligned      Flags = 1 << 0  // Remove all invisible columns, although this moves the rows to slow addresses.
	FlagQuality        Flags = 1 << 1  // Use a constant quality and not a bit rate.
	FlagFourVectors    Flags = 1 << 2  // A macroblock can have four vectors.
	FlagOutputCorrupt  Flags = 1 << 3  // Also show the frames that can be damaged.
	FlagQuarterPixel   Flags = 1 << 4  // The unit of the vectors is a quarter of a pixel.
	FlagFirstPass      Flags = 1 << 9  // Write the statistics for the second pass.
	FlagSecondPass     Flags = 1 << 10 // Use the statistics of the first pass.
	FlagLoopFilter     Flags = 1 << 11 // Use the filter for the edges of the blocks.
	FlagGray           Flags = 1 << 13 // Encode only the luma.
	FlagPSNR           Flags = 1 << 15 // Measure the errors.
	FlagFieldTransform Flags = 1 << 18 // The transform can apply to one field.
	FlagLowDelay       Flags = 1 << 19 // Do not wait for later frames.
	FlagGlobalHeader   Flags = 1 << 22 // Write the header to the extradata and not to the packets.
	FlagBitExact       Flags = 1 << 23 // The output must not depend on the version of the program.
	FlagAdvancedIntra  Flags = 1 << 24 // Use the prediction of the coefficients.
	FlagFieldMotion    Flags = 1 << 29 // The vectors can apply to one field.
	FlagClosedGroup    Flags = 1 << 31 // A group of pictures does not refer to other groups.
)

// flagNames has the names of the bits.
var flagNames = map[string]Flags{
	"unaligned": FlagUnaligned, "qscale": FlagQuality, "mv4": FlagFourVectors, "output_corrupt": FlagOutputCorrupt,
	"qpel": FlagQuarterPixel, "recon_frame": 1 << 6, "copy_opaque": 1 << 7, "frame_duration": 1 << 8,
	"pass1": FlagFirstPass, "pass2": FlagSecondPass, "loop": FlagLoopFilter, "gray": FlagGray, "psnr": FlagPSNR,
	"ildct": FlagFieldTransform, "low_delay": FlagLowDelay, "global_header": FlagGlobalHeader, "bitexact": FlagBitExact,
	"aic": FlagAdvancedIntra, "ilme": FlagFieldMotion, "cgop": FlagClosedGroup,
}

// Has tells if a flag is set.
//
// Parameters:
//   - flag: the flag.
func (f Flags) Has(flag Flags) bool { return f&flag != 0 }

// ReadFlags reads the option "flags".
//
// Parameters:
//   - o: the options of the codec.
func ReadFlags(o *avutil.Options) Flags { return ReadFlagsFrom(o, 0) }

// ReadFlagsFrom reads the option "flags" for a codec that has other default flags.
//
// Parameters:
//   - o: the options of the codec.
//   - value: the default flags.
func ReadFlagsFrom(o *avutil.Options, value Flags) Flags {
	return avutil.Flags(o, "flags", value, flagNames)
}

// IsBitExact tells if the user selected the flag [FlagBitExact], or the option "bitexact" that the program sets for all codecs.
//
// Parameters:
//   - o: the options of the codec.
func IsBitExact(o *avutil.Options) bool {
	hasOption := o.Bool("bitexact", false)
	return ReadFlags(o).Has(FlagBitExact) || hasOption
}

// QualityScale is the value of the option "global_quality" that is equal to the value 1 of the option "q".
const QualityScale = 118

// ReadQuality reads the options "q" and "global_quality". The result is that of the second option, which has more precision. It is
// zero if the user gives none of them.
//
// Parameters:
//   - o: the options of the encoder.
func ReadQuality(o *avutil.Options) int { return ReadQualityFrom(o, 0) }

// ReadQualityFrom is [ReadQuality] for an encoder with a different default quality.
//
// Parameters:
//   - o: the options of the encoder.
//   - value: the result if the user gives none of the options.
func ReadQualityFrom(o *avutil.Options, value int) int {
	quality := o.Int("global_quality", value, math.MinInt32, math.MaxInt32)
	if q := o.Float("q", -1, -1, math.MaxFloat32); q >= 0 {
		quality = int(QualityScale * q)
	}
	return quality
}

// LambdaScale is the precision of the errors in the comparison of errors and sizes. Refer to [ReadLambda].
const LambdaScale = 128

// ReadLambda reads the options of [ReadQuality] for an encoder that compares the errors and the sizes of its methods. The result is the
// weight of one bit. The weight of a squared error of 1 is [LambdaScale]. Thus a small result gives large packets with a good quality.
//
// Parameters:
//   - o: the options of the encoder.
func ReadLambda(o *avutil.Options) int64 {
	if quality := ReadQuality(o); quality > 0 {
		return int64(quality) - 1
	}
	return 2 * LambdaScale
}
