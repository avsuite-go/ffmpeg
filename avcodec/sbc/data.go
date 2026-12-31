// Bluetooth low-complexity, subband codec (SBC)
//
// Copyright (C) 2017  Aurelien Jacobs <aurel@gnuage.org>
// Copyright (C) 2012-2013  Intel Corporation
// Copyright (C) 2008-2010  Nokia Corporation
// Copyright (C) 2004-2010  Marcel Holtmann <marcel@holtmann.org>
// Copyright (C) 2004-2005  Henryk Ploetz <henryk@ploetzli.ch>
// Copyright (C) 2005-2008  Brad Midgley <bmidgley@xmission.com>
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

// Ported to Go from libavcodec/sbcdec_data.h in FFmpeg 9.1.

package sbc

// even4 contains the coefficients of the filter for 4 bands that go with the even blocks of the memory.
var even4 = [20]int32{
	0, -1431, -17773, 17772, 1430, -71, -2679, -25558, 10177, 401, -196, -3785, -32328, 3777, -245, -359, -4220, -36940,
	-804, -511,
}

// odd4 contains the coefficients of the filter for 4 bands that go with the odd blocks of the memory.
var odd4 = [20]int32{
	-503, -3392, -38577, -3392, -503, -511, -804, -36940, -4220, -359, -245, 3777, -32328, -3785, -196, 401, 10177,
	-25558, -2679, -71,
}

// even8 contains the coefficients of the filter for 8 bands that go with the even blocks of the memory.
var even8 = [40]int32{
	0, -1484, -17826, 17825, 1483, -42, -2105, -21754, 13942, 916, -90, -2742, -25579, 10243, 432, -146, -3342, -29150,
	6844, 46, -216, -3842, -32314, 3837, -237, -299, -4170, -34935, 1288, -424, -388, -4253, -36898, -767, -523, -468,
	-4016, -38114, -2322, -552,
}

// odd8 contains the coefficients of the filter for 8 bands that go with the odd blocks of the memory.
var odd8 = [40]int32{
	-528, -3392, -38524, -3392, -528, -552, -2322, -38114, -4016, -468, -523, -767, -36898, -4253, -388, -424, 1288,
	-34935, -4170, -299, -237, 3837, -32314, -3842, -216, 46, 6844, -29150, -3342, -146, 432, 10243, -25579, -2742, -90,
	916, 13942, -21754, -2105, -42,
}

// matrix4 contains the cosines of the transform for 4 bands.
var matrix4 = [32]int32{
	5792, -5793, -5793, 5792,
	3134, -7569, 7568, -3135,
	0, 0, 0, 0,
	-3135, 7568, -7569, 3134,
	-5793, 5792, 5792, -5793,
	-7569, -3135, 3134, 7568,
	-8192, -8192, -8192, -8192,
	-7569, -3135, 3134, 7568,
}

// matrix8 contains the cosines of the transform for 8 bands.
var matrix8 = [128]int32{
	5792, -5793, -5793, 5792, 5792, -5793, -5793, 5792,
	4551, -8035, 1598, 6811, -6812, -1599, 8034, -4552,
	3134, -7569, 7568, -3135, -3135, 7568, -7569, 3134,
	1598, -4552, 6811, -8035, 8034, -6812, 4551, -1599,
	0, 0, 0, 0, 0, 0, 0, 0,
	-1599, 4551, -6812, 8034, -8035, 6811, -4552, 1598,
	-3135, 7568, -7569, 3134, 3134, -7569, 7568, -3135,
	-4552, 8034, -1599, -6812, 6811, 1598, -8035, 4551,
	-5793, 5792, 5792, -5793, -5793, 5792, 5792, -5793,
	-6812, 1598, 8034, 4551, -4552, -8035, -1599, 6811,
	-7569, -3135, 3134, 7568, 7568, 3134, -3135, -7569,
	-8035, -6812, -4552, -1599, 1598, 4551, 6811, 8034,
	-8192, -8192, -8192, -8192, -8192, -8192, -8192, -8192,
	-8035, -6812, -4552, -1599, 1598, 4551, 6811, 8034,
	-7569, -3135, 3134, 7568, 7568, 3134, -3135, -7569,
	-6812, 1598, 8034, 4551, -4552, -8035, -1599, 6811,
}

// window4 contains the window of the encoder for 4 bands, with the coefficient of the newest sample first.
var window4 = [taps * 4]int32{
	0, 46, -164, 234, 275, 333, 0, 262,
	782, 1749, -3174, 2755, 1854, 525, 0, 6644,
	9715, 16685, -27110, 24116, 21087, 24116, 0, -16685,
	-9715, -6644, 3168, 525, 1854, 2755, 0, -1749,
	-782, -262, -205, 333, 275, 234, 0, -46,
}

// window8 contains the window of the encoder for 8 bands. Refer to window4.
var window8 = [taps * 8]int32{
	0, 25, 63, 115, -137, 237, 271, 284, 368, 335, 366, 336, 0, 37, 303, 556,
	1035, 1277, 1920, 2649, -2437, 3305, 2978, 2436, 2366, 1409, 537, -1022, 0, 5426, 7174, 8460,
	12436, 13199, 17915, 23109, -20501, 27695, 25843, 23125, 26876, 23125, 25843, 27695, 0, -23109, -17915, -13199,
	-12436, -8460, -7174, -5426, 2435, -1022, 537, 1409, 2366, 2436, 2978, 3305, 0, -2649, -1920, -1277,
	-1035, -556, -303, -37, -150, 336, 366, 335, 368, 284, 271, 237, 0, -115, -63, -25,
}

// cosines4 contains the cosines of the transform of the encoder for 4 bands, one row for each band.
var cosines4 = [4 * 4]int32{
	21194, 23186, -19537, 9604,
	-21194, 9604, -19537, -23186,
	-21194, -9604, -19537, 23186,
	21194, -23186, -19537, -9604,
}

// cosines8 contains the cosines of the transform of the encoder for 8 bands. Refer to cosines4.
var cosines8 = [8 * 8]int32{
	8303, 11226, 10806, 10135, -12912, 7501, 4476, 2016,
	-8303, -2634, 4476, 8592, -12912, -13242, -10806, -5741,
	-8303, -13242, -4476, 5741, -12912, 2634, 10806, 8592,
	8303, -7501, -10806, 2016, -12912, 11226, -4476, -10135,
	8303, 7501, -10806, -2016, -12912, -11226, -4476, 10135,
	-8303, 13242, -4476, -5741, -12912, -2634, 10806, -8592,
	-8303, 2634, 4476, -8592, -12912, 13242, -10806, 5741,
	8303, -11226, 10806, -10135, -12912, -7501, 4476, -2016,
}
