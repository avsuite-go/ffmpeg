// properties of the amd64 processors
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

package cpu

import "golang.org/x/sys/cpu"

// HasAssembly tells if the processor has the instructions of all assembly code in this project. These are AVX2 and BMI2.
func HasAssembly() bool { return cpu.X86.HasAVX2 && cpu.X86.HasBMI2 }
