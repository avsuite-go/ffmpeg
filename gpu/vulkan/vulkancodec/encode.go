// Video encoders of a graphics card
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
// Ported to Go from libavcodec/vulkan_encode.c, libavcodec/vulkan_encode.h and libavcodec/hw_base_encode.c in FFmpeg 9.1.

package vulkancodec

import (
	"errors"
	"fmt"
	"math"
	"math/bits"
	"strings"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/cbs"
	"github.com/avsuite-go/ffmpeg/avcodec/h2645"
	"github.com/avsuite-go/ffmpeg/avcodec/nal"
	"github.com/avsuite-go/ffmpeg/avcodec/sei"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/vulkan"
	"github.com/avsuite-go/ffmpeg/internal/gop"
)

// encoderOptions are the options that all encoders have.
var encoderOptions = strings.Fields("idr_interval b_depth async_depth qp quality rc_mode tune usage content profile level units " +
	"flags q global_quality b maxrate bufsize rc_init_occupancy g bf refs i_qfactor i_qoffset b_qfactor b_qoffset qmin qmax")

// format is the part of an encoder that is different for each type of video.
type format interface {
	// open examines the card, starts the encoder, and sets the headers.
	open(o *avutil.Options) error
	// describe fills the work for a picture. The result is the data before the picture.
	//
	// Parameters:
	//   - p: the picture. The function sets the members of its data.
	//   - w: the work. It has the reference with the slot already.
	describe(p *picture, w *vulkan.EncodePicture) ([]byte, error)
	// padding makes a unit without contents.
	//
	// Parameters:
	//   - size: the size of the unit. It is not less than smallestPadding.
	padding(size int) ([]byte, error)
	// arrange makes packets from an encoded picture.
	//
	// Parameters:
	//   - p: the picture.
	//   - data: the headers and the picture. The function can keep a copy of it.
	arrange(p *picture, data []byte) []finished
}

// finished is a picture with the data of its packet.
type finished struct {
	*picture
	data []byte
	dts  int64
}

// usual contains the usual values of the options that are not the same for all types of video.
type usual struct {
	intraFactor, bFactor, bOffset float64
	least, most                   int // The limits of the quantizer.
}

// smallestPadding is the smallest size of the unit that puts the data of the card at a correct position.
const smallestPadding = 7

// coded is the state of a picture in the memory of the encoder.
type coded struct {
	reference vulkan.VideoReference
	number    int   // The number of references since the last key picture.
	keyOrder  int64 // The number of the last key picture in the order of the display.
	order     int32 // The position of the picture in the order of the display after the last key picture.

	// These members are only for AV1.
	hidden bool       // The decoder shows the picture later.
	shows  []*picture // The hidden pictures that the decoder shows after this picture.
}

// picture is a picture with its references.
type picture = gop.Picture[coded]

// job is a picture that the card encodes.
type job struct {
	*vulkan.EncodeJob
	picture *picture
}

// encoder is the part of an encoder that is the same for all types of video. It implements [avcodec.Encoder] and
// [avcodec.Closer].
type encoder struct {
	format
	parameters avcodec.Parameters
	settings   settings
	warnings   func(string)

	pool    *avutil.SurfacePool
	driver  *vulkan.Device
	session *vulkan.EncodeSession
	headers vk.VideoSessionParametersKHR
	rate    *vk.VideoEncodeRateControlInfoKHR
	stream  *cbs.Stream // It writes the units before a picture.

	queue *gop.Queue[coded]
	jobs  []job
}

// quantizers contains the quantizer for each type of picture.
type quantizers struct{ intra, predicted, bidirectional int }

// settings contains the values that the user can select.
type settings struct {
	flags avcodec.Flags
	jobs  int // The number of pictures that the card has at the same time.

	quality   uint32
	quantizer int // It is negative if the user did not select it.
	mode      int // The control of the bit rate, or automaticRate.
	usage     vk.VideoEncodeUsageInfoKHR

	group gop.Choice

	bitRate, maxRate, buffer, fullness int64
	least, most                        int // The limits of the quantizer, or negative numbers.

	intraFactor, intraOffset, bFactor, bOffset float64
}

const (
	automaticRate = -1

	usualQuantizer = 18 // The quantizer if the user selects no quantizer and no bit rate.
)

// These are the names of the values of the options.
var (
	rateModes = map[string]int{
		"auto": automaticRate, "driver": int(vk.VideoEncodeRateControlModeDefaultKHR), "cqp": int(vk.VideoEncodeRateControlModeDisabledKHR),
		"cbr": int(vk.VideoEncodeRateControlModeCbrKHR), "vbr": int(vk.VideoEncodeRateControlModeVbrKHR),
	}
	tunings = map[string]int{
		"default": int(vk.VideoEncodeTuningModeDefaultKHR), "hq": int(vk.VideoEncodeTuningModeHighQualityKHR), "ll": int(vk.VideoEncodeTuningModeLowLatencyKHR),
		"ull": int(vk.VideoEncodeTuningModeUltraLowLatencyKHR), "lossless": int(vk.VideoEncodeTuningModeLosslessKHR),
	}
	usages = map[string]int{
		"default": int(vk.VideoEncodeUsageDefaultKHR), "transcode": int(vk.VideoEncodeUsageTranscodingKHR), "stream": int(vk.VideoEncodeUsageStreamingKHR),
		"record": int(vk.VideoEncodeUsageRecordingKHR), "conference": int(vk.VideoEncodeUsageConferencingKHR),
	}
	contents = map[string]int{
		"default": int(vk.VideoEncodeContentDefaultKHR), "camera": int(vk.VideoEncodeContentCameraKHR), "desktop": int(vk.VideoEncodeContentDesktopKHR),
		"rendered": int(vk.VideoEncodeContentRenderedKHR),
	}
)

// readSettings reads the options that all encoders have.
//
// Parameters:
//   - o: the options.
//   - u: the usual values for the type of video.
func readSettings(o *avutil.Options, u usual) (settings, error) {
	const largest = math.MaxInt32
	number := func(name string, value float64) float64 {
		return o.Float(name, value, -math.MaxFloat32, math.MaxFloat32)
	}
	amount := func(name string) int64 { return int64(o.Int(name, 0, 0, math.MaxInt)) }
	s := settings{
		flags: avcodec.ReadFlags(o), jobs: o.Int("async_depth", 2, 1, 64), quality: uint32(o.Int("quality", 0, 0, largest)),
		quantizer: o.Int("qp", -1, -1, 255), mode: avutil.Choice(o, "rc_mode", automaticRate, rateModes),
		usage: vk.VideoEncodeUsageInfoKHR{
			SType:             vk.StructureTypeVideoEncodeUsageInfoKHR,
			VideoUsageHints:   vk.VideoEncodeUsageFlagsKHR(avutil.Flags(o, "usage", 0, usages)),
			TuningMode:        vk.VideoEncodeTuningModeKHR(avutil.Choice(o, "tune", 0, tunings)),
			VideoContentHints: vk.VideoEncodeContentFlagsKHR(avutil.Flags(o, "content", 0, contents)),
		},
		group: gop.Choice{
			Size: o.Int("g", 300, math.MinInt32, largest), B: o.Int("bf", 2, -1, largest), Depth: o.Int("b_depth", 1, 1, largest),
			KeyInterval: o.Int("idr_interval", 0, 0, largest), References: o.Int("refs", 0, 0, largest),
		},
		bitRate: amount("b"), maxRate: amount("maxrate"), buffer: amount("bufsize"), fullness: amount("rc_init_occupancy"),
		least: o.Int("qmin", u.least, -1, largest), most: o.Int("qmax", u.most, -1, largest),
		intraFactor: number("i_qfactor", u.intraFactor), intraOffset: number("i_qoffset", 0),
		bFactor: number("b_qfactor", u.bFactor), bOffset: number("b_qoffset", u.bOffset),
	}
	s.group.Closed = s.flags.Has(avcodec.FlagClosedGroup)
	quality := int(o.Float("q", 0, 0, 255))
	if quality == 0 {
		quality = o.Int("global_quality", 0, 0, largest)
	}
	if quality > 0 && s.quantizer <= 0 {
		s.quantizer = quality
	}
	if s.buffer == 0 {
		if s.buffer = s.maxRate; s.buffer == 0 {
			s.buffer = s.bitRate
		}
	}
	if s.fullness > s.buffer {
		return s, fmt.Errorf("the option rc_init_occupancy is %d, but the buffer has only %d bits", s.fullness, s.buffer)
	} else if s.fullness == 0 {
		s.fullness = s.buffer * 3 / 4
	}
	return s, o.Err()
}

// registerEncoder adds the encoder for a type of video.
//
// Parameters:
//   - name: the first part of the name.
//   - longName: the name for the user.
//   - id: the type of video.
//   - options: the options that only this encoder has.
//   - u: the usual values of the options.
//   - create: connects the common part to the part for the type of video.
func registerEncoder(name, longName string, id avcodec.ID, options []string, u usual, create func(e *encoder) format) {
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor: avcodec.Descriptor{
			Name: name + "_vulkan", LongName: longName + " (Vulkan)", ID: id, Type: avcodec.Video,
			Devices: []avcodec.DeviceSupport{{Type: vulkan.TypeName, Format: avutil.PixelFormatVULKAN}},
			Options: append(options, encoderOptions...),
		},
		VideoSupport: avcodec.VideoSupport{
			PixelFormats: []avutil.PixelFormat{avutil.PixelFormatVULKAN}, Ranges: []avutil.ColorRange{avutil.RangeLimited, avutil.RangeFull},
		},
		New: func(frames *avcodec.Parameters, o *avutil.Options) (avcodec.Encoder, error) {
			e := &encoder{parameters: *frames}
			e.parameters.ID, e.parameters.Tag = id, 0
			e.warnings = func(text string) { o.Warnings = append(o.Warnings, text) }
			e.format = create(e)
			if err := e.start(o, u); err != nil {
				e.Close()
				return nil, err
			}
			return e, nil
		},
	})
}

// start connects the encoder to the card of the frames.
//
// Parameters:
//   - o: the options of the user.
//   - u: the usual values of the options.
func (e *encoder) start(o *avutil.Options, u usual) (err error) {
	p := &e.parameters
	if e.settings, err = readSettings(o, u); err != nil {
		return err
	}
	if e.stream, err = cbs.NewStream(p.ID); err != nil {
		return err
	}
	if p.Pool == nil {
		return errors.New("the frames must be in the memory of a graphics card")
	}
	driver, ok := p.Pool.Device.Driver.(*vulkan.Device)
	if !ok {
		return fmt.Errorf("frames of a device that does not use Vulkan: %w", avutil.ErrUnsupported)
	}
	e.driver, e.pool = driver, p.Pool.Retain()
	p.PixelFormat, p.Device, p.Pool = e.pool.Contents, nil, nil
	p.BitRate = 0
	return e.open(o)
}

// examine asks the card about an encoder.
//
// Parameters:
//   - extension: the necessary extension.
//   - operation: the type of video.
//   - profile: the structure with the profile. The function gives it to the driver with the tuning of the user.
//   - capabilities: the structure that receives the limits for the type of video.
func (e *encoder) examine(extension string, operation vk.VideoCodecOperationFlagsKHR, profile, capabilities unsafe.Pointer) (*vulkan.EncodeSession, error) {
	usage := e.settings.usage
	usage.Next = profile
	return e.driver.NewEncodeSession(&vulkan.EncodeFormat{
		Extension: extension, Operation: operation, Contents: e.pool.Contents, Width: e.parameters.Width, Height: e.parameters.Height,
		Profile: unsafe.Pointer(&usage), Capabilities: capabilities,
	})
}

// constantQuantizer tells if each type of picture has a quantizer that does not change.
func (e *encoder) constantQuantizer() bool {
	return e.settings.mode == int(vk.VideoEncodeRateControlModeDisabledKHR)
}

// selectRate selects the control of the bit rate. The result has the quantizers for the first pictures.
//
// Parameters:
//   - least, most: the limits of the card for the quantizer.
func (e *encoder) selectRate(least, most int) (quantizers, error) {
	const firstQuantizer = 26
	s := &e.settings
	modes := int(e.session.Limits.RateControlModes)
	if s.mode == automaticRate {
		switch {
		case s.quantizer >= 0 || s.bitRate == 0:
			s.mode = int(vk.VideoEncodeRateControlModeDisabledKHR)
		case modes&rateModes["vbr"] != 0:
			s.mode = rateModes["vbr"]
		case modes&rateModes["cbr"] != 0:
			s.mode = rateModes["cbr"]
		default:
			s.mode = int(vk.VideoEncodeRateControlModeDefaultKHR)
		}
	} else if !e.constantQuantizer() && s.bitRate == 0 {
		return quantizers{}, errors.New("the option rc_mode needs a bit rate")
	}
	if s.mode != 0 && modes&s.mode == 0 {
		return quantizers{}, fmt.Errorf("this value of the option rc_mode on %s: %w", e.driver.Name, avutil.ErrUnsupported)
	}
	if !e.constantQuantizer() {
		e.parameters.BitRate = s.bitRate
		return quantizers{firstQuantizer, firstQuantizer, firstQuantizer}, nil
	}
	if s.quantizer < 0 {
		s.quantizer = usualQuantizer
		e.warnings(fmt.Sprintf("There is no bit rate and no quantizer. The encoder uses the quantizer %d.", usualQuantizer))
	}
	limit := func(q int) int { return min(max(q, least), most) }
	base := limit(s.quantizer)
	scale := func(factor, offset float64) int {
		if factor <= 0 {
			return base
		}
		return limit(int(float64(factor*float64(base)) + offset + 0.5))
	}
	return quantizers{scale(s.intraFactor, s.intraOffset), base, scale(s.bFactor, s.bOffset)}, nil
}

// startSession starts the encoder with a structure of the groups of pictures. The result is the largest number of pictures that
// stay available as references.
//
// Parameters:
//   - structure: the structure.
func (e *encoder) startSession(structure gop.Structure) (kept int, err error) {
	kept = structure.Kept()
	e.queue = gop.NewQueue[coded](structure)
	if structure.B > 0 {
		e.parameters.VideoDelay = structure.Depth
	}
	references := 0
	if structure.Size > 1 {
		references = structure.Backward
		if !structure.ManyBackwards {
			references = 1
		}
		if structure.B > 0 {
			references++
		}
	}
	return kept, e.session.Start(references, kept, e.settings.jobs, e.settings.quality)
}

// setRate makes the structures for the control of the bit rate.
//
// Parameters:
//   - next: the structure for the type of video.
//   - layer: the structure for the type of video with the limits of the quantizer. The function uses it only if the driver
//     controls the bit rate.
func (e *encoder) setRate(next, layer unsafe.Pointer) {
	const milliseconds = 1000
	s := &e.settings
	e.rate = &vk.VideoEncodeRateControlInfoKHR{
		SType: vk.StructureTypeVideoEncodeRateControlInfoKHR, Next: next, RateControlMode: vk.VideoEncodeRateControlModeFlagsKHR(s.mode),
	}
	if !e.controlsRate() {
		return
	}
	frames := e.parameters.FrameRate
	if frames.Num <= 0 || frames.Den <= 0 {
		frames = avutil.Rational{Num: 25, Den: 1}
	}
	limits := &vk.VideoEncodeRateControlLayerInfoKHR{
		SType: vk.StructureTypeVideoEncodeRateControlLayerInfoKHR, Next: layer, AverageBitrate: uint64(s.bitRate), MaxBitrate: uint64(s.bitRate),
		FrameRateNumerator: uint32(frames.Num), FrameRateDenominator: uint32(frames.Den),
	}
	if s.maxRate > s.bitRate && s.mode != rateModes["cbr"] {
		limits.MaxBitrate = uint64(s.maxRate)
	}
	e.rate.LayerCount, e.rate.Layers = 1, limits
	e.rate.VirtualBufferSizeInMs = uint32(s.buffer * milliseconds / s.bitRate)
	e.rate.InitialVirtualBufferSizeInMs = uint32(s.fullness * milliseconds / s.bitRate)
}

// controlsRate tells if the driver controls the bit rate with the numbers of the user.
func (e *encoder) controlsRate() bool {
	return e.settings.mode > int(vk.VideoEncodeRateControlModeDisabledKHR)
}

// setHeaders gives the headers of the stream to the driver.
//
// Parameters:
//   - next: the structure of the type of video.
func (e *encoder) setHeaders(next unsafe.Pointer) error {
	e.freeHeaders()
	headers, err := e.session.NewParameters(next)
	if err == nil {
		e.headers = headers
	}
	return err
}

// driverUnits returns the headers that the driver writes. The driver can change some elements of the headers.
//
// Parameters:
//   - next: the structure that selects the headers.
func (e *encoder) driverUnits(next unsafe.Pointer) ([]cbs.Unit, error) {
	data, err := e.session.Headers(e.headers, next)
	if err != nil {
		return nil, err
	}
	reader, err := cbs.NewStream(e.parameters.ID)
	if err != nil {
		return nil, err
	}
	units, err := reader.Read(data, false)
	if err != nil {
		return nil, fmt.Errorf("the headers of the driver are not correct: %w", err)
	}
	return units, nil
}

// finish completes the description of the stream for the program.
//
// Parameters:
//   - profile, level: the profile and the level.
//   - headers: makes the headers of the stream.
func (e *encoder) finish(profile, level int, headers func() ([]byte, error)) (err error) {
	e.parameters.Profile, e.parameters.Level = avcodec.KnownGrade(profile), avcodec.KnownGrade(level)
	if e.settings.flags.Has(avcodec.FlagGlobalHeader) {
		e.parameters.Extradata, err = headers()
	}
	return err
}

// freeHeaders releases the headers of the driver.
func (e *encoder) freeHeaders() {
	if e.headers != 0 {
		e.session.FreeParameters(e.headers)
		e.headers = 0
	}
}

// Parameters implements [avcodec.Encoder].
func (e *encoder) Parameters() *avcodec.Parameters { return &e.parameters }

// Close implements [avcodec.Closer].
func (e *encoder) Close() {
	for _, j := range e.jobs {
		j.Close()
	}
	if e.queue != nil {
		for _, p := range e.queue.Pictures() {
			releaseInput(p)
		}
	}
	if e.session != nil {
		e.freeHeaders()
		e.session.Close()
	}
	e.pool.Release()
	e.jobs, e.queue, e.session, e.pool = nil, nil, nil, nil
}

// releaseInput releases the frame of a picture.
//
// Parameters:
//   - p: the picture.
func releaseInput(p *picture) {
	if p.Frame != nil {
		p.Frame.Release()
		p.Frame = nil
	}
}

// Encode implements [avcodec.Encoder].
func (e *encoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	keep := e.settings.jobs - 1 // The card operates at the same time as the program.
	if frame != nil {
		if frame.Pool() == nil || frame.Pool().Device.Driver != avutil.DeviceDriver(e.driver) || frame.Pool().Contents != e.pool.Contents {
			return errors.New("the frame is not in the memory of the card of the encoder")
		}
		e.queue.Add(frame.Share())
	} else {
		e.queue.End()
		keep = 0
	}
	for p := e.queue.Next(); p != nil; p = e.queue.Next() {
		if err := e.issue(p); err != nil {
			return err
		}
		if err := e.receive(e.settings.jobs-1, emit); err != nil {
			return err
		}
	}
	return e.receive(keep, emit)
}

// issue gives a picture to the card.
//
// Parameters:
//   - p: the picture.
func (e *encoder) issue(p *picture) error {
	w, err := e.prepare(p)
	if err != nil {
		return err
	}
	j, err := e.session.Encode(w)
	if err != nil {
		return err
	}
	releaseInput(p) // Other work for the same image waits for the card.
	e.jobs = append(e.jobs, job{j, p})
	return nil
}

// prepare selects the place of a picture in the memory for references, and makes the work for the card.
//
// Parameters:
//   - p: the picture.
func (e *encoder) prepare(p *picture) (*vulkan.EncodePicture, error) {
	used := make([]bool, e.session.Slots)
	w := &vulkan.EncodePicture{Parameters: e.headers, Rate: e.rate}
	for _, list := range [][]*picture{p.Backward, p.Forward} {
		for _, r := range list {
			used[r.Data.reference.Slot] = true
			w.References = append(w.References, r.Data.reference)
		}
	}
	for _, r := range p.Kept {
		if r != p {
			used[r.Data.reference.Slot] = true
		}
	}
	slot := 0
	for slot < len(used) && used[slot] {
		slot++
	}
	if slot == len(used) {
		return nil, errors.New("the memory for references is full")
	}
	w.VideoReference = vulkan.VideoReference{Slot: slot, Width: e.parameters.Width, Height: e.parameters.Height}
	header, err := e.describe(p, w)
	if err != nil {
		return nil, err
	}
	if size := e.session.Padding(len(header), smallestPadding); size > 0 {
		unit, err := e.padding(size)
		if err != nil {
			return nil, err
		}
		header = append(header, unit...)
	}
	p.Data.reference = w.VideoReference
	w.Header, w.Image = header, vulkan.ImageOf(p.Frame)
	return w, nil
}

// pictureTypes gives the type of a picture for the user.
var pictureTypes = map[gop.Type]avutil.PictureType{
	gop.Key: avutil.PictureI, gop.Intra: avutil.PictureI, gop.Predicted: avutil.PictureP, gop.Bidirectional: avutil.PictureB,
}

// receive gives the encoded pictures to the receiver. It waits for the card if necessary.
//
// Parameters:
//   - keep: the number of pictures that can stay in the card.
//   - emit: the receiver.
func (e *encoder) receive(keep int, emit func(*avcodec.Packet) error) error {
	for len(e.jobs) > keep {
		j := e.jobs[0]
		e.jobs = e.jobs[1:]
		if err := e.emitJob(j, emit); err != nil {
			return err
		}
	}
	return nil
}

// emitJob waits for a job and gives its packets to the receiver.
//
// Parameters:
//   - j: the job.
//   - emit: the receiver.
func (e *encoder) emitJob(j job, emit func(*avcodec.Packet) error) error {
	defer j.Close()
	data, err := j.Data()
	if err != nil {
		return err
	}
	packets := e.format.arrange(j.picture, data)
	e.queue.Complete(j.picture)
	for _, f := range packets {
		packet := &avcodec.Packet{}
		packet.Allocate(len(f.data))
		copy(packet.Data, f.data)
		packet.PTS, packet.DTS, packet.Duration, packet.Key = f.PTS, f.dts, f.Duration, f.Type == gop.Key
		stats := avcodec.QualityStats{Picture: pictureTypes[f.Type]}
		packet.SideData.Set(avcodec.SideQualityStats, stats.Pack())
		err := emit(packet)
		packet.Release()
		if err != nil {
			return err
		}
	}
	return nil
}

// arrange implements [format] for the types of video that have one packet for each picture, in the order of the decoder.
func (e *encoder) arrange(p *picture, data []byte) []finished {
	return []finished{{p, data, e.queue.DecodingTime(p)}}
}

// display makes the first part of the usability information of a sequence.
//
// Parameters:
//   - p: the format of the video.
func display(p *avcodec.Parameters) h2645.RawDisplay {
	const customAspect, unspecifiedFormat, largestAspect = 255, 5, 65535
	d := h2645.RawDisplay{
		VideoFormat: unspecifiedFormat, VideoFullRangeFlag: p.Color.Range == avutil.RangeFull,
		ColourPrimaries: avutil.ColorCode(p.Color.Primaries), TransferCharacteristics: avutil.ColorCode(p.Color.Transfer),
		MatrixCoefficients: avutil.ColorCode(p.Color.Space),
	}
	if p.SampleAspect.Num != 0 && p.SampleAspect.Den != 0 {
		aspect, _ := avutil.Reduce(int64(p.SampleAspect.Num), int64(p.SampleAspect.Den), largestAspect)
		if d.AspectRatioIDC = nal.AspectCode(aspect); d.AspectRatioIDC < 0 {
			d.AspectRatioIDC, d.SARWidth, d.SARHeight = customAspect, aspect.Num, aspect.Den
		}
		d.AspectRatioInfoPresentFlag = true
	}
	d.ColourDescriptionPresentFlag = p.Color.Primaries != avutil.PrimariesUnspecified || p.Color.Transfer != avutil.TransferUnspecified ||
		p.Color.Space != avutil.SpaceUnspecified
	d.VideoSignalTypePresentFlag = d.ColourDescriptionPresentFlag || p.Color.Range != avutil.RangeUnknown
	if p.Color.Location != avutil.ChromaUnspecified {
		d.ChromaLocInfoPresentFlag = true
		d.ChromaSampleLocTypeTopField = int(p.Color.Location) - 1
		d.ChromaSampleLocTypeBottomField = d.ChromaSampleLocTypeTopField
	}
	return d
}

// nalLimits returns what an encoder for H.264 or HEVC can do with references. The parameters have the names of the driver.
//
// Parameters:
//   - predicted: the number of earlier references of a predicted picture.
//   - backward: the number of earlier references of a bidirectional picture.
//   - forward: the number of later references.
func nalLimits(predicted, backward, forward uint32) gop.Limits {
	l := gop.Limits{Backward: int(predicted), Forward: int(forward), KeepsB: true, IntraNotKey: true}
	if backward > 0 {
		l.Backward = min(l.Backward, int(backward))
	} else {
		l.Forward = 0
	}
	return l
}

// setList fills a list with the slots of the references. The other entries have no picture.
//
// Parameters:
//   - list: the list.
//   - references: the references.
func setList(list []uint8, references []*picture) {
	const noPicture = 0xFF
	for i := range list {
		list[i] = noPicture
		if i < len(references) {
			list[i] = uint8(references[i].Data.reference.Slot)
		}
	}
}

// appendMessages adds a unit with messages to the data before a picture. It adds nothing if there are no messages.
//
// Parameters:
//   - header: the data.
//   - kind: the type of the unit.
//   - messages: the messages.
//   - unit: makes the contents of the unit.
func (e *encoder) appendMessages(header []byte, kind int, messages []h2645.Message, unit func(h2645.MessageList) any) ([]byte, error) {
	if len(messages) == 0 {
		return header, nil
	}
	data, err := e.stream.Write([]cbs.Unit{{Type: kind, Content: unit(h2645.MessageList{Messages: messages})}})
	return append(header, data...), err
}

// captions returns the message with the captions of a picture, or nothing.
//
// Parameters:
//   - p: the picture.
func captions(p *picture) []h2645.Message {
	found, hasCaptions := avutil.FindFrameData[avcodec.FrameCaptions](p.Frame.SideData)
	if !hasCaptions {
		return nil
	}
	data := sei.CaptionMessage(found.Data)
	return []h2645.Message{{
		Type: h2645.MessageUserDataRegistered, Payload: &h2645.RawUserDataRegistered{CountryCode: int(data[0]), Data: data[1:]},
	}}
}

// orderBits returns the number of low bits of the position of a picture that a slice needs. The references of a picture are not
// more than two groups of bidirectional pictures away.
//
// Parameters:
//   - s: the structure of the groups of pictures.
func orderBits(s gop.Structure) int {
	const least, most = 8, 16
	return min(max(bits.Len(uint(4*(s.B+1))), least), most)
}

// ticks returns the time scale of a stream. The last result tells if the frame rate is constant.
//
// Parameters:
//   - p: the format of the video.
func ticks(p *avcodec.Parameters) (units, scale int, constant bool) {
	if p.FrameRate.Num > 0 && p.FrameRate.Den > 0 {
		return p.FrameRate.Den, p.FrameRate.Num, true
	}
	return p.TimeBase.Num, p.TimeBase.Den, false
}
