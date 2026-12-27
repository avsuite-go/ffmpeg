// A graphics card with Vulkan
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

// Package vulkan adds the type of device "vulkan", which keeps frames in the memory of a graphics card.
//
// It also runs programs on the card. Refer to [Program] and [Device.Submit].
package vulkan

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
)

// TypeName is the name of the type of device.
const TypeName = "vulkan"

func init() { avutil.RegisterDeviceType(&avutil.DeviceType{Name: TypeName, Open: open}) }

// apiVersion is the oldest version of Vulkan that has all necessary functions: 1.3.
const apiVersion = 1<<22 | 3<<12

// validationLayer is the layer that finds incorrect use of Vulkan.
const validationLayer = "VK_LAYER_KHRONOS_validation"

// Device is the [avutil.DeviceDriver] for a graphics card.
type Device struct {
	*vk.Table
	Handle   vk.Device
	Physical vk.PhysicalDevice
	Name     string
	Compute  *Queue // The queue for programs and for copies.
	Decode   *Queue // The queue for the decoders of the card, or nil.
	Encode   *Queue // The queue for the encoders of the card, or nil.

	instance    vk.Instance
	onInstance  *vk.Table // The commands of the instance.
	limits      vk.PhysicalDeviceLimits
	memory      vk.PhysicalDeviceMemoryProperties
	families    []uint32 // The families of all queues.
	queues      []*Queue // One queue for each family.
	contents    []avutil.PixelFormat
	onePlane    bool     // Use one image for each plane, also if the card has a format with all planes.
	unified     bool     // One layout of the images is sufficient. Refer to [Device.layout].
	extensions  []string // The optional extensions that the device uses.
	staging     bufferPool
	submissions sync.Mutex // It protects the states of the images and the order of the submissions.
}

// open connects to a graphics card.
//
// Parameters:
//   - name: the number of the card or a part of its name. Empty selects the fastest type of card.
//   - options: the options. "debug" with the value 1 finds incorrect use of Vulkan. "disable_multiplane" with the value 1 uses
//     one image for each plane.
func open(name string, options map[string]string) (avutil.DeviceDriver, error) {
	if value := options["linear_images"]; value != "" && value != "0" {
		return nil, fmt.Errorf("the option linear_images: %w", avutil.ErrUnsupported)
	}
	table, err := vk.Load()
	if err != nil {
		return nil, err
	}
	d := &Device{onInstance: table, onePlane: isSet(options["disable_multiplane"])}
	if err := d.connect(name, isSet(options["debug"])); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

// isSet tells if the value of an option is not zero and not empty.
//
// Parameters:
//   - value: the value.
func isSet(value string) bool { return value != "" && value != "0" }

// connect makes the instance and the device.
//
// Parameters:
//   - name: selects the card.
//   - debug: use the layer that finds incorrect use of Vulkan.
func (d *Device) connect(name string, debug bool) error {
	if err := d.createInstance(debug); err != nil {
		return err
	}
	if err := d.selectCard(name); err != nil {
		return err
	}
	family, err := d.computeFamily()
	if err != nil {
		return err
	}
	d.families = []uint32{family}
	extensions, err := d.listExtensions()
	if err != nil {
		return err
	}
	decodeFamily, canDecode := d.videoFamily(vk.QueueVideoDecodeKHR, extensions, decodeExtensions, DecodeH264, DecodeHEVC, DecodeVP9, DecodeAV1)
	if slices.Contains(extensions, unifiedLayouts) {
		d.extensions = append(d.extensions, unifiedLayouts)
	}
	encodeFamily, canEncode := d.videoFamily(vk.QueueVideoEncodeKHR, extensions, encodeExtensions, EncodeH264, EncodeHEVC, EncodeAV1)
	if canDecode && !slices.Contains(d.families, decodeFamily) {
		d.families = append(d.families, decodeFamily)
	}
	if canEncode && !slices.Contains(d.families, encodeFamily) {
		d.families = append(d.families, encodeFamily)
	}
	if err := d.createDevice(); err != nil {
		return err
	}
	d.onInstance.GetPhysicalDeviceMemoryProperties(d.Physical, &d.memory)
	d.staging.device, d.staging.usage = d, vk.BufferUsageTransferSrc|vk.BufferUsageTransferDst
	for _, family := range d.families {
		q, err := d.newQueue(family)
		if err != nil {
			return err
		}
		d.queues = append(d.queues, q)
	}
	d.Compute = d.queues[0]
	if canDecode {
		d.Decode = d.queues[slices.Index(d.families, decodeFamily)]
	}
	if canEncode {
		d.Encode = d.queues[slices.Index(d.families, encodeFamily)]
	}
	for _, f := range formats {
		if d.find(f.contents, vk.ImageUsageStorage, false) != nil {
			d.contents = append(d.contents, f.contents)
		}
	}
	return nil
}

// createInstance connects to the driver.
//
// Parameters:
//   - debug: use the layer that finds incorrect use of Vulkan.
func (d *Device) createInstance(debug bool) error {
	info := &vk.InstanceCreateInfo{
		SType: vk.StructureTypeInstanceCreateInfo,
		ApplicationInfo: &vk.ApplicationInfo{
			SType: vk.StructureTypeApplicationInfo, EngineName: vk.Text("ffmpeg-go"), ApiVersion: apiVersion,
		},
	}
	if debug {
		layers := []*byte{vk.Text(validationLayer)}
		info.EnabledLayerCount, info.EnabledLayerNames = 1, &layers[0]
	}
	if err := vk.Check("Vulkan", d.onInstance.CreateInstance(info, &d.instance)); err != nil {
		return err
	}
	d.onInstance.FindInstanceCommands(d.instance)
	return nil
}

// cardOrder gives the order of the types of card, with the usual choice first.
var cardOrder = []vk.PhysicalDeviceType{
	vk.PhysicalDeviceTypeDiscreteGpu, vk.PhysicalDeviceTypeIntegratedGpu, vk.PhysicalDeviceTypeVirtualGpu,
	vk.PhysicalDeviceTypeCpu, vk.PhysicalDeviceTypeOther,
}

// selectCard finds the card and reads its properties.
//
// Parameters:
//   - name: the number of the card or a part of its name, or empty.
func (d *Device) selectCard(name string) error {
	var count uint32
	if err := vk.Check("list of the graphics cards", d.onInstance.EnumeratePhysicalDevices(d.instance, &count, nil)); err != nil {
		return err
	}
	cards := make([]vk.PhysicalDevice, count)
	if count > 0 {
		if err := vk.Check("list of the graphics cards", d.onInstance.EnumeratePhysicalDevices(d.instance, &count, &cards[0])); err != nil {
			return err
		}
	}
	index, numberErr := strconv.Atoi(name)
	best := len(cardOrder)
	for i, card := range cards[:count] {
		p := &vk.PhysicalDeviceProperties2{SType: vk.StructureTypePhysicalDeviceProperties2}
		d.onInstance.GetPhysicalDeviceProperties2(card, p)
		text, _, _ := strings.Cut(string(p.Properties.DeviceName[:]), "\x00")
		order := slices.Index(cardOrder, p.Properties.DeviceType)
		switch {
		case name == "" && order < best:
			best = order
		case name != "" && numberErr == nil && i == index:
		case name != "" && numberErr != nil && d.Physical == 0 && strings.Contains(strings.ToLower(text), strings.ToLower(name)):
		default:
			continue
		}
		if p.Properties.ApiVersion < apiVersion {
			return fmt.Errorf("the driver of %s is too old, because it does not have Vulkan 1.3: %w", text, avutil.ErrUnsupported)
		}
		d.Physical, d.Name, d.limits = card, text, p.Properties.Limits
	}
	if d.Physical == 0 {
		if name != "" {
			return fmt.Errorf("the computer has no graphics card %q with Vulkan", name)
		}
		return fmt.Errorf("the computer has no graphics card with Vulkan: %w", avutil.ErrUnsupported)
	}
	return nil
}

// computeFamily finds the family of queues that can run programs. The first one is the usual one of the card, and it can also
// copy frames.
func (d *Device) computeFamily() (uint32, error) {
	if family, ok := d.findFamily(vk.QueueCompute); ok {
		return family, nil
	}
	return 0, fmt.Errorf("the graphics card cannot run programs: %w", avutil.ErrUnsupported)
}

// findFamily returns the first family of queues with a function. The second result is false if there is none.
//
// Parameters:
//   - function: the function.
func (d *Device) findFamily(function vk.QueueFlags) (uint32, bool) {
	var count uint32
	d.onInstance.GetPhysicalDeviceQueueFamilyProperties2(d.Physical, &count, nil)
	families := make([]vk.QueueFamilyProperties2, count)
	for i := range families {
		families[i].SType = vk.StructureTypeQueueFamilyProperties2
	}
	d.onInstance.GetPhysicalDeviceQueueFamilyProperties2(d.Physical, &count, vk.First(families))
	for i, f := range families[:count] {
		if f.QueueFamilyProperties.QueueFlags&function != 0 {
			return uint32(i), true
		}
	}
	return 0, false
}

// features contains the optional functions of a card.
type features struct {
	base vk.PhysicalDeviceFeatures2
	v12  vk.PhysicalDeviceVulkan12Features
	v13  vk.PhysicalDeviceVulkan13Features

	// These structures are only for cards with the related extension.
	vp9          vk.PhysicalDeviceVideoDecodeVP9FeaturesKHR
	av1          vk.PhysicalDeviceVideoEncodeAV1FeaturesKHR
	maintenance1 vk.PhysicalDeviceVideoMaintenance1FeaturesKHR
	unified      vk.PhysicalDeviceUnifiedImageLayoutsFeaturesKHR
}

// newFeatures returns connected structures without functions.
func newFeatures() *features {
	f := &features{}
	f.base.SType = vk.StructureTypePhysicalDeviceFeatures2
	f.v12.SType = vk.StructureTypePhysicalDeviceVulkan12Features
	f.v13.SType = vk.StructureTypePhysicalDeviceVulkan13Features
	f.base.Next = unsafe.Pointer(&f.v12)
	f.v12.Next = unsafe.Pointer(&f.v13)
	return f
}

// extend connects the structures for extensions.
//
// Parameters:
//   - extensions: the extensions.
func (f *features) extend(extensions []string) {
	f.vp9.SType = vk.StructureTypePhysicalDeviceVideoDecodeVP9FeaturesKHR
	f.av1.SType = vk.StructureTypePhysicalDeviceVideoEncodeAV1FeaturesKHR
	f.maintenance1.SType = vk.StructureTypePhysicalDeviceVideoMaintenance1FeaturesKHR
	f.unified.SType = vk.StructureTypePhysicalDeviceUnifiedImageLayoutsFeaturesKHR
	next := &f.v13.Next
	for _, e := range []struct {
		extension string
		structure unsafe.Pointer
		next      *unsafe.Pointer
	}{
		{DecodeVP9, unsafe.Pointer(&f.vp9), &f.vp9.Next},
		{EncodeAV1, unsafe.Pointer(&f.av1), &f.av1.Next},
		{maintenance1, unsafe.Pointer(&f.maintenance1), &f.maintenance1.Next},
		{unifiedLayouts, unsafe.Pointer(&f.unified), &f.unified.Next},
	} {
		if slices.Contains(extensions, e.extension) {
			*next = e.structure
			next = e.next
		}
	}
}

// necessary returns the functions that this package needs. The key is the name in Vulkan.
func (f *features) necessary() map[string]*vk.Bool32 {
	return map[string]*vk.Bool32{
		"shaderStorageImageReadWithoutFormat":       &f.base.Features.ShaderStorageImageReadWithoutFormat,
		"shaderStorageImageWriteWithoutFormat":      &f.base.Features.ShaderStorageImageWriteWithoutFormat,
		"runtimeDescriptorArray":                    &f.v12.RuntimeDescriptorArray,
		"scalarBlockLayout":                         &f.v12.ScalarBlockLayout,
		"shaderSampledImageArrayNonUniformIndexing": &f.v12.ShaderSampledImageArrayNonUniformIndexing,
		"shaderStorageImageArrayNonUniformIndexing": &f.v12.ShaderStorageImageArrayNonUniformIndexing,
		"timelineSemaphore":                         &f.v12.TimelineSemaphore,
		"maintenance4":                              &f.v13.Maintenance4, // The size of the groups of a program is a constant.
		"synchronization2":                          &f.v13.Synchronization2,
	}
}

// createDevice connects to the selected card.
func (d *Device) createDevice() error {
	available, enabled := newFeatures(), newFeatures()
	available.extend(d.extensions)
	enabled.extend(d.extensions)
	d.onInstance.GetPhysicalDeviceFeatures2(d.Physical, &available.base)
	enable := enabled.necessary()
	for name, value := range available.necessary() {
		if *value == 0 {
			return fmt.Errorf("the graphics card %s does not have the function %s: %w", d.Name, name, avutil.ErrUnsupported)
		}
		*enable[name] = 1
	}
	enabled.vp9.VideoDecodeVP9 = available.vp9.VideoDecodeVP9
	enabled.av1.VideoEncodeAV1 = available.av1.VideoEncodeAV1
	enabled.maintenance1.VideoMaintenance1 = available.maintenance1.VideoMaintenance1
	enabled.unified.UnifiedImageLayouts = available.unified.UnifiedImageLayouts
	enabled.unified.UnifiedImageLayoutsVideo = available.unified.UnifiedImageLayoutsVideo
	d.unified = available.unified.UnifiedImageLayouts != 0 && (len(d.families) == 1 || available.unified.UnifiedImageLayoutsVideo != 0)
	priority := float32(1)
	queues := []vk.DeviceQueueCreateInfo{}
	for _, family := range d.families {
		queues = append(queues, vk.DeviceQueueCreateInfo{
			SType: vk.StructureTypeDeviceQueueCreateInfo, QueueFamilyIndex: family, QueueCount: 1, QueuePriorities: &priority,
		})
	}
	info := &vk.DeviceCreateInfo{
		SType: vk.StructureTypeDeviceCreateInfo, Next: unsafe.Pointer(&enabled.base),
		QueueCreateInfoCount: uint32(len(queues)), QueueCreateInfos: &queues[0],
	}
	names := []*byte{}
	for _, name := range d.extensions {
		names = append(names, vk.Text(name))
	}
	info.EnabledExtensionCount, info.EnabledExtensionNames = uint32(len(names)), vk.First(names)
	if err := vk.Check("connection to "+d.Name, d.onInstance.CreateDevice(d.Physical, info, &d.Handle)); err != nil {
		return err
	}
	d.Table = d.onInstance.ForDevice(d.Handle)
	return nil
}

// Constraints implements [avutil.DeviceDriver].
func (d *Device) Constraints() avutil.DeviceConstraints {
	size := int(d.limits.MaxImageDimension2D)
	return avutil.DeviceConstraints{
		Formats: []avutil.PixelFormat{avutil.PixelFormatVULKAN}, Contents: d.contents,
		MinWidth: 1, MinHeight: 1, MaxWidth: size, MaxHeight: size,
	}
}

// Close implements [avutil.DeviceDriver].
func (d *Device) Close() {
	if d.Table != nil {
		d.DeviceWaitIdle(d.Handle)
		d.staging.close()
		for _, q := range d.queues {
			q.close()
		}
		d.DestroyDevice(d.Handle)
	}
	if d.instance != 0 {
		d.onInstance.DestroyInstance(d.instance)
	}
}

// DeviceOf returns the graphics card that holds the frames of a pool.
//
// Parameters:
//   - p: the pool. It can be nil.
func DeviceOf(p *avutil.SurfacePool) (*Device, error) {
	if p != nil {
		if d, ok := p.Device.Driver.(*Device); ok {
			return d, nil
		}
	}
	return nil, errors.New("the frames are not in the memory of a Vulkan device; use the filter hwupload")
}
