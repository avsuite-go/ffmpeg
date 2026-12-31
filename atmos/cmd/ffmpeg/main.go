// Copyright 2025-2026 Rainbaby
//
// This file is part of ffmpeg-go.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Command ffmpeg converts media files. It has the components of the core module and the decoders and the filter for Dolby Atmos. The licence of the
// program is the LGPL, version 3 or later, because the licence of the decoder is Apache 2.0.
package main

import (
	_ "github.com/avsuite-go/ffmpeg/atmos/damf"
	_ "github.com/avsuite-go/ffmpeg/atmos/eac3"
	_ "github.com/avsuite-go/ffmpeg/atmos/render"
	_ "github.com/avsuite-go/ffmpeg/atmos/truehd"
	_ "github.com/avsuite-go/ffmpeg/internal/components"
	"github.com/avsuite-go/ffmpeg/internal/ffmpeg"
)

func main() { ffmpeg.Main() }
