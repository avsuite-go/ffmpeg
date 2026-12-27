// Work for a graphics card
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

package vulkan

import (
	"math"
	"sync"

	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
)

// maxPending is the largest number of submissions that a queue can have at the same time.
const maxPending = 16

// These are the numbers of descriptors for one submission.
const (
	maxSets        = 32
	maxDescriptors = 512
)

// Queue does the work of the card in the order of the submissions. Its semaphore counts the submissions that are complete.
type Queue struct {
	device    *Device
	handle    vk.Queue
	family    uint32
	semaphore vk.Semaphore
	last      uint64 // The number of the last submission.

	mutex    sync.Mutex  // It protects the list of the submissions.
	commands []*Commands // The oldest submission is the first one.
}

// Point is a position in the work of a queue. The zero value is always complete.
type Point struct {
	queue *Queue
	value uint64
}

// Commands contains the commands of one submission.
type Commands struct {
	*Device
	Buffer vk.CommandBuffer

	queue       *Queue
	pool        vk.CommandPool
	descriptors vk.DescriptorPool
	value       uint64 // The number of its last submission.
}

// newQueue prepares the first queue of a family.
//
// Parameters:
//   - family: the number of the family.
func (d *Device) newQueue(family uint32) (*Queue, error) {
	q := &Queue{device: d, family: family}
	d.GetDeviceQueue(d.Handle, family, 0, &q.handle)
	kind := &vk.SemaphoreTypeCreateInfo{SType: vk.StructureTypeSemaphoreTypeCreateInfo, SemaphoreType: vk.SemaphoreTypeTimeline}
	info := &vk.SemaphoreCreateInfo{SType: vk.StructureTypeSemaphoreCreateInfo, Next: pointer(kind)}
	if err := vk.Check("semaphore", d.CreateSemaphore(d.Handle, info, &q.semaphore)); err != nil {
		return nil, err
	}
	return q, nil
}

// close releases the resources of the queue. The card has no more work.
func (q *Queue) close() {
	for _, c := range q.commands {
		c.close()
	}
	q.device.DestroySemaphore(q.device.Handle, q.semaphore)
}

// newCommands makes the resources for a submission.
func (q *Queue) newCommands() (*Commands, error) {
	c := &Commands{Device: q.device, queue: q}
	pool := &vk.CommandPoolCreateInfo{SType: vk.StructureTypeCommandPoolCreateInfo, QueueFamilyIndex: q.family}
	if err := vk.Check("command pool", c.CreateCommandPool(c.Handle, pool, &c.pool)); err != nil {
		return nil, err
	}
	buffer := &vk.CommandBufferAllocateInfo{
		SType: vk.StructureTypeCommandBufferAllocateInfo, CommandPool: c.pool, Level: vk.CommandBufferLevelPrimary, CommandBufferCount: 1,
	}
	sizes := []vk.DescriptorPoolSize{
		{Type: vk.DescriptorTypeCombinedImageSampler, DescriptorCount: maxDescriptors},
		{Type: vk.DescriptorTypeStorageImage, DescriptorCount: maxDescriptors},
		{Type: vk.DescriptorTypeStorageBuffer, DescriptorCount: maxDescriptors},
	}
	descriptors := &vk.DescriptorPoolCreateInfo{
		SType: vk.StructureTypeDescriptorPoolCreateInfo, MaxSets: maxSets, PoolSizeCount: uint32(len(sizes)), PoolSizes: &sizes[0],
	}
	err := vk.Check("command buffer", c.AllocateCommandBuffers(c.Handle, buffer, &c.Buffer))
	if err == nil {
		err = vk.Check("descriptor pool", c.CreateDescriptorPool(c.Handle, descriptors, &c.descriptors))
	}
	if err != nil {
		c.close()
		return nil, err
	}
	return c, nil
}

// close releases the resources.
func (c *Commands) close() {
	c.DestroyDescriptorPool(c.Handle, c.descriptors)
	c.DestroyCommandPool(c.Handle, c.pool)
}

// next returns resources without a use. It waits if the queue has too much work. Other queues can get work at the same time.
func (q *Queue) next() (*Commands, error) {
	oldest, err := q.takeOldest()
	if err != nil {
		return nil, err
	} else if oldest == nil {
		return q.newCommands()
	}
	if err = (Point{q, oldest.value}).Wait(); err == nil {
		err = vk.Check("command pool", oldest.ResetCommandPool(oldest.Handle, oldest.pool, 0))
	}
	if err == nil {
		err = vk.Check("descriptor pool", oldest.ResetDescriptorPool(oldest.Handle, oldest.descriptors, 0))
	}
	if err != nil {
		q.add(oldest) // The queue releases it.
		return nil, err
	}
	return oldest, nil
}

// takeOldest removes the oldest submission from the list if it is complete or if the list is full. Otherwise, the result is nil.
func (q *Queue) takeOldest() (*Commands, error) {
	q.mutex.Lock()
	defer q.mutex.Unlock()
	if len(q.commands) == 0 {
		return nil, nil
	}
	oldest := q.commands[0]
	done, err := Point{q, oldest.value}.done()
	if err != nil || !done && len(q.commands) < maxPending {
		return nil, err
	}
	q.commands = q.commands[1:]
	return oldest, nil
}

// add puts a submission at the end of the list.
//
// Parameters:
//   - c: the submission.
func (q *Queue) add(c *Commands) {
	q.mutex.Lock()
	defer q.mutex.Unlock()
	q.commands = append(q.commands, c)
}

// done tells if the work until the point is complete.
func (p Point) done() (bool, error) {
	if p.queue == nil {
		return true, nil
	}
	var value uint64
	d := p.queue.device
	err := vk.Check("progress of the graphics card", d.GetSemaphoreCounterValue(d.Handle, p.queue.semaphore, &value))
	return value >= p.value, err
}

// Wait waits until the work until the point is complete.
func (p Point) Wait() error {
	if p.queue == nil {
		return nil
	}
	value := p.value
	info := &vk.SemaphoreWaitInfo{
		SType: vk.StructureTypeSemaphoreWaitInfo, SemaphoreCount: 1, Semaphores: &p.queue.semaphore, Values: &value,
	}
	d := p.queue.device
	return vk.Check("work of the graphics card", d.WaitSemaphores(d.Handle, info, math.MaxUint64))
}

// Access tells how a submission uses an image.
type Access struct {
	Image  *Image
	Layout vk.ImageLayout // Refer to [Device.layout].
	Flags  vk.AccessFlags2
	Stage  vk.PipelineStageFlags2
}

// Sample is the access of a program that reads an image through a sampler.
//
// Parameters:
//   - image: the image.
func Sample(image *Image) Access {
	return Access{image, vk.ImageLayoutShaderReadOnlyOptimal, vk.Access2ShaderRead, vk.PipelineStage2ComputeShader}
}

// Load is the access of a program that reads an image without a sampler.
//
// Parameters:
//   - image: the image.
func Load(image *Image) Access {
	return Access{image, vk.ImageLayoutGeneral, vk.Access2ShaderRead, vk.PipelineStage2ComputeShader}
}

// Store is the access of a program that writes an image. The program can also read it.
//
// Parameters:
//   - image: the image.
func Store(image *Image) Access {
	return Access{image, vk.ImageLayoutGeneral, vk.Access2ShaderRead | vk.Access2ShaderWrite, vk.PipelineStage2ComputeShader}
}

// Submit gives work to a queue and does not wait for it. The driver starts it after all earlier work that changes the same images.
// The result is the point where the work is complete.
//
// Parameters:
//   - q: the queue.
//   - images: the images that the work uses. An image can be in the list only one time.
//   - record: writes the commands. It must be fast, because other work for the card cannot be recorded at the same time.
func (d *Device) Submit(q *Queue, images []Access, record func(c *Commands) error) (Point, error) {
	c, err := q.next()
	if err != nil {
		return Point{}, err
	}
	d.submissions.Lock()
	defer d.submissions.Unlock()
	submitted := false
	defer func() {
		if submitted {
			q.add(c)
		} else {
			c.close()
		}
	}()
	begin := &vk.CommandBufferBeginInfo{SType: vk.StructureTypeCommandBufferBeginInfo, Flags: vk.CommandBufferUsageOneTimeSubmit}
	if err := vk.Check("command buffer", c.BeginCommandBuffer(c.Buffer, begin)); err != nil {
		return Point{}, err
	}
	waits := c.prepare(images)
	if err := record(c); err != nil {
		return Point{}, err
	}
	if err := vk.Check("command buffer", c.EndCommandBuffer(c.Buffer)); err != nil {
		return Point{}, err
	}
	signal := &vk.SemaphoreSubmitInfo{
		SType: vk.StructureTypeSemaphoreSubmitInfo, Semaphore: q.semaphore, Value: q.last + 1, StageMask: vk.PipelineStage2AllCommands,
	}
	submit := &vk.SubmitInfo2{
		SType:                  vk.StructureTypeSubmitInfo2,
		WaitSemaphoreInfoCount: uint32(len(waits)), WaitSemaphoreInfos: vk.First(waits),
		CommandBufferInfoCount:   1,
		CommandBufferInfos:       &vk.CommandBufferSubmitInfo{SType: vk.StructureTypeCommandBufferSubmitInfo, CommandBuffer: c.Buffer},
		SignalSemaphoreInfoCount: 1, SignalSemaphoreInfos: signal,
	}
	if err := vk.Check("work for the graphics card", d.QueueSubmit2(q.handle, 1, submit, 0)); err != nil {
		return Point{}, err
	}
	submitted = true
	q.last++
	c.value = q.last
	point := Point{q, q.last}
	for _, a := range images {
		d.remember(a, point)
	}
	return point, nil
}

// use is the use of an image by a submission.
type use struct {
	Point
	stage vk.PipelineStageFlags2
	flags vk.AccessFlags2
}

// writes contains all types of access that change an image.
const writes = vk.Access2ShaderWrite | vk.Access2TransferWrite | vk.Access2VideoDecodeWriteKHR | vk.Access2VideoEncodeWriteKHR

// layout returns the layout for a type of access. If the card supports it, one layout is sufficient for all types. Two queues can
// then read an image at the same time.
//
// Parameters:
//   - usual: the layout for cards that need different layouts.
func (d *Device) layout(usual vk.ImageLayout) vk.ImageLayout {
	if d.unified {
		return vk.ImageLayoutGeneral
	}
	return usual
}

// changes tells if a submission changes an image or its layout. It must then wait for all earlier work with the image.
// Otherwise, it waits only for the last change.
//
// Parameters:
//   - a: the use of the image.
func (d *Device) changes(a Access) bool {
	return a.Flags&writes != 0 || d.layout(a.Layout) != a.Image.layout
}

// remember keeps the use of an image for the subsequent submissions.
//
// Parameters:
//   - a: the use.
//   - point: the end of the submission.
func (d *Device) remember(a Access, point Point) {
	i, u := a.Image, use{point, a.Stage, a.Flags}
	if d.changes(a) {
		i.layout, i.changed, i.reads = d.layout(a.Layout), u, i.reads[:0]
		return
	}
	for n := range i.reads {
		if r := &i.reads[n]; r.queue == point.queue {
			r.value, r.stage, r.flags = point.value, r.stage|u.stage, r.flags|u.flags
			return
		}
	}
	i.reads = append(i.reads, u)
}

// prepare changes the images to the necessary layouts. The result contains the points of the other queues that the submission
// waits for. An earlier submission to the same queue needs only the barrier.
//
// Parameters:
//   - images: the images that the work uses.
func (c *Commands) prepare(images []Access) (waits []vk.SemaphoreSubmitInfo) {
	var barriers []vk.ImageMemoryBarrier2
	for _, a := range images {
		var stage vk.PipelineStageFlags2
		var flags vk.AccessFlags2
		follow := func(u use) {
			if u.queue == c.queue {
				stage, flags = stage|u.stage, flags|u.flags
			} else if u.queue != nil {
				waits = append(waits, vk.SemaphoreSubmitInfo{
					SType: vk.StructureTypeSemaphoreSubmitInfo, Semaphore: u.queue.semaphore, Value: u.value,
					StageMask: vk.PipelineStage2AllCommands,
				})
				stage |= vk.PipelineStage2AllCommands // The semaphore also gives access to the memory.
			}
		}
		follow(a.Image.changed)
		if c.changes(a) {
			for _, r := range a.Image.reads {
				follow(r)
			}
		}
		for _, image := range a.Image.images {
			barriers = append(barriers, vk.ImageMemoryBarrier2{
				SType:        vk.StructureTypeImageMemoryBarrier2,
				SrcStageMask: stage, SrcAccessMask: flags, OldLayout: a.Image.layout,
				DstStageMask: a.Stage, DstAccessMask: a.Flags, NewLayout: c.layout(a.Layout),
				SrcQueueFamilyIndex: vk.QueueFamilyIgnored, DstQueueFamilyIndex: vk.QueueFamilyIgnored,
				Image:            image,
				SubresourceRange: vk.ImageSubresourceRange{AspectMask: vk.ImageAspectColor, LevelCount: 1, LayerCount: vk.RemainingArrayLayers},
			})
		}
	}
	if len(barriers) > 0 {
		c.CmdPipelineBarrier2(c.Buffer, &vk.DependencyInfo{
			SType: vk.StructureTypeDependencyInfo, ImageMemoryBarrierCount: uint32(len(barriers)), ImageMemoryBarriers: &barriers[0],
		})
	}
	return waits
}
