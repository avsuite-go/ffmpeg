// The factors for the quantizer in the x265 encoder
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

// Ported to Go from common/scalinglist.cpp in x265 4.2, commit e444744c.

package x265

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
)

const (
	transformSizes = 4 // 4x4, 8x8, 16x16 and 32x32 pixels.
	scalingLists   = 6 // Three planes for each of the two types of prediction.
	quantSteps     = 6 // The quantizer has six steps for each factor of two.
	defaultFactor  = 16
)

var (
	quantScales        = [quantSteps]int32{26214, 23302, 20560, 18396, 16384, 14564}
	inverseQuantScales = [quantSteps]int32{40, 45, 51, 57, 64, 72}
)

// defaultIntra and defaultInter have the factors that the standard gives for blocks of 8x8 pixels and larger blocks.
var (
	defaultIntra = [64]int32{
		16, 16, 16, 16, 17, 18, 21, 24,
		16, 16, 16, 16, 17, 19, 22, 25,
		16, 16, 17, 18, 20, 22, 25, 29,
		16, 16, 18, 21, 24, 27, 31, 36,
		17, 17, 20, 24, 30, 35, 41, 47,
		18, 19, 22, 27, 35, 44, 54, 65,
		21, 22, 25, 31, 41, 54, 70, 88,
		24, 25, 29, 36, 47, 65, 88, 115,
	}
	defaultInter = [64]int32{
		16, 16, 16, 16, 17, 18, 20, 24,
		16, 16, 16, 17, 18, 20, 24, 25,
		16, 16, 17, 18, 20, 24, 25, 28,
		16, 17, 18, 20, 24, 25, 28, 33,
		17, 18, 20, 24, 25, 28, 33, 41,
		18, 20, 24, 25, 28, 33, 41, 54,
		20, 24, 25, 28, 33, 41, 54, 71,
		24, 25, 28, 33, 41, 54, 71, 91,
	}
	defaultFlat = [16]int32{16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16}
)

// scalingList has the factors of the quantizer for each size, prediction and plane.
type scalingList struct {
	enabled bool
	present bool // The stream must have the factors.
	factors [transformSizes][scalingLists][]int32
	first   [transformSizes][scalingLists]int32 // The factors of the first coefficients of the large blocks.
	// These are the factors for the quantizer and for the inverse. The indexes are the size, the list and the step.
	quant   [transformSizes][scalingLists][quantSteps][]int32
	inverse [transformSizes][scalingLists][quantSteps][]int32
}

// defaultFactors returns the factors that the standard gives.
//
// Parameters:
//   - size: The number of the size.
//   - list: The number of the list.
func defaultFactors(size, list int) []int32 {
	switch {
	case size == 0:
		return defaultFlat[:]
	case list < 1 || size < 3 && list < 3:
		return defaultIntra[:]
	}
	return defaultInter[:]
}

// newScalingList returns the factors for the settings.
//
// Parameters:
//   - p: The settings.
func newScalingList(p *Parameters) (*scalingList, error) {
	l := new(scalingList)
	for size := range transformSizes {
		for list := range scalingLists {
			l.factors[size][list], l.first[size][list] = slices.Clone(defaultFactors(size, list)), defaultFactor
		}
	}
	switch p.ScalingLists {
	case "", "off":
	case "default":
		l.enabled = true
	default:
		file, err := os.Open(p.ScalingLists)
		if err != nil {
			return nil, fmt.Errorf("x265: cannot open the scaling list file: %w", err)
		}
		defer file.Close()
		if err := l.parse(file); err != nil {
			return nil, fmt.Errorf("x265: cannot read the scaling list file %s: %w", p.ScalingLists, err)
		}
		l.enabled, l.present = true, true
	}
	l.prepare(p.ColorSpace)
	return l, nil
}

// parse reads the factors from a file.
//
// Parameters:
//   - r: The file.
func (l *scalingList) parse(r io.Reader) error {
	in := bufio.NewReader(r)
	for size := range transformSizes {
		step := 1
		if size == 3 {
			step = 3
		}
		for list := 0; list < scalingLists; list += step {
			name := []string{"INTRA", "INTER"}[list/3] + []string{"4X4", "8X8", "16X16", "32X32"}[size] +
				[]string{"_LUMA", "_CHROMAU", "_CHROMAV"}[list%3]
			if err := findLine(in, name); err != nil {
				return err
			}
			for i := range l.factors[size][list] {
				v, err := readNumber(in)
				if err != nil {
					return err
				}
				l.factors[size][list][i] = v
			}
			l.first[size][list] = l.factors[size][list][0]
			if size > 1 {
				if err := findLine(in, name+"_DC"); err != nil {
					return err
				}
				v, err := readNumber(in)
				if err != nil {
					return err
				}
				l.first[size][list] = v
			}
		}
	}
	for _, list := range []int{1, 2, 4, 5} {
		copy(l.factors[3][list], l.factors[2][list])
		l.first[3][list] = l.first[2][list]
	}
	return nil
}

// findLine reads lines until one has a name.
//
// Parameters:
//   - in: The file.
//   - name: The name.
func findLine(in *bufio.Reader, name string) error {
	for {
		line, err := in.ReadString('\n')
		if strings.Contains(line, name) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s is missing", name)
		}
	}
}

// readNumber reads a number and the comma after it.
//
// Parameters:
//   - in: The file.
func readNumber(in *bufio.Reader) (int32, error) {
	var text []byte
	for {
		b, err := in.ReadByte()
		switch {
		case err == nil && (b >= '0' && b <= '9' || b == '-' || b == '+'):
			text = append(text, b)
			continue
		case err == nil && len(text) == 0 && strings.IndexByte(" \t\r\n", b) >= 0:
			continue
		case err == nil && b != ',':
			in.UnreadByte()
		}
		v, err := strconv.Atoi(string(text))
		if err != nil {
			return 0, errors.New("a number is missing")
		}
		return int32(v), nil
	}
}

// prepare calculates the factors for the quantizer and for the inverse.
//
// Parameters:
//   - format: The format of the color planes.
func (l *scalingList) prepare(format int) {
	if l.enabled && format == chroma444 {
		for _, list := range []int{1, 2, 4, 5} {
			copy(l.factors[3][list], l.factors[2][list])
			l.first[3][list] = l.first[2][list]
		}
	}
	for size := range transformSizes {
		width := unitSize << size
		stride := min(8, width)
		ratio := width / stride
		for list := range scalingLists {
			for step := range quantSteps {
				quant, inverse := make([]int32, width*width), make([]int32, width*width)
				l.quant[size][list][step], l.inverse[size][list][step] = quant, inverse
				if !l.enabled {
					fill(quant, quantScales[step])
					fill(inverse, inverseQuantScales[step])
					continue
				}
				set := func(i int, factor int32) {
					quant[i], inverse[i] = quantScales[step]<<4/factor, inverseQuantScales[step]*factor
				}
				for i := range quant {
					set(i, l.factors[size][list][i/width/ratio*stride+i%width/ratio])
				}
				if ratio > 1 {
					set(0, l.first[size][list])
				}
			}
		}
	}
}

// sameAs returns the number of a list with the same factors, or -1.
//
// Parameters:
//   - size: The number of the size.
//   - list: The number of the list.
func (l *scalingList) sameAs(size, list int) int {
	for other := list; other >= 0; other-- {
		if size < 2 && l.first[size][list] != l.first[size][other] {
			continue
		}
		factors := l.factors[size][other]
		if other == list {
			factors = defaultFactors(size, other)
		}
		if slices.Equal(l.factors[size][list], factors) {
			return other
		}
	}
	return -1
}
