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

package picture_test

import (
	"bytes"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec/dovi"
	"github.com/avsuite-go/ffmpeg/avfilter"
	_ "github.com/avsuite-go/ffmpeg/avfilter/flow"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/pixels"
)

// These are the sizes and the precision of the pictures in the tests.
const (
	dolbyWidth, dolbyHeight = 32, 16
	dolbyBits               = 23
)

// dolbyCase is a picture with metadata.
type dolbyCase struct {
	name        string
	metadata    *dovi.Metadata
	base        *avutil.Frame
	enhancement *avutil.Frame // It can be nil.
}

// fixed converts a number to a coefficient.
//
// Parameters:
//   - v: the number.
func fixed(v float64) int64 { return int64(math.Round(v * (1 << dolbyBits))) }

// straight returns a part of a curve that is a polynomial.
//
// Parameters:
//   - coefficients: the factors for x to the power of 0, 1 and 2.
func straight(coefficients ...float64) dovi.Piece {
	p := dovi.Piece{PolynomialOrder: len(coefficients) - 1}
	for i, v := range coefficients {
		p.Polynomial[i] = fixed(v)
	}
	return p
}

// regression returns a part of a curve that uses all components.
//
// Parameters:
//   - random: supplies the small factors.
//   - component: the component with the large factor.
//   - orders: the number of orders.
func regression(random *rand.Rand, component, orders int) dovi.Piece {
	p := dovi.Piece{Method: dovi.MethodRegression, RegressionOrder: orders, Constant: fixed(0.05)}
	for i := range orders {
		for j := range p.Regression[i] {
			p.Regression[i][j] = fixed(0.2*random.Float64() - 0.1)
		}
	}
	p.Regression[0][component] += fixed(0.85)
	return p
}

// curve joins the parts of a curve.
//
// Parameters:
//   - pivots: the limits of the parts.
//   - pieces: the parts.
func curve(pivots []int, pieces ...dovi.Piece) (c dovi.Curve) {
	c.PivotCount = len(pivots)
	copy(c.Pivots[:], pivots)
	copy(c.Pieces[:], pieces)
	return c
}

// dolbyFrame makes a picture that has smooth areas and noise.
//
// Parameters:
//   - random: supplies the noise.
//   - format: the pixel format.
//   - width, height: the size.
//   - location: the position of the chroma samples.
//   - middle, size: the range of the samples.
func dolbyFrame(tb testing.TB, random *rand.Rand, format string, width, height int, location avutil.ChromaLocation, middle, size int) *avutil.Frame {
	tb.Helper()
	pixelFormat, err := avutil.ParsePixelFormat(format)
	if err != nil {
		tb.Fatal(err)
	}
	f := &avutil.Frame{PixelFormat: pixelFormat, Width: width, Height: height}
	if err := f.AllocateImage(); err != nil {
		tb.Fatal(err)
	}
	f.Color.Location = location
	for i := range 3 {
		w, h := pixels.PlaneSize(f, i)
		for y := range h {
			for x, row := 0, pixels.PlaneRow[uint16](f, i, y, w); x < w; x++ {
				wave := math.Sin(float64(x*(i+2))/float64(w)*3 + float64(y*(3-i))/float64(h)*2)
				row[x] = uint16(min(max(float64(middle)+float64(size)*(0.8*wave+0.4*(random.Float64()-0.5)), 0), 1023))
			}
		}
	}
	return f
}

// dolbyCases makes the pictures for the tests. They are always the same.
func dolbyCases(tb testing.TB) []dolbyCase {
	random := rand.New(rand.NewPCG(5, 8))
	metadata := func(curves ...dovi.Curve) *dovi.Metadata {
		m := &dovi.Metadata{
			Header: dovi.Header{CoefficientBits: dolbyBits, BaseDepth: 10, EnhancementDepth: 10, Depth: 12, NoResidual: true},
			Color:  dovi.UsualColor(),
		}
		m.Mapping.EnhancementMethod = dovi.EnhancementNone
		copy(m.Mapping.Curves[:], curves)
		return m
	}
	full := []int{0, 1023}
	luma := curve([]int{0, 200, 600, 1023}, straight(0.01, 0.9), straight(-0.015, 1.05, -0.12), straight(0.02, 0.85, 0.12))
	frame := func(format string, location avutil.ChromaLocation) *avutil.Frame {
		return dolbyFrame(tb, random, format, dolbyWidth, dolbyHeight, location, 500, 350)
	}

	// The profile 5 has the components I, P and T, and it uses the full range.
	five := metadata(luma, curve(full, regression(random, 1, 3)), curve(full, regression(random, 2, 2)))
	fraction := func(den int, list ...int) (r [9]avutil.Rational) {
		for i, v := range list {
			r[i] = avutil.Rational{Num: v, Den: den}
		}
		return r
	}
	five.Color.ToRGB = fraction(8192, 8192, 799, 1681, 8192, -933, 1091, 8192, 267, -5545)
	five.Color.Offset = [3]avutil.Rational{{Num: 0, Den: 1}, {Num: 1, Den: 2}, {Num: 1, Den: 2}}
	five.Color.ToLMS = fraction(16384, 17081, -349, -349, -349, 17081, -349, -349, -349, 17081)

	eight := metadata(luma, curve(full, straight(0, 1)), curve(full, straight(0.01, 0.98)))
	eight.Color.Offset = [3]avutil.Rational{{Num: 1, Den: 16}, {Num: 1, Den: 2}, {Num: 1, Den: 2}}
	mixed := metadata(luma,
		curve([]int{0, 480, 540, 1023}, regression(random, 1, 1), straight(0, 1), regression(random, 1, 3)),
		curve([]int{100, 512, 900}, regression(random, 2, 2), straight(0.02, 0.97)))
	mixed.Color.Offset = eight.Color.Offset

	seven := *eight
	seven.Header.NoResidual = false
	seven.Mapping.EnhancementMethod = dovi.EnhancementDeadzone
	for i := range seven.Mapping.Enhancements {
		seven.Mapping.Enhancements[i] = dovi.Enhancement{Offset: 512, Most: fixed(0.02), Slope: fixed(0.0001), Threshold: fixed(0.0003)}
	}
	layer := func(width, height int, location avutil.ChromaLocation) *avutil.Frame {
		f := dolbyFrame(tb, random, "yuv420p10", width, height, location, 512, 250)
		// With these steps, all samples between two samples are integers. The rounding of other samples depends on the graphics card.
		const step = 32
		for i := range 3 {
			w, h := pixels.PlaneSize(f, i)
			for y := range h {
				row := pixels.PlaneRow[uint16](f, i, y, w)
				for x := range row {
					row[x] = row[x] / step * step
				}
			}
		}
		return f
	}
	return []dolbyCase{
		{"profile5", five, frame("yuv420p10", avutil.ChromaTopleft), nil},
		{"profile8", eight, frame("yuv420p10", avutil.ChromaLeft), nil},
		{"mixed", mixed, frame("yuv420p10", avutil.ChromaCenter), nil},
		{"fullchroma", mixed, frame("yuv444p10", avutil.ChromaUnspecified), nil},
		{"enhanced", &seven, frame("yuv420p10", avutil.ChromaTopleft), layer(dolbyWidth, dolbyHeight, avutil.ChromaTopleft)},
		{"halfsize", &seven, frame("yuv420p10", avutil.ChromaTopleft), layer(dolbyWidth/2, dolbyHeight/2, avutil.ChromaTopleft)},
	}
}

// applyDolbyVision runs the filter.
//
// Parameters:
//   - c: the picture.
//   - format: the pixel format of the output.
func applyDolbyVision(tb testing.TB, c *dolbyCase, format string) (*avutil.Frame, error) {
	tb.Helper()
	g := new(avfilter.Graph)
	tb.Cleanup(g.Close)
	text, frames := "dolbyvision", []*avutil.Frame{c.base}
	if c.enhancement != nil {
		text, frames = "dolbyvision=enhancement=1", append(frames, c.enhancement)
	}
	inputs, outputs, err := g.Parse(text)
	if err != nil {
		tb.Fatal(err)
	}
	sink, err := g.AddSink("out", avutil.MediaVideo, avfilter.Formats{PixelFormats: avfilter.NewList(avfilter.PixelFormatsByName(format)...)})
	if err != nil {
		tb.Fatal(err)
	}
	if err := avfilter.Connect(outputs[0].Filter, outputs[0].Index, sink.Context(), 0); err != nil {
		tb.Fatal(err)
	}
	sources := make([]*avfilter.Source, len(frames))
	for i, f := range frames {
		sources[i], err = g.AddSource(fmt.Sprint("in", i), avfilter.Properties{
			Type: avutil.MediaVideo, TimeBase: avutil.Rational{Num: 1, Den: 25}, PixelFormat: f.PixelFormat, Width: f.Width, Height: f.Height,
			SampleAspect: avutil.Rational{Num: 1, Den: 1}, Color: f.Color,
		})
		if err != nil {
			tb.Fatal(err)
		}
		if err := avfilter.Connect(sources[i].Context(), 0, inputs[i].Filter, inputs[i].Index); err != nil {
			tb.Fatal(err)
		}
	}
	if err := g.Configure(); err != nil {
		return nil, err
	}
	for i, f := range frames {
		f := f.Share()
		if i == 0 && c.metadata != nil {
			f.SideData = avutil.FrameDataList{c.metadata}
		}
		if err := sources[i].Write(f); err != nil {
			return nil, err
		}
		sources[i].Finish(avutil.NoTimestamp)
	}
	return sink.Read()
}

// dolbyTolerance is the largest permitted difference from libplacebo for a value with 16 bits. A step of a value with 10 bits is 64. The
// pow function of the graphics driver causes the largest differences, not the filter.
const dolbyTolerance = 24

// expectedDolbyVision reads the pictures that testdata/dolbyvision.c made with libplacebo.
func expectedDolbyVision(tb testing.TB) []byte {
	tb.Helper()
	data, err := os.ReadFile("testdata/dolbyvision.raw")
	if err != nil {
		tb.Fatal(err)
	}
	return data
}

// TestDolbyVision compares the filter with libplacebo.
func TestDolbyVision(t *testing.T) {
	cases := dolbyCases(t)
	if directory := os.Getenv("DOLBYVISION_CASES"); directory != "" {
		for i := range cases {
			writeDolbyCase(t, filepath.Join(directory, fmt.Sprint(i)), &cases[i])
		}
		return
	}
	expected := expectedDolbyVision(t)
	const size = 3 * 2 * dolbyWidth * dolbyHeight
	for i := range cases {
		t.Run(cases[i].name, func(t *testing.T) {
			f, err := applyDolbyVision(t, &cases[i], "gbrp16")
			if err != nil {
				t.Fatal(err)
			}
			if f.Color.Primaries != avutil.PrimariesBT2020 || f.Color.Transfer != avutil.TransferSMPTE2084 || len(f.SideData) > 0 {
				t.Errorf("the colors are %+v and the side data is %v", f.Color, f.SideData)
			}
			// The file has the sequence red, green, blue.
			want, largest := avutil.View[uint16](expected[i*size:][:size]), 0
			for component, plane := range []int{2, 0, 1} {
				for y := range dolbyHeight {
					for x, v := range pixels.PlaneRow[uint16](f, plane, y, dolbyWidth) {
						difference := int(v) - int(want[3*(y*dolbyWidth+x)+component])
						largest = max(largest, difference, -difference)
					}
				}
			}
			t.Logf("the largest difference is %d", largest)
			if largest > dolbyTolerance {
				t.Error("the picture is not correct")
			}
		})
	}
}

// TestDolbyVisionErrors makes sure that the filter refuses video that it cannot convert.
func TestDolbyVisionErrors(t *testing.T) {
	cases := dolbyCases(t)
	withoutMetadata, wrongSize := cases[0], cases[len(cases)-1]
	withoutMetadata.metadata = nil
	wrongSize.enhancement = dolbyFrame(t, rand.New(rand.NewPCG(1, 1)), "yuv420p10", dolbyWidth, dolbyHeight/2+2, avutil.ChromaLeft, 512, 0)
	for want, c := range map[string]*dolbyCase{"no Dolby Vision metadata": &withoutMetadata, "the enhancement layer has the size": &wrongSize} {
		if _, err := applyDolbyVision(t, c, "gbrp16"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got the error %v, want %q", err, want)
		}
	}
}

// writeDolbyCase writes a picture and its metadata for testdata/dolbyvision.c.
//
// Parameters:
//   - name: the name of the file.
//   - c: the picture.
func writeDolbyCase(t *testing.T, name string, c *dolbyCase) {
	var text bytes.Buffer
	number := func(v float64) { fmt.Fprintf(&text, "%.9g\n", v) }
	list := func(values []avutil.Rational) {
		for _, v := range values {
			number(v.Float())
		}
	}
	list(c.metadata.Color.Offset[:])
	list(c.metadata.Color.ToRGB[:])
	list(c.metadata.Color.ToLMS[:])
	coefficient := func(v int64) { number(float64(v) / (1 << dolbyBits)) }
	for _, curve := range c.metadata.Mapping.Curves {
		number(float64(curve.PivotCount))
		for _, v := range curve.Pivots[:curve.PivotCount] {
			number(float64(v) / 1024)
		}
		for _, p := range curve.Pieces[:curve.PivotCount-1] {
			number(float64(p.Method))
			for _, v := range p.Polynomial {
				coefficient(v)
			}
			number(float64(p.RegressionOrder))
			coefficient(p.Constant)
			for _, order := range p.Regression {
				for _, v := range order {
					coefficient(v)
				}
			}
		}
	}
	for _, e := range c.metadata.Mapping.Enhancements {
		number(float64(e.Offset))
		coefficient(e.Slope)
		coefficient(e.Threshold)
		coefficient(e.Most)
	}
	for _, f := range []*avutil.Frame{c.base, c.enhancement} {
		if f == nil {
			number(0)
			continue
		}
		number(float64(f.Width))
		number(float64(f.Height))
		number(float64(max(f.Color.Location, avutil.ChromaLeft)))
		for i := range 3 {
			w, h := pixels.PlaneSize(f, i)
			number(float64(w))
			number(float64(h))
			for y := range h {
				for _, v := range pixels.PlaneRow[uint16](f, i, y, w) {
					number(float64(v))
				}
			}
		}
	}
	if err := os.WriteFile(name, text.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// BenchmarkDolbyVision measures the conversion of a picture with 1920x1080 pixels.
func BenchmarkDolbyVision(b *testing.B) {
	random := rand.New(rand.NewPCG(1, 1))
	base := dolbyFrame(b, random, "yuv420p10", 1920, 1080, avutil.ChromaTopleft, 500, 350)
	enhancement := dolbyFrame(b, random, "yuv420p10", 960, 540, avutil.ChromaTopleft, 512, 40)
	for _, c := range dolbyCases(b) {
		if c.base = base; c.enhancement != nil {
			c.enhancement = enhancement
		}
		b.Run(c.name, func(b *testing.B) {
			for b.Loop() {
				f, err := applyDolbyVision(b, &c, "yuv420p10")
				if err != nil {
					b.Fatal(err)
				}
				f.Release()
			}
		})
	}
}
