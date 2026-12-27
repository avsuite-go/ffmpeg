// Photo CD pictures (Kodak)
// Copyright (c) 1996-2002 Gerd Knorr
// Copyright (c) 2010 Kenneth Vermeirsch
// Copyright (c) 2020 Paul B Mahol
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

// Ported to Go from libavcodec/photocd.c in FFmpeg 9.1.

package still

import (
	"encoding/binary"
	"strings"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

func init() {
	picture.Register(avcodec.Descriptor{Name: "photocd", LongName: "Kodak Photo CD", Options: []string{"lowres"}},
		func(stream *avcodec.Parameters, options *avutil.Options) (picture.Reader, error) {
			d := &photoReader{Base: picture.NewBase(stream), reduction: options.Int("lowres", 0, 0, 4)}
			d.Stream.PixelFormat = avutil.PixelFormatYUV420P
			d.Stream.Color.Space, d.Stream.Color.Range = avutil.SpaceBT709, avutil.RangeFull
			d.Stream.Color.Primaries, d.Stream.Color.Transfer = avutil.PrimariesBT709, avutil.TransferIEC6196621
			return d, options.Err()
		})
}

const (
	photoSector     = 2048    // The number of bytes in a sector of the disc.
	photoBaseEnd    = 0xC2000 // The end of the image that has no compression.
	photoIndexStart = 10240   // The position of the first small picture in the file with the index of a disc.
	photoBase       = 2       // The size of the largest image that has no compression.
)

// photoSizes gives the position and the size of each image in a file. The last two images are the differences to the image before them.
var photoSizes = [5]struct{ start, width, height int }{
	{8192, 192, 128}, {47104, 384, 256}, {196608, 768, 512}, {0, 1536, 1024}, {0, 3072, 2048},
}

// photoReader decodes Photo CD files.
type photoReader struct {
	picture.Base
	reduction int // The largest size divided by two this number of times.
	thumbs    int // The number of pictures in the index. As in FFmpeg, it stays for the next packet.
}

// ReadPicture implements [picture.Reader].
func (d *photoReader) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	data := packet.Data
	switch {
	case len(data) < photoSizes[0].start:
		return nil, picture.Invalid("size of the file")
	case strings.HasPrefix(string(data[:7]), "PCD_OPA"):
		d.thumbs = int(binary.LittleEndian.Uint16(data[10:]))
	case len(data) < 768*1024 || string(data[2048:2048+7]) != "PCD_IPI":
		return nil, picture.Invalid("signature")
	}
	size := max(4-d.reduction, 0)
	if d.thumbs != 0 {
		size = 0
	} else if len(data) <= 770*1024 {
		size = photoBase
	}
	info := photoSizes[size]
	if err := d.SetSize(info.width, info.height); err != nil {
		return nil, err
	}
	f, err := d.NewFrame()
	if err != nil {
		return nil, err
	}
	if size <= photoBase {
		if d.thumbs != 0 {
			info.start = photoIndexStart
		}
		r := bitio.NewBytes(data)
		r.Seek(info.start)
		readPhotoBase(&r, info.width, info.height, func(plane, y int, row []byte) { copy(picture.Row(f, plane, y), row) })
	} else if err := readPhotoDifferences(f, data, size); err != nil {
		f.Release()
		return nil, err
	}
	for i, zero := range []int{28, 9} { // The value for gray in the color differences is not the usual one.
		for y := range info.height / 2 {
			row := picture.Row(f, i+1, y)[:info.width/2]
			for x, v := range row {
				row[x] = byte(max(int(v)-zero, 0))
			}
		}
	}
	return f, nil
}

// readPhotoBase reads an image without compression. After two rows of the first plane, there is one row of each other plane.
//
// Parameters:
//   - r: the file at the start of the image.
//   - width, height: the size of the image.
//   - write: receives each row.
func readPhotoBase(r *bitio.Bytes, width, height int, write func(plane, y int, row []byte)) {
	for y := 0; y < height; y += 2 {
		write(0, y, r.Next(width))
		write(0, y+1, r.Next(width))
		write(1, y/2, r.Next(width/2))
		write(2, y/2, r.Next(width/2))
	}
}

// readPhotoDifferences reads one of the images with compression. It starts with the largest image that has no compression.
//
// Parameters:
//   - f: the picture.
//   - data: the file.
//   - size: the index in [photoSizes].
func readPhotoDifferences(f *avutil.Frame, data []byte, size int) error {
	base, next, largest := photoSizes[photoBase], photoSizes[photoBase+1], photoSizes[photoBase+2]
	r := bitio.NewBytes(data)
	r.Seek(base.start)
	readPhotoBase(&r, base.width, base.height, func(plane, y int, row []byte) {
		widenPhoto(picture.Row(f, plane, 2*y)[:2*len(row)], row)
	})
	for plane := 1; plane <= 2; plane++ {
		addPhotoRows(f, plane, base.width, base.height)
		if size > photoBase+1 {
			enlargePhoto(f, plane, next.width, next.height)
		}
	}
	addPhotoRows(f, 0, next.width, next.height)

	at := photoBaseEnd
	for step := photoBase + 1; step <= size; step++ {
		if step > photoBase+1 {
			enlargePhoto(f, 0, largest.width, largest.height)
		}
		r.Seek(at)
		var tables [3]*bitio.VLC
		for i := range tables {
			var err error
			if tables[i], err = readPhotoTable(&r); err != nil {
				return err
			}
		}
		at = (r.Position() + photoSector - 1) &^ (photoSector/2 - 1)
		used, ok := addPhotoDifferences(f, data[min(at, len(data)):], &tables, photoSizes[step].height, f.Width>>(size-step))
		if !ok {
			return picture.Invalid("difference image")
		}
		at = (at + used + 12*photoSector + photoSector - 1) &^ (photoSector - 1)
	}
	return nil
}

// widenPhoto doubles the number of pixels in a row. If the two rows start at the same position, a pixel gets the wrong value. FFmpeg
// has the same result.
//
// Parameters:
//   - dst: the destination.
//   - src: the pixels, half as many.
func widenPhoto(dst, src []byte) {
	last := len(src) - 1
	dst[2*last], dst[2*last+1] = src[last], src[last]
	for x := last - 1; x >= 0; x-- {
		dst[2*x] = src[x]
		dst[2*x+1] = byte((int(src[x]) + int(src[x+1]) + 1) >> 1)
	}
}

// addPhotoRows calculates each second row of a plane from the rows above and below it.
//
// Parameters:
//   - f: the picture.
//   - plane: the number of the plane.
//   - width, height: the size of the image in the plane.
func addPhotoRows(f *avutil.Frame, plane, width, height int) {
	for y := 0; y < height; y += 2 {
		above, dst := picture.Row(f, plane, y)[:width], picture.Row(f, plane, y+1)[:width]
		below := above
		if y+2 < height {
			below = picture.Row(f, plane, y+2)[:width]
		}
		x := 0
		for ; x < width-2; x += 2 {
			sum := int(above[x]) + int(below[x])
			dst[x] = byte((sum + 1) >> 1)
			dst[x+1] = byte((sum + int(above[x+2]) + int(below[x+2]) + 2) >> 2)
		}
		dst[x] = byte((int(above[x]) + int(below[x]) + 1) >> 1)
		dst[x+1] = dst[x]
	}
}

// enlargePhoto doubles the width and the height of the image in a plane.
//
// Parameters:
//   - f: the picture.
//   - plane: the number of the plane.
//   - width, height: the new size of the image.
func enlargePhoto(f *avutil.Frame, plane, width, height int) {
	for y := height/2 - 1; y >= 0; y-- {
		widenPhoto(picture.Row(f, plane, 2*y)[:width], picture.Row(f, plane, y)[:width/2])
	}
	addPhotoRows(f, plane, width, height)
}

// readPhotoTable reads a table of codes.
//
// Parameters:
//   - r: the file.
func readPhotoTable(r *bitio.Bytes) (*bitio.VLC, error) {
	count := int(r.Byte()) + 1
	if r.Left() < count*4 {
		return nil, picture.Invalid("size of a table")
	}
	codes := make([]bitio.Code, count)
	for i := range codes {
		size := int(r.Byte()) + 1
		if size > 16 {
			return nil, picture.Invalid("size of a code")
		}
		codes[i] = bitio.Code{Length: size, Bits: uint32(r.Big16()) >> (16 - size), Symbol: int32(int8(r.Byte()))}
	}
	table, err := bitio.NewVLC(12, codes)
	if err != nil {
		return nil, picture.Invalid("table of codes")
	}
	return table, nil
}

// addPhotoDifferences adds the differences to the picture. It returns the number of bytes that it used. The result ok is false if the
// data is damaged.
//
// Parameters:
//   - f: the picture.
//   - data: the differences.
//   - tables: the codes for each plane.
//   - height: the number of rows in the image.
//   - width: the number of pixels in a row.
func addPhotoDifferences(f *avutil.Frame, data []byte, tables *[3]*bitio.VLC, height, width int) (used int, ok bool) {
	const (
		ones    = 0xFFF    // The first bits of the mark before a row.
		mark    = 0xFFFFFE // The mark.
		invalid = 1        // The code of a plane that does not exist.
	)
	r := bitio.NewReader(data)
	for {
		for r.Left() > 0 && r.Peek(12) != ones {
			r.Skip(8)
		}
		for r.Peek(24) != mark {
			if r.Left() <= 0 {
				return 0, false
			}
			r.Skip(1)
		}
		r.Skip(24)
		position := r.Bits(16) // Two bits for the plane, 13 bits for the row and one more bit.
		plane, y := int(position>>14), int(position>>1&0x1FFF)
		if y >= height {
			// FFmpeg does not use up this number.
			return (r.Position() - 16 + 7) / 8, true
		}
		if plane == invalid {
			return 0, false
		}
		half := 0 // The other planes have half the size.
		if plane > 0 {
			plane, half = plane-1, 1
		}
		row, table := picture.Row(f, plane, y>>half)[:width>>half], tables[plane]
		for x, v := range row {
			difference, size := table.Find(r.Window())
			if r.Left() <= 0 || size == 0 {
				return 0, false
			}
			r.Skip(size)
			row[x] = byte(min(max(int(v)+int(difference), 0), 255))
		}
	}
}
