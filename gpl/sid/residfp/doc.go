// Emulation of the sound chips MOS6581 and CSG8580 (SID)
//
// Copyright 2011-2026 Leandro Nini <drfiemost@users.sourceforge.net>
// Copyright 2007-2010 Antti Lankila
// Copyright 2004, 2010 Dag Lem <resid@nimrod.no>
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from libresidfp 1.1.0.

// Package residfp calculates the sound of the SID, which is the sound chip of the Commodore 64. It follows the electronic
// circuit of the two versions of the chip, MOS6581 and CSG8580, one clock cycle at a time.
//
// A [Chip] has three voices. A voice is a waveform generator and an envelope generator, and each of them has a digital to
// analogue converter with errors. A filter mixes the voices. The amplifiers and the transistors of the filter are not
// linear, thus the package calculates tables of their curves when a program uses a model for the first time. A resampler
// then makes the samples from the output of the filter.
package residfp
