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

// Package still decodes and encodes the picture files of many programs, computers and devices. Most of them have a short header and pixels with a
// simple compression.
package still

import "github.com/avsuite-go/ffmpeg/avcodec/picture"

func init() {
	picture.RegisterFunction("alias_pix", "Alias/Wavefront PIX image", readAlias)
	picture.RegisterFunction("bmp", "BMP (Windows and OS/2 bitmap)", readBMP)
	picture.RegisterFunction("brender_pix", "BRender PIX image", readBRender)
	picture.RegisterFunction("hdr", "HDR (Radiance RGBE format) image", readHDR)
	picture.RegisterFunction("msp2", "Microsoft Paint (MSP) version 2", readMSP)
	picture.RegisterFunction("pcx", "PC Paintbrush PCX image", readPCX)
	picture.RegisterFunction("pgx", "PGX (JPEG2000 Test Format)", readPGX)
	picture.RegisterFunction("pictor", "Pictor/PC Paint", readPictor)
	picture.RegisterFunction("psd", "Photoshop PSD file", readPSD)
	picture.RegisterFunction("ptx", "V.Flash PTX image", readPTX)
	picture.RegisterFunction("qdraw", "Apple QuickDraw", readPICT)
	picture.RegisterFunction("qoi", "QOI (Quite OK Image format) image", readQOI)
	picture.RegisterFunction("sgi", "SGI image", readSGI)
	picture.RegisterFunction("sunrast", "Sun Rasterfile image", readSun)
	picture.RegisterFunction("targa", "Truevision Targa image", readTarga)
	picture.RegisterFunction("txd", "Renderware TXD (TeXture Dictionary) image", readTXD)
	picture.RegisterFunction("wbmp", "WBMP (Wireless Application Protocol Bitmap) image", readWBMP)
	picture.RegisterFunction("xbm", "XBM (X BitMap) image", readXBM)
	picture.RegisterFunction("xwd", "XWD (X Window Dump) image", readXWD)
}
