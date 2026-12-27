// Simulated encoder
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

package fakedriver

import (
	"errors"
	"fmt"
	"slices"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/driver"
)

// Message is a message for the stream.
type Message struct {
	Type uint32
	Data string
}

// Picture is a picture that the encoder got.
type Picture struct {
	driver.Source
	Messages  []Message
	Mastering driver.Mastering
	Light     driver.LightLevel
	pixels    []byte
}

// layout describes the rows of a picture. The encoder reads each plane from the end of the one before.
type layout struct {
	pixels      avutil.PixelFormat
	halfStrides bool // The rows of the second plane and of the third plane have half of the pitch.
}

var layoutsOfInputs = map[driver.SurfaceFormat]layout{
	driver.SurfaceNV12: {pixels: avutil.PixelFormatNV12}, driver.SurfaceYV12: {pixels: avutil.PixelFormatYUV420P, halfStrides: true},
	driver.SurfaceNV16: {pixels: avutil.PixelFormatNV16}, driver.SurfaceP210: {pixels: avutil.PixelFormatP210LE},
	driver.SurfaceP010: {pixels: avutil.PixelFormatP010LE}, driver.Surface444: {pixels: avutil.PixelFormatYUV444P},
	driver.Surface444P10: {pixels: avutil.PixelFormatYUV444P16LE}, driver.SurfaceARGB: {pixels: avutil.PixelFormatBGRA},
	driver.SurfaceABGR: {pixels: avutil.PixelFormatRGBA}, driver.SurfaceARGB10: {pixels: avutil.PixelFormatX2RGB10LE},
	driver.SurfaceABGR10: {pixels: avutil.PixelFormatX2BGR10LE},
}

// input is a picture in the memory of the encoder, or a registered picture in the memory of the card.
type input struct {
	memory        []byte
	pitch         int
	width, height int
	format        driver.SurfaceFormat
	isMapped      bool
}

// session is a simulated encoder. A coded picture contains the pixels of the picture without a change, in the order of the
// planes of the pixel format. It implements [driver.Session].
type session struct {
	card          *Card
	settings      *driver.EncodeSettings
	inputs        map[driver.Input]*input
	registrations map[driver.Registration]*input
	outputs       map[driver.Output]*coded
	order         []driver.Output // The outputs for the next coded pictures.
	waiting       []*Picture      // The pictures before the next P-picture.
	started, open bool
}

// coded is a coded picture.
type coded struct {
	driver.Coded
	data []byte
}

// OpenSession implements [driver.Encoding].
func (c *Card) OpenSession(driver.Context) (driver.Session, error) {
	err := c.enter()
	defer c.lock.Unlock()
	c.sessions++
	return &session{card: c, inputs: map[driver.Input]*input{}, registrations: map[driver.Registration]*input{},
		outputs: map[driver.Output]*coded{}, open: true}, err
}

// enter locks the card for one function of a started encoder. The caller must unlock it.
func (s *session) enter() error {
	err := s.card.enter()
	if s.settings == nil || !s.open {
		return errors.Join(err, errors.New("the encoder did not start"))
	}
	return err
}

// key returns a new number for a resource.
func (s *session) key() uintptr {
	s.card.next += alignment
	return uintptr(s.card.next)
}

// Codecs implements [driver.Session].
func (s *session) Codecs() ([]driver.GUID, error) {
	return []driver.GUID{driver.EncodeH264, driver.EncodeHEVC, driver.EncodeAV1}, nil
}

// Feature implements [driver.Session].
func (s *session) Feature(_ driver.GUID, f driver.Feature) int {
	if value, found := s.card.Features[f]; found {
		return value
	}
	switch f {
	case driver.MaxWidth, driver.MaxHeight:
		return 4096
	case driver.MaxBFrames:
		return 4
	case driver.SupportsBReferences, driver.MaxLookaheadLevel:
		return 3
	}
	return 1
}

// Preset implements [driver.Session].
func (s *session) Preset(_, preset driver.GUID, t driver.Tuning) (*driver.EncodeConfig, error) {
	c := &driver.EncodeConfig{GOPLength: 250, Interval: 1}
	c.Rate.Mode, c.Rate.Average = driver.RateVariable, 1_000_000
	if preset == driver.Presets[6] {
		c.Interval = 4
		c.Rate.Flags, c.Rate.LookaheadDepth = driver.RateLookahead, 8
	}
	return c, nil
}

// Start implements [driver.Session].
func (s *session) Start(settings *driver.EncodeSettings) error {
	defer s.card.lock.Unlock()
	if err := s.card.enter(); err != nil {
		return err
	}
	s.settings, s.card.Settings = settings, settings
	return nil
}

// Header implements [driver.Session].
func (s *session) Header() ([]byte, error) {
	defer s.card.lock.Unlock()
	return []byte("header"), s.enter()
}

// NewInput implements [driver.Session].
func (s *session) NewInput(width, height int, f driver.SurfaceFormat) (driver.Input, error) {
	defer s.card.lock.Unlock()
	if err := s.enter(); err != nil {
		return 0, err
	}
	i := &input{width: width, height: height, format: f}
	widths, err := avutil.ImageLinesizes(layoutsOfInputs[f].pixels, width)
	if err != nil {
		return 0, err
	}
	i.pitch = (widths[0] + 2*alignment - 1) / alignment * alignment
	_, _, size := i.planes()
	i.memory = make([]byte, size)
	key := driver.Input(s.key())
	s.inputs[key] = i
	return key, nil
}

// planes returns the size of each plane in the memory of a picture, the strides, and the total number of bytes.
func (i *input) planes() (sizes, strides [4]int, total int) {
	l := layoutsOfInputs[i.format]
	strides = [4]int{i.pitch, i.pitch, i.pitch, i.pitch}
	if l.halfStrides {
		strides[1], strides[2] = i.pitch/2, i.pitch/2
	}
	sizes = avutil.ImagePlaneSizes(l.pixels, i.height, strides)
	for _, size := range sizes {
		total += size
	}
	return sizes, strides, total
}

// Write implements [driver.Session].
func (s *session) Write(key driver.Input, fill func(data unsafe.Pointer, pitch int) error) error {
	err := s.enter()
	i := s.inputs[key]
	s.card.lock.Unlock()
	if err != nil {
		return err
	}
	return fill(unsafe.Pointer(&i.memory[0]), i.pitch)
}

// FreeInput implements [driver.Session].
func (s *session) FreeInput(i driver.Input) error { return remove(s, s.inputs, i) }

// remove deletes a resource.
//
// Parameters:
//   - s: the session.
//   - resources: the resources of one type.
//   - key: the resource.
func remove[K comparable, V any](s *session, resources map[K]V, key K) error {
	defer s.card.lock.Unlock()
	if err := s.enter(); err != nil {
		return err
	}
	if _, found := resources[key]; !found {
		return fmt.Errorf("the resource %v does not exist", key)
	}
	delete(resources, key)
	return nil
}

// Register implements [driver.Session].
func (s *session) Register(address driver.Pointer, width, height, pitch int, f driver.SurfaceFormat) (driver.Registration, error) {
	defer s.card.lock.Unlock()
	if err := s.enter(); err != nil {
		return 0, err
	}
	i := &input{pitch: pitch, width: width, height: height, format: f}
	_, _, size := i.planes()
	var err error
	i.memory, err = s.card.bytes(&driver.Plane{Type: driver.DeviceMemory, Device: address, Pitch: uint64(size)}, uint64(size), 1)
	key := driver.Registration(s.key())
	s.registrations[key] = i
	return key, err
}

// Unregister implements [driver.Session].
func (s *session) Unregister(r driver.Registration) error { return remove(s, s.registrations, r) }

// MapInput implements [driver.Session].
func (s *session) MapInput(r driver.Registration) (driver.Input, driver.SurfaceFormat, error) {
	defer s.card.lock.Unlock()
	if err := s.enter(); err != nil {
		return 0, 0, err
	}
	i := s.registrations[r]
	if i == nil || i.isMapped {
		return 0, 0, errors.New("the picture is not registered, or it is mapped")
	}
	i.isMapped = true
	key := driver.Input(s.key())
	s.inputs[key] = i
	return key, i.format, nil
}

// UnmapInput implements [driver.Session].
func (s *session) UnmapInput(key driver.Input) error {
	if i := s.inputs[key]; i != nil {
		i.isMapped = false
	}
	return remove(s, s.inputs, key)
}

// NewOutput implements [driver.Session].
func (s *session) NewOutput() (driver.Output, error) {
	defer s.card.lock.Unlock()
	if err := s.enter(); err != nil {
		return 0, err
	}
	key := driver.Output(s.key())
	s.outputs[key] = &coded{}
	return key, nil
}

// FreeOutput implements [driver.Session].
func (s *session) FreeOutput(o driver.Output) error { return remove(s, s.outputs, o) }

// Encode implements [driver.Session].
func (s *session) Encode(source *driver.Source) (ready bool, err error) {
	defer s.card.lock.Unlock()
	if err := s.enter(); err != nil {
		return false, err
	}
	if source.Flags&driver.SourceEnd != 0 {
		s.finishGroup()
		return true, nil
	}
	i := s.inputs[source.Input]
	if i == nil || s.outputs[source.Output] == nil || int(source.Pitch) != i.pitch || source.Format != i.format {
		return false, errors.New("the description of the picture is not correct")
	}
	p := &Picture{Source: *source, pixels: i.visible()}
	p.readMetadata(s.settings.Codec)
	s.card.Pictures = append(s.card.Pictures, p)
	s.order = append(s.order, source.Output)
	s.waiting = append(s.waiting, p)
	isKey := !s.started || source.Flags&driver.SourceForceKey != 0
	s.started = true
	if !isKey && len(s.waiting) < int(s.settings.Config.Interval) {
		return false, nil
	}
	if isKey {
		s.waiting = s.waiting[:len(s.waiting)-1]
		s.finishGroup()
		s.write(p, driver.CodedKey)
		return true, nil
	}
	s.finishGroup()
	return true, nil
}

// finishGroup codes all pictures that wait. The last one is a P-picture, and the other ones are B-pictures. The P-picture is
// the first one in the stream. But an AV1 encoder puts it in one packet with the first B-picture, and shows it later. Thus the
// packets have the order of the times.
func (s *session) finishGroup() {
	if last := len(s.waiting) - 1; last >= 0 {
		inOrder := s.settings.Codec == driver.EncodeAV1
		if !inOrder {
			s.write(s.waiting[last], driver.CodedP)
		}
		for _, p := range s.waiting[:last] {
			s.write(p, driver.CodedB)
		}
		if inOrder {
			s.write(s.waiting[last], driver.CodedP)
		}
	}
	s.waiting = nil
}

// write puts a coded picture in the next output.
//
// Parameters:
//   - p: the picture.
//   - t: the type of the picture.
func (s *session) write(p *Picture, t driver.CodedType) {
	o := s.outputs[s.order[0]]
	s.order = s.order[1:]
	*o = coded{Coded: driver.Coded{Time: p.Time, Tag: p.Tag, Type: t, Quantizer: 20}, data: p.pixels}
}

// visible returns the pixels of a picture without the bytes between the rows.
func (i *input) visible() (pixels []byte) {
	l := layoutsOfInputs[i.format]
	widths, _ := avutil.ImageLinesizes(l.pixels, i.width)
	sizes, strides, _ := i.planes()
	var planes [4][]byte
	offset := 0
	for plane, size := range sizes {
		for start := offset; start < offset+size; start += strides[plane] {
			planes[plane] = append(planes[plane], i.memory[start:][:widths[plane]]...)
		}
		offset += size
	}
	if l.pixels == avutil.PixelFormatYUV420P {
		planes[1], planes[2] = planes[2], planes[1] // The plane V is before the plane U in the memory.
	}
	return slices.Concat(planes[:]...)
}

// readMetadata copies the data that the description contains as addresses.
//
// Parameters:
//   - codec: the codec.
func (p *Picture) readMetadata(codec driver.GUID) {
	// The addresses are in pinned memory. The conversion through a pointer tells this to the vet tool.
	at := func(address *uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(address)) }
	var messages, mastering, light *uintptr
	var count uint32
	switch codec {
	case driver.EncodeH264:
		s := p.H264()
		messages, count = &s.Messages, s.MessageCount
	case driver.EncodeHEVC:
		s := p.HEVC()
		messages, count, mastering, light = &s.Messages, s.MessageCount, &s.Mastering, &s.LightLevel
	default:
		s := p.AV1()
		messages, count, mastering, light = &s.Messages, s.MessageCount, &s.Mastering, &s.LightLevel
	}
	for _, m := range unsafe.Slice((*driver.Message)(at(messages)), count) {
		p.Messages = append(p.Messages, Message{m.Type, string(unsafe.Slice((*byte)(m.Data), m.Size))})
	}
	if mastering != nil && *mastering != 0 {
		p.Mastering = *(*driver.Mastering)(at(mastering))
	}
	if light != nil && *light != 0 {
		p.Light = *(*driver.LightLevel)(at(light))
	}
}

// Read implements [driver.Session].
func (s *session) Read(o driver.Output, receive func(c *driver.Coded, data []byte) error) error {
	err := s.enter()
	c := s.outputs[o]
	s.card.lock.Unlock()
	if err != nil {
		return err
	}
	if c == nil || c.data == nil {
		return errors.New("the output has no picture")
	}
	data := c.data
	c.data = nil
	return receive(&c.Coded, data)
}

// Close implements [driver.Session].
func (s *session) Close() error {
	defer s.card.lock.Unlock()
	err := s.card.enter()
	s.open = false
	s.card.sessions--
	s.card.encoderLeaks += len(s.inputs) + len(s.outputs) + len(s.registrations)
	return err
}
