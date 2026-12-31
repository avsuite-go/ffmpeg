// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 3 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Command ffmpeg converts media files. It has the components of the command gpl/cmd/ffmpeg, and the decoder for Dolby AC-4. Thus the
// licence of the program is the GPL, version 3 or later.
package main

import (
	_ "github.com/avsuite-go/ffmpeg/gpl/all"
	_ "github.com/avsuite-go/ffmpeg/gpl3/ac4"
	_ "github.com/avsuite-go/ffmpeg/internal/components"
	"github.com/avsuite-go/ffmpeg/internal/ffmpeg"
)

func main() { ffmpeg.Main() }
