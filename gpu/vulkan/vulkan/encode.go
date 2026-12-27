// Encoders of a graphics card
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

// Ported to Go from libavcodec/vulkan_encode.c in FFmpeg 9.1.

package vulkan

import (
	"errors"
	"fmt"
	"slices"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
)

// EncodeFormat describes the video that an encoder makes.
type EncodeFormat struct {
	Extension string // The necessary extension.
	Operation vk.VideoCodecOperationFlagsKHR
	Contents  avutil.PixelFormat
	Width     int
	Height    int

	// These structures belong to the type of video.
	Profile      unsafe.Pointer
	Capabilities unsafe.Pointer
}

// EncodeSession is an encoder of the card for one stream.
type EncodeSession struct {
	session
	Limits vk.VideoEncodeCapabilitiesKHR

	format  vk.Format
	quality uint32
	queries vk.QueryPool // It has the size of the data of each job.
	unused  []uint32     // The queries that no job uses.
}

// EncodePicture is the work for an encoder. The image is the input. The members Slot and Info describe the picture as a
// reference for later pictures.
type EncodePicture struct {
	VideoReference
	References []VideoReference
	Parameters vk.VideoSessionParametersKHR
	Info       unsafe.Pointer // The structure of the type of video.
	Rate       *vk.VideoEncodeRateControlInfoKHR
	Header     []byte // The data before the picture. [EncodeSession.Padding] tells if it has a correct size.
}

// EncodeJob is a picture that the card encodes.
type EncodeJob struct {
	session *EncodeSession
	buffer  *Buffer
	start   int // The size of the header.
	query   uint32
	done    Point
}

// feedback has the numbers that the card must give for each picture.
const feedback = vk.VideoEncodeFeedbackBitstreamBufferOffsetKHR | vk.VideoEncodeFeedbackBitstreamBytesWrittenKHR

// NewEncodeSession examines the encoder of the card. Call [EncodeSession.Start] before the first picture. The error is
// [avutil.ErrUnsupported] if the card cannot make the video.
//
// Parameters:
//   - f: the format of the video.
func (d *Device) NewEncodeSession(f *EncodeFormat) (*EncodeSession, error) {
	if d.Encode == nil || !slices.Contains(d.extensions, f.Extension) {
		return nil, fmt.Errorf("%s cannot encode this type of video: %w", d.Name, avutil.ErrUnsupported)
	}
	profile, err := newVideoProfile(f.Operation, f.Contents, f.Profile)
	if err != nil {
		return nil, err
	}
	s := &EncodeSession{}
	s.prepare(d.Encode, profile, vk.BufferUsageVideoEncodeDstKHR, f.Width, f.Height)
	s.Limits = vk.VideoEncodeCapabilitiesKHR{SType: vk.StructureTypeVideoEncodeCapabilitiesKHR, Next: f.Capabilities}
	if err := s.examine(pointer(&s.Limits)); err != nil {
		return nil, err
	}
	if s.Limits.SupportedEncodeFeedbackFlags&feedback != feedback {
		return nil, fmt.Errorf("the driver does not give the size of the encoded pictures: %w", avutil.ErrUnsupported)
	}
	formats, err := s.listFormats(vk.ImageUsageVideoEncodeDpbKHR)
	if err != nil {
		return nil, err
	}
	contents := d.find(f.Contents, vk.ImageUsageStorage, false)
	if contents == nil || contents.combined == 0 || !slices.Contains(formats, contents.combined) {
		return nil, fmt.Errorf("the encoder of %s and the pixel format %s: %w", d.Name, f.Contents, avutil.ErrUnsupported)
	}
	s.format = contents.combined
	return s, nil
}

// Start makes the resources. After an error, the caller must close the session.
//
// Parameters:
//   - references: the largest number of references of a picture.
//   - kept: the largest number of pictures that stay available as references.
//   - jobs: the largest number of pictures that the card has at the same time.
//   - quality: the quality level. A higher level is slower.
func (s *EncodeSession) Start(references, kept, jobs int, quality uint32) error {
	if quality >= max(s.Limits.MaxQualityLevels, 1) {
		return fmt.Errorf("the quality level is %d, but the largest one is %d", quality, max(s.Limits.MaxQualityLevels, 1)-1)
	}
	if references > int(s.capabilities.MaxActiveReferencePictures) || kept+1 > int(s.capabilities.MaxDpbSlots) {
		return fmt.Errorf("%d references on %s: %w", kept, s.device.Name, avutil.ErrUnsupported)
	}
	s.References, s.Slots, s.quality = references, kept+1, quality

	// The images must have the size of the blocks of the encoder.
	block := s.Limits.EncodeInputPictureGranularity
	s.extent.Width = uint32(align(int(s.extent.Width), int(max(block.Width, 1))))
	s.extent.Height = uint32(align(int(s.extent.Height), int(max(block.Height, 1))))
	if err := s.create(s.format, vk.VideoSessionCreateAllowEncodeParameterOptimizationsKHR); err != nil {
		return err
	}
	if err := s.createStored(s.format, vk.ImageUsageVideoEncodeDpbKHR); err != nil {
		return err
	}
	numbers := &vk.QueryPoolVideoEncodeFeedbackCreateInfoKHR{
		SType: vk.StructureTypeQueryPoolVideoEncodeFeedbackCreateInfoKHR, Next: pointer(s.profiles.Profiles), EncodeFeedbackFlags: feedback,
	}
	info := &vk.QueryPoolCreateInfo{
		SType: vk.StructureTypeQueryPoolCreateInfo, Next: pointer(numbers), QueryType: vk.QueryTypeVideoEncodeFeedbackKHR, QueryCount: uint32(jobs),
	}
	for i := range jobs {
		s.unused = append(s.unused, uint32(i))
	}
	return vk.Check("size of the encoded pictures", s.device.CreateQueryPool(s.device.Handle, info, &s.queries))
}

// Close releases the encoder after the card has completed its work.
func (s *EncodeSession) Close() {
	s.last.Wait() // After an error, the card does no more work.
	s.device.DestroyQueryPool(s.device.Handle, s.queries)
	s.session.Close()
}

// NewParameters gives the headers of the stream to the driver.
//
// Parameters:
//   - next: the structure of the type of video.
func (s *EncodeSession) NewParameters(next unsafe.Pointer) (vk.VideoSessionParametersKHR, error) {
	return s.session.NewParameters(pointer(&vk.VideoEncodeQualityLevelInfoKHR{
		SType: vk.StructureTypeVideoEncodeQualityLevelInfoKHR, Next: next, QualityLevel: s.quality,
	}))
}

// Headers returns the headers that the driver uses. The driver can change the headers that it got.
//
// Parameters:
//   - p: the headers.
//   - next: the structure of the type of video. It selects the headers.
func (s *EncodeSession) Headers(p vk.VideoSessionParametersKHR, next unsafe.Pointer) ([]byte, error) {
	info := &vk.VideoEncodeSessionParametersGetInfoKHR{
		SType: vk.StructureTypeVideoEncodeSessionParametersGetInfoKHR, Next: next, VideoSessionParameters: p,
	}
	var size uint
	get := func(data *byte) error {
		return vk.Check("headers of the driver", s.device.GetEncodedVideoSessionParametersKHR(s.device.Handle, info, nil, &size, unsafe.Pointer(data)))
	}
	if err := get(nil); err != nil {
		return nil, err
	}
	data := make([]byte, size)
	if err := get(vk.First(data)); err != nil {
		return nil, err
	}
	return data[:size], nil
}

// Padding returns the number of bytes that a header needs at its end, so that the data of the card starts at a correct
// position.
//
// Parameters:
//   - size: the size of the header.
//   - smallest: the size of the smallest unit for the padding.
func (s *EncodeSession) Padding(size, smallest int) int {
	step := int(max(s.capabilities.MinBitstreamBufferOffsetAlignment, 1))
	padding := align(size, step) - size
	for padding > 0 && padding < smallest {
		padding += step
	}
	return padding
}

// capacity is the size of the buffer for an encoded picture. The picture can be larger than its input.
func (s *EncodeSession) capacity() int {
	const headers = 1 << 16
	size := 3*int(s.extent.Width)*int(s.extent.Height) + headers
	return align(size, max(int(s.capabilities.MinBitstreamBufferSizeAlignment), 1))
}

// slot describes a picture in the memory for references.
//
// Parameters:
//   - r: the picture.
func (s *EncodeSession) slot(r *VideoReference) vk.VideoReferenceSlotInfoKHR {
	return vk.VideoReferenceSlotInfoKHR{
		SType: vk.StructureTypeVideoReferenceSlotInfoKHR, Next: r.Info, SlotIndex: int32(r.Slot), PictureResource: s.resource(r),
	}
}

// Encode starts to encode a picture. It does not wait for the card. The number of jobs cannot be larger than the number for
// [EncodeSession.Start].
//
// Parameters:
//   - p: the picture.
func (s *EncodeSession) Encode(p *EncodePicture) (job *EncodeJob, err error) {
	if p.Image == nil || p.Image.source == 0 {
		return nil, errors.New("the encoder cannot read the frame, because it is not in a pool of the same card")
	}
	job = &EncodeJob{session: s, start: len(p.Header), query: s.unused[0]}
	if job.buffer, err = s.data.take(s.capacity(), true); err != nil {
		return nil, err
	}
	s.unused = s.unused[1:]
	defer func() {
		if err != nil {
			job.Close()
		}
	}()
	copy(job.buffer.Data, p.Header)

	setup := s.slot(&p.VideoReference)
	slots := make([]vk.VideoReferenceSlotInfoKHR, 0, len(p.References)+1)
	for i := range p.References {
		slots = append(slots, s.slot(&p.References[i]))
	}
	input := vk.VideoPictureResourceInfoKHR{
		SType: vk.StructureTypeVideoPictureResourceInfoKHR, ImageViewBinding: p.Image.source, CodedExtent: setup.PictureResource.CodedExtent,
	}
	// The size of the data must be a multiple of the alignment.
	left := len(job.buffer.Data) - job.start
	left -= left % max(int(s.capabilities.MinBitstreamBufferSizeAlignment), 1)
	encode := &vk.VideoEncodeInfoKHR{
		SType: vk.StructureTypeVideoEncodeInfoKHR, Next: p.Info, DstBuffer: job.buffer.Handle, DstBufferOffset: vk.DeviceSize(job.start),
		DstBufferRange: vk.DeviceSize(left), SrcPictureResource: input, SetupReferenceSlot: &setup,
		ReferenceSlotCount: uint32(len(slots)), ReferenceSlots: vk.First(slots),
	}
	current := setup
	current.SlotIndex = -1 // The slot is free until the end of the operation.
	slots = append(slots, current)
	begin := &vk.VideoBeginCodingInfoKHR{
		SType: vk.StructureTypeVideoBeginCodingInfoKHR, VideoSession: s.handle, VideoSessionParameters: p.Parameters,
		ReferenceSlotCount: uint32(len(slots)), ReferenceSlots: vk.First(slots),
	}
	if s.started {
		begin.Next = pointer(p.Rate) // The state of the session must be known.
	}
	images := []Access{
		{p.Image, vk.ImageLayoutVideoEncodeSrcKHR, vk.Access2VideoEncodeReadKHR, vk.PipelineStage2VideoEncodeKHR},
		{s.stored, vk.ImageLayoutVideoEncodeDpbKHR, vk.Access2VideoEncodeReadKHR | vk.Access2VideoEncodeWriteKHR, vk.PipelineStage2VideoEncodeKHR},
	}
	job.done, err = s.device.Submit(s.queue, images, func(c *Commands) error {
		c.CmdResetQueryPool(c.Buffer, s.queries, job.query, 1)
		c.CmdBeginVideoCodingKHR(c.Buffer, begin)
		if !s.started {
			c.CmdControlVideoCodingKHR(c.Buffer, s.control(p.Rate))
		}
		c.CmdBeginQuery(c.Buffer, s.queries, job.query, 0)
		c.CmdEncodeVideoKHR(c.Buffer, encode)
		c.CmdEndQuery(c.Buffer, s.queries, job.query)
		c.CmdEndVideoCodingKHR(c.Buffer, &vk.VideoEndCodingInfoKHR{SType: vk.StructureTypeVideoEndCodingInfoKHR})
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.started, s.last, job.buffer.last = true, job.done, job.done
	return job, nil
}

// control returns the command that prepares the encoder for the first picture.
//
// Parameters:
//   - rate: the control of the bit rate.
func (s *EncodeSession) control(rate *vk.VideoEncodeRateControlInfoKHR) *vk.VideoCodingControlInfoKHR {
	quality := &vk.VideoEncodeQualityLevelInfoKHR{
		SType: vk.StructureTypeVideoEncodeQualityLevelInfoKHR, Next: pointer(rate), QualityLevel: s.quality,
	}
	return &vk.VideoCodingControlInfoKHR{
		SType: vk.StructureTypeVideoCodingControlInfoKHR, Next: pointer(quality),
		Flags: vk.VideoCodingControlResetKHR | vk.VideoCodingControlEncodeRateControlKHR | vk.VideoCodingControlEncodeQualityLevelKHR,
	}
}

// Data waits for the card and returns the header and the encoded picture. The data is valid until [EncodeJob.Close].
func (j *EncodeJob) Data() ([]byte, error) {
	if err := j.done.Wait(); err != nil {
		return nil, err
	}
	var result struct {
		offset, size uint32
		status       vk.QueryResultStatusKHR
	}
	d := j.session.device
	size := uint(unsafe.Sizeof(result))
	err := vk.Check("size of an encoded picture", d.GetQueryPoolResults(d.Handle, j.session.queries, j.query, 1, size, unsafe.Pointer(&result),
		vk.DeviceSize(size), vk.QueryResultWithStatusKHR))
	if err != nil {
		return nil, err
	}
	if result.status != vk.QueryResultStatusCompleteKHR {
		return nil, fmt.Errorf("the graphics card could not encode a picture (status %d)", result.status)
	}
	end := j.start + int(result.offset) + int(result.size)
	if end > len(j.buffer.Data) {
		return nil, errors.New("the graphics card gave an incorrect size of an encoded picture")
	}
	return j.buffer.Data[:end], nil
}

// Close gives the resources back to the session.
func (j *EncodeJob) Close() {
	j.session.data.give(j.buffer, true)
	j.session.unused = append(j.session.unused, j.query)
}
