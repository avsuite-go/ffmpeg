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

package vulkanfilter

import (
	"math"
	"slices"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// parseFormat returns the description of a pixel format.
//
// Parameters:
//   - t: the current test.
//   - name: the name of the format.
func parseFormat(t *testing.T, name string) *avutil.PixelDescriptor {
	t.Helper()
	format, err := avutil.ParsePixelFormat(name)
	if err != nil {
		t.Fatal(err)
	}
	return format.Descriptor()
}

// TestConvertValues calculates white and black with the values for the program. An image has the value 1 for its largest number.
func TestConvertValues(t *testing.T) {
	limited, full := avutil.Color{Space: avutil.SpaceBT709, Range: avutil.RangeLimited}, avutil.Color{Space: avutil.SpaceBT709, Range: avutil.RangeFull}
	for _, test := range []struct {
		src, dst     string
		in, out      avutil.Color
		black, white [2][3]float64 // The levels of the input and of the output.
	}{
		{"yuv444p", "rgba", limited, full, [2][3]float64{{16, 128, 128}, {0, 0, 0}}, [2][3]float64{{235, 128, 128}, {255, 255, 255}}},
		{"bgra", "yuv444p10le", full, limited, [2][3]float64{{0, 0, 0}, {64, 512, 512}}, [2][3]float64{{255, 255, 255}, {940, 512, 512}}},
		{"p010le", "yuv420p", limited, limited, [2][3]float64{{64, 512, 512}, {16, 128, 128}}, [2][3]float64{{940, 512, 512}, {235, 128, 128}}},
		{"rgba", "yuv444p16le", full, full, [2][3]float64{{0, 0, 0}, {0, 32768, 32768}}, [2][3]float64{{255, 255, 255}, {65535, 32768, 32768}}},
	} {
		v := &convertValues{}
		src, dst := parseFormat(t, test.src), parseFormat(t, test.dst)
		if _, err := v.set(src, dst, test.in, test.out); err != nil {
			t.Errorf("%s to %s: %v", test.src, test.dst, err)
			continue
		}
		from, err := layoutOf(src)
		if err != nil {
			t.Fatal(err)
		}
		for _, pair := range [][2][3]float64{test.black, test.white} {
			for i, row := range v.rows {
				got := float64(row[3])
				for j, level := range pair[0] {
					got += float64(float64(row[j]) * level * from.unit)
				}
				if math.Abs(got-pair[1][i]) > 0.02 {
					t.Errorf("%s to %s: the component %d is %.3f instead of %.0f", test.src, test.dst, i, got, pair[1][i])
				}
			}
		}
	}
}

// TestConstants examines the positions of the components in the images.
func TestConstants(t *testing.T) {
	v := &convertValues{}
	got, err := v.set(parseFormat(t, "bgra"), parseFormat(t, "nv12"), avutil.Color{}, avutil.Color{})
	if err != nil {
		t.Fatal(err)
	}
	want := []int32{0, 0, 0, 0, 2, 1, 0, 3, 0xfff0, 0xff21, 0xffff, 0xffff, 2, 1, 1, 2, 2, 255}
	if !slices.Equal(got, want) {
		t.Errorf("the constants are %d instead of %d", got, want)
	}
}

// TestGaussianWeights examines the sum and the order of the weights.
func TestGaussianWeights(t *testing.T) {
	for _, sigma := range []float64{0.1, 0.5, 3, 100} {
		weights := gaussianWeights(sigma, 10)
		sum := float64(-weights[0])
		for i, w := range weights {
			if sum += 2 * float64(w); i > 0 && w > weights[i-1] {
				t.Errorf("sigma %g: the weight %d is larger than the one before it", sigma, i)
			}
		}
		if math.Abs(sum-1) > 1e-6 {
			t.Errorf("sigma %g: the sum is %g", sigma, sum)
		}
	}
}
