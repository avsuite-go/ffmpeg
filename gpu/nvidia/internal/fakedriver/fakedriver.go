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

// Package fakedriver replaces the NVIDIA driver in tests, on computers without a graphics card. Only tests import it.
//
// The memory of the card is a part of the memory of the program, and the decoder is the usual decoder of the port. The
// package finds addresses that are not correct, calls without an active context, and resources that stay open.
package fakedriver

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/driver"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/fakedriver/ptx"
)

// alignment is the alignment of the rows in the memory of the card.
const alignment = 256

// Card is a graphics card for tests. It implements [driver.CUDA], [driver.Compute], [driver.Video] and [driver.Encoding].
type Card struct {
	// Unsupported makes the card refuse all streams.
	Unsupported bool
	// Decoded is the number of pictures that the decoder made.
	Decoded int
	// Features replaces the properties of the encoder.
	Features map[driver.Feature]int
	// Settings has the settings of the last encoder.
	Settings *driver.EncodeSettings
	// Pictures has all pictures that the encoders got.
	Pictures []*Picture

	lock     sync.Mutex
	active   int // The number of calls of Do that did not return.
	contexts int
	next     uint64
	memory   map[driver.Pointer][]byte
	parsers  map[driver.Parser]*parser
	decoders map[driver.Decoder]*decoder
	mapped   int
	sessions int
	modules  map[driver.Module]map[string]*ptx.Program
	programs map[driver.Function]*ptx.Program
	textures map[driver.Texture]*texture

	encoderLeaks int // The number of resources of encoders that were open when the encoder closed.
}

// Install makes a card and replaces the driver with it.
func Install() *Card {
	c := &Card{next: 1 << 20, memory: map[driver.Pointer][]byte{}, parsers: map[driver.Parser]*parser{}, decoders: map[driver.Decoder]*decoder{},
		modules: map[driver.Module]map[string]*ptx.Program{}, programs: map[driver.Function]*ptx.Program{}, textures: map[driver.Texture]*texture{}}
	driver.Load = func() (*driver.Libraries, error) {
		return &driver.Libraries{CUDA: c, Compute: c, Video: c, Encoding: func() (driver.Encoding, error) { return c, nil }}, nil
	}
	return c
}

// Leaks returns an error if a resource of the card is still open.
func (c *Card) Leaks() error {
	c.lock.Lock()
	defer c.lock.Unlock()
	if c.contexts != 0 || len(c.memory) != 0 || len(c.parsers) != 0 || len(c.decoders) != 0 || c.mapped != 0 ||
		c.sessions != 0 || c.encoderLeaks != 0 || len(c.modules) != 0 || len(c.textures) != 0 {
		return fmt.Errorf("resources in use: %d contexts, %d blocks of memory, %d parsers, %d decoders, %d mapped pictures, %d encoders with %d resources, %d modules, %d textures",
			c.contexts, len(c.memory), len(c.parsers), len(c.decoders), c.mapped, c.sessions, c.encoderLeaks, len(c.modules), len(c.textures))
	}
	return nil
}

// enter locks the card for one function. The caller must call unlock. The error tells that no context is active.
func (c *Card) enter() error {
	c.lock.Lock()
	if c.active == 0 {
		return errors.New("no context is active")
	}
	return nil
}

// Open implements [driver.CUDA].
func (c *Card) Open(index int) (driver.Hardware, error) {
	if index != 0 {
		return 0, &driver.Error{Function: "cuDeviceGet", Status: 101, Description: "invalid device ordinal"}
	}
	return 0, nil
}

// TextureAlignment implements [driver.CUDA].
func (c *Card) TextureAlignment(driver.Hardware) (int, error) { return alignment, nil }

// NewContext implements [driver.CUDA].
func (c *Card) NewContext(driver.Hardware) (driver.Context, error) {
	c.lock.Lock()
	defer c.lock.Unlock()
	c.contexts++
	return 1, nil
}

// DeleteContext implements [driver.CUDA].
func (c *Card) DeleteContext(driver.Context) error {
	c.lock.Lock()
	defer c.lock.Unlock()
	c.contexts--
	return nil
}

// Do implements [driver.CUDA].
func (c *Card) Do(_ driver.Context, work func() error) error {
	count := func(change int) {
		c.lock.Lock()
		defer c.lock.Unlock()
		c.active += change
	}
	count(1)
	defer count(-1)
	return work()
}

// Allocate implements [driver.CUDA].
func (c *Card) Allocate(size int) (driver.Pointer, error) {
	err := c.enter()
	defer c.lock.Unlock()
	if err != nil {
		return 0, err
	}
	return c.allocate(make([]byte, size)), nil
}

// allocate gives an address to memory. There is a gap after each block, so that an incorrect address is not in a block.
//
// Parameters:
//   - block: the memory.
func (c *Card) allocate(block []byte) driver.Pointer {
	p := driver.Pointer(c.next)
	c.next += uint64(len(block)+2*alignment-1) / alignment * alignment
	c.memory[p] = block
	return p
}

// Free implements [driver.CUDA].
func (c *Card) Free(p driver.Pointer) error {
	err := c.enter()
	defer c.lock.Unlock()
	if _, found := c.memory[p]; !found && err == nil {
		err = fmt.Errorf("the address %#x is not the start of a block", p)
	}
	delete(c.memory, p)
	return err
}

// bytes returns the memory from the first row of a plane to the end of the last row.
//
// Parameters:
//   - p: the plane.
//   - width, height: the size of the copy.
func (c *Card) bytes(p *driver.Plane, width, height uint64) ([]byte, error) {
	start, size := p.Y*p.Pitch+p.X, p.Pitch*(height-1)+width
	if p.Pitch < width {
		return nil, fmt.Errorf("a pitch of %d for rows of %d bytes", p.Pitch, width)
	}
	if p.Type == driver.HostMemory {
		return unsafe.Slice((*byte)(p.Host), start+size)[start:], nil
	}
	return c.Memory(uint64(p.Device)+start, int(size))
}

// Memory implements [ptx.Machine].
func (c *Card) Memory(address uint64, size int) ([]byte, error) {
	for first, block := range c.memory {
		if start := address - uint64(first); address >= uint64(first) && start+uint64(size) <= uint64(len(block)) {
			return block[start:][:size], nil
		}
	}
	return nil, fmt.Errorf("the %d bytes after the address %#x are not in a block of memory", size, address)
}

// StartCopy implements [driver.CUDA].
func (c *Card) StartCopy(d *driver.Copy) error {
	err := c.enter()
	defer c.lock.Unlock()
	if err != nil {
		return err
	}
	src, err := c.bytes(&d.Source, d.Width, d.Height)
	if err != nil {
		return err
	}
	dst, err := c.bytes(&d.Destination, d.Width, d.Height)
	if err != nil {
		return err
	}
	avutil.CopyRows(dst, src, int(d.Destination.Pitch), int(d.Source.Pitch), int(d.Width), int(d.Height))
	return nil
}

// Wait implements [driver.CUDA].
func (c *Card) Wait() error {
	defer c.lock.Unlock()
	return c.enter()
}

// Query implements [driver.Video].
func (c *Card) Query(limits *driver.Capabilities) error {
	err := c.enter()
	defer c.lock.Unlock()
	if !c.Unsupported && limits.Chroma == driver.Chroma420 && limits.Depth <= 2 {
		limits.Supported = 1
		limits.MinWidth, limits.MinHeight, limits.MaxWidth, limits.MaxHeight, limits.MaxBlocks = 16, 16, 4096, 4096, 65536
	}
	return err
}

// decoder is a decoder on the card.
type decoder struct {
	settings driver.DecoderSettings
	surfaces []*avutil.Frame // The pictures in the usual memory.
}

// NewDecoder implements [driver.Video].
func (c *Card) NewDecoder(s *driver.DecoderSettings) (driver.Decoder, error) {
	err := c.enter()
	defer c.lock.Unlock()
	if err != nil {
		return 0, err
	}
	c.next += alignment
	d := driver.Decoder(c.next)
	c.decoders[d] = &decoder{*s, make([]*avutil.Frame, s.Surfaces)}
	return d, nil
}

// DeleteDecoder implements [driver.Video].
func (c *Card) DeleteDecoder(d driver.Decoder) error {
	err := c.enter()
	defer c.lock.Unlock()
	for _, s := range c.decoders[d].surfaces {
		if s != nil {
			s.Release()
		}
	}
	delete(c.decoders, d)
	return err
}

// picture is a picture from the parser. The first field is the part that the driver gives to a program.
type picture struct {
	driver.Picture
	frame *avutil.Frame
}

// Decode implements [driver.Video].
func (c *Card) Decode(d driver.Decoder, p *driver.Picture) error {
	err := c.enter()
	defer c.lock.Unlock()
	if err != nil {
		return err
	}
	surface := &c.decoders[d].surfaces[p.Index]
	if *surface != nil {
		(*surface).Release()
	}
	*surface = (*picture)(unsafe.Pointer(p)).frame.Share()
	c.Decoded++
	return nil
}

// Map implements [driver.Video]. It makes the format NV12 or P010, and supports the option for a part of the picture.
func (c *Card) Map(d driver.Decoder, index int, _ *driver.Processing) (driver.Pointer, int, error) {
	err := c.enter()
	defer c.lock.Unlock()
	if err != nil {
		return 0, 0, err
	}
	s, frame := &c.decoders[d].settings, c.decoders[d].surfaces[index]
	size := frame.PixelFormat.Descriptor().Component[0].Step
	width, height := int(s.TargetWidth), int(s.TargetHeight)
	pitch := (width*size + alignment - 1) / alignment * alignment
	block := make([]byte, pitch*height*3/2)

	// put copies one sample, and moves the bits of a format with 10 bits to the high end.
	put := func(to int, plane, x, y int) {
		from := frame.Data[plane][y*frame.Linesize[plane]+x*size:]
		if size == 1 {
			block[to] = from[0]
			return
		}
		v := (int(from[0]) | int(from[1])<<8) << 6
		block[to], block[to+1] = byte(v), byte(v>>8)
	}
	left, top := int(s.Display.Left), int(s.Display.Top)
	for y := range height {
		for x := range width {
			put(y*pitch+x*size, 0, x+left, y+top)
			if x%2 == 0 && y%2 == 0 {
				row := (height + y/2) * pitch
				put(row+x*size, 1, (x+left)/2, (y+top)/2)
				put(row+(x+1)*size, 2, (x+left)/2, (y+top)/2)
			}
		}
	}
	c.mapped++
	return c.allocate(block), pitch, nil
}

// Unmap implements [driver.Video].
func (c *Card) Unmap(_ driver.Decoder, address driver.Pointer) error {
	err := c.enter()
	defer c.lock.Unlock()
	delete(c.memory, address)
	c.mapped--
	return err
}

// parser is a parser of the card. It uses a decoder of the port.
type parser struct {
	avcodec.Decoder
	events   driver.ParserEvents
	codec    driver.Codec
	width    int
	height   int
	surfaces int
	next     int
}

// NewParser implements [driver.Video].
func (c *Card) NewParser(codec driver.Codec, _ int, header []byte, events driver.ParserEvents) (driver.Parser, error) {
	id := map[driver.Codec]avcodec.ID{
		driver.MPEG1: avcodec.MPEG1Video, driver.MPEG2: avcodec.MPEG2Video, driver.MPEG4: avcodec.MPEG4,
		driver.H264: avcodec.H264, driver.HEVC: avcodec.HEVC, driver.JPEG: avcodec.MJPEG,
	}[codec]
	descriptor, err := avcodec.FindDecoder(id)
	if err != nil {
		return 0, err
	}
	stream := &avcodec.Parameters{Type: avcodec.Video, ID: id, Extradata: header}
	usual, err := avcodec.OpenDecoder(descriptor, stream, avutil.Rational{Num: 1, Den: 10_000_000}, avutil.NewOptions(nil))
	if err != nil {
		return 0, err
	}
	err = c.enter()
	defer c.lock.Unlock()
	c.next += alignment
	p := driver.Parser(c.next)
	c.parsers[p] = &parser{Decoder: usual, events: events, codec: codec}
	return p, err
}

// Parse implements [driver.Video].
func (c *Card) Parse(key driver.Parser, data []byte, flags driver.PacketFlags, time int64) error {
	err := c.enter()
	p := c.parsers[key]
	c.lock.Unlock()
	if err != nil {
		return err
	}
	if flags&driver.EndOfStream != 0 {
		return p.Decode(nil, p.show)
	}
	packet := &avcodec.Packet{PTS: avutil.NoTimestamp, DTS: avutil.NoTimestamp, Data: data}
	if flags&driver.HasTime != 0 {
		packet.PTS = time
	}
	p.Decode(packet, p.show) // The driver does not return an error for a damaged stream.
	return nil
}

// show gives a frame to the program.
//
// Parameters:
//   - frame: the frame.
func (p *parser) show(frame *avutil.Frame) error {
	if frame.Width != p.width || frame.Height != p.height {
		p.width, p.height = frame.Width, frame.Height
		depth := uint8(frame.PixelFormat.Descriptor().Component[0].Depth - 8)
		progressive := uint8(1)
		if frame.Interlaced {
			progressive = 0
		}
		p.surfaces = p.events.Start(&driver.VideoFormat{
			Codec: p.codec, Chroma: driver.Chroma420, LumaDepth: depth, ChromaDepth: depth, Progressive: progressive, MinSurfaces: 2,
			CodedWidth: uint32(p.width+15) &^ 15, CodedHeight: uint32(p.height+15) &^ 15,
			Display: driver.Rectangle[int32]{Right: int32(p.width), Bottom: int32(p.height)},
			AspectX: int32(p.width), AspectY: int32(p.height),
		})
	}
	if p.surfaces == 0 {
		return nil
	}
	p.next = (p.next + 1) % p.surfaces
	decoded := &picture{frame: frame}
	decoded.Index = int32(p.next)
	if frame.Key {
		decoded.Intra = 1
	}
	if p.events.Decode(&decoded.Picture) {
		p.events.Show(&driver.Shown{Index: decoded.Index, Time: max(frame.PTS, 0), Progressive: 1})
	}
	return nil
}

// DeleteParser implements [driver.Video].
func (c *Card) DeleteParser(p driver.Parser) error {
	err := c.enter()
	defer c.lock.Unlock()
	delete(c.parsers, p)
	return err
}
