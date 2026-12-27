// The part of the video coders that is the same for decoders and encoders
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

// Ported to Go from libavcodec/vulkan_video.c in FFmpeg 9.1.

package vulkan

import (
	"bytes"
	"fmt"
	"slices"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
)

// chromaSubsampling gives the type of the chroma planes for the shifts of their size.
var chromaSubsampling = map[[2]int]vk.VideoChromaSubsamplingFlagsKHR{
	{0, 0}: vk.VideoChromaSubsampling444KHR, {1, 0}: vk.VideoChromaSubsampling422KHR, {1, 1}: vk.VideoChromaSubsampling420KHR,
}

// componentDepth gives the type for the number of bits of a sample.
var componentDepth = map[int]vk.VideoComponentBitDepthFlagsKHR{
	8: vk.VideoComponentDepth8KHR, 10: vk.VideoComponentDepth10KHR, 12: vk.VideoComponentDepth12KHR,
}

// newVideoProfile describes the video for the driver.
//
// Parameters:
//   - operation: the work of the coder.
//   - contents: the pixel format.
//   - next: the structures of the type of video.
func newVideoProfile(operation vk.VideoCodecOperationFlagsKHR, contents avutil.PixelFormat, next unsafe.Pointer) (*vk.VideoProfileInfoKHR, error) {
	info := contents.Descriptor()
	depth, ok := componentDepth[info.Component[0].Depth]
	if !ok || info.Flags&avutil.PixelRGB != 0 {
		return nil, fmt.Errorf("video in the pixel format %s on a graphics card: %w", contents, avutil.ErrUnsupported)
	}
	p := &vk.VideoProfileInfoKHR{
		SType: vk.StructureTypeVideoProfileInfoKHR, Next: next, VideoCodecOperation: operation,
		ChromaSubsampling: chromaSubsampling[[2]int{info.ChromaShiftX, info.ChromaShiftY}],
		LumaBitDepth:      depth, ChromaBitDepth: depth,
	}
	if info.Components == 1 {
		p.ChromaSubsampling, p.ChromaBitDepth = vk.VideoChromaSubsamplingMonochromeKHR, 0
	}
	return p, nil
}

// These are the extensions that the video coders need.
var (
	decodeExtensions = []string{"VK_KHR_video_queue", "VK_KHR_video_decode_queue"}
	encodeExtensions = []string{"VK_KHR_video_queue", "VK_KHR_video_encode_queue", maintenance1}
)

// maintenance1 lets a coder use images that do not belong to one type of video.
const maintenance1 = "VK_KHR_video_maintenance1"

// unifiedLayouts permits the same layout for all types of access. Refer to [Device.layout].
const unifiedLayouts = "VK_KHR_unified_image_layouts"

// These are the extensions for the types of video.
const (
	DecodeH264 = "VK_KHR_video_decode_h264"
	DecodeHEVC = "VK_KHR_video_decode_h265"
	DecodeVP9  = "VK_KHR_video_decode_vp9"
	DecodeAV1  = "VK_KHR_video_decode_av1"
	EncodeH264 = "VK_KHR_video_encode_h264"
	EncodeHEVC = "VK_KHR_video_encode_h265"
	EncodeAV1  = "VK_KHR_video_encode_av1"
)

// listExtensions returns the names of the extensions of the card.
func (d *Device) listExtensions() ([]string, error) {
	var count uint32
	list := func(first *vk.ExtensionProperties) error {
		return vk.Check("list of the extensions", d.onInstance.EnumerateDeviceExtensionProperties(d.Physical, nil, &count, first))
	}
	if err := list(nil); err != nil {
		return nil, err
	}
	extensions := make([]vk.ExtensionProperties, count)
	if err := list(vk.First(extensions)); err != nil {
		return nil, err
	}
	names := []string{}
	for _, e := range extensions {
		name, _, _ := bytes.Cut(e.ExtensionName[:], []byte{0})
		names = append(names, string(name))
	}
	return names, nil
}

// videoFamily finds the family of queues for video coders and selects the extensions. The second result is false if the card
// has no such coders.
//
// Parameters:
//   - function: the function of the queues.
//   - available: the extensions of the card.
//   - needs: the extensions that all these coders need.
//   - types: the extensions for the types of video.
func (d *Device) videoFamily(function vk.QueueFlags, available, needs []string, types ...string) (uint32, bool) {
	family, found := d.findFamily(function)
	for _, name := range needs {
		found = found && slices.Contains(available, name)
	}
	if !found {
		return 0, false
	}
	for _, name := range slices.Concat(needs, types) {
		if slices.Contains(available, name) && !slices.Contains(d.extensions, name) {
			d.extensions = append(d.extensions, name)
		}
	}
	return family, true
}

// session is the part of a coder that is the same for decoders and encoders.
type session struct {
	Slots      int // The number of pictures that the card can keep, with the current picture.
	References int // The largest number of references for one operation.

	device       *Device
	queue        *Queue
	handle       vk.VideoSessionKHR
	memory       []vk.DeviceMemory
	profiles     *vk.VideoProfileListInfoKHR
	capabilities vk.VideoCapabilitiesKHR
	extent       vk.Extent2D
	stored       *Image // The images for the references, or nil if the pictures of a decoder are the references.
	data         bufferPool
	started      bool
	last         Point
}

// prepare sets the parts of a coder that need no resources.
//
// Parameters:
//   - q: the queue for the work.
//   - profile: the type of video.
//   - usage: the use of the buffers for the compressed data.
//   - width, height: the size of the pictures.
func (s *session) prepare(q *Queue, profile *vk.VideoProfileInfoKHR, usage vk.BufferUsageFlags, width, height int) {
	s.device, s.queue, s.extent = q.device, q, vk.Extent2D{Width: uint32(width), Height: uint32(height)}
	s.profiles = &vk.VideoProfileListInfoKHR{SType: vk.StructureTypeVideoProfileListInfoKHR, ProfileCount: 1, Profiles: profile}
	s.data.device, s.data.usage, s.data.next = q.device, usage, pointer(s.profiles)
}

// examine reads what the card can do with the video. The error is [avutil.ErrUnsupported] if the card has no coder for it.
//
// Parameters:
//   - next: the structures for more information.
func (s *session) examine(next unsafe.Pointer) error {
	d, c := s.device, &s.capabilities
	*c = vk.VideoCapabilitiesKHR{SType: vk.StructureTypeVideoCapabilitiesKHR, Next: next}
	if err := vk.Check("video coder of "+d.Name, d.onInstance.GetPhysicalDeviceVideoCapabilitiesKHR(d.Physical, s.profiles.Profiles, c)); err != nil {
		return err
	}
	if least, most := c.MinCodedExtent, c.MaxCodedExtent; s.extent.Width < least.Width || s.extent.Height < least.Height ||
		s.extent.Width > most.Width || s.extent.Height > most.Height {
		return fmt.Errorf("video with the size %dx%d on %s: %w", s.extent.Width, s.extent.Height, d.Name, avutil.ErrUnsupported)
	}
	return nil
}

// listFormats returns the formats of the images for the coder.
//
// Parameters:
//   - usage: the use of the images.
func (s *session) listFormats(usage vk.ImageUsageFlags) ([]vk.Format, error) {
	d := s.device
	info := &vk.PhysicalDeviceVideoFormatInfoKHR{
		SType: vk.StructureTypePhysicalDeviceVideoFormatInfoKHR, Next: pointer(s.profiles), ImageUsage: usage,
	}
	var count uint32
	list := func(first *vk.VideoFormatPropertiesKHR) error {
		return vk.Check("formats of the video coder", d.onInstance.GetPhysicalDeviceVideoFormatPropertiesKHR(d.Physical, info, &count, first))
	}
	if err := list(nil); err != nil {
		return nil, err
	}
	found := make([]vk.VideoFormatPropertiesKHR, count)
	for i := range found {
		found[i].SType = vk.StructureTypeVideoFormatPropertiesKHR
	}
	if err := list(vk.First(found)); err != nil {
		return nil, err
	}
	names := []vk.Format{}
	for _, f := range found[:count] {
		names = append(names, f.Format)
	}
	return names, nil
}

// create makes the coder and its memory.
//
// Parameters:
//   - format: the format of the pictures.
//   - flags: more properties of the coder.
func (s *session) create(format vk.Format, flags vk.VideoSessionCreateFlagsKHR) error {
	d := s.device
	info := &vk.VideoSessionCreateInfoKHR{
		SType: vk.StructureTypeVideoSessionCreateInfoKHR, Flags: flags, QueueFamilyIndex: s.queue.family, VideoProfile: s.profiles.Profiles,
		PictureFormat: format, MaxCodedExtent: s.extent, ReferencePictureFormat: format,
		MaxDpbSlots: uint32(s.Slots), MaxActiveReferencePictures: uint32(s.References), StdHeaderVersion: &s.capabilities.StdHeaderVersion,
	}
	if err := vk.Check("video coder", d.CreateVideoSessionKHR(d.Handle, info, &s.handle)); err != nil {
		return err
	}
	return s.bindMemory()
}

// bindMemory gives the coder the memory that it needs.
func (s *session) bindMemory() error {
	d := s.device
	var count uint32
	list := func(first *vk.VideoSessionMemoryRequirementsKHR) error {
		return vk.Check("memory of the video coder", d.GetVideoSessionMemoryRequirementsKHR(d.Handle, s.handle, &count, first))
	}
	if err := list(nil); err != nil {
		return err
	}
	needs := make([]vk.VideoSessionMemoryRequirementsKHR, count)
	for i := range needs {
		needs[i].SType = vk.StructureTypeVideoSessionMemoryRequirementsKHR
	}
	if err := list(vk.First(needs)); err != nil {
		return err
	}
	binds := make([]vk.BindVideoSessionMemoryInfoKHR, count)
	for i, n := range needs[:count] {
		r := n.MemoryRequirements
		memory, err := d.allocate(r.Size, r.MemoryTypeBits, vk.MemoryPropertyDeviceLocal, 0)
		if err != nil {
			return err
		}
		s.memory = append(s.memory, memory)
		binds[i] = vk.BindVideoSessionMemoryInfoKHR{
			SType: vk.StructureTypeBindVideoSessionMemoryInfoKHR, MemoryBindIndex: n.MemoryBindIndex, Memory: memory, MemorySize: r.Size,
		}
	}
	return vk.Check("memory of the video coder", d.BindVideoSessionMemoryKHR(d.Handle, s.handle, count, vk.First(binds)))
}

// createStored makes the images for the references. It is one image with a layer for each reference, because some cards do not
// permit separate images.
//
// Parameters:
//   - format: the format of the images.
//   - usage: the use of the images by the coder.
func (s *session) createStored(format vk.Format, usage vk.ImageUsageFlags) error {
	s.stored = &Image{}
	if err := s.device.createImages(s.stored, []vk.ImageCreateInfo{{
		Next: pointer(s.profiles), Format: format, Extent: vk.Extent3D{Width: s.extent.Width, Height: s.extent.Height},
		ArrayLayers: uint32(s.Slots), Usage: usage,
	}}); err != nil {
		return err
	}
	return s.device.createVideoView(s.stored, format, usage, vk.ImageViewType2dArray, &s.stored.video)
}

// NewParameters gives the headers of the stream to the driver.
//
// Parameters:
//   - next: the structure of the type of video.
func (s *session) NewParameters(next unsafe.Pointer) (p vk.VideoSessionParametersKHR, err error) {
	info := &vk.VideoSessionParametersCreateInfoKHR{
		SType: vk.StructureTypeVideoSessionParametersCreateInfoKHR, Next: next, VideoSession: s.handle,
	}
	return p, vk.Check("headers of the video", s.device.CreateVideoSessionParametersKHR(s.device.Handle, info, &p))
}

// FreeParameters releases the headers after the card has completed its work.
//
// Parameters:
//   - p: the headers.
func (s *session) FreeParameters(p vk.VideoSessionParametersKHR) {
	s.last.Wait() // After an error, the card does no more work.
	s.device.DestroyVideoSessionParametersKHR(s.device.Handle, p)
}

// Close releases the coder after the card has completed its work. The pictures stay available.
func (s *session) Close() {
	d := s.device
	s.last.Wait() // After an error, the card does no more work.
	s.data.close()
	if s.stored != nil {
		d.freeImage(s.stored)
	}
	d.DestroyVideoSessionKHR(d.Handle, s.handle)
	for _, memory := range s.memory {
		d.FreeMemory(d.Handle, memory)
	}
}

// createVideoView makes the access of a video coder to an image with all planes.
//
// Parameters:
//   - i: the image.
//   - format: the format of the image.
//   - usage: the use of the image by the coder.
//   - kind: the type of the access.
//   - view: receives the access.
func (d *Device) createVideoView(i *Image, format vk.Format, usage vk.ImageUsageFlags, kind vk.ImageViewType, view *vk.ImageView) error {
	more := &vk.ImageViewUsageCreateInfo{SType: vk.StructureTypeImageViewUsageCreateInfo, Usage: usage}
	info := &vk.ImageViewCreateInfo{
		SType: vk.StructureTypeImageViewCreateInfo, Next: pointer(more), Image: i.images[0], ViewType: kind, Format: format,
		SubresourceRange: vk.ImageSubresourceRange{AspectMask: vk.ImageAspectColor, LevelCount: 1, LayerCount: vk.RemainingArrayLayers},
	}
	return vk.Check("view of an image", d.CreateImageView(d.Handle, info, view))
}

// VideoReference is a picture in the memory for references.
type VideoReference struct {
	Image *Image
	Slot  int
	Info  unsafe.Pointer // The structure of the type of video.

	Separate bool // The reference is different from the picture for the user.

	// This is the size of the picture if the size can change in the stream. Zero is the size of the stream.
	Width, Height int
}

// resource tells the driver where a picture is in the images for references.
//
// Parameters:
//   - r: the picture.
func (s *session) resource(r *VideoReference) *vk.VideoPictureResourceInfoKHR {
	p := &vk.VideoPictureResourceInfoKHR{SType: vk.StructureTypeVideoPictureResourceInfoKHR, CodedExtent: s.extent}
	if s.stored != nil {
		p.BaseArrayLayer, p.ImageViewBinding = uint32(r.Slot), s.stored.video
	}
	if r.Width > 0 {
		p.CodedExtent = vk.Extent2D{Width: uint32(r.Width), Height: uint32(r.Height)}
	}
	return p
}
