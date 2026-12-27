// options of sockets on systems without them, such as WebAssembly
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

// Ported to Go from libavformat/tcp.c and libavformat/udp.c in FFmpeg 9.1.

//go:build !unix && !windows

package network

import "syscall"

// setSegmentSize does nothing, because the system does not have this option.
func setSegmentSize(syscall.RawConn, int) error { return nil }

// shareAddress does nothing, because the system does not have this option.
func shareAddress(syscall.RawConn) error { return nil }
