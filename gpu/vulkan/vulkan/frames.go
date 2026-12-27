// Frames in the memory of a graphics card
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

// Ported to Go from libavutil/hwcontext_vulkan.c in FFmpeg 9.1.

package vulkan

import (
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
)

// Image is the handle of a surface: the memory of one frame.
type Image struct {
	Planes []Plane

	images []vk.Image // One image with all planes, or one image for each plane.
	memory vk.DeviceMemory
	video  vk.ImageView // The access for a decoder, or for the references of a video coder. It can be zero.
	source vk.ImageView // The access for an encoder, or zero.

	// This is the state after the last submission. The device protects it.
	layout  vk.ImageLayout
	changed use   // The last change of the image or its layout.
	reads   []use // The last use of each queue after the change.
}

// Plane is one plane of a frame.
type Plane struct {
	View          vk.ImageView // The access for programs.
	Width, Height int

	image  vk.Image
	aspect vk.ImageAspectFlags // The part of the image that contains the plane.
}

// ImageOf returns the memory of a frame. The result is nil if the frame is not in the memory of a card.
//
// Parameters:
//   - f: the frame.
func ImageOf(f *avutil.Frame) *Image {
	if s := f.Surface(); s != nil {
		if image, ok := s.Handle.(*Image); ok {
			return image
		}
	}
	return nil
}

// pool is the [avutil.PoolDriver] for a graphics card.
type pool struct {
	device *Device
	avutil.SurfaceFormat
	format *format
	video  *videoUse // The use for a decoder, or nil.

	canEncode bool // An encoder of the card can read the frames.
}

// NewPool implements [avutil.DeviceDriver].
func (d *Device) NewPool(p *avutil.SurfacePool) (avutil.PoolDriver, error) {
	if p.Source != nil {
		return nil, avutil.ErrUnsupported
	}
	info := p.Contents.Descriptor()
	odd := p.Width%(1<<info.ChromaShiftX) != 0 || p.Height%(1<<info.ChromaShiftY) != 0 // One image cannot have such a size.
	f := d.find(p.Contents, vk.ImageUsageStorage, odd)
	if f == nil {
		return nil, avutil.ErrUnsupported
	}
	video, _ := p.Use.(*videoUse)
	if video != nil {
		f.combined = video.format
	}
	canEncode := d.Encode != nil && f.combined != 0 && d.featuresOf(f.combined)&vk.FormatFeature2VideoEncodeInputKHR != 0
	return &pool{d, p.SurfaceFormat, f, video, canEncode}, nil
}

// planeAspects gives the parts of an image with all planes.
var planeAspects = [...]vk.ImageAspectFlags{vk.ImageAspectPlane0, vk.ImageAspectPlane1, vk.ImageAspectPlane2}

// NewSurface implements [avutil.PoolDriver].
func (p *pool) NewSurface() (any, error) {
	i := &Image{layout: vk.ImageLayoutUndefined}
	info := p.Contents.Descriptor()
	for plane := range p.format.planes {
		i.Planes = append(i.Planes, Plane{Width: info.PlaneWidth(plane, p.Width), Height: info.PlaneHeight(plane, p.Height)})
	}
	err := p.createImages(i)
	if err == nil {
		err = p.createViews(i)
	}
	if err != nil {
		p.FreeSurface(i)
		return nil, err
	}
	return i, nil
}

// createImages makes the images of a surface and their memory.
//
// Parameters:
//   - i: the surface.
func (p *pool) createImages(i *Image) error {
	list := p.format.planes
	flags := vk.ImageCreateMutableFormat
	if p.format.combined != 0 {
		list = []vk.Format{p.format.combined}
		flags |= vk.ImageCreateExtendedUsage
	}
	infos := make([]vk.ImageCreateInfo, len(list))
	for n, f := range list {
		infos[n] = vk.ImageCreateInfo{
			Flags: flags, Format: f, Extent: vk.Extent3D{Width: uint32(i.Planes[n].Width), Height: uint32(i.Planes[n].Height)}, ArrayLayers: 1,
			Usage: vk.ImageUsageSampled | vk.ImageUsageStorage | vk.ImageUsageTransferSrc | vk.ImageUsageTransferDst,
		}
		if p.video != nil {
			infos[n].Next = p.video.next
			infos[n].Usage = infos[n].Usage&^vk.ImageUsageTransferDst | p.video.usage
		}
		if p.canEncode {
			infos[n].Usage |= vk.ImageUsageVideoEncodeSrcKHR
			infos[n].Flags |= vk.ImageCreateVideoProfileIndependentKHR
		}
		if d := p.device; len(d.families) > 1 {
			infos[n].SharingMode = vk.SharingModeConcurrent
			infos[n].QueueFamilyIndexCount, infos[n].QueueFamilyIndices = uint32(len(d.families)), &d.families[0]
		}
	}
	return p.device.createImages(i, infos)
}

// createImages makes images in one block of memory.
//
// Parameters:
//   - i: receives the images and the memory.
//   - infos: the properties of the images. The function adds the properties that are always the same.
func (d *Device) createImages(i *Image, infos []vk.ImageCreateInfo) error {
	var size vk.DeviceSize
	types := ^uint32(0)
	offsets := make([]vk.DeviceSize, len(infos))
	for n := range infos {
		info := &infos[n]
		info.SType, info.ImageType, info.Tiling = vk.StructureTypeImageCreateInfo, vk.ImageType2d, vk.ImageTilingOptimal
		info.Extent.Depth, info.MipLevels, info.Samples = 1, 1, vk.SampleCount1
		var image vk.Image
		if err := vk.Check("image", d.CreateImage(d.Handle, info, &image)); err != nil {
			return err
		}
		i.images = append(i.images, image)
		var needs vk.MemoryRequirements
		d.GetImageMemoryRequirements(d.Handle, image, &needs)
		offsets[n] = align(size, needs.Alignment)
		size = offsets[n] + needs.Size
		types &= needs.MemoryTypeBits
	}
	var err error
	if i.memory, err = d.allocate(size, types, vk.MemoryPropertyDeviceLocal, 0); err != nil {
		return err
	}
	for n, image := range i.images {
		if err := vk.Check("memory of an image", d.BindImageMemory(d.Handle, image, i.memory, offsets[n])); err != nil {
			return err
		}
	}
	return nil
}

// createViews makes the access for programs.
//
// Parameters:
//   - i: the surface with its images.
func (p *pool) createViews(i *Image) error {
	for n := range i.Planes {
		plane := &i.Planes[n]
		if plane.image, plane.aspect = i.images[0], planeAspects[min(n, len(planeAspects)-1)]; p.format.combined == 0 {
			plane.image, plane.aspect = i.images[n], vk.ImageAspectColor
		}
		usage := &vk.ImageViewUsageCreateInfo{
			SType: vk.StructureTypeImageViewUsageCreateInfo, Usage: vk.ImageUsageSampled | vk.ImageUsageStorage,
		}
		info := &vk.ImageViewCreateInfo{
			SType: vk.StructureTypeImageViewCreateInfo, Next: pointer(usage), Image: plane.image, ViewType: vk.ImageViewType2d,
			Format:           p.format.planes[n],
			SubresourceRange: vk.ImageSubresourceRange{AspectMask: plane.aspect, LevelCount: 1, LayerCount: 1},
		}
		if err := vk.Check("view of an image", p.device.CreateImageView(p.device.Handle, info, &plane.View)); err != nil {
			return err
		}
	}
	if p.canEncode {
		if err := p.device.createVideoView(i, p.format.combined, vk.ImageUsageVideoEncodeSrcKHR, vk.ImageViewType2d, &i.source); err != nil {
			return err
		}
	}
	if p.video == nil {
		return nil
	}
	return p.device.createVideoView(i, p.format.combined, p.video.usage, vk.ImageViewType2d, &i.video)
}

// FreeSurface implements [avutil.PoolDriver].
func (p *pool) FreeSurface(handle any) { p.device.freeImage(handle.(*Image)) }

// freeImage releases the memory of a surface after the card has completed its work.
//
// Parameters:
//   - i: the surface.
func (d *Device) freeImage(i *Image) {
	for _, u := range append(i.reads, i.changed) {
		u.Wait() // After an error, the card does no more work.
	}
	for _, plane := range i.Planes {
		d.DestroyImageView(d.Handle, plane.View)
	}
	d.DestroyImageView(d.Handle, i.video)
	d.DestroyImageView(d.Handle, i.source)
	for _, image := range i.images {
		d.DestroyImage(d.Handle, image)
	}
	d.FreeMemory(d.Handle, i.memory)
}

// TransferFormats implements [avutil.PoolDriver].
func (p *pool) TransferFormats(bool) []avutil.PixelFormat { return []avutil.PixelFormat{p.Contents} }

// Close implements [avutil.PoolDriver].
func (p *pool) Close() {}

// Transfer implements [avutil.PoolDriver].
func (p *pool) Transfer(dst, src *avutil.Frame) error {
	from, to := ImageOf(src), ImageOf(dst)
	switch {
	case from != nil && to == nil && dst.PixelFormat == p.Contents:
		return p.download(dst, from)
	case from == nil && to != nil && src.PixelFormat == p.Contents && p.video == nil:
		return p.upload(to, src)
	}
	return avutil.ErrUnsupported
}

// placement gives the position of each plane in a buffer.
type placement struct {
	widths  [4]int // The number of bytes in a row without padding.
	pitches [4]int // The number of bytes from one row to the next.
	heights [4]int
	offsets [4]int
	regions []vk.BufferImageCopy
	size    int
}

// place finds the positions of the planes for a copy.
//
// Parameters:
//   - width, height: the size of the frame in pixels.
//   - i: the surface.
func (p *pool) place(width, height int, i *Image) (*placement, error) {
	info := p.Contents.Descriptor()
	widths, err := avutil.ImageLinesizes(p.Contents, width)
	if err != nil {
		return nil, err
	}
	l := &placement{widths: widths}
	steps := info.PixelSteps()
	const alignment = 16 // The card needs a multiple of the size of a pixel and of four bytes.
	for n, plane := range i.Planes {
		block := alignment * steps[n]
		l.pitches[n] = align(l.widths[n], block)
		l.heights[n] = info.PlaneHeight(n, height)
		l.offsets[n] = align(l.size, block)
		l.size = l.offsets[n] + l.pitches[n]*l.heights[n]
		l.regions = append(l.regions, vk.BufferImageCopy{
			BufferOffset: vk.DeviceSize(l.offsets[n]), BufferRowLength: uint32(l.pitches[n] / steps[n]), BufferImageHeight: uint32(l.heights[n]),
			ImageSubresource: vk.ImageSubresourceLayers{AspectMask: plane.aspect, LayerCount: 1},
			ImageExtent:      vk.Extent3D{Width: uint32(info.PlaneWidth(n, width)), Height: uint32(l.heights[n]), Depth: 1},
		})
	}
	return l, nil
}

// rows calls a function for the parts of a frame and of a buffer that contain the same pixels.
//
// Parameters:
//   - f: the frame.
//   - b: the buffer.
//   - work: the function.
func (l *placement) rows(f *avutil.Frame, b *Buffer, work func(inFrame, inBuffer []byte)) {
	for n := range l.regions {
		start, pitch, stride := l.offsets[n], l.pitches[n], f.Linesize[n]
		if stride == pitch { // One copy is faster.
			size := pitch*(l.heights[n]-1) + l.widths[n]
			work(f.Data[n][:size], b.Data[start:start+size])
			continue
		}
		for y := range l.heights[n] {
			work(f.Data[n][y*stride:][:l.widths[n]], b.Data[start+y*pitch:][:l.widths[n]])
		}
	}
}

// upload copies pixels to the card. The copy to the image continues after the function.
//
// Parameters:
//   - dst: the surface.
//   - src: the frame.
func (p *pool) upload(dst *Image, src *avutil.Frame) error {
	d := p.device
	l, err := p.place(src.Width, src.Height, dst)
	if err != nil {
		return err
	}
	b, err := d.staging.take(l.size, false)
	if err != nil {
		return err
	}
	defer d.staging.give(b, false)
	l.rows(src, b, func(inFrame, inBuffer []byte) { copy(inBuffer, inFrame) })
	access := Access{dst, vk.ImageLayoutTransferDstOptimal, vk.Access2TransferWrite, vk.PipelineStage2Transfer}
	b.last, err = d.Submit(d.Compute, []Access{access}, func(c *Commands) error {
		for n, plane := range dst.Planes {
			c.CmdCopyBufferToImage(c.Buffer, b.Handle, plane.image, d.layout(access.Layout), 1, &l.regions[n])
		}
		return nil
	})
	return err
}

// download copies pixels from the card.
//
// Parameters:
//   - dst: the frame. Its size can be smaller than the size of the surface.
//   - src: the surface.
func (p *pool) download(dst *avutil.Frame, src *Image) error {
	d := p.device
	l, err := p.place(dst.Width, dst.Height, src)
	if err != nil {
		return err
	}
	b, err := d.staging.take(l.size, true)
	if err != nil {
		return err
	}
	defer d.staging.give(b, true)
	access := Access{src, vk.ImageLayoutTransferSrcOptimal, vk.Access2TransferRead, vk.PipelineStage2Transfer}
	b.last, err = d.Submit(d.Compute, []Access{access}, func(c *Commands) error {
		for n, plane := range src.Planes {
			c.CmdCopyImageToBuffer(c.Buffer, plane.image, d.layout(access.Layout), b.Handle, 1, &l.regions[n])
		}
		c.CmdPipelineBarrier2(c.Buffer, &vk.DependencyInfo{
			SType: vk.StructureTypeDependencyInfo, MemoryBarrierCount: 1, MemoryBarriers: &vk.MemoryBarrier2{
				SType:        vk.StructureTypeMemoryBarrier2,
				SrcStageMask: vk.PipelineStage2Transfer, SrcAccessMask: vk.Access2TransferWrite,
				DstStageMask: vk.PipelineStage2Host, DstAccessMask: vk.Access2HostRead,
			},
		})
		return nil
	})
	if err == nil {
		err = b.last.Wait()
	}
	if err != nil {
		return err
	}
	l.rows(dst, b, func(inFrame, inBuffer []byte) { copy(inFrame, inBuffer) })
	return nil
}
