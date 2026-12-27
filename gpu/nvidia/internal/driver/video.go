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

package driver

import "unsafe"

// Codec is the type cudaVideoCodec of the driver.
type Codec int32

// These are the values of [Codec].
const (
	MPEG1 Codec = 0
	MPEG2 Codec = 1
	MPEG4 Codec = 2
	VC1   Codec = 3
	H264  Codec = 4
	JPEG  Codec = 5
	HEVC  Codec = 8
	VP8   Codec = 9
	VP9   Codec = 10
	AV1   Codec = 11
)

// Chroma is the type cudaVideoChromaFormat of the driver.
type Chroma int32

// These are the values of [Chroma].
const (
	Monochrome Chroma = iota
	Chroma420
	Chroma422
	Chroma444
)

// Layout is the arrangement of the pixels in a decoded picture. It is cudaVideoSurfaceFormat in the driver.
type Layout int32

// These are the values of [Layout]. The number is the bits of a value, and formats with 10 or 12 bits use the high bits.
const (
	Layout420With8 Layout = iota
	Layout420With16
	Layout444With8
	Layout444With16
	Layout422With8
	Layout422With16
)

// Deinterlace is the method to make full pictures from fields. It is cudaVideoDeinterlaceMode in the driver.
type Deinterlace int32

// These are the values of [Deinterlace].
const (
	Weave    Deinterlace = iota // Keep the two fields in one picture.
	Bob                         // Make a picture from each field.
	Adaptive                    // The same as Bob, but use the other fields where nothing moves.
)

// long is the type "unsigned long" of Microsoft compilers. On other systems, it has 64 bits.
type long = uint32

// Rectangle is a part of a picture. The right and the bottom are not in it.
type Rectangle[T int16 | int32] struct{ Left, Top, Right, Bottom T }

// VideoFormat describes a stream. It is CUVIDEOFORMAT in the driver.
type VideoFormat struct {
	Codec                          Codec
	RateNumerator, RateDenominator uint32 // They are zero if the frame rate is not known.
	Progressive                    uint8  // Zero if the stream can have fields.
	LumaDepth, ChromaDepth         uint8  // The number of bits minus 8.
	MinSurfaces                    uint8  // The smallest number of pictures that the decoder needs.
	CodedWidth, CodedHeight        uint32
	Display                        Rectangle[int32]
	Chroma                         Chroma
	BitRate                        uint32
	AspectX, AspectY               int32 // The shape of the picture on the display.
	Signal                         uint8 // Refer to FullRange.
	Primaries, Transfer, Matrix    uint8 // The codes of ITU-T H.273.
	headerSize                     uint32
}

// FullRange tells if the values of the pixels use the full range.
func (f *VideoFormat) FullRange() bool { return f.Signal&(1<<3) != 0 }

// Picture contains the headers and the data of a picture for the decoder. The parser makes it, and a program uses only
// these first fields. It is CUVIDPICPARAMS in the driver.
type Picture struct {
	widthBlocks, heightBlocks       int32
	Index                           int32 // The number of the surface for the picture.
	field, bottomField, secondField int32
	dataSize                        uint32
	data                            uintptr
	sliceCount                      uint32
	sliceOffsets                    uintptr
	reference                       int32
	Intra                           int32 // It is not zero if the picture does not use other pictures.
}

// Shown describes a picture that is ready for the display. It is CUVIDPARSERDISPINFO in the driver.
type Shown struct {
	Index            int32 // The number of the surface.
	Progressive      int32
	TopFieldFirst    int32
	RepeatFirstField int32
	Time             int64 // The time of the packet, in units of 100 nanoseconds.
}

// ParserEvents gets the results of a parser. The parser calls the methods while Parse operates.
type ParserEvents interface {
	// Start occurs before the first picture, and when the format changes. The result is the number of surfaces of the
	// decoder, or zero after an error.
	Start(f *VideoFormat) int
	// Decode occurs for each picture in the order of the stream. The result is false after an error.
	Decode(p *Picture) bool
	// Show occurs for each picture in the order of the display. The result is false after an error.
	Show(s *Shown) bool
}

// Capabilities tells what a card can decode. It is CUVIDDECODECAPS in the driver.
type Capabilities struct {
	Codec     Codec  // The caller sets this field and the next two fields.
	Chroma    Chroma //
	Depth     uint32 // The number of bits minus 8.
	_         [3]uint32
	Supported uint8 // Zero if the card cannot decode the format.
	Engines   uint8
	Layouts   uint16 // One bit for each [Layout].
	MaxWidth  uint32
	MaxHeight uint32
	MaxBlocks uint32 // The largest number of blocks of 16x16 pixels.
	MinWidth  uint16
	MinHeight uint16
	_         [11]uint32
}

// DecoderSettings describes a new decoder. It is CUVIDDECODECREATEINFO in the driver.
type DecoderSettings struct {
	Width, Height             long // The coded size.
	Surfaces                  long // The number of pictures that the decoder can keep.
	Codec                     Codec
	Chroma                    Chroma
	Flags                     long
	Depth                     long // The number of bits minus 8.
	intraOnly                 long
	maxWidth, maxHeight       long
	_                         long
	Display                   Rectangle[int16] // The part of the picture for the output.
	Layout                    Layout
	Deinterlace               Deinterlace
	TargetWidth, TargetHeight long // The size of the output.
	Outputs                   long // The largest number of pictures that a program maps at the same time.
	lock                      uintptr
	Target                    Rectangle[int16] // The part of the output that the picture fills.
	histogram, features       long
	_                         [3]long
}

// UseVideoEngine is the usual value of [DecoderSettings.Flags]. The decoder then uses the special part of the card.
const UseVideoEngine = 4

// Processing tells how to make the output from a decoded picture. It is CUVIDPROCPARAMS in the driver.
type Processing struct {
	Progressive   int32
	SecondField   int32 // Not zero to get the picture from the second field.
	TopFieldFirst int32
	unpaired      int32
	_             [2]uint32
	_             uint64
	_             [2]uint32
	_             uint64
	_             [2]uint32
	stream        uintptr
	_             [46]uint32
	histogram     uintptr
	extension     uintptr
}

// Decoder is a decoder on the card.
type Decoder uintptr

// Parser finds the headers and the pictures in a stream.
type Parser uintptr

// PacketFlags gives properties of a packet for the parser.
type PacketFlags = long

const (
	EndOfStream PacketFlags = 1 // The packet has no data, and the parser shows all pictures.
	HasTime     PacketFlags = 2
)

// Video contains the functions for the decoder on the card. All functions need an active context.
type Video interface {
	// Query sets all fields of the capabilities that the caller did not set.
	Query(c *Capabilities) error

	// NewDecoder makes a decoder. The caller must call DeleteDecoder.
	NewDecoder(s *DecoderSettings) (Decoder, error)
	DeleteDecoder(d Decoder) error
	// Decode starts to decode a picture from the parser.
	Decode(d Decoder, p *Picture) error
	// Map waits for a picture and returns the address of its first plane. The other planes follow. The result pitch is
	// the number of bytes from one row to the next. The caller must call Unmap.
	//
	// Parameters:
	//   - d: the decoder.
	//   - index: the number of the surface.
	//   - how: the changes to the picture.
	Map(d Decoder, index int, how *Processing) (address Pointer, pitch int, err error)
	Unmap(d Decoder, address Pointer) error

	// NewParser makes a parser. The caller must call DeleteParser.
	//
	// Parameters:
	//   - codec: the codec.
	//   - delay: the number of pictures that the parser can keep before it shows them. The decoder is faster if this
	//     number is from 2 to 4.
	//   - header: the headers from the file. It can be empty.
	//   - events: gets the results.
	NewParser(codec Codec, delay int, header []byte, events ParserEvents) (Parser, error)
	// Parse reads one packet.
	//
	// Parameters:
	//   - p: the parser.
	//   - data: the packet.
	//   - flags: the properties of the packet.
	//   - time: the time in units of 100 nanoseconds.
	Parse(p Parser, data []byte, flags PacketFlags, time int64) error
	DeleteParser(p Parser) error
}

// maxHeader is the size of the usual memory for the headers of a stream in extendedFormat.
const maxHeader = 1024

// extendedFormat has the headers of a stream from the file. It is CUVIDEOFORMATEX in the driver.
type extendedFormat struct {
	VideoFormat
	header [maxHeader]byte
}

// parserSettings describes a new parser. It is CUVIDPARSERPARAMS in the driver.
type parserSettings struct {
	codec                   Codec
	surfaces                uint32
	clock                   uint32
	errorThreshold          uint32
	delay                   uint32
	flags                   uint32
	_                       [4]uint32
	user                    uintptr
	start, decode, show     uintptr
	operatingPoint, message uintptr
	_                       [5]uintptr
	format                  *extendedFormat
}

// packet is one packet for the parser. It is CUVIDSOURCEDATAPACKET in the driver.
type packet struct {
	flags PacketFlags
	size  long
	data  unsafe.Pointer
	time  int64
}
