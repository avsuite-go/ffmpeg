// information about the Dolby Vision metadata of a frame
// Copyright (c) 2007-2010 Stefano Sabatini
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

// Ported to Go from fftools/ffprobe.c in FFmpeg 9.1.

package main

import (
	"fmt"
	"strings"

	"github.com/avsuite-go/ffmpeg/avcodec/dovi"
)

// namedInteger is a field with an integer.
type namedInteger struct {
	name  string
	value int
}

// integers writes several fields.
//
// Parameters:
//   - fields: the fields.
func (v sideDataView) integers(fields ...namedInteger) {
	for _, f := range fields {
		v.w.Integer(f.name, int64(f.value))
	}
}

// flag converts a flag to the number that FFmpeg shows.
//
// Parameters:
//   - set: the flag.
func flag(set bool) int {
	if set {
		return 1
	}
	return 0
}

// join returns a text with the values of a list and a space between them.
//
// Parameters:
//   - values: the list.
func join[T any](values []T) string { return strings.Trim(fmt.Sprint(values), "[]") }

// showDolbyVisionMetadata writes the functions and the colors of a picture.
//
// Parameters:
//   - m: the metadata.
func (v sideDataView) showDolbyVisionMetadata(m *dovi.Metadata) {
	h, mapping, c := &m.Header, &m.Mapping, &m.Color
	v.integers(
		namedInteger{"rpu_type", h.Type}, namedInteger{"rpu_format", h.Format},
		namedInteger{"vdr_rpu_profile", h.Profile}, namedInteger{"vdr_rpu_level", h.Level},
		namedInteger{"chroma_resampling_explicit_filter_flag", flag(h.ChromaResamplingExplicit)},
		namedInteger{"coef_data_type", h.CoefficientType}, namedInteger{"coef_log2_denom", h.CoefficientBits},
		namedInteger{"vdr_rpu_normalized_idc", h.NormalizedIDC}, namedInteger{"bl_video_full_range_flag", flag(h.FullRange)},
		namedInteger{"bl_bit_depth", h.BaseDepth}, namedInteger{"el_bit_depth", h.EnhancementDepth},
		namedInteger{"vdr_bit_depth", h.Depth}, namedInteger{"spatial_resampling_filter_flag", flag(h.SpatialResampling)},
		namedInteger{"el_spatial_resampling_filter_flag", flag(h.EnhancementSpatialResampling)},
		namedInteger{"disable_residual_flag", flag(h.NoResidual)},
		namedInteger{"vdr_rpu_id", mapping.ID}, namedInteger{"mapping_color_space", mapping.ColorSpace},
		namedInteger{"mapping_chroma_format_idc", mapping.ChromaFormat}, namedInteger{"nlq_method_idc", mapping.EnhancementMethod},
	)
	method := "none"
	if mapping.EnhancementMethod == dovi.EnhancementDeadzone {
		method = "linear_dz"
	}
	v.w.String("nlq_method_idc_name", method)
	v.integers(namedInteger{"num_x_partitions", mapping.HorizontalPartitions}, namedInteger{"num_y_partitions", mapping.VerticalPartitions})

	v.w.Begin("frame_side_data_components")
	for i := range mapping.Curves {
		v.showCurve(mapping, i)
	}
	v.w.End()

	v.integers(namedInteger{"dm_metadata_id", c.ID}, namedInteger{"scene_refresh_flag", c.SceneRefresh})
	v.w.String("ycc_to_rgb_matrix", fractions(c.ToRGB[:]))
	v.w.String("ycc_to_rgb_offset", fractions(c.Offset[:]))
	v.w.String("rgb_to_lms_matrix", fractions(c.ToLMS[:]))
	v.integers(
		namedInteger{"signal_eotf", c.Transfer}, namedInteger{"signal_eotf_param0", c.TransferParameters[0]},
		namedInteger{"signal_eotf_param1", c.TransferParameters[1]}, namedInteger{"signal_eotf_param2", c.TransferParameters[2]},
		namedInteger{"signal_bit_depth", c.Depth}, namedInteger{"signal_color_space", c.Space},
		namedInteger{"signal_chroma_format", c.ChromaFormat}, namedInteger{"signal_full_range_flag", c.Range},
		namedInteger{"source_min_pq", c.MinPQ}, namedInteger{"source_max_pq", c.MaxPQ}, namedInteger{"source_diagonal", c.Diagonal},
	)
}

// showCurve writes the function of one component.
//
// Parameters:
//   - m: the functions of the picture.
//   - component: the index of the component.
func (v sideDataView) showCurve(m *dovi.Mapping, component int) {
	curve := &m.Curves[component]
	v.w.BeginType("frame_side_data_component", "Reshaping curve")
	defer v.w.End()
	v.w.String("pivots", join(curve.Pivots[:curve.PivotCount]))
	v.w.Begin("frame_side_data_pieces")
	for i := range curve.PivotCount - 1 {
		v.showPiece(&curve.Pieces[i])
	}
	v.w.End()
	if m.EnhancementMethod == dovi.EnhancementNone {
		return
	}
	e := &m.Enhancements[component]
	v.w.Integer("nlq_offset", int64(e.Offset))
	v.w.Integer("vdr_in_max", e.Most)
	v.w.Integer("linear_deadzone_slope", e.Slope)
	v.w.Integer("linear_deadzone_threshold", e.Threshold)
}

// showPiece writes one part of a function.
//
// Parameters:
//   - p: the part.
func (v sideDataView) showPiece(p *dovi.Piece) {
	w, isPolynomial := v.w, p.Method == dovi.MethodPolynomial
	title, name := "MMR mapping", "mmr"
	if isPolynomial {
		title, name = "Polynomial mapping", "polynomial"
	}
	w.BeginType("frame_side_data_piece", title)
	defer w.End()
	w.Integer("mapping_idc", int64(p.Method))
	w.String("mapping_idc_name", name)
	if isPolynomial {
		w.Integer("poly_order", int64(p.PolynomialOrder))
		w.String("poly_coef", join(p.Polynomial[:p.PolynomialOrder+1]))
		return
	}
	w.Integer("mmr_order", int64(p.RegressionOrder))
	w.Integer("mmr_constant", p.Constant)
	var coefficients []int64
	for _, order := range p.Regression[:p.RegressionOrder] {
		coefficients = append(coefficients, order[:]...)
	}
	w.String("mmr_coef", join(coefficients))
}
