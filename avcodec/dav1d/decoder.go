// dav1d, decoder
// Copyright © 2018-2021, VideoLAN and dav1d authors
// Copyright © 2018, Two Orioles, LLC
// Copyright © 2018, VideoLAN and dav1d authors
// The file COPYING has the licence.

// Ported to Go from src/obu.c, src/lib.c and src/decode.c in dav1d 1.6.0.

// Package dav1d decodes AV1 video. It is a port of dav1d, the decoder of the VideoLAN project.
package dav1d

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"runtime"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/av1"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/progress"
)

func init() {
	avcodec.RegisterDecoder(&avcodec.DecoderDescriptor{
		Descriptor: avcodec.Descriptor{
			Name: "libdav1d", LongName: "dav1d AV1 decoder by VideoLAN", ID: avcodec.AV1, Type: avcodec.Video,
			Options: []string{"threads", "max_frame_delay", "filmgrain", "oppoint", "alllayers", "skip_frame", "flags"},
		},
		New: newDecoder,
	})
}

// mostFrames is the largest number of frames that the decoder decodes at the same time.
const mostFrames = 8

// settings has the options of the user.
type settings struct {
	parallel  bool
	frames    int  // The number of frames that the decoder decodes at the same time.
	grain     bool // Add the film grain.
	point     int  // The operating point.
	allLayers bool // Show all spatial layers.
	skip      avcodec.Discard
}

// readSettings reads the options.
//
// Parameters:
//   - o: the options.
func readSettings(o *avutil.Options) settings {
	threads := o.NamedInt("threads", 0, 0, 1<<16, map[string]int{"auto": 0})
	if threads == 0 {
		threads = runtime.GOMAXPROCS(0)
	}
	s := settings{
		parallel: threads > 1, frames: o.Int("max_frame_delay", 0, 0, 256), grain: o.AutoBool("filmgrain") != 0,
		point: max(o.Int("oppoint", -1, -1, 31), 0), allLayers: o.Bool("alllayers", false), skip: avcodec.ReadDiscard(o, "skip_frame"),
	}
	if s.frames == 0 {
		s.frames = int(math.Ceil(math.Sqrt(float64(threads))))
	}
	s.frames = min(s.frames, threads, mostFrames)
	if avcodec.ReadFlags(o)&avcodec.FlagLowDelay != 0 {
		s.frames = 1
	}
	return s
}

// tileGroup has the data of one or more tiles.
type tileGroup struct {
	first, last int
	data        []byte
}

// output is a frame in the decoding order.
type output struct {
	picture  *picture
	job      *frame // The decoding of the picture, or nil if the frame shows an earlier picture.
	isShown  bool
	isLast   bool // The frame is in the highest spatial layer.
	unit     int  // The number of the temporal unit.
	metadata av1.FrameInformation
	time     int64
	duration int64
	discard  bool
}

// decoder makes pictures from the packets of an AV1 stream.
type decoder struct {
	parameters avcodec.Parameters
	settings   settings
	times      avcodec.TimeGuesser

	sequence *sequenceHeader
	shown    *sequenceHeader // The sequence of the last frame for the user.
	layers   int             // The layers in the operating point. The value is 0 if the stream has no layers.
	last     int             // The highest spatial layer.
	stored   [storedFrames]*picture
	headers  [storedFrames]*frameHeader // The headers of the stored frames. A frame that the decoder did not decode has only a header.

	header   *frameHeader // The header of the current frame. The value is nil if the current frame is complete.
	groups   []tileGroup
	tiles    int // The number of tiles in groups.
	metadata av1.Information

	unit         int // The number of the temporal unit.
	unitSpatial  int // The smallest spatial layer that can come next in the temporal unit.
	hasDelimiter bool
	unitTime     int64

	queue  []*output // The frames in the decoding order.
	idle   []*frame
	read   <-chan struct{} // The end of the first stage of the last frame, or nil.
	waits  *output         // A frame that the decoder shows if the temporal unit has no higher spatial layer.
	failed error           // The errors of the current packet.
}

// newDecoder makes a decoder.
//
// Parameters:
//   - stream: the format of the stream.
//   - options: refer to DETAILS.md.
func newDecoder(stream *avcodec.Parameters, options *avutil.Options) (avcodec.Decoder, error) {
	d := &decoder{parameters: *stream, settings: readSettings(options), unitTime: avutil.NoTimestamp, metadata: av1.NewInformation(stream)}
	data := stream.Extradata
	if len(data) > 0 && data[0]&0x80 != 0 {
		data = data[min(len(data), 4):] // These bytes are the start of the record in an MP4 file.
	}
	for u, err := range av1.Units(data) {
		if err != nil {
			break
		}
		if u.Type != av1.SequenceHeader {
			continue
		}
		if s, err := readSequence(newHeaderReader(u.Payload)); err == nil {
			d.describe(s)
			d.parameters.Width, d.parameters.Height = s.width, s.height
		}
		break
	}
	return d, nil
}

// Parameters implements [avcodec.Decoder].
func (d *decoder) Parameters() *avcodec.Parameters { return &d.parameters }

// describe sets the properties of the stream.
//
// Parameters:
//   - s: the sequence header.
func (d *decoder) describe(s *sequenceHeader) {
	point := &s.operatingPoints[0]
	format := av1.Sequence{
		Profile: uint8(s.profile), Level: uint8((point.level-2)<<2 | point.minor), BitDepth: uint8(s.depth), Monochrome: s.monochrome,
		HalfWidth: s.smallX, HalfHeight: s.smallY, SamplePosition: uint8(s.position), HasColor: s.hasColor,
		Primaries: avutil.FromColorCode[avutil.ColorPrimaries](s.primaries), Transfer: avutil.FromColorCode[avutil.ColorTransfer](s.transfer),
		Space: avutil.FromColorCode[avutil.ColorSpace](s.matrix), FullRange: s.fullRange,
	}
	format.Describe(&d.parameters)
}

// Decode implements [avcodec.Decoder].
func (d *decoder) Decode(packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	d.failed = nil
	if packet == nil || len(packet.Data) == 0 {
		if err := d.deliver(0, emit); err != nil {
			return err
		}
		if last := d.waits; last != nil {
			d.waits = nil
			if err := d.show(last, emit); err != nil {
				return err
			}
		}
		return d.failed
	}
	for u, err := range av1.Units(packet.Data) {
		if err == nil {
			err = d.readUnit(&u, packet)
		}
		if err != nil {
			d.resetFrame()
			d.failed = errors.Join(d.failed, fmt.Errorf("%w: %w", avutil.ErrInvalidData, err))
			break
		}
		if err := d.deliver(d.settings.frames-1, emit); err != nil {
			return err
		}
	}
	return d.failed
}

// resetFrame removes the data of the current frame.
func (d *decoder) resetFrame() { d.header, d.groups, d.tiles = nil, nil, 0 }

// readUnit reads a unit of the stream.
//
// Parameters:
//   - u: the unit.
//   - packet: the packet that contains the unit.
func (d *decoder) readUnit(u *av1.Unit, packet *avcodec.Packet) error {
	hasLayers := u.Data[0]&4 != 0
	if u.Type != av1.SequenceHeader && u.Type != av1.TemporalDelimiter && hasLayers && d.layers != 0 &&
		(d.layers>>uint(u.Temporal)&1 == 0 || d.layers>>uint(8+u.Spatial)&1 == 0) {
		return nil
	}
	r := newHeaderReader(u.Payload)
	switch u.Type {
	case av1.SequenceHeader:
		return d.readSequence(r)
	case av1.TemporalDelimiter:
		d.unit++
		d.unitSpatial, d.hasDelimiter = 0, true
	case av1.Metadata:
		return d.metadata.Read(u.Payload)
	case av1.RedundantFrameHeader, av1.FrameHeader, av1.Frame:
		if u.Type == av1.RedundantFrameHeader && d.header != nil {
			return nil
		}
		if err := d.readHeader(r, u, packet); err != nil {
			return err
		}
		if u.Type == av1.Frame {
			r.Align()
			return d.readTiles(r, packet)
		}
		if d.header.showsStored {
			return d.showStored(packet)
		}
	case av1.TileGroup:
		return d.readTiles(r, packet)
	}
	return nil
}

// readSequence reads a sequence header. A new sequence does not use the stored frames.
//
// Parameters:
//   - r: the reader.
func (d *decoder) readSequence(r *headerReader) error {
	s, err := readSequence(r)
	if err != nil {
		return err
	}
	if d.sequence != nil && *d.sequence == *s {
		return nil
	}
	point := d.settings.point
	if point >= s.points {
		point = 0
	}
	d.layers = s.operatingPoints[point].layers
	d.last = lastLayer(d.layers)
	if d.sequence != nil && !d.sequence.isSameSequence(s) {
		d.dropIncomplete()
		d.metadata.Forget()
		for i := range d.stored {
			d.store(i, nil, nil)
		}
		d.unit++
	}
	d.sequence = s
	return nil
}

// dropIncomplete removes a frame that does not have all tiles.
func (d *decoder) dropIncomplete() {
	if d.header != nil {
		d.failed = errors.Join(d.failed, fmt.Errorf("%w: an AV1 frame does not have all tiles", avutil.ErrInvalidData))
		d.resetFrame()
	}
}

// store replaces a stored frame.
//
// Parameters:
//   - i: the index.
//   - h: the header of the new frame, or nil.
//   - p: the new frame, or nil.
func (d *decoder) store(i int, h *frameHeader, p *picture) {
	p.retain()
	d.stored[i].release()
	d.headers[i], d.stored[i] = h, p
}

// readHeader reads the header of a frame.
//
// Parameters:
//   - r: the reader.
//   - u: the unit.
//   - packet: the packet that contains the unit.
func (d *decoder) readHeader(r *headerReader, u *av1.Unit, packet *avcodec.Packet) error {
	if d.sequence == nil {
		return errSequence
	}
	d.dropIncomplete()
	h, err := readFrame(r, d.sequence, &d.headers, u.Temporal, u.Spatial)
	if err != nil {
		return err
	}
	if r.isShort() {
		return errTruncated
	}
	if u.Spatial < d.unitSpatial || !d.hasDelimiter && packet.PTS != avutil.NoTimestamp && packet.PTS != d.unitTime {
		d.unit++
		d.unitTime, d.hasDelimiter = packet.PTS, false
	}
	d.unitSpatial = u.Spatial + number(h.isShown || h.showsStored)
	if !h.showsStored {
		if err := avutil.CheckImageSize(h.width, h.height); err != nil {
			return err
		}
	} else if u.Type == av1.Frame {
		return errFrame
	}
	d.header = h
	return nil
}

// readTiles reads a tile group. If the frame is complete, the decoding starts.
//
// Parameters:
//   - r: the reader.
//   - packet: the packet that contains the group.
func (d *decoder) readTiles(r *headerReader, packet *avcodec.Packet) error {
	if d.header == nil {
		return errUnit
	}
	t := &d.header.tiles
	count := t.columns * t.rows
	g := tileGroup{last: count - 1}
	if count > 1 && r.Flag() {
		n := t.log2Columns + t.log2Rows
		g.first, g.last = r.bits(n), r.bits(n)
	}
	r.Align()
	if r.isShort() || g.first > g.last || g.first != d.tiles || g.last >= count {
		return errUnit
	}
	g.data = bytes.Clone(r.Rest()) // The packet is not available after Decode.
	d.groups = append(d.groups, g)
	d.tiles = g.last + 1
	if d.tiles < count {
		return nil
	}
	defer d.resetFrame()
	return d.decodeFrame(packet)
}

// isSkipped tells if the user does not want a frame.
//
// Parameters:
//   - h: the frame header.
func (d *decoder) isSkipped(h *frameHeader) bool {
	skip := d.settings.skip
	switch {
	case h.kind == frameKey:
		return false
	case skip >= avcodec.DiscardNonKey, skip >= avcodec.DiscardNonIntra && !h.isIntra():
		return true
	}
	return skip >= avcodec.DiscardUnreferenced && skip < avcodec.DiscardNonIntra && !h.showsStored && h.refresh == 0
}

// decodeFrame decodes the current frame.
//
// Parameters:
//   - packet: the last packet of the frame.
func (d *decoder) decodeFrame(packet *avcodec.Packet) error {
	h := d.header
	if d.isSkipped(h) {
		for i := range d.stored {
			if h.refresh>>uint(i)&1 != 0 {
				d.store(i, h, nil)
			}
		}
		return nil
	}
	f := new(frame)
	if n := len(d.idle); n > 0 {
		f, d.idle = d.idle[n-1], d.idle[:n-1]
	}
	if err := f.prepare(d.sequence, h, &d.stored); err != nil {
		f.release()
		d.idle = append(d.idle, f)
		return err
	}
	for i := range d.stored {
		if h.refresh>>uint(i)&1 != 0 {
			d.store(i, h, f.output)
		}
	}
	o := d.newOutput(f.output, h, packet)
	o.job, o.isShown = f, h.isShown
	if !f.setTiles(d.groups) {
		f.failed.Store(true)
	}
	f.ready, d.read = d.read, f.read
	f.decode(d.settings.parallel)
	return nil
}

// newOutput adds a picture to the queue.
//
// Parameters:
//   - p: the picture.
//   - h: the header that shows the picture.
//   - packet: the packet that contains the header.
func (d *decoder) newOutput(p *picture, h *frameHeader, packet *avcodec.Packet) *output {
	o := &output{
		picture: p.retain(), isShown: true, isLast: h.spatial >= d.last, unit: d.unit, time: packet.PTS, duration: packet.Duration,
		discard: packet.Discard,
	}
	if h.isShown || h.showsStored {
		o.metadata = d.metadata.Take()
	}
	d.queue = append(d.queue, o)
	return o
}

// showStored shows a stored frame. A key frame then also replaces all other stored frames.
//
// Parameters:
//   - packet: the packet that contains the header.
func (d *decoder) showStored(packet *avcodec.Packet) error {
	h := d.header
	defer d.resetFrame()
	p, stored := d.stored[h.stored], d.headers[h.stored]
	switch {
	case stored == nil:
		return errReference
	case d.isSkipped(&frameHeader{kind: stored.kind, showsStored: true}):
		return nil
	case p == nil:
		return errReference
	}
	d.newOutput(p, h, packet)
	if stored.kind == frameKey {
		for i := range d.stored {
			if i != h.stored {
				d.store(i, stored, p)
			}
		}
	}
	return nil
}

// deliver gives the first frames of the queue to the user.
//
// Parameters:
//   - most: the number of frames that can stay in the queue.
//   - emit: refer to [avcodec.Decoder].
func (d *decoder) deliver(most int, emit func(*avutil.Frame) error) error {
	for len(d.queue) > most {
		o := d.queue[0]
		d.queue[0] = nil
		d.queue = d.queue[1:]
		o.picture.rows.Wait(progress.All)
		if o.job != nil {
			o.job.finish()
			d.idle = append(d.idle, o.job)
			o.job = nil
		}
		if o.picture.failed.Load() {
			d.failed = errors.Join(d.failed, fmt.Errorf("%w: %w", avutil.ErrInvalidData, errFrameData))
			o.picture.release()
			continue
		}
		if !o.isShown {
			o.picture.release()
			continue
		}
		if err := d.selectLayer(o, emit); err != nil {
			return err
		}
	}
	return nil
}

// selectLayer shows a frame if a temporal unit cannot have a better frame.
//
// Parameters:
//   - o: the frame.
//   - emit: refer to [avcodec.Decoder].
func (d *decoder) selectLayer(o *output, emit func(*avutil.Frame) error) error {
	if d.settings.allLayers {
		return d.show(o, emit)
	}
	if last := d.waits; last != nil {
		d.waits = nil
		if last.unit == o.unit {
			last.picture.release()
		} else if err := d.show(last, emit); err != nil {
			o.picture.release()
			return err
		}
	}
	if o.isLast {
		return d.show(o, emit)
	}
	d.waits = o
	return nil
}

// show gives a frame to the user.
//
// Parameters:
//   - o: the frame.
//   - emit: refer to [avcodec.Decoder].
func (d *decoder) show(o *output, emit func(*avutil.Frame) error) error {
	p, h := o.picture, o.picture.header
	defer func() { p.release() }()
	if d.shown != p.sequence {
		d.describe(p.sequence)
		d.shown = p.sequence
	}
	s := &d.parameters
	s.Width, s.Height = p.width, p.height
	s.SampleAspect, _ = avutil.Reduce(int64(p.height)*int64(h.renderWidth), int64(p.width)*int64(h.renderHeight), math.MaxInt32)
	if o.discard {
		return nil
	}
	if d.settings.grain && h.grain.isOn() {
		q := p.addGrain(d.settings.parallel)
		p.release()
		p = q
	}
	f := p.frameOf(s.PixelFormat)
	f.PTS, f.Duration, f.Key = d.times.Guess(o.time, o.time), o.duration, h.kind == frameKey
	f.SampleAspect, f.Color = s.SampleAspect, s.Color
	f.Picture = [4]avutil.PictureType{avutil.PictureI, avutil.PictureP, avutil.PictureI, avutil.PictureSP}[h.kind]
	o.metadata.Attach(&f)
	f.SetBuffer(p.buffer)
	defer f.Release()
	return emit(&f)
}

// errFrameData shows that the data of a frame is not correct.
var errFrameData = errors.New("the data of an AV1 frame is incorrect")
