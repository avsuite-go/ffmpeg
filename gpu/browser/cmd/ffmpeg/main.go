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

// Command ffmpeg converts media files in a web browser. It has the components of the core module, and it can use the video codecs of the
// browser. Build it with GOOS=js and GOARCH=wasm. The page must give it a file system in globalThis.fs, as Node.js does.
package main

import (
	_ "github.com/avsuite-go/ffmpeg/gpu/browser"
	_ "github.com/avsuite-go/ffmpeg/internal/components"
	"github.com/avsuite-go/ffmpeg/internal/ffmpeg"
)

func main() { ffmpeg.Main() }
