// The video hardware of a graphics card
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

// Ported to Go from libavcodec/vulkan_decode.c and libavcodec/vulkan_video.c in FFmpeg 9.1.

package vulkan

import (
	"fmt"
	"math/bits"
	"slices"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
)

// videoUse is the use of the frames of a pool for a decoder. It is the member Use of [avutil.SurfaceFormat].
type videoUse struct {
	usage  vk.ImageUsageFlags
	format vk.Format
	next   unsafe.Pointer // The profile of the video.
}

// VideoFormat describes compressed video.
type VideoFormat struct {
	Extension  string // The necessary extension.
	Operation  vk.VideoCodecOperationFlagsKHR
	Contents   avutil.PixelFormat
	Width      int // The size of the images in the stream, before the crop.
	Height     int
	References int  // The largest number of references of a picture.
	Separate   bool // Some pictures are different from their references, such as pictures with film grain.
	Kept       int  // The number of pictures that stay available as references. Zero has the same effect as References.

	// These structures belong to the type of video.
	Profile      unsafe.Pointer
	Capabilities unsafe.Pointer
}

// VideoSession is a decoder of the card for one stream.
type VideoSession struct {
	session
	Surfaces  avutil.SurfaceFormat // The format for the pool of the pictures.
	allStored bool                 // The card cannot use the pictures as references.
}

// VideoPicture is the work for a decoder: one picture or one field.
type VideoPicture struct {
	VideoReference // The new picture.
	References     []VideoReference
	Parameters     vk.VideoSessionParametersKHR
	Info           unsafe.Pointer // The structure of the type of video.
	Parts          [][]byte       // The data of the picture.
}

// NewVideoSession prepares a decoder. The error is [avutil.ErrUnsupported] if the card cannot decode the video.
//
// Parameters:
//   - f: the format of the video.
func (d *Device) NewVideoSession(f *VideoFormat) (*VideoSession, error) {
	if d.Decode == nil || !slices.Contains(d.extensions, f.Extension) {
		return nil, fmt.Errorf("%s cannot decode this type of video: %w", d.Name, avutil.ErrUnsupported)
	}
	profile, err := newVideoProfile(f.Operation, f.Contents, f.Profile)
	if err != nil {
		return nil, err
	}
	s := &VideoSession{}
	s.prepare(d.Decode, profile, vk.BufferUsageVideoDecodeSrcKHR, f.Width, f.Height)
	if err := s.configure(f); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// configure makes the resources.
//
// Parameters:
//   - f: the format of the video.
func (s *VideoSession) configure(f *VideoFormat) error {
	decode := &vk.VideoDecodeCapabilitiesKHR{SType: vk.StructureTypeVideoDecodeCapabilitiesKHR, Next: f.Capabilities}
	if err := s.examine(pointer(decode)); err != nil {
		return err
	}
	c := &s.capabilities
	s.References = min(max(f.References, 1), int(c.MaxActiveReferencePictures))
	s.Slots = min(max(f.References, f.Kept)+1, int(c.MaxDpbSlots))
	s.allStored = decode.Flags&vk.VideoDecodeCapabilityDpbAndOutputDistinctKHR != 0

	use := &videoUse{usage: vk.ImageUsageVideoDecodeDstKHR, next: pointer(s.profiles)}
	if !s.allStored {
		use.usage |= vk.ImageUsageVideoDecodeDpbKHR
	}
	contents, format, err := s.selectFormat(f.Contents, use.usage)
	if err != nil {
		return err
	}
	use.format = format
	s.Surfaces = avutil.SurfaceFormat{Format: avutil.PixelFormatVULKAN, Contents: contents, Width: f.Width, Height: f.Height, Use: use}
	if err := s.create(format, 0); err != nil || !s.allStored && !f.Separate {
		return err
	}
	return s.createStored(format, vk.ImageUsageVideoDecodeDpbKHR)
}

// selectFormat finds the format of the pictures. The result is the format with the smallest samples that can hold the video.
//
// Parameters:
//   - contents: the pixel format of the stream.
//   - usage: the use of the pictures by the decoder.
func (s *VideoSession) selectFormat(contents avutil.PixelFormat, usage vk.ImageUsageFlags) (avutil.PixelFormat, vk.Format, error) {
	found, err := s.listFormats(usage | vk.ImageUsageTransferSrc | vk.ImageUsageSampled)
	if err != nil {
		return avutil.PixelNone, 0, err
	}
	source := contents.Descriptor()
	best, combined, bestDepth := avutil.PixelNone, vk.Format(0), 0
	for _, f := range formats {
		target := f.contents.Descriptor()
		depth := target.Component[0].Depth
		if (target.Components == 1) != (source.Components == 1) || target.ChromaShiftX != source.ChromaShiftX || target.ChromaShiftY != source.ChromaShiftY ||
			depth < source.Component[0].Depth || best != avutil.PixelNone && depth >= bestDepth {
			continue
		}
		if f.combined != 0 && slices.Contains(found, f.combined) {
			best, combined, bestDepth = f.contents, f.combined, depth
		}
	}
	if best == avutil.PixelNone {
		return best, 0, fmt.Errorf("%s cannot decode video to the pixel format %s: %w", s.device.Name, contents, avutil.ErrUnsupported)
	}
	return best, combined, nil
}

// smallestData is the size of the smallest buffer for compressed data. Large buffers fit more pictures.
const smallestData = 1 << 20

// load copies the data of a picture to a buffer.
//
// Parameters:
//   - parts: the data.
func (s *VideoSession) load(parts [][]byte) (b *Buffer, size int, err error) {
	for _, part := range parts {
		size += len(part)
	}
	size = align(size, max(int(s.capabilities.MinBitstreamBufferSizeAlignment), 1))
	capacity := max(1<<bits.Len(uint(size-1)), smallestData)
	if b, err = s.data.take(capacity, false); err != nil {
		return nil, 0, err
	}
	position := 0
	for _, part := range parts {
		position += copy(b.Data[position:], part)
	}
	clear(b.Data[position:size])
	return b, size, nil
}

// isStored tells if the image of a reference is different from the image for the user.
//
// Parameters:
//   - r: the picture.
func (s *VideoSession) isStored(r *VideoReference) bool { return s.allStored || r.Separate }

// resource tells the driver where a picture is.
//
// Parameters:
//   - r: the picture.
//   - output: use the image for the user and not the image for references.
func (s *VideoSession) resource(r *VideoReference, output bool) *vk.VideoPictureResourceInfoKHR {
	p := s.session.resource(r)
	if output || !s.isStored(r) {
		p.BaseArrayLayer, p.ImageViewBinding = 0, r.Image.video
	}
	return p
}

// slot describes a picture in the memory for references.
//
// Parameters:
//   - r: the picture.
func (s *VideoSession) slot(r *VideoReference) vk.VideoReferenceSlotInfoKHR {
	return vk.VideoReferenceSlotInfoKHR{
		SType: vk.StructureTypeVideoReferenceSlotInfoKHR, Next: r.Info, SlotIndex: int32(r.Slot), PictureResource: s.resource(r, false),
	}
}

// accesses returns the images that an operation uses. An image can be the current picture and a reference at the same time.
//
// Parameters:
//   - p: the operation.
func (s *VideoSession) accesses(p *VideoPicture) []Access {
	const both = vk.Access2VideoDecodeReadKHR | vk.Access2VideoDecodeWriteKHR
	const stage = vk.PipelineStage2VideoDecodeKHR
	usesStored := s.isStored(&p.VideoReference)
	list := []Access{{p.Image, vk.ImageLayoutVideoDecodeDpbKHR, both, stage}}
	if usesStored {
		list[0] = Access{p.Image, vk.ImageLayoutVideoDecodeDstKHR, vk.Access2VideoDecodeWriteKHR, stage}
	}
	for i := range p.References {
		if r := &p.References[i]; s.isStored(r) {
			usesStored = true
		} else if r.Image != p.Image {
			list = append(list, Access{r.Image, vk.ImageLayoutVideoDecodeDpbKHR, vk.Access2VideoDecodeReadKHR, stage})
		}
	}
	if usesStored {
		list = append(list, Access{s.stored, vk.ImageLayoutVideoDecodeDpbKHR, both, stage})
	}
	return list
}

// Decode makes a picture. It does not wait for the card.
//
// Parameters:
//   - p: the picture.
func (s *VideoSession) Decode(p *VideoPicture) error {
	data, size, err := s.load(p.Parts)
	if err != nil {
		return err
	}
	defer s.data.give(data, false)
	setup := s.slot(&p.VideoReference)
	slots := make([]vk.VideoReferenceSlotInfoKHR, 0, len(p.References)+1)
	known := false // The slot of the current picture has contents already, such as the first field.
	for i := range p.References {
		slots = append(slots, s.slot(&p.References[i]))
		known = known || p.References[i].Slot == p.Slot
	}
	decode := &vk.VideoDecodeInfoKHR{
		SType: vk.StructureTypeVideoDecodeInfoKHR, Next: p.Info, SrcBuffer: data.Handle, SrcBufferRange: vk.DeviceSize(size),
		DstPictureResource: *s.resource(&p.VideoReference, true), SetupReferenceSlot: &setup,
		ReferenceSlotCount: uint32(len(slots)), ReferenceSlots: vk.First(slots),
	}
	if !known {
		current := setup
		current.SlotIndex = -1 // The slot is free until the end of the operation.
		slots = append(slots, current)
	}
	begin := &vk.VideoBeginCodingInfoKHR{
		SType: vk.StructureTypeVideoBeginCodingInfoKHR, VideoSession: s.handle, VideoSessionParameters: p.Parameters,
		ReferenceSlotCount: uint32(len(slots)), ReferenceSlots: vk.First(slots),
	}
	point, err := s.device.Submit(s.queue, s.accesses(p), func(c *Commands) error {
		c.CmdBeginVideoCodingKHR(c.Buffer, begin)
		if !s.started {
			c.CmdControlVideoCodingKHR(c.Buffer, &vk.VideoCodingControlInfoKHR{
				SType: vk.StructureTypeVideoCodingControlInfoKHR, Flags: vk.VideoCodingControlResetKHR,
			})
		}
		c.CmdDecodeVideoKHR(c.Buffer, decode)
		c.CmdEndVideoCodingKHR(c.Buffer, &vk.VideoEndCodingInfoKHR{SType: vk.StructureTypeVideoEndCodingInfoKHR})
		return nil
	})
	if err != nil {
		return err
	}
	s.started, s.last, data.last = true, point, point
	return nil
}
