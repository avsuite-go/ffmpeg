// conversion of Dolby Vision video to HDR10 colors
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

// The positions of the samples are the same as in src/renderer.c in libplacebo 7.

package picture

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"

	"github.com/avsuite-go/ffmpeg/avcodec/dovi"
	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/pixels"
)

func init() {
	avfilter.Register(&avfilter.Descriptor{
		Name: "dolbyvision", Description: "Apply Dolby Vision metadata and convert the video to HDR10 colors.", Options: []string{"enhancement"},
		Inputs: avfilter.VideoPads, Outputs: avfilter.VideoPads,
		New: func(c *avfilter.Context, o *avutil.Options) (avfilter.Filter, error) {
			d := dolbyVision{context: c}
			if !o.Bool("enhancement", false) {
				return &d, nil
			}
			c.SetInputs([]avfilter.Pad{{Name: "base", Type: avutil.MediaVideo}, {Name: "enhancement", Type: avutil.MediaVideo}})
			return &layeredDolbyVision{dolbyVision: d}, nil
		},
	})
}

// These are the names of the formats of the filter dolbyvision.
const (
	dolbyInputs  = pixels.YUVFormats16 + "yuv444p yuv422p yuv420p"
	dolbyOutputs = "yuv420p10 yuv422p10 yuv444p10 yuv420p12 yuv422p12 yuv444p12 yuv420p16 yuv422p16 yuv444p16 gbrp10 gbrp12 gbrp16 gbrpf32"
)

// dolbyVision restores the original colors of a video with the metadata in its frames. The output has the primaries of BT.2020 and
// the PQ transfer function, as HDR10 has.
type dolbyVision struct {
	context *avfilter.Context
	last    *dovi.Metadata // The metadata of the previous picture, for a picture that has none.
	chroma  [2][]float32   // The two chroma planes of the output before the reduction of their size.
	warned  bool
}

// Negotiate implements [avfilter.Negotiator].
func (d *dolbyVision) Negotiate() error {
	for _, in := range d.context.Inputs {
		in.To.PixelFormats = avfilter.NewList(avfilter.PixelFormatsByName(dolbyInputs)...)
	}
	out := &d.context.Outputs[0].From
	out.PixelFormats = avfilter.NewList(avfilter.PixelFormatsByName(dolbyOutputs)...)
	out.Spaces, out.Ranges = avfilter.NewList(avutil.SpaceBT2020NCL), avfilter.NewList(avutil.RangeLimited)
	return nil
}

// FilterFrame implements [avfilter.FrameFilter].
func (d *dolbyVision) FilterFrame(_ *avfilter.Link, frame *avutil.Frame) error {
	return d.convert(frame, nil)
}

// convert sends a picture with the original colors to the output.
//
// Parameters:
//   - base: the picture. The function releases it.
//   - enhancement: the picture of the enhancement layer, or nil.
func (d *dolbyVision) convert(base, enhancement *avutil.Frame) error {
	metadata, found := avutil.FindFrameData[*dovi.Metadata](base.SideData)
	if !found && enhancement != nil {
		metadata, found = avutil.FindFrameData[*dovi.Metadata](enhancement.SideData)
	}
	if !found {
		metadata = d.last
	}
	if d.last = metadata; metadata == nil {
		base.Release()
		return errors.New("the video has no Dolby Vision metadata")
	}
	if enhancement == nil && metadata.HasResidual() && !d.warned {
		d.context.Log("The picture is not exact without its enhancement layer. Refer to the option enhancement")
		d.warned = true
	}
	return pixels.Draw(d.context, base, func(out *avutil.Frame) {
		out.Color.Primaries, out.Color.Transfer = avutil.PrimariesBT2020, avutil.TransferSMPTE2084
		out.Color.Space, out.Color.Range = d.context.Outputs[0].Color.Space, d.context.Outputs[0].Color.Range
		out.SideData = out.SideData.WithoutColor()
		p := dolbyPicture{converter: dovi.NewConverter(metadata), out: newRowWriter(out, &d.chroma)}
		p.base = newLayerReader(base, base, math.Ldexp(1, -base.PixelFormat.Descriptor().Component[0].Depth))
		if enhancement != nil {
			layer := newLayerReader(enhancement, base, 1)
			p.enhancement = &layer
		}
		eachBand(base.Height, p.convertRows)
		p.out.finish()
	})
}

// layeredDolbyVision is a [dolbyVision] that also gets the video of the enhancement layer.
type layeredDolbyVision struct {
	dolbyVision
	avfilter.Synchronizer
}

// ConfigureOutput implements [avfilter.OutputConfigurer].
func (l *layeredDolbyVision) ConfigureOutput(out *avfilter.Link) error {
	base, enhancement := l.context.Inputs[0], l.context.Inputs[1]
	if _, ok := layerShift(enhancement.Width, base.Width); !ok || !isLayerHeight(enhancement.Height, base.Height) {
		return fmt.Errorf("the enhancement layer has the size %dx%d. It must have the size of the base layer (%dx%d) or the half of it",
			enhancement.Width, enhancement.Height, base.Width, base.Height)
	}
	out.Width, out.Height = base.Width, base.Height
	err := l.StartPair(l.context, avfilter.SyncOptions{RepeatLast: true, Nearest: true}, l.convertPair)
	out.TimeBase = l.TimeBase
	return err
}

// convertPair converts the pictures of the two layers for the current time.
func (l *layeredDolbyVision) convertPair() error {
	const tolerance = 0.002 // A file can round the times to milliseconds.
	base, enhancement := l.TakePair()
	if enhancement != nil {
		// The residual of a different picture is worse than no residual.
		distance := l.context.Inputs[1].PTSSeconds(enhancement.PTS) - l.context.Outputs[0].PTSSeconds(base.PTS)
		if math.Abs(distance) > tolerance {
			enhancement = nil
		}
	}
	return l.convert(base, enhancement)
}

// layerShift compares a size of a layer with the size of the base layer. The result is 0 if they are equal and 1 if the layer has
// the half of the size.
//
// Parameters:
//   - size, base: the sizes.
func layerShift(size, base int) (shift int, ok bool) {
	switch size {
	case base:
		return 0, true
	case (base + 1) / 2:
		return 1, true
	}
	return 0, false
}

// isLayerHeight tells if an enhancement layer can have a height.
//
// Parameters:
//   - height, base: the heights of the two layers.
func isLayerHeight(height, base int) bool {
	_, ok := layerShift(height, base)
	return ok
}

// eachBand divides the rows of a picture between goroutines.
//
// Parameters:
//   - height: the number of rows.
//   - process: processes the rows from start to the row before end.
func eachBand(height int, process func(start, end int)) {
	workers := min(runtime.GOMAXPROCS(0), height)
	var group sync.WaitGroup
	for i := range workers {
		group.Go(func() { process(i*height/workers, (i+1)*height/workers) })
	}
	group.Wait()
}

// dolbyPicture is the conversion of one picture.
type dolbyPicture struct {
	converter   *dovi.Converter
	base        layerReader
	enhancement *layerReader
	out         *rowWriter
}

// convertRows converts some rows.
//
// Parameters: refer to [eachBand].
func (p *dolbyPicture) convertRows(start, end int) {
	width := p.out.frame.Width
	base := newRowBuffer(width)
	var enhancement *rowBuffer
	var residual *dovi.Row
	if p.enhancement != nil {
		enhancement = newRowBuffer(width)
		residual = &enhancement.row
	}
	for y := start; y < end; y++ {
		p.base.read(base, y)
		if p.enhancement != nil {
			p.enhancement.read(enhancement, y)
		}
		p.converter.Convert(&base.row, residual)
		p.out.write(&base.row, y)
	}
}

// rowBuffer is the memory for one row of pixels.
type rowBuffer struct {
	row   dovi.Row
	mixed []float32 // The mean of two rows of a plane.
}

// newRowBuffer makes a buffer.
//
// Parameters:
//   - width: the width of the picture.
func newRowBuffer(width int) *rowBuffer {
	b := &rowBuffer{mixed: make([]float32, width)}
	for i := range b.row {
		b.row[i] = make([]float32, width)
	}
	return b
}

// layerReader reads the rows of a layer. It enlarges the planes to the size of the base layer.
type layerReader struct {
	frame  *avutil.Frame
	planes [3]planeReader
	scale  float32 // The factor for the samples.
}

// planeReader has the positions of the samples of one plane.
type planeReader struct {
	columns       []samplePosition // It is nil if the plane has the size of the base layer.
	width, height int
	shift         int     // The logarithm of the relation between the heights.
	offset        float64 // The vertical position of the first sample.
}

// samplePosition is a position between two samples.
type samplePosition struct {
	first, second int32
	weight        float32 // The part of the second sample.
}

// newSamplePosition finds the samples for a pixel. The center of the first pixel has the position 0.5.
//
// Parameters:
//   - pixel: the index of the pixel.
//   - offset: the distance between the centers of the first sample and of the pixels that it covers. The unit is a pixel.
//   - shift: the logarithm of the number of pixels for each sample.
//   - size: the number of samples.
func newSamplePosition(pixel int, offset float64, shift, size int) samplePosition {
	position := math.Ldexp(float64(pixel)+0.5-offset, -shift) - 0.5
	first := math.Floor(position)
	limit := func(v float64) int32 { return int32(min(max(v, 0), float64(size-1))) }
	return samplePosition{limit(first), limit(first + 1), float32(position - first)}
}

// newLayerReader prepares a layer.
//
// Parameters:
//   - frame: the picture of the layer.
//   - base: the picture of the base layer.
//   - scale: the factor for the samples.
func newLayerReader(frame, base *avutil.Frame, scale float64) layerReader {
	l := layerReader{frame: frame, scale: float32(scale)}
	d := frame.PixelFormat.Descriptor()
	layerX, _ := layerShift(frame.Width, base.Width)
	layerY, _ := layerShift(frame.Height, base.Height)
	for i := range l.planes {
		p := &l.planes[i]
		p.width, p.height = pixels.PlaneSize(frame, i)
		shiftX := layerX
		var offsetX float64
		if p.shift = layerY; layerX > 0 {
			offsetX = -0.5 // The first sample is at the left pixel. No metadata tells this.
		}
		if i > 0 {
			left, top := chromaOffset(frame.Color.Location, d)
			offsetX += math.Ldexp(left, layerX)
			p.offset = math.Ldexp(top, layerY)
			shiftX, p.shift = shiftX+int(d.ChromaShiftX), p.shift+int(d.ChromaShiftY)
		}
		if shiftX > 0 {
			p.columns = make([]samplePosition, base.Width)
			for x := range p.columns {
				p.columns[x] = newSamplePosition(x, offsetX, shiftX, p.width)
			}
		}
	}
	return l
}

// chromaOffset returns the position of the chroma samples relative to the center of their luma samples. The unit is a luma sample.
//
// Parameters:
//   - location: the position from the stream.
//   - d: the format.
func chromaOffset(location avutil.ChromaLocation, d *avutil.PixelDescriptor) (x, y float64) {
	if d.ChromaShiftX > 0 {
		switch location {
		case avutil.ChromaCenter, avutil.ChromaTop, avutil.ChromaBottom:
		default:
			x = -0.5
		}
	}
	if d.ChromaShiftY > 0 {
		switch location {
		case avutil.ChromaTopleft, avutil.ChromaTop:
			y = -0.5
		case avutil.ChromaBottomleft, avutil.ChromaBottom:
			y = 0.5
		}
	}
	return x, y
}

// read reads one row.
//
// Parameters:
//   - b: gets the row.
//   - y: the index of the row in the base layer.
func (l *layerReader) read(b *rowBuffer, y int) {
	readRow := readSamples[uint16]
	if l.frame.PixelFormat.Descriptor().Component[0].Depth == 8 {
		readRow = readSamples[uint8]
	}
	for i := range l.planes {
		p, dst := &l.planes[i], b.row[i]
		row := dst
		if p.columns != nil {
			row = b.mixed[:p.width]
		}
		position := samplePosition{first: int32(y), second: int32(y)}
		if p.shift > 0 {
			position = newSamplePosition(y, p.offset, p.shift, p.height)
		}
		readRow(row, l.frame, i, position, l.scale)
		if p.columns != nil {
			for x, c := range p.columns {
				v := row[c.first]
				dst[x] = v + float32((row[c.second]-v)*c.weight)
			}
		}
	}
}

// readSamples reads a row between two rows of a plane.
//
// Parameters:
//   - dst: gets the row.
//   - frame: the picture.
//   - plane: the index of the plane.
//   - position: the position of the row.
//   - scale: the factor for the samples.
func readSamples[T uint8 | uint16](dst []float32, frame *avutil.Frame, plane int, position samplePosition, scale float32) {
	first := pixels.PlaneRow[T](frame, plane, int(position.first), len(dst))
	if position.weight == 0 {
		for x, v := range first {
			dst[x] = float32(float32(v) * scale)
		}
		return
	}
	second := pixels.PlaneRow[T](frame, plane, int(position.second), len(dst))
	a, b := float32((1-position.weight)*scale), float32(position.weight*scale)
	for x, v := range first {
		dst[x] = float32(float32(v)*a) + float32(float32(second[x])*b)
	}
}

// rowWriter writes RGB rows to a picture that can have a different format.
type rowWriter struct {
	frame    *avutil.Frame
	matrix   [3][3]float32 // The conversion from RGB to the planes of the picture. It includes the range of the integers.
	starts   [3]float32    // The values of the planes for black.
	most     float32       // The largest integer, or 0 for a picture with floating-point numbers.
	chroma   *[2][]float32 // The chroma planes before the reduction of their size, or nil.
	location avutil.ChromaLocation
}

// newRowWriter prepares a picture.
//
// Parameters:
//   - frame: the picture.
//   - chroma: the memory for the chroma planes.
func newRowWriter(frame *avutil.Frame, chroma *[2][]float32) *rowWriter {
	d := frame.PixelFormat.Descriptor()
	w := &rowWriter{frame: frame, location: frame.Color.Location}
	depth := d.Component[0].Depth
	if d.Flags&avutil.PixelFloat == 0 {
		w.most = float32(int(1)<<depth - 1)
	}
	if d.Flags&avutil.PixelRGB != 0 {
		// The sequence of the planes is green, blue, red.
		scale := max(w.most, 1)
		w.matrix = [3][3]float32{{1: scale}, {2: scale}, {0: scale}}
		return w
	}
	matrix, _ := frame.Color.Space.FromRGB()
	unit := math.Ldexp(1, depth-8)
	for i, row := range matrix {
		size, start := 219*unit, 16*unit
		if i > 0 {
			size, start = 224*unit, 128*unit
		}
		w.starts[i] = float32(start)
		for j, v := range row {
			w.matrix[i][j] = float32(v * size)
		}
	}
	if d.ChromaShiftX > 0 {
		w.chroma = chroma
		for i := range chroma {
			if size := frame.Width * frame.Height; len(chroma[i]) != size {
				chroma[i] = make([]float32, size)
			}
		}
	}
	return w
}

// write writes one row. It changes the row.
//
// Parameters:
//   - row: red, green and blue.
//   - y: the index of the row.
func (w *rowWriter) write(row *dovi.Row, y int) {
	red, green, blue := row[0], row[1][:len(row[0])], row[2][:len(row[0])]
	m := &w.matrix
	for x, r := range red {
		g, b := green[x], blue[x]
		red[x] = float32(m[0][0]*r) + float32(m[0][1]*g) + float32(m[0][2]*b) + w.starts[0]
		green[x] = float32(m[1][0]*r) + float32(m[1][1]*g) + float32(m[1][2]*b) + w.starts[1]
		blue[x] = float32(m[2][0]*r) + float32(m[2][1]*g) + float32(m[2][2]*b) + w.starts[2]
	}
	for i, values := range row {
		switch {
		case w.most == 0:
			copy(pixels.PlaneRow[float32](w.frame, i, y, len(values)), values)
		case i > 0 && w.chroma != nil:
			copy(w.chroma[i-1][y*len(values):], values)
		default:
			w.store(pixels.PlaneRow[uint16](w.frame, i, y, len(values)), values)
		}
	}
}

// store writes integers.
//
// Parameters:
//   - dst: gets the integers.
//   - values: the values. They are not negative.
func (w *rowWriter) store(dst []uint16, values []float32) {
	for x, v := range values {
		dst[x] = uint16(min(v+0.5, w.most))
	}
}

// finish writes the chroma planes that are smaller than the picture.
func (w *rowWriter) finish() {
	if w.chroma == nil {
		return
	}
	left, top := chromaOffset(w.location, w.frame.PixelFormat.Descriptor())
	width, height := pixels.PlaneSize(w.frame, 1)
	isHigh := w.frame.PixelFormat.Descriptor().ChromaShiftY == 0
	eachBand(height, func(start, end int) {
		mixed, small := make([]float32, w.frame.Width), make([]float32, width)
		for y := start; y < end; y++ {
			weights := reduction{second: y, weights: [3]float32{0, 1, 0}}
			if !isHigh {
				weights = newReduction(y, top)
			}
			for i, plane := range w.chroma {
				rows := [3][]float32{}
				for j := range rows {
					row := min(max(weights.second+j-1, 0), w.frame.Height-1)
					rows[j] = plane[row*w.frame.Width:][:w.frame.Width]
				}
				k := &weights.weights
				for x := range mixed {
					mixed[x] = float32(rows[0][x]*k[0]) + float32(rows[1][x]*k[1]) + float32(rows[2][x]*k[2])
				}
				reduceRow(small, mixed, left)
				w.store(pixels.PlaneRow[uint16](w.frame, i+1, y, width), small)
			}
		}
	})
}

// reduction calculates one chroma sample from three adjacent samples of the large plane.
type reduction struct {
	second  int // The index of the sample in the middle.
	weights [3]float32
}

// newReduction finds the samples for a chroma sample.
//
// Parameters:
//   - index: the index of the chroma sample.
//   - offset: its position from [chromaOffset].
func newReduction(index int, offset float64) reduction {
	switch {
	case offset < 0:
		return reduction{2 * index, [3]float32{0.25, 0.5, 0.25}}
	case offset > 0:
		return reduction{2*index + 1, [3]float32{0.25, 0.5, 0.25}}
	}
	return reduction{2 * index, [3]float32{0, 0.5, 0.5}}
}

// reduceRow makes a row with the half of the width.
//
// Parameters:
//   - dst: gets the row.
//   - src: the row.
//   - offset: the horizontal position of the samples from [chromaOffset].
func reduceRow(dst, src []float32, offset float64) {
	r, last := newReduction(0, offset), len(src)-1
	for x := range dst {
		middle := min(2*x+r.second, last)
		a, b, c := src[max(middle-1, 0)], src[middle], src[min(middle+1, last)]
		dst[x] = float32(a*r.weights[0]) + float32(b*r.weights[1]) + float32(c*r.weights[2])
	}
}
