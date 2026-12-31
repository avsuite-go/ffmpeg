// Assembly code for arithmetic decoding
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

//go:build !purego

package cabac

// symbolAsm is [symbolPlain] in assembly. It calls symbolPlain if the processor does not support the instructions.
//
//go:noescape
func symbolAsm(d *Decoder, state *uint8) int

// refillDecoder calls [Decoder.refill] for symbolAsm at the end of the data.
//
// Parameters:
//   - d: the decoder.
func refillDecoder(d *Decoder, _ *uint8, _ int) { d.refill() }

// Symbol reads one binary symbol.
//
// Parameters:
//   - state: the state of the context.
func (d *Decoder) Symbol(state *uint8) int { return symbolAsm(d, state) }
