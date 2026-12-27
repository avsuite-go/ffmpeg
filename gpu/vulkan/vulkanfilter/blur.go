// Filters that mix adjacent pixels with Vulkan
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

// Ported to Go from libavfilter/vf_avgblur_vulkan.c, vf_gblur_vulkan.c and vf_chromaber_vulkan.c in FFmpeg 9.1.

package vulkanfilter

import (
	"encoding/binary"
	"math"

	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/vulkan"
)

func init() {
	register("avgblur_vulkan", "Apply avgblur mask to input video", []string{"sizeX", "sizeY", "planes"},
		func(_ *avfilter.Context, o *avutil.Options) (effect, error) {
			return &averageBlur{
				radius: [2]int{o.Int("sizeX", 3, 1, 32), o.Int("sizeY", 3, 1, 32)}, planes: uint32(o.Int("planes", 15, 0, 15)),
			}, nil
		})
	register("gblur_vulkan", "Gaussian Blur in Vulkan", []string{"sigma", "sigmaV", "planes", "size", "sizeV"}, newGaussianBlur)
	register("chromaber_vulkan", "Offset chroma of input video (chromatic aberration)", []string{"dist_x", "dist_y"},
		func(_ *avfilter.Context, o *avutil.Options) (effect, error) {
			return &aberration{distance: [2]float32{float32(o.Float("dist_x", 0, -10, 10)), float32(o.Float("dist_y", 0, -10, 10))}}, nil
		})
}

// averageBlur is the effect that calculates the average of the pixels in a rectangle.
type averageBlur struct {
	radius [2]int
	planes uint32 // Each bit selects a plane.
}

// averageValues is the layout of the values for the program.
type averageValues struct {
	factor [4]float32
	radius [2]int32
	planes uint32
}

// configure implements [effect]. The radius is not larger than one half of the chroma planes.
func (e *averageBlur) configure(f *filter, out *avfilter.Link) ([]pass, error) {
	d := f.contents.Descriptor()
	v := &averageValues{planes: e.planes}
	v.radius[0] = int32(min(e.radius[0], d.PlaneWidth(1, out.Width)/2))
	v.radius[1] = int32(min(e.radius[1], d.PlaneHeight(1, out.Height)/2))
	for i := range v.factor {
		v.factor[i] = 1 / float32((2*v.radius[0]+1)*(2*v.radius[1]+1))
	}
	p, err := newPass("avgblur", vulkan.Storage, [2]int{f.planes(), f.planes()}, [3]int{32, 1, f.planes()})
	setPush(&p, v)
	return []pass{p}, err
}

// gaussianBlur is the effect that uses a Gaussian filter for each direction.
type gaussianBlur struct {
	sigma  [2]float64
	size   [2]int // The number of weights in one half of the filter, with the center.
	planes int32  // Each bit selects a plane.
}

// newGaussianBlur makes the effect of the filter gblur_vulkan.
//
// Parameters:
//   - o: the options.
func newGaussianBlur(_ *avfilter.Context, o *avutil.Options) (effect, error) {
	const largest = 127
	e := &gaussianBlur{planes: int32(o.Int("planes", 15, 0, 15))}
	e.sigma = [2]float64{o.Float("sigma", 0.5, 0.01, 1024), o.Float("sigmaV", 0, 0, 1024)}
	e.size = [2]int{o.Int("size", 19, 1, largest)/2 + 1, o.Int("sizeV", 0, 0, largest)/2 + 1}
	if e.sigma[1] <= 0 {
		e.sigma[1] = e.sigma[0]
	}
	if o.Int("sizeV", 0, 0, largest) == 0 {
		e.size[1] = e.size[0]
	}
	return e, nil
}

// gaussianWeights calculates one half of a filter. The first weight is the center. Each weight is the integral of the function
// for one pixel, with the rule of Simpson.
//
// Parameters:
//   - sigma: the standard deviation.
//   - size: the number of weights.
func gaussianWeights(sigma float64, size int) []float32 {
	gaussian := func(x float64) float64 { return math.Exp(-(x*x)/(2*sigma*sigma)) / (math.Sqrt(2*math.Pi) * sigma) }
	weights, sum := make([]float64, size), 0.0
	for i := range weights {
		x := float64(i)
		weights[i] = (gaussian(x-0.5) + float64(4*gaussian(x)) + gaussian(x+0.5)) / 6
		if sum += weights[i]; i > 0 {
			sum += weights[i] // The two sides of the filter are the same.
		}
	}
	result := make([]float32, size)
	for i, w := range weights {
		result[i] = float32(w / sum)
	}
	return result
}

// configure implements [effect].
func (e *gaussianBlur) configure(f *filter, _ *avfilter.Link) (passes []pass, err error) {
	for i, group := range [][3]int{{32, 1, 1}, {1, 32, 1}} {
		p, err := newPass("gblur", vulkan.Storage, [2]int{f.planes(), f.planes()}, group)
		if err != nil {
			return nil, err
		}
		weights, err := f.device.NewStorage(4 * e.size[i])
		if err != nil {
			return nil, err
		}
		for n, w := range gaussianWeights(e.sigma[i], e.size[i]) {
			binary.LittleEndian.PutUint32(weights.Data[4*n:], math.Float32bits(w))
		}
		p.Sets = append(p.Sets, []vulkan.Binding{{Kind: vulkan.Memory, Count: 1}})
		p.memory = []vulkan.Resource{{Buffer: weights}}
		p.depth = f.planes()
		setPush(&p, &e.planes)
		passes = append(passes, p)
	}
	return passes, nil
}

// aberration is the effect that moves the colors as a lens does.
type aberration struct{ distance [2]float32 }

// aberrationValues is the layout of the values for the program.
type aberrationValues struct {
	distance [2]float32
	packed   uint32 // 1 if all colors are in one plane.
}

// configure implements [effect].
func (e *aberration) configure(f *filter, _ *avfilter.Link) ([]pass, error) {
	v := &aberrationValues{}
	for i, d := range e.distance {
		v.distance[i] = 1 + d/100
	}
	if f.planes() == 1 {
		v.packed = 1
	}
	p, err := newPass("chromaber", vulkan.Sampled, [2]int{f.planes(), f.planes()}, [3]int{32, 32, 1})
	p.depth = f.planes()
	setPush(&p, v)
	return []pass{p}, err
}
