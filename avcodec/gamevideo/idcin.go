// id Quake II CIN video decoder
// Copyright (C) 2003 The FFmpeg project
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

// Ported to Go from libavcodec/idcinvideo.c in FFmpeg 9.1.

package gamevideo

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// quake decodes the videos of the game "Quake II". There is one Huffman tree for each color of the pixel before the current one.
type quake struct {
	screen
	trees [256]quakeTree
}

// quakeTree is a Huffman tree. The numbers of the leaves are the colors. The larger numbers are the other nodes.
type quakeTree struct {
	root     int
	children [256][2]int16 // The children of the node with the number 256 and of the nodes after it.
}

func init() {
	register("idcin", "idcinvideo", "id Quake II CIN video", 0, 0, func(stream *avcodec.Parameters) (picture.Reader, error) {
		const maximum = 320 * 240
		d := &quake{}
		if len(stream.Extradata) != len(d.trees)*256 {
			return nil, picture.Invalid("size of the Huffman tables")
		}
		if stream.Width*stream.Height > maximum {
			return nil, picture.Invalid("size of the picture")
		}
		d.screen = newScreen(stream)
		for i := range d.trees {
			d.trees[i].build(stream.Extradata[i*256:][:256])
		}
		return d, nil
	})
}

// build makes the tree.
//
// Parameters:
//   - counts: how frequently each color occurs. A color with the count 0 has no code.
func (t *quakeTree) build(counts []byte) {
	var weights [512]int // The weight of a node that has a parent is 0.
	for i, v := range counts {
		weights[i] = int(v)
	}
	// smallest removes the node with the smallest weight. It returns -1 if there is no node.
	smallest := func(nodes int) int {
		best := -1
		for i, v := range weights[:nodes] {
			if v != 0 && (best < 0 || v < weights[best]) {
				best = i
			}
		}
		return best
	}
	for nodes := 256; ; nodes++ {
		t.root = nodes - 1
		first := smallest(nodes)
		if first < 0 {
			return
		}
		weight := weights[first]
		weights[first] = 0
		second := smallest(nodes)
		if second < 0 {
			return
		}
		t.children[nodes-256] = [2]int16{int16(first), int16(second)}
		weights[nodes] = weight + weights[second]
		weights[second] = 0
	}
}

// ReadPicture implements [picture.Reader].
func (d *quake) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	r := bitio.NewBytes(packet.Data)
	last, bits := 0, uint(1) // The bits have one more bit after the last one.
	for i := range d.pixels {
		tree := &d.trees[last]
		node := tree.root
		for node >= 256 {
			if bits == 1 {
				if r.Left() == 0 {
					return nil, picture.Invalid("size of the data")
				}
				bits = uint(r.Byte()) | 1<<8
			}
			node = int(tree.children[node-256][bits&1])
			bits >>= 1
		}
		d.pixels[i], last = byte(node), node
	}
	picture.UpdatePalette(&d.palette, packet)
	return d.show()
}
