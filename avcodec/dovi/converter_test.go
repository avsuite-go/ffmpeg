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

package dovi

import (
	"math/rand/v2"
	"testing"
)

// TestRegression compares the versions of the regression.
func TestRegression(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	var old [componentsInPixels]block
	for i := range old {
		for x := range old[i] {
			old[i][x] = random.Float32()
		}
	}
	for orders := 1; orders <= mostOrders; orders++ {
		p := reshaperPiece{orders: orders, constant: random.Float32()}
		for i := range p.regression {
			for j := range p.regression[i] {
				p.regression[i][j] = 4*random.Float32() - 2
			}
		}
		var want block
		for name, f := range regressBlock.All() {
			var got block
			if f(&got, &old, &p); name == "plain" {
				want = got
			} else if got != want {
				t.Errorf("%s, %d orders: got %v, want %v", name, orders, got, want)
			}
		}
	}
}

// TestUsualColors makes sure that gray stays gray in a stream that does not describe its colors, and that black is 0 and white is 1.
func TestUsualColors(t *testing.T) {
	m := &Metadata{Header: Header{CoefficientBits: 23, BaseDepth: 10, NoResidual: true}, Color: UsualColor()}
	row := Row{{64. / 1024, 502. / 1024, 940. / 1024}, {0.5, 0.5, 0.5}, {0.5, 0.5, 0.5}}
	NewConverter(m).Convert(&row, nil)
	const tolerance = 0.005
	for i := range row {
		for x, want := range []float32{0, 0.5, 1} {
			if got := row[i][x]; got < want-tolerance || got > want+tolerance {
				t.Errorf("component %d of pixel %d is %g, want %g", i, x, got, want)
			}
		}
	}
}

// BenchmarkRegression measures the versions of the regression with three orders.
func BenchmarkRegression(b *testing.B) {
	var old [componentsInPixels]block
	var dst block
	for name, f := range regressBlock.All() {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				f(&dst, &old, &reshaperPiece{orders: mostOrders})
			}
		})
	}
}
