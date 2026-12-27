// Pixel formats of images on a graphics card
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

// format connects a pixel format with the formats of Vulkan.
type format struct {
	contents avutil.PixelFormat
	combined vk.Format   // The format of one image with all planes, or zero.
	planes   []vk.Format // The format of each plane.
}

// formats contains the pixel formats that this package supports. A program sees the first component of a pixel in memory as red,
// also for a format such as BGRA.
var formats = []format{
	{avutil.PixelFormatGRAY8, 0, []vk.Format{vk.FormatR8Unorm}},
	{avutil.PixelFormatGRAY10LE, 0, []vk.Format{vk.FormatR16Unorm}},
	{avutil.PixelFormatGRAY12LE, 0, []vk.Format{vk.FormatR16Unorm}},
	{avutil.PixelFormatGRAY14LE, 0, []vk.Format{vk.FormatR16Unorm}},
	{avutil.PixelFormatGRAY16LE, 0, []vk.Format{vk.FormatR16Unorm}},
	{avutil.PixelFormatGRAY32LE, 0, []vk.Format{vk.FormatR32Uint}},
	{avutil.PixelFormatGRAYF32LE, 0, []vk.Format{vk.FormatR32Sfloat}},
	{avutil.PixelFormatBGRA, 0, []vk.Format{vk.FormatR8g8b8a8Unorm}},
	{avutil.PixelFormatRGBA, 0, []vk.Format{vk.FormatR8g8b8a8Unorm}},
	{avutil.PixelFormatRGB24, 0, []vk.Format{vk.FormatR8g8b8Unorm}},
	{avutil.PixelFormatBGR24, 0, []vk.Format{vk.FormatB8g8r8Unorm}},
	{avutil.PixelFormatRGB48LE, 0, []vk.Format{vk.FormatR16g16b16Unorm}},
	{avutil.PixelFormatRGBA64LE, 0, []vk.Format{vk.FormatR16g16b16a16Unorm}},
	{avutil.PixelFormatBGR0, 0, []vk.Format{vk.FormatR8g8b8a8Unorm}},
	{avutil.PixelFormatRGB0, 0, []vk.Format{vk.FormatR8g8b8a8Unorm}},
	{avutil.PixelFormatX2RGB10LE, 0, []vk.Format{vk.FormatA2r10g10b10UnormPack32}},
	{avutil.PixelFormatX2BGR10LE, 0, []vk.Format{vk.FormatA2b10g10r10UnormPack32}},
	{avutil.PixelFormatRGBF32LE, 0, []vk.Format{vk.FormatR32g32b32Sfloat}},
	{avutil.PixelFormatRGBAF16LE, 0, []vk.Format{vk.FormatR16g16b16a16Sfloat}},
	{avutil.PixelFormatRGBAF32LE, 0, []vk.Format{vk.FormatR32g32b32a32Sfloat}},
	{avutil.PixelFormatRGB96LE, 0, []vk.Format{vk.FormatR32g32b32Uint}},
	{avutil.PixelFormatRGBA128LE, 0, []vk.Format{vk.FormatR32g32b32a32Uint}},
	{avutil.PixelFormatGBRP, 0, []vk.Format{vk.FormatR8Unorm, vk.FormatR8Unorm, vk.FormatR8Unorm}},
	{avutil.PixelFormatGBRP10LE, 0, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatGBRP12LE, 0, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatGBRP14LE, 0, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatGBRP16LE, 0, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatGBRPF16LE, 0, []vk.Format{vk.FormatR16Sfloat, vk.FormatR16Sfloat, vk.FormatR16Sfloat}},
	{avutil.PixelFormatGBRPF32LE, 0, []vk.Format{vk.FormatR32Sfloat, vk.FormatR32Sfloat, vk.FormatR32Sfloat}},
	{avutil.PixelFormatXYZP12LE, 0, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatGBRAP, 0, []vk.Format{vk.FormatR8Unorm, vk.FormatR8Unorm, vk.FormatR8Unorm, vk.FormatR8Unorm}},
	{avutil.PixelFormatGBRAP10LE, 0, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatGBRAP12LE, 0, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatGBRAP14LE, 0, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatGBRAP16LE, 0, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatGBRAPF16LE, 0, []vk.Format{vk.FormatR16Sfloat, vk.FormatR16Sfloat, vk.FormatR16Sfloat, vk.FormatR16Sfloat}},
	{avutil.PixelFormatGBRAP32LE, 0, []vk.Format{vk.FormatR32Uint, vk.FormatR32Uint, vk.FormatR32Uint, vk.FormatR32Uint}},
	{avutil.PixelFormatGBRAPF32LE, 0, []vk.Format{vk.FormatR32Sfloat, vk.FormatR32Sfloat, vk.FormatR32Sfloat, vk.FormatR32Sfloat}},
	{avutil.PixelFormatBAYERRGGB16LE, 0, []vk.Format{vk.FormatR16Unorm}},
	{avutil.PixelFormatNV12, vk.FormatG8B8r82plane420Unorm, []vk.Format{vk.FormatR8Unorm, vk.FormatR8g8Unorm}},
	{avutil.PixelFormatP010LE, vk.FormatG10x6B10x6r10x62plane420Unorm3pack16, []vk.Format{vk.FormatR16Unorm, vk.FormatR16g16Unorm}},
	{avutil.PixelFormatP012LE, vk.FormatG12x4B12x4r12x42plane420Unorm3pack16, []vk.Format{vk.FormatR16Unorm, vk.FormatR16g16Unorm}},
	{avutil.PixelFormatP016LE, vk.FormatG16B16r162plane420Unorm, []vk.Format{vk.FormatR16Unorm, vk.FormatR16g16Unorm}},
	{avutil.PixelFormatNV16, vk.FormatG8B8r82plane422Unorm, []vk.Format{vk.FormatR8Unorm, vk.FormatR8g8Unorm}},
	{avutil.PixelFormatP210LE, vk.FormatG10x6B10x6r10x62plane422Unorm3pack16, []vk.Format{vk.FormatR16Unorm, vk.FormatR16g16Unorm}},
	{avutil.PixelFormatP212LE, vk.FormatG12x4B12x4r12x42plane422Unorm3pack16, []vk.Format{vk.FormatR16Unorm, vk.FormatR16g16Unorm}},
	{avutil.PixelFormatP216LE, vk.FormatG16B16r162plane422Unorm, []vk.Format{vk.FormatR16Unorm, vk.FormatR16g16Unorm}},
	{avutil.PixelFormatNV24, vk.FormatG8B8r82plane444Unorm, []vk.Format{vk.FormatR8Unorm, vk.FormatR8g8Unorm}},
	{avutil.PixelFormatP410LE, vk.FormatG10x6B10x6r10x62plane444Unorm3pack16, []vk.Format{vk.FormatR16Unorm, vk.FormatR16g16Unorm}},
	{avutil.PixelFormatP412LE, vk.FormatG12x4B12x4r12x42plane444Unorm3pack16, []vk.Format{vk.FormatR16Unorm, vk.FormatR16g16Unorm}},
	{avutil.PixelFormatP416LE, vk.FormatG16B16r162plane444Unorm, []vk.Format{vk.FormatR16Unorm, vk.FormatR16g16Unorm}},
	{avutil.PixelFormatYUV420P, vk.FormatG8B8R83plane420Unorm, []vk.Format{vk.FormatR8Unorm, vk.FormatR8Unorm, vk.FormatR8Unorm}},
	{avutil.PixelFormatYUV420P10LE, vk.FormatG16B16R163plane420Unorm, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatYUV420P12LE, vk.FormatG16B16R163plane420Unorm, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatYUV420P16LE, vk.FormatG16B16R163plane420Unorm, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatYUV422P, vk.FormatG8B8R83plane422Unorm, []vk.Format{vk.FormatR8Unorm, vk.FormatR8Unorm, vk.FormatR8Unorm}},
	{avutil.PixelFormatYUV422P10LE, vk.FormatG16B16R163plane422Unorm, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatYUV422P12LE, vk.FormatG16B16R163plane422Unorm, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatYUV422P16LE, vk.FormatG16B16R163plane422Unorm, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatYUV444P, vk.FormatG8B8R83plane444Unorm, []vk.Format{vk.FormatR8Unorm, vk.FormatR8Unorm, vk.FormatR8Unorm}},
	{avutil.PixelFormatYUV444P10LE, vk.FormatG16B16R163plane444Unorm, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatYUV444P12LE, vk.FormatG16B16R163plane444Unorm, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatYUV444P16LE, vk.FormatG16B16R163plane444Unorm, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatYUVA420P, 0, []vk.Format{vk.FormatR8Unorm, vk.FormatR8Unorm, vk.FormatR8Unorm, vk.FormatR8Unorm}},
	{avutil.PixelFormatYUVA420P10LE, 0, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatYUVA420P16LE, 0, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatYUVA422P, 0, []vk.Format{vk.FormatR8Unorm, vk.FormatR8Unorm, vk.FormatR8Unorm, vk.FormatR8Unorm}},
	{avutil.PixelFormatYUVA422P10LE, 0, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatYUVA422P12LE, 0, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatYUVA422P16LE, 0, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatYUVA444P, 0, []vk.Format{vk.FormatR8Unorm, vk.FormatR8Unorm, vk.FormatR8Unorm, vk.FormatR8Unorm}},
	{avutil.PixelFormatYUVA444P10LE, 0, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatYUVA444P12LE, 0, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatYUVA444P16LE, 0, []vk.Format{vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm, vk.FormatR16Unorm}},
	{avutil.PixelFormatXV30LE, 0, []vk.Format{vk.FormatA2r10g10b10UnormPack32}},
	{avutil.PixelFormatXV36LE, 0, []vk.Format{vk.FormatR16g16b16a16Unorm}},
	{avutil.PixelFormatXV48LE, 0, []vk.Format{vk.FormatR16g16b16a16Unorm}},
}

// These are the functions of a format that all images need.
const usualFeatures = vk.FormatFeature2SampledImage | vk.FormatFeature2TransferSrc | vk.FormatFeature2TransferDst

// featuresOf returns the functions that the card has for a format.
//
// Parameters:
//   - f: the format.
func (d *Device) featuresOf(f vk.Format) vk.FormatFeatureFlags2 {
	more := &vk.FormatProperties3{SType: vk.StructureTypeFormatProperties3}
	d.onInstance.GetPhysicalDeviceFormatProperties2(d.Physical, f, &vk.FormatProperties2{
		SType: vk.StructureTypeFormatProperties2, Next: pointer(more),
	})
	return more.OptimalTilingFeatures
}

// find returns the format for the images of a pixel format. The member combined is zero if each plane has its own image. The
// result is nil if the card does not support the format.
//
// Parameters:
//   - contents: the pixel format.
//   - usage: the special uses of the images.
//   - separate: use one image for each plane.
func (d *Device) find(contents avutil.PixelFormat, usage vk.ImageUsageFlags, separate bool) *format {
	for _, f := range formats {
		if f.contents != contents {
			continue
		}
		needs := vk.FormatFeatureFlags2(usualFeatures)
		if usage&vk.ImageUsageStorage != 0 {
			needs |= vk.FormatFeature2StorageImage
		}
		for _, plane := range f.planes {
			if d.featuresOf(plane)&needs != needs {
				return nil
			}
		}
		if separate || d.onePlane || f.combined == 0 || d.featuresOf(f.combined)&usualFeatures != usualFeatures {
			f.combined = 0
		}
		return &f
	}
	return nil
}
