// Programs for a graphics card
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

// Ported to Go from libavutil/vulkan.c in FFmpeg 9.1.

package vulkan

import (
	"errors"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
)

// Kind is the type of a resource of a program.
type Kind = vk.DescriptorType

// These are the types of resources.
const (
	Sampled = vk.DescriptorTypeCombinedImageSampler // Images that a program reads through a sampler.
	Storage = vk.DescriptorTypeStorageImage         // Images that a program reads and writes without a sampler.
	Memory  = vk.DescriptorTypeStorageBuffer        // Memory that is not an image.
)

// Binding describes one resource of a program. An array of images is one resource.
type Binding struct {
	Kind  Kind
	Count int // The number of elements.
}

// Source describes a program.
type Source struct {
	Code      []byte      // The program in the format SPIR-V.
	Constants []int32     // The values of the constants 0, 1, and so on.
	LocalSize [3]int      // The number of pixels in a group. The programs have it in the constants 253 to 255.
	Sets      [][]Binding // The resources of each set.
	Push      int         // The number of bytes that change for each frame.
	Nearest   bool        // The samplers do not mix adjacent pixels.
}

// Program is a program that is ready to run.
type Program struct {
	device   *Device
	source   Source
	sampler  vk.Sampler
	sets     []vk.DescriptorSetLayout
	layout   vk.PipelineLayout
	pipeline vk.Pipeline
}

// firstSizeConstant is the number of the constant with the width of a group.
const firstSizeConstant = 253

// NewProgram prepares a program. The caller must close it after its work is complete.
//
// Parameters:
//   - s: the description.
func (d *Device) NewProgram(s Source) (*Program, error) {
	p := &Program{device: d, source: s}
	if err := p.create(); err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

// create makes the parts of the program.
func (p *Program) create() error {
	d := p.device
	sampler := &vk.SamplerCreateInfo{
		SType: vk.StructureTypeSamplerCreateInfo, MagFilter: vk.FilterLinear, MinFilter: vk.FilterLinear,
		AddressModeU: vk.SamplerAddressModeClampToEdge, AddressModeV: vk.SamplerAddressModeClampToEdge, AddressModeW: vk.SamplerAddressModeClampToEdge,
	}
	if p.source.Nearest {
		sampler.MagFilter, sampler.MinFilter = vk.FilterNearest, vk.FilterNearest
	}
	if err := vk.Check("sampler", d.CreateSampler(d.Handle, sampler, &p.sampler)); err != nil {
		return err
	}
	for _, set := range p.source.Sets {
		bindings := []vk.DescriptorSetLayoutBinding{}
		for i, b := range set {
			bindings = append(bindings, vk.DescriptorSetLayoutBinding{
				Binding: uint32(i), DescriptorType: b.Kind, DescriptorCount: uint32(b.Count), StageFlags: vk.ShaderStageCompute,
			})
		}
		info := &vk.DescriptorSetLayoutCreateInfo{
			SType: vk.StructureTypeDescriptorSetLayoutCreateInfo, BindingCount: uint32(len(bindings)), Bindings: vk.First(bindings),
		}
		var layout vk.DescriptorSetLayout
		if err := vk.Check("resources of a program", d.CreateDescriptorSetLayout(d.Handle, info, &layout)); err != nil {
			return err
		}
		p.sets = append(p.sets, layout)
	}
	layout := &vk.PipelineLayoutCreateInfo{
		SType: vk.StructureTypePipelineLayoutCreateInfo, SetLayoutCount: uint32(len(p.sets)), SetLayouts: vk.First(p.sets),
	}
	if p.source.Push > 0 {
		layout.PushConstantRangeCount = 1
		layout.PushConstantRanges = &vk.PushConstantRange{StageFlags: vk.ShaderStageCompute, Size: uint32(p.source.Push)}
	}
	if err := vk.Check("resources of a program", d.CreatePipelineLayout(d.Handle, layout, &p.layout)); err != nil {
		return err
	}
	return p.compile()
}

// compile gives the code and its constants to the driver.
func (p *Program) compile() error {
	d := p.device
	code := make([]uint32, len(p.source.Code)/4) // The driver needs the correct alignment.
	copy(unsafe.Slice((*byte)(unsafe.Pointer(vk.First(code))), 4*len(code)), p.source.Code)
	info := &vk.ShaderModuleCreateInfo{SType: vk.StructureTypeShaderModuleCreateInfo, CodeSize: uint(4 * len(code)), Code: vk.First(code)}
	var module vk.ShaderModule
	if err := vk.Check("program for the graphics card", d.CreateShaderModule(d.Handle, info, &module)); err != nil {
		return err
	}
	defer d.DestroyShaderModule(d.Handle, module)

	values := append([]int32{}, p.source.Constants...)
	entries := []vk.SpecializationMapEntry{}
	for i := range values {
		entries = append(entries, vk.SpecializationMapEntry{ConstantID: uint32(i), Offset: uint32(4 * i), Size: 4})
	}
	for i, size := range p.source.LocalSize {
		entries = append(entries, vk.SpecializationMapEntry{ConstantID: uint32(firstSizeConstant + i), Offset: uint32(4 * len(values)), Size: 4})
		values = append(values, int32(size))
	}
	constants := &vk.SpecializationInfo{
		MapEntryCount: uint32(len(entries)), MapEntries: &entries[0], DataSize: uint(4 * len(values)), Data: pointer(&values[0]),
	}
	pipeline := &vk.ComputePipelineCreateInfo{
		SType: vk.StructureTypeComputePipelineCreateInfo, Layout: p.layout,
		Stage: vk.PipelineShaderStageCreateInfo{
			SType: vk.StructureTypePipelineShaderStageCreateInfo, Stage: vk.ShaderStageCompute, Module: module,
			Name: vk.Text("main"), SpecializationInfo: constants,
		},
	}
	return vk.Check("program for the graphics card", d.CreateComputePipelines(d.Handle, 0, 1, pipeline, &p.pipeline))
}

// Close releases the program. A nil program is permitted.
func (p *Program) Close() {
	if p == nil {
		return
	}
	d := p.device
	d.DestroyPipeline(d.Handle, p.pipeline)
	d.DestroyPipelineLayout(d.Handle, p.layout)
	for _, set := range p.sets {
		d.DestroyDescriptorSetLayout(d.Handle, set)
	}
	d.DestroySampler(d.Handle, p.sampler)
}

// Resource is the value of one resource: images for the types [Sampled] and [Storage], or memory.
type Resource struct {
	Image  *Image
	Buffer *Buffer
}

// Run adds a call of a program to the commands.
//
// Parameters:
//   - p: the program.
//   - sets: the resources, in the same order as in the description of the program.
//   - push: the values that change for each frame, or nil.
//   - width, height: the number of pixels to calculate.
//   - depth: the number of groups in the third dimension.
func (c *Commands) Run(p *Program, sets [][]Resource, push unsafe.Pointer, width, height, depth int) error {
	info := &vk.DescriptorSetAllocateInfo{
		SType: vk.StructureTypeDescriptorSetAllocateInfo, DescriptorPool: c.descriptors,
		DescriptorSetCount: uint32(len(p.sets)), SetLayouts: vk.First(p.sets),
	}
	handles := make([]vk.DescriptorSet, len(p.sets))
	if err := vk.Check("resources of a program", c.AllocateDescriptorSets(c.Handle, info, vk.First(handles))); err != nil {
		return err
	}
	var writes []vk.WriteDescriptorSet
	for s, set := range sets {
		for b, r := range set {
			w, err := p.write(p.source.Sets[s][b], r)
			if err != nil {
				return err
			}
			w.DstSet, w.DstBinding = handles[s], uint32(b)
			writes = append(writes, w)
		}
	}
	c.UpdateDescriptorSets(c.Handle, uint32(len(writes)), vk.First(writes), 0, nil)
	c.CmdBindPipeline(c.Buffer, vk.PipelineBindPointCompute, p.pipeline)
	c.CmdBindDescriptorSets(c.Buffer, vk.PipelineBindPointCompute, p.layout, 0, uint32(len(handles)), vk.First(handles), 0, nil)
	if push != nil {
		c.CmdPushConstants(c.Buffer, p.layout, vk.ShaderStageCompute, 0, uint32(p.source.Push), push)
	}
	size := p.source.LocalSize
	c.CmdDispatch(c.Buffer, uint32((width+size[0]-1)/size[0]), uint32((height+size[1]-1)/size[1]), uint32(depth))
	return nil
}

// WaitForPrograms makes the results of the programs before this command available to the programs after it.
func (c *Commands) WaitForPrograms() {
	c.CmdPipelineBarrier2(c.Buffer, &vk.DependencyInfo{
		SType: vk.StructureTypeDependencyInfo, MemoryBarrierCount: 1, MemoryBarriers: &vk.MemoryBarrier2{
			SType:        vk.StructureTypeMemoryBarrier2,
			SrcStageMask: vk.PipelineStage2ComputeShader, SrcAccessMask: vk.Access2ShaderWrite,
			DstStageMask: vk.PipelineStage2ComputeShader, DstAccessMask: vk.Access2ShaderRead | vk.Access2ShaderWrite,
		},
	})
}

// write describes the value of one resource for the driver.
//
// Parameters:
//   - b: the resource.
//   - r: the value.
func (p *Program) write(b Binding, r Resource) (vk.WriteDescriptorSet, error) {
	w := vk.WriteDescriptorSet{SType: vk.StructureTypeWriteDescriptorSet, DescriptorType: b.Kind, DescriptorCount: uint32(b.Count)}
	if b.Kind == Memory {
		w.BufferInfo = &vk.DescriptorBufferInfo{Buffer: r.Buffer.Handle, Range: vk.WholeSize}
		return w, nil
	}
	if len(r.Image.Planes) != b.Count {
		return w, errors.New("the program needs a different number of planes")
	}
	images := []vk.DescriptorImageInfo{}
	for _, plane := range r.Image.Planes {
		view := vk.DescriptorImageInfo{ImageView: plane.View, ImageLayout: vk.ImageLayoutGeneral}
		if b.Kind == Sampled {
			view.Sampler, view.ImageLayout = p.sampler, p.device.layout(vk.ImageLayoutShaderReadOnlyOptimal)
		}
		images = append(images, view)
	}
	w.ImageInfo = &images[0]
	return w, nil
}
