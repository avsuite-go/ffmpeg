// The Snow encoder
// Copyright (C) 2004 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/snowenc.c in FFmpeg 9.1.
// Ported to Go from libavcodec/snowenc.c in FFmpeg 9.1.

package snow

import (
	"math"
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/mpegenc"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avcodec/rangecoder"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/libm"
)

func init() {
	picture.RegisterEncoder(avcodec.Descriptor{
		Name: "snow", LongName: "Snow",
		Options: append(slices.Clone(mpegenc.MotionOptions), "refs", "memc_only", "no_bitstream", "iterative_dia_size", "pred"),
	}, avcodec.VideoSupport{
		PixelFormats: []avutil.PixelFormat{
			avutil.PixelFormatYUV420P, avutil.PixelFormatYUV410P, avutil.PixelFormatYUV444P, avutil.PixelFormatGRAY8,
		}, Ranges: []avutil.ColorRange{avutil.RangeLimited},
	}, openCoder)
}

const (
	usualLevels  = 5
	usualQuality = 2 * avcodec.QualityScale // The Lagrange factor for the first picture if the encoder has a bit rate.
)

// usualTaps is the filter for vectors between the pixels.
var usualTaps = taps{40, -10, 2}

// header has the parameters that each picture contains as the difference from the last picture.
type header struct {
	wavelet       uint32
	scale, offset int32
	vectorScale   uint32
	depth         int
}

// coderPlane is the part of a plane that only the encoder has.
type coderPlane struct {
	bands        [maxLevels][orientations]coderBand
	prediction   []int16
	coefficients []int32 // The results of the forward transform.
	decomposer   decomposer
	error        int // The sum of the squared errors.
}

// coder makes Snow packets. It contains a decoder, because the prediction needs the pictures that the decoder shows.
type coder struct {
	decoder
	r           rangecoder.Encoder
	planeCoders [3]coderPlane
	last        header
	sendsTaps   bool // The decoder does not have the filter for the vectors.

	keyDistance    int
	number         int // The number of the picture.
	quality        int // The constant Lagrange factor.
	isConstant     bool
	lambda         int
	sceneThreshold int
	sceneChange    int
	onlyPredicts   bool // The packets have no coefficients.
	hidesBands     bool // The encoder does not write the coefficients.
	measuresErrors bool
	rates          *mpegenc.PictureRate // Nil if the user selected a constant quality.
	isFirstPass    bool
	isSecondPass   bool
	clock          clock

	search  *mpegenc.BlockSearch
	mover   predictor // Moves blocks for the search.
	trials  [2][2]trial
	edges   [spareSize]uint8
	refiner *refiner // Nil if the encoder does not improve the vectors.

	// These are the states before the current picture.
	oldHeader rangecoder.States
	oldMotion motionStates
}

// openCoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openCoder(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
	flags := avcodec.ReadFlags(options)
	c := &coder{
		decoder:     decoder{Base: picture.NewBase(frames), threads: picture.ReadThreads(options), levels: usualLevels},
		keyDistance: options.Int("g", 12, 0, math.MaxInt32), quality: avcodec.ReadQuality(options),
		isConstant:     flags.Has(avcodec.FlagQuality) || options.Float("q", -1, -1, math.MaxFloat32) >= 0,
		sceneThreshold: options.Int("sc_threshold", 0, math.MinInt32, math.MaxInt32),
		onlyPredicts:   options.Bool("memc_only", false), hidesBands: options.Bool("no_bitstream", false),
		measuresErrors: flags.Has(avcodec.FlagPSNR), isFirstPass: flags.Has(avcodec.FlagFirstPass), isSecondPass: flags.Has(avcodec.FlagSecondPass),
	}
	const iterative = 3 // This method is only for this encoder.
	method := options.NamedInt("motion_est", 1, 0, iterative, map[string]int{"zero": 0, "epzs": 1, "xone": 2, "iter": iterative})
	options.Set("motion_est", "epzs") // As in FFmpeg, the other names have no effect.

	c.wavelet = uint32(options.NamedInt("pred", 0, 0, len(wavelets)-1, map[string]int{"dwt97": 0, "dwt53": 1}))
	if c.wavelet == 0 && c.isConstant && c.quality == 0 {
		return picture.Encoding{}, picture.Unsupported("wavelet dwt97 without loss")
	}
	if c.vectorScale = 4; flags.Has(avcodec.FlagQuarterPixel) {
		c.vectorScale = 2
	}
	if flags.Has(avcodec.FlagFourVectors) {
		c.depth = 1
	}
	c.maxReferences = min(max(options.Int("refs", 1, math.MinInt32, math.MaxInt32), 1), maxReferences)
	c.clock = newClock(c.maxReferences)
	c.planeCount = frames.PixelFormat.Descriptor().Planes()
	c.chromaShift = int(frames.PixelFormat.Descriptor().ChromaShiftX)
	for min(frames.Width, frames.Height)>>(c.chromaShift+c.levels) == 0 {
		if c.levels--; c.levels == 0 {
			return picture.Encoding{}, picture.Unsupported("very small picture")
		}
	}
	if err := c.setPrediction(options, method == iterative); err != nil {
		return picture.Encoding{}, err
	}
	if !c.isConstant || c.isSecondPass || c.isFirstPass {
		var err error
		if c.rates, err = mpegenc.NewPictureRate(frames, options); err != nil {
			return picture.Encoding{}, err
		}
	}
	return picture.Encoding{Parameters: *frames, Threads: 1, New: func() picture.Coder { return c }}, options.Err()
}

// setPrediction prepares the planes and the search for the motion.
//
// Parameters:
//   - options: the options of the encoder.
//   - refines: true to improve the vectors.
func (c *coder) setPrediction(options *avutil.Options, refines bool) error {
	c.setPlanes()
	c.setBlocks()
	for i := range c.planes[:c.planeCount] {
		p, own := &c.planes[i], &c.planeCoders[i]
		p.predictor.taps, p.predictor.isDiagonal = usualTaps, true
		own.prediction, own.coefficients = make([]int16, len(p.residual)), make([]int32, len(p.residual))
		if i < 2 {
			p.setScales(&wavelets[c.wavelet], c.levels)
		} else {
			p.eachBand(c.levels, func(b *band, level, orientation int) { b.scale = c.planes[1].bands[level][orientation].scale })
		}
	}
	c.mover.taps, c.mover.isDiagonal = usualTaps, true
	var err error
	c.search, err = mpegenc.NewBlockSearch(c.Stream.Width, c.Stream.Height, c.maxReferences, c.moveBlock, c.vectorScale == 2, options)
	if err != nil {
		return err
	}
	if refines {
		c.refiner = newRefiner(c, options)
	}
	return nil
}

// moveBlock is a [mpegenc.BlockMover].
//
// Parameters: refer to BlockMover.
func (c *coder) moveBlock(dst, src []byte, at, stride, size, right, down int) {
	const quarter = 4 // The unit of the filter is 1/16 pixel.
	pix, pixStride := c.mover.move(src[at-reach-reach*stride:], stride, quarter*right, quarter*down, size, size, 0)
	for y := range size {
		copy(dst[y*stride:][:size], pix[y*pixStride:])
	}
}

// setScales selects the scale of each band. An error in a coefficient of a band must have the same effect on the pixels as in all other
// bands.
//
// Parameters:
//   - w: the inverse transform.
//   - levels: the number of levels.
func (p *plane) setScales(w *wavelet, levels int) {
	const (
		amplitude = 256 * 16
		scale     = 352256.0
	)
	total := int64(0)
	p.eachBand(levels, func(b *band, level, orientation int) {
		// Find the effect of one coefficient in the middle of the band.
		clear(p.residual)
		p.residual[b.start+b.width/2+b.height/2*b.stride] = amplitude
		p.composer.compose(w, p.residual, p.width, p.height, levels)
		for _, v := range p.residual[:p.width*p.height] {
			total += int64(v) * int64(v) * 16 * 16
		}
		if orientation == 2 {
			total /= 2
		}
		b.scale = int(float64(scaleSteps*libm.Log2(scale/math.Sqrt(float64(total)))) + 0.5)
		if orientation != 1 { // The two bands with one high frequency have the same scale.
			total = 0
		}
	})
	for level := range levels {
		p.bands[level][1].scale = p.bands[level][2].scale
	}
}

// scaleOf returns the scale of a picture for a Lagrange factor.
//
// Parameters:
//   - quality: the factor.
func scaleOf(quality int) int32 {
	const usual = 61 * scaleSteps / 8 // The scale for the quantizer 1.
	return int32(math.RoundToEven(scaleSteps*libm.Log2(float64(float32(quality)/avcodec.QualityScale)))) + usual
}

// EncodePicture implements [picture.Coder].
func (c *coder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	c.clock.start(c.number, f.PTS)
	quality, err := c.selectQuality()
	if err != nil {
		return err
	}
	shown, err := c.newPicture()
	if err != nil {
		return err
	}
	if !c.isKey {
		c.search.Load(mpegenc.Plane{Pixels: f.Data[0], Stride: f.Linesize[0]}, c.lambda)
		c.clock.setReference(c.number)
	}
	c.r.Reset(out.Data)
	size, err := c.predictPicture(f, shown)
	if err != nil {
		return err
	}
	if !c.onlyPredicts {
		c.eachPlane(func(i int) { c.transformPlane(f, i) })
		if c.isRated() {
			if quality, err = c.selectScale(); err != nil {
				return err
			}
		}
	}
	c.codePlanes(f, shown)

	total := 8 * c.r.Len()
	out.Data, out.Dependent = c.r.Finish(false), !c.isKey
	c.finishPicture(shown, quality, out)
	return c.finishRate(quality, size, total)
}

// isRated tells if the encoder selects the quality of each picture without the statistics of a first pass.
func (c *coder) isRated() bool { return !c.isConstant && !c.isSecondPass }

// kind returns the type of the current picture.
func (c *coder) kind() avutil.PictureType {
	if c.isKey {
		return avutil.PictureI
	}
	return avutil.PictureP
}

// selectQuality selects the type of the current picture, its Lagrange factor and its scale. If the factor is not yet known, the result
// is zero. Then the picture has the scale of the last picture until [coder.selectScale].
func (c *coder) selectQuality() (quality int, err error) {
	c.isKey = c.keyDistance == 0 || c.number%c.keyDistance == 0
	quality = c.quality
	if c.rates != nil {
		kind, err := c.rates.Start(c.kind())
		if err != nil {
			return 0, err
		}
		c.isKey = kind == avutil.PictureI
	}
	if c.isSecondPass && !c.isConstant {
		if quality, err = c.rates.Plan(c.clock.reference()); err != nil {
			return 0, err
		}
	}
	if c.isRated() && c.number == 0 {
		quality = usualQuality
	}
	if quality != 0 {
		c.setQuality(quality)
	}
	if c.scale < 0 || quality == 0 && c.isConstant {
		c.scale, c.lambda = losslessScale, 0
	}
	return quality, nil
}

// setQuality sets the scale and the Lagrange factor for the motion.
//
// Parameters:
//   - quality: the Lagrange factor of the picture.
func (c *coder) setQuality(quality int) { c.scale, c.lambda = scaleOf(quality), quality*3/2 }

// eachPlane calls a function for each plane. The calls are at the same time.
//
// Parameters:
//   - do: gets the index of the plane.
func (c *coder) eachPlane(do func(i int)) { c.threads.Each(c.planeCount, do) }

// predictPicture writes the header and the motion, and calculates the prediction. If the picture is very different from the last one, the
// function makes it independent. It returns the numbers of bits.
//
// Parameters:
//   - f: the picture of the user.
//   - shown: the picture that the decoder shows.
func (c *coder) predictPicture(f, shown *avutil.Frame) (size mpegenc.PictureSize, err error) {
	c.oldHeader, c.oldMotion = c.header, c.motion
	for {
		c.sceneChange = 0
		c.writeHeader()
		size.Other = 8 * c.r.Len()
		c.writeMotion(f)
		size.Vectors = 8*c.r.Len() - size.Other
		c.eachPlane(c.predictPlane)
		if c.isKey || c.isSecondPass || c.sceneChange <= c.sceneThreshold || c.onlyPredicts {
			break
		}
		c.r.Reset(c.r.Finish(false))
		c.isKey, c.current.isKey, shown.Key, shown.Picture = true, true, true, avutil.PictureI
		if c.rates != nil {
			c.rates.SetKind(avutil.PictureI)
		}
	}
	return size, nil
}

// selectScale selects the Lagrange factor of the current picture from its coefficients. It writes the header and the motion again if the
// scale changes.
func (c *coder) selectScale() (quality int, err error) {
	if quality, err = c.rates.Select(int64(c.measureDetail()), c.clock.reference()); err != nil {
		return 0, err
	}
	last := c.scale
	if c.setQuality(quality); c.scale == last {
		return quality, nil
	}
	c.header, c.motion = c.oldHeader, c.oldMotion
	c.r.Reset(c.r.Finish(false))
	c.writeHeader()
	c.writeMotion(nil)
	return quality, nil
}

// measureDetail returns a measure of the number of details in the first plane.
func (c *coder) measureDetail() uint32 {
	const (
		one    = 16 // The number of bits after the point.
		middle = 2 * scaleSteps
	)
	p, own := &c.planes[0], &c.planeCoders[0]
	sum := uint32(0)
	p.eachBand(c.levels, func(b *band, level, orientation int) {
		step := min(max(middle+b.scale, 0), scaleSteps*largestScale)
		factor := int32(1<<one) / (scales[step%scaleSteps] << (step / scaleSteps))
		for y := range b.height {
			// As in FFmpeg, the coefficients have 16 bits here.
			narrow.Best(p.residual[b.start+y*b.stride:][:b.width], own.coefficients[b.start+y*b.stride:])
		}
		if level == 0 && orientation == 0 {
			predictLowest(b, p.residual)
		}
		for y := range b.height {
			sum += sumScaled.Best(p.residual[b.start+y*b.stride:][:b.width], factor)
		}
	})
	return uint32(uint64(sum) * uint64(sum) >> one)
}

// writeNumber writes a number of the header.
//
// Parameters:
//   - v: the number.
//   - signed: true if the number has a sign.
func (c *coder) writeNumber(v int, signed bool) { c.r.Number(&c.header, int32(v), signed) }

// writeFlag writes a flag of the header.
//
// Parameters:
//   - isSet: the flag.
func (c *coder) writeFlag(isSet bool) { c.r.Bit(&c.header[0], isSet) }

// writeHeader writes the header of a picture. Refer to [decoder.readHeader].
func (c *coder) writeHeader() {
	state := uint8(rangecoder.Middle)
	c.r.Bit(&state, c.isKey)
	last := c.last
	if c.offset = 2; c.isKey {
		c.reset()
		last, c.offset, c.sendsTaps = header{}, 0, true
		c.writeKeyHeader()
	} else {
		c.writeFlag(c.sendsTaps)
		if c.sendsTaps {
			for range min(c.planeCount, 2) {
				c.writeTaps()
			}
		}
		c.writeFlag(false) // The number of levels did not change.
	}
	c.writeNumber(int(c.wavelet-last.wavelet), true)
	c.writeNumber(int(c.scale-last.scale), true)
	c.writeNumber(int(int32(c.vectorScale-last.vectorScale)), true)
	c.writeNumber(int(c.offset-last.offset), true)
	c.writeNumber(c.depth-last.depth, true)
}

// writeKeyHeader writes the parameters that only an independent picture has.
func (c *coder) writeKeyHeader() {
	c.writeNumber(0, false) // The version.
	c.writeFlag(false)      // Pictures with references do not start with the initial states.
	c.writeNumber(0, false) // The type of the temporal transform.
	c.writeNumber(0, false) // The number of temporal levels.
	c.writeNumber(c.levels, false)
	if c.planeCount == 1 {
		c.writeNumber(1, false)
	} else {
		c.writeNumber(0, false)
		c.writeNumber(c.chromaShift, false)
		c.writeNumber(c.chromaShift, false)
	}
	c.writeFlag(false) // The stream does not have different sizes.
	c.writeNumber(c.maxReferences-1, false)
	for i := range c.planes[:min(c.planeCount, 2)] {
		c.planes[i].eachBand(c.levels, func(b *band, _, orientation int) {
			if orientation != 2 {
				c.writeNumber(b.scale, true)
			}
		})
	}
}

// writeTaps writes the filter for vectors between the pixels.
func (c *coder) writeTaps() {
	c.writeFlag(true) // The filter has a special method for the diagonals.
	c.writeNumber(reach-1, false)
	for i := reach; i > 0; i-- {
		c.writeNumber(max(int(usualTaps[i]), -int(usualTaps[i])), false)
	}
}

// predictPlane calculates the prediction of a plane.
//
// Parameters:
//   - i: the index of the plane.
func (c *coder) predictPlane(i int) {
	p, out := &c.planes[i], c.planeCoders[i].prediction
	if c.isKey {
		for x := range out {
			out[x] = 128 << fractionBits
		}
		return
	}
	c.setReferences(i)
	p.predictor.eachPart(&c.decoder, i, func(a area) {
		mixBlocks.Best(out[a.y*p.width+a.x:], p.width, &p.predictor.parts, a.stride, a.width, a.height)
	})
}

// transformPlane calculates the coefficients of a plane.
//
// Parameters:
//   - f: the picture of the user.
//   - i: the index of the plane.
func (c *coder) transformPlane(f *avutil.Frame, i int) {
	p, own := &c.planes[i], &c.planeCoders[i]
	shift := extraBits
	if c.scale == losslessScale {
		shift = -1
	}
	own.decomposer.decompose(&analyses[c.wavelet], own.coefficients, p.width, p.height, c.levels, func(row []int32, y int) {
		subtract.Best(row, f.Data[i][y*f.Linesize[i]:], own.prediction[y*p.width:], shift)
	})
}

// codePlanes writes the coefficients, and calculates the pixels that the decoder shows.
//
// Parameters:
//   - f: the picture of the user.
//   - shown: gets the pixels.
func (c *coder) codePlanes(f, shown *avutil.Frame) {
	if c.onlyPredicts {
		c.eachPlane(func(i int) {
			clear(c.planes[i].residual)
			if c.isKey {
				p, dst := &c.planes[i], planeOf(shown, i, &c.planes[i])
				for y := range p.height {
					copy(dst.Pix[y*dst.Stride:][:p.width], f.Data[i][y*f.Linesize[i]:])
				}
			} else {
				c.showPlane(f, shown, i)
			}
		})
		return
	}
	c.eachPlane(c.quantizePlane)
	if !c.hidesBands {
		for i := range c.planes[:c.planeCount] {
			p, own := &c.planes[i], &c.planeCoders[i]
			p.eachBand(c.levels, func(b *band, level, orientation int) { own.bands[level][orientation].write(&c.r, b, p.residual) })
		}
	}
	c.eachPlane(func(i int) {
		c.restorePlane(i)
		c.showPlane(f, shown, i)
	})
}

// quantizePlane divides the coefficients of a plane.
//
// Parameters:
//   - i: the index of the plane.
func (c *coder) quantizePlane(i int) {
	p, own := &c.planes[i], &c.planeCoders[i]
	p.eachBand(c.levels, func(b *band, level, orientation int) {
		q := newQuantizer(int(c.scale)+b.scale, c.isKey)
		for y := range b.height {
			dst, src := p.residual[b.start+y*b.stride:][:b.width], own.coefficients[b.start+y*b.stride:][:b.width]
			if c.scale == losslessScale {
				narrow.Best(dst, src)
			} else {
				quantize.Best(dst, src, &q)
			}
		}
		var parent *bandMarks
		if level > 0 && b.parent != nil {
			parent = &own.bands[level-1][orientation].marks
		}
		if level == 0 && orientation == 0 {
			predictLowest(b, p.residual)
		}
		own.bands[level][orientation].marks.set(b, p.residual, parent)
	})
}

// restorePlane multiplies the coefficients of a plane as the decoder does.
//
// Parameters:
//   - i: the index of the plane.
func (c *coder) restorePlane(i int) {
	p, own := &c.planes[i], &c.planeCoders[i]
	p.eachBand(c.levels, func(b *band, level, orientation int) {
		if level == 0 && orientation == 0 {
			b.restoreLowest(p.residual, c.scale, c.offset)
		} else if c.scale != losslessScale {
			factor, add := b.factor(c.scale, c.offset)
			own.bands[level][orientation].restore(b, p.residual, factor, add)
		}
	})
}

// showPlane calculates the pixels of a plane from the coefficients and the prediction.
//
// Parameters:
//   - f: the picture of the user.
//   - shown: gets the pixels.
//   - i: the index of the plane.
func (c *coder) showPlane(f, shown *avutil.Frame, i int) {
	p, own, dst := &c.planes[i], &c.planeCoders[i], planeOf(shown, i, &c.planes[i])
	c.compose(p)
	own.error = 0
	for y := range p.height {
		row := dst.Pix[y*dst.Stride:][:p.width]
		addRow.Best(row, p.residual[y*p.width:], own.prediction[y*p.width:])
		if c.measuresErrors {
			for x, v := range f.Data[i][y*f.Linesize[i]:][:p.width] {
				difference := int(v) - int(row[x])
				own.error += difference * difference
			}
		}
	}
}

// finishPicture prepares the next picture.
//
// Parameters:
//   - shown: the picture that the decoder shows.
//   - quality: the Lagrange factor.
//   - out: gets the side data.
func (c *coder) finishPicture(shown *avutil.Frame, quality int, out *picture.Output) {
	c.last = header{c.wavelet, c.scale, c.offset, c.vectorScale, c.depth}
	c.sendsTaps = c.sendsTaps && c.isKey
	if c.keyDistance > 1 {
		c.search.AddReference(mpegenc.Plane{Pixels: shown.Data[0], Stride: shown.Linesize[0]})
	}
	c.drop(&c.kept[c.maxReferences-1])
	stats := avcodec.QualityStats{Lambda: quality, Picture: c.kind()}
	if c.measuresErrors {
		stats.SquaredErrors = make([]int, len(c.planes)+1) // As in FFmpeg, there is one more plane.
		for i := range c.planes {
			stats.SquaredErrors[i] = c.planeCoders[i].error
		}
	}
	out.SideData.Set(avcodec.SideQualityStats, stats.Pack())
}

// finishRate gives the size of the picture to the rate control.
//
// Parameters:
//   - quality: the Lagrange factor.
//   - size: the numbers of bits. The function calculates that of the coefficients.
//   - total: the number of bits.
func (c *coder) finishRate(quality int, size mpegenc.PictureSize, total int) error {
	c.clock.finish(c.number)
	c.number++
	if c.rates == nil {
		return nil
	}
	c.rates.Measure(total)
	if c.isRated() {
		if err := c.rates.Update(c.clock.reference()); err != nil {
			return err
		}
	}
	if c.isFirstPass {
		size.Coefficients = total - size.Vectors - size.Other
		c.rates.AddStatistics(quality, size)
	}
	c.rates.Finish()
	return nil
}

// FinalStatistics returns the statistics for the second pass. Refer to [avcodec.FinalStatisticsEncoder].
func (c *coder) FinalStatistics() string {
	if !c.isFirstPass {
		return ""
	}
	return c.rates.Statistics()
}

// clock has the times of the last pictures for the rate control. FFmpeg uses the time of the reference at the last picture with references.
// Its memory then gets a different picture. Thus the result can also be the time of a newer picture.
type clock struct {
	times []int64 // One for each reference, and one for the current picture.
	at    int     // The index of the time, or -1.
}

// newClock returns a clock.
//
// Parameters:
//   - references: the number of references.
func newClock(references int) clock { return clock{times: make([]int64, references+1), at: -1} }

// start keeps the time of a new picture.
//
// Parameters:
//   - number: the number of the picture.
//   - time: its time.
func (c *clock) start(number int, time int64) { c.times[number%len(c.times)] = time }

// setReference selects the picture before the current one.
//
// Parameters:
//   - number: the number of the current picture.
func (c *clock) setReference(number int) { c.at = (number - 1) % len(c.times) }

// finish removes the oldest reference.
//
// Parameters:
//   - number: the number of the current picture.
func (c *clock) finish(number int) { c.times[(number+1)%len(c.times)] = avutil.NoTimestamp }

// reference returns the time for the rate control, or [avutil.NoTimestamp].
func (c *clock) reference() int64 {
	if c.at < 0 {
		return avutil.NoTimestamp
	}
	return c.times[c.at]
}
