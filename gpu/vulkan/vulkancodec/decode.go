// Decoders that use the video hardware of a graphics card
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

// Ported to Go from libavcodec/vulkan_decode.c in FFmpeg 9.1.

// Package vulkancodec adds decoders that use the video hardware of a graphics card through Vulkan.
//
// The usual decoder of the program reads the headers and controls the references. The card makes the pixels.
package vulkancodec

import (
	"fmt"
	"slices"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/vulkan"

	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
)

// opener makes a decoder with a connection to a graphics card.
type opener func(stream *avcodec.Parameters, options *avutil.Options, c *card) (avcodec.Decoder, error)

func init() {
	register("h264", "H.264", avcodec.H264, openH264)
	register("hevc", "HEVC", avcodec.HEVC, openHEVC)
	register("vp9", "VP9", avcodec.VP9, openVP9)
	register("av1", "AV1", avcodec.AV1, openAV1)
}

// register adds the decoder for a type of video.
//
// Parameters:
//   - name: the first part of the name.
//   - longName: the name for the user.
//   - id: the type of video.
//   - open: makes the decoder.
func register(name, longName string, id avcodec.ID, open opener) {
	avcodec.RegisterAccelerator(&avcodec.DecoderDescriptor{
		Descriptor: avcodec.Descriptor{
			Name: name + "_vulkan", LongName: longName + " (Vulkan)", ID: id, Type: avcodec.Video,
			Devices: []avcodec.DeviceSupport{{Type: vulkan.TypeName, Format: avutil.PixelFormatVULKAN}},
		},
		New: func(stream *avcodec.Parameters, options *avutil.Options) (avcodec.Decoder, error) {
			if stream.Device == nil {
				return nil, avutil.ErrUnsupported
			}
			driver, ok := stream.Device.Driver.(*vulkan.Device)
			if !ok {
				return nil, avutil.ErrUnsupported
			}
			return open(stream, options, &card{device: stream.Device.Retain(), driver: driver})
		},
	})
}

// card is the part of a decoder that is the same for all types of video.
type card struct {
	device     *avutil.Device
	driver     *vulkan.Device
	session    *vulkan.VideoSession
	pool       *avutil.SurfacePool
	slots      map[*vulkan.Image]*slot
	parameters map[any]vk.VideoSessionParametersKHR // The key is the set of parameters in the decoder.
	parts      [][]byte                             // The data of the last picture. It keeps its memory for the next one.
}

// slot is a place in the memory for references.
type slot struct {
	index    int
	fields   fields // The fields that the card has decoded.
	separate bool   // Refer to [vulkan.VideoReference].
}

// fields is a set of fields.
type fields uint8

// These are the fields of a picture. A picture without fields has both.
const (
	topField fields = 1 << iota
	bottomField
	allFields = topField | bottomField
)

// start prepares the card for a stream. It keeps no pictures of the previous stream.
//
// Parameters:
//   - f: the format of the stream.
func (c *card) start(f *vulkan.VideoFormat) (*avutil.SurfacePool, error) {
	c.stop()
	session, err := c.driver.NewVideoSession(f)
	if err != nil {
		return nil, err
	}
	c.session, c.slots, c.parameters = session, map[*vulkan.Image]*slot{}, map[any]vk.VideoSessionParametersKHR{}
	c.pool, err = c.device.NewPool(session.Surfaces, 0)
	return c.pool, err
}

// resize prepares the card for pictures with a different size. The session and its references stay the same if the pictures are
// not too large.
//
// Parameters:
//   - f: the format of the stream. Its size is the largest size that is known.
//   - width, height: the size of the pictures.
func (c *card) resize(f *vulkan.VideoFormat, width, height int) (*avutil.SurfacePool, error) {
	width, height = even(width), even(height)
	f.Width, f.Height = max(even(f.Width), width), max(even(f.Height), height)
	if c.pool == nil || width > c.session.Surfaces.Width || height > c.session.Surfaces.Height {
		if _, err := c.start(f); err != nil {
			return nil, err
		}
	}
	surfaces := c.session.Surfaces
	surfaces.Width, surfaces.Height = width, height
	pool, err := c.device.NewPool(surfaces, 0)
	if err != nil {
		return nil, err
	}
	c.pool.Release()
	c.pool = pool
	return pool, nil
}

// even returns the smallest even number that is not less than a size. The images for planes with half of the samples need it.
//
// Parameters:
//   - size: the size.
func even(size int) int { return (size + 1) &^ 1 }

// stop releases the resources for a stream.
func (c *card) stop() {
	if c.session != nil {
		c.freeParameters()
		c.session.Close()
	}
	c.pool.Release()
	c.session, c.pool = nil, nil
}

// Close implements the method of the interfaces for engines.
func (c *card) Close() {
	c.stop()
	c.device.Release()
}

// maxParameters is the largest number of sets of parameters that the card keeps.
const maxParameters = 64

// useParameters returns the object of the driver for a set of parameters.
//
// Parameters:
//   - key: the set of parameters. A set does not change.
//   - describe: makes the structure for the driver.
func (c *card) useParameters(key any, describe func() unsafe.Pointer) (vk.VideoSessionParametersKHR, error) {
	if p, ok := c.parameters[key]; ok {
		return p, nil
	}
	if len(c.parameters) >= maxParameters {
		c.freeParameters()
	}
	p, err := c.session.NewParameters(describe())
	if err == nil {
		c.parameters[key] = p
	}
	return p, err
}

// freeParameters releases all sets of parameters.
func (c *card) freeParameters() {
	for _, p := range c.parameters {
		c.session.FreeParameters(p)
	}
	clear(c.parameters)
}

// takeSlot returns the place for a new picture. It releases the places of all pictures that are not references.
//
// Parameters:
//   - image: the new picture.
//   - references: the references. If there is not sufficient memory, the last references lose their places.
func (c *card) takeSlot(image *vulkan.Image, references []*vulkan.Image) *slot {
	keep := map[*vulkan.Image]bool{}
	for _, r := range references {
		if c.slots[r] != nil && r != image && len(keep) < c.session.Slots-1 {
			keep[r] = true
		}
	}
	used := make([]bool, c.session.Slots)
	for i, s := range c.slots {
		if keep[i] {
			used[s.index] = true
		} else {
			delete(c.slots, i)
		}
	}
	s := &slot{index: slices.Index(used, false)}
	c.slots[image] = s
	return s
}

// imagesOf returns the images of frames. The image is nil if there is no frame.
//
// Parameters:
//   - frames: the frames.
func imagesOf(frames []*avutil.Frame) []*vulkan.Image {
	images := make([]*vulkan.Image, len(frames))
	for i, f := range frames {
		if f != nil {
			images[i] = vulkan.ImageOf(f)
		}
	}
	return images
}

// sizedReference describes a picture of a stream in which the size can change.
//
// Parameters:
//   - f: the picture.
//   - s: its place in the memory.
//   - info: the structure of the type of video, or nil.
func sizedReference(f *avutil.Frame, s *slot, info unsafe.Pointer) vulkan.VideoReference {
	return vulkan.VideoReference{
		Image: vulkan.ImageOf(f), Slot: s.index, Separate: s.separate, Width: f.Width, Height: f.Height, Info: info,
	}
}

// addReference adds a picture to the references of the current picture, but only one time. It returns the place of the picture.
//
// Parameters:
//   - p: the current picture.
//   - f: the reference.
//   - info: the structure of the type of video, or nil.
func (c *card) addReference(p *vulkan.VideoPicture, f *avutil.Frame, info unsafe.Pointer) (*slot, error) {
	s := c.slots[vulkan.ImageOf(f)]
	if s == nil {
		return nil, fmt.Errorf("the graphics card does not have a reference: %w", avutil.ErrUnsupported)
	}
	if !slices.ContainsFunc(p.References, func(r vulkan.VideoReference) bool { return r.Slot == s.index }) {
		p.References = append(p.References, sizedReference(f, s, info))
	}
	return s, nil
}

// startCode is the start of each slice in the data for the card.
var startCode = []byte{0, 0, 1}

// join puts the start codes between the NAL units of a picture. The results are the data and the positions of the units.
//
// Parameters:
//   - units: the units.
func (c *card) join(units [][]byte) (parts [][]byte, offsets []uint32) {
	c.parts = c.parts[:0]
	size := 0
	for _, unit := range units {
		offsets = append(offsets, uint32(size))
		size += len(startCode) + len(unit)
		c.parts = append(c.parts, startCode, unit)
	}
	return c.parts, offsets
}

// decodeUsage returns the profile of the video with the use of the decoder.
//
// Parameters:
//   - profile: the structure for the type of video.
func decodeUsage(profile unsafe.Pointer) unsafe.Pointer {
	return unsafe.Pointer(&vk.VideoDecodeUsageInfoKHR{SType: vk.StructureTypeVideoDecodeUsageInfoKHR, Next: profile})
}

// levelIndex returns the constant of Vulkan for a level. The constants are the positions in the list of levels. An unknown
// level becomes the highest one.
//
// Parameters:
//   - levels: the levels.
//   - level: the level in the stream.
func levelIndex(levels []uint8, level int) int32 {
	for i, l := range levels {
		if int(l) == level {
			return int32(i)
		}
	}
	return int32(len(levels) - 1)
}

// flag is one flag of a structure of the driver.
type flag struct {
	bit uint32
	set bool
}

// flags returns the flags that are set.
//
// Parameters:
//   - list: the flags.
func flags(list ...flag) (bits uint32) {
	for _, f := range list {
		if f.set {
			bits |= f.bit
		}
	}
	return bits
}
