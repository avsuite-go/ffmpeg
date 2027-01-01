// The results of the encoder
// Copyright (C) 2013-2020 MulticoreWare, Inc
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from encoder.cpp in x265 4.2, commit e444744c.

package x265

import (
	"fmt"
	"math"
	"time"
)

// Quality has the differences between the source picture and the decoded picture.
type Quality struct {
	PSNR [3]float64 // The values for each plane, in dB.
	SSIM float64
}

// qualitySums has the results for the frames of one type.
type qualitySums struct {
	frames int
	bits   int64
	qp     float64
	psnr   [3]float64
	ssim   float64
}

// add adds the results of a frame.
//
// Parameters:
//   - bits: The number of bits.
//   - qp: The mean quantizer.
//   - q: The quality.
func (s *qualitySums) add(bits int64, qp float64, q *Quality) {
	s.frames++
	s.bits += bits
	s.qp += qp
	for i, v := range q.PSNR {
		s.psnr[i] += v
	}
	s.ssim += q.SSIM
}

// summary has the results of all frames. It writes them to the log when the encoder stops.
type summary struct {
	all       qualitySums
	kinds     [3]qualitySums // The results for each type of slice.
	weighted  [3][2]int      // The number of frames with weights for the brightness and for the colors.
	startTime time.Time
}

// similarityToDB returns a similarity in dB.
//
// Parameters:
//   - v: The similarity.
func similarityToDB(v float64) float64 {
	if 1-v <= 0.0000000001 {
		return 100
	}
	return -10 * math.Log10(1-v)
}

// signalQuality returns the quality of a frame.
//
// Parameters:
//   - q: The differences between the pictures.
//   - p: The settings.
func (q *pictureQuality) signalQuality(p *Parameters) (out Quality) {
	largest := float64(int(255) << (p.BitDepth - 8))
	signal := largest * largest * float64((p.Width-p.conformance.right)*(p.Height-p.conformance.bottom))
	for i, e := range q.errors {
		out.PSNR[i] = 99.99
		if e != 0 {
			out.PSNR[i] = 10 * math.Log10(signal/float64(e))
		}
		if i == 0 {
			signal /= 4
		}
	}
	if q.blocks != 0 {
		out.SSIM = q.similarity / float64(q.blocks)
	}
	return out
}

// add adds the results of a frame.
//
// Parameters:
//   - d: The data of the frame.
//   - bits: The number of bits.
//   - q: The quality.
func (s *summary) add(d *frameData, bits int64, q *Quality) {
	kind := d.slice.kind
	s.all.add(bits, d.meanQP, q)
	s.kinds[kind].add(bits, d.meanQP, q)
	if kind == sliceI {
		return
	}
	luma, chroma := false, false
	for list := range 1 + toInt(kind == sliceB) {
		w := &d.slice.weights[list][0]
		luma, chroma = luma || w[0].present, chroma || w[1].present || w[2].present
	}
	s.weighted[kind][0] += toInt(luma)
	s.weighted[kind][1] += toInt(chroma)
}

// describe returns a text with the results for the frames of one type.
//
// Parameters:
//   - p: The settings.
func (s *qualitySums) describe(p *Parameters) string {
	count := float64(s.frames)
	scale := float64(p.FrameRateNum) / float64(p.FrameRateDen) / 1000 / count
	text := fmt.Sprintf("%6d, Avg QP:%2.2f  kb/s: %-8.2f", s.frames, s.qp/count, float64(s.bits)*scale)
	if p.PSNR {
		text += fmt.Sprintf("  PSNR Mean: Y:%.3f U:%.3f V:%.3f", s.psnr[0]/count, s.psnr[1]/count, s.psnr[2]/count)
	}
	if p.SSIM {
		text += fmt.Sprintf("  SSIM Mean: %.6f (%.3fdB)", s.ssim/count, similarityToDB(s.ssim/count))
	}
	return text
}

// show writes the results to the log.
//
// Parameters:
//   - p: The settings.
//   - saved: The number of frames from an earlier pass.
//   - inSets: The number of those frames with a set of references in the parameters of the sequence.
func (s *summary) show(p *Parameters, saved, inSets int) {
	for _, kind := range []struct {
		index int
		name  string
	}{{sliceI, "I"}, {sliceP, "P"}, {sliceB, "B"}} {
		if sums := &s.kinds[kind.index]; sums.frames != 0 {
			p.log(LogInfo, "frame %s: %s", kind.name, sums.describe(p))
		}
	}
	for _, kind := range []struct {
		index int
		name  string
		used  bool
	}{{sliceP, "P", p.WeightedP}, {sliceB, "B", p.WeightedB}} {
		if count := s.kinds[kind.index].frames; kind.used && count != 0 {
			part := func(plane int) float32 { return float32(100) * float32(s.weighted[kind.index][plane]) / float32(count) }
			p.log(LogInfo, "Weighted %s-Frames: Y:%.1f%% UV:%.1f%%", kind.name, part(0), part(1))
		}
	}
	all := &s.all
	if p.Lossless {
		size := float32(p.Width-p.conformance.right) * float32(p.Height-p.conformance.bottom)
		size *= float32(p.BitDepth) * float32(all.frames)
		p.log(LogInfo, "lossless compression ratio %.2f::1", size/float32(all.bits))
	}
	if p.MultiPassReferenceSet && p.Rate.StatRead {
		part := func(count int) float32 { return float32(100) * float32(count) / float32(saved) }
		p.log(LogInfo, "RPS in SPS: %d frames (%.2f%%), RPS not in SPS: %d frames (%.2f%%)", inSets, part(inSets),
			saved-inSets, part(saved-inSets))
	}
	// A message that starts with a new line is for the output without a name before it.
	if all.frames == 0 {
		p.log(LogInfo, "\nencoded 0 frames")
		return
	}
	count, elapsed := float64(all.frames), time.Since(s.startTime).Seconds()
	length := count * float64(p.FrameRateDen) / float64(p.FrameRateNum)
	text := fmt.Sprintf("\nencoded %d frames in %.2fs (%.2f fps), %.2f kb/s, Avg QP:%2.2f", all.frames, elapsed, count/elapsed,
		float64(float32(0.001)*float32(all.bits))/length, all.qp/count)
	if p.PSNR {
		text += fmt.Sprintf(", Global PSNR: %.3f", (float64(all.psnr[0]*6)+all.psnr[1]+all.psnr[2])/(8*count))
	}
	if p.SSIM {
		text += fmt.Sprintf(", SSIM Mean Y: %.7f (%6.3f dB)", all.ssim/count, similarityToDB(all.ssim/count))
	}
	p.log(LogInfo, "%s", text)
}
