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

// Symbol reads one binary symbol. For one symbol, assembly is not faster, because the compiler makes code without jumps.
//
// Parameters:
//   - state: the state of the context.
func (d *Decoder) Symbol(state *uint8) int { return symbolPlain(d, state) }
