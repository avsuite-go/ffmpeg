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

package driver

import (
	"testing"
	"unsafe"
)

// TestLayouts compares the structures with the sizes and the offsets that a C compiler gives for the headers of the driver.
func TestLayouts(t *testing.T) {
	var (
		format     VideoFormat
		parser     parserSettings
		settings   DecoderSettings
		limits     Capabilities
		processing Processing
		picture    Picture
		source     packet
	)
	for _, test := range []struct {
		name      string
		got, want uintptr
	}{
		{"Copy", unsafe.Sizeof(Copy{}), 128},
		{"TextureSource", unsafe.Sizeof(TextureSource{}), 144},
		{"TextureSource.Memory", unsafe.Offsetof(TextureSource{}.Memory), 8},
		{"TextureSource.Pitch", unsafe.Offsetof(TextureSource{}.Pitch), 40},
		{"TextureMode", unsafe.Sizeof(TextureMode{}), 104},
		{"TextureMode.Linear", unsafe.Offsetof(TextureMode{}.Linear), 12},
		{"VideoFormat", unsafe.Sizeof(format), 64},
		{"VideoFormat.Display", unsafe.Offsetof(format.Display), 24},
		{"VideoFormat.Signal", unsafe.Offsetof(format.Signal), 56},
		{"VideoFormat.headerSize", unsafe.Offsetof(format.headerSize), 60},
		{"extendedFormat", unsafe.Sizeof(extendedFormat{}), 1088},
		{"parserSettings", unsafe.Sizeof(parser), 136},
		{"parserSettings.user", unsafe.Offsetof(parser.user), 40},
		{"parserSettings.format", unsafe.Offsetof(parser.format), 128},
		{"packet", unsafe.Sizeof(source), 24},
		{"packet.time", unsafe.Offsetof(source.time), 16},
		{"Shown", unsafe.Sizeof(Shown{}), 24},
		{"Capabilities", unsafe.Sizeof(limits), 88},
		{"Capabilities.MaxWidth", unsafe.Offsetof(limits.MaxWidth), 28},
		{"Capabilities.MinWidth", unsafe.Offsetof(limits.MinWidth), 40},
		{"DecoderSettings", unsafe.Sizeof(settings), 112},
		{"DecoderSettings.Display", unsafe.Offsetof(settings.Display), 44},
		{"DecoderSettings.Layout", unsafe.Offsetof(settings.Layout), 52},
		{"DecoderSettings.lock", unsafe.Offsetof(settings.lock), 72},
		{"DecoderSettings.Target", unsafe.Offsetof(settings.Target), 80},
		{"Processing", unsafe.Sizeof(processing), 264},
		{"Processing.stream", unsafe.Offsetof(processing.stream), 56},
		{"Processing.histogram", unsafe.Offsetof(processing.histogram), 248},
		{"Picture.Index", unsafe.Offsetof(picture.Index), 8},
		{"Picture.Intra", unsafe.Offsetof(picture.Intra), 60},
		{"featureRequest", unsafe.Sizeof(featureRequest{}), 256},
		{"newInput", unsafe.Sizeof(newInput{}), 776},
		{"newOutput", unsafe.Sizeof(newOutput{}), 776},
		{"RateControl", unsafe.Sizeof(RateControl{}), 128},
		{"RateControl.Min", unsafe.Offsetof(RateControl{}.Min), 40},
		{"RateControl.Quality", unsafe.Offsetof(RateControl{}.Quality), 88},
		{"RateControl.mapMode", unsafe.Offsetof(RateControl{}.mapMode), 96},
		{"RateControl.CbOffset", unsafe.Offsetof(RateControl{}.CbOffset), 108},
		{"RateControl.LookaheadLevel", unsafe.Offsetof(RateControl{}.LookaheadLevel), 112},
		{"Usability", unsafe.Sizeof(Usability{}), 112},
		{"H264Config", unsafe.Sizeof(H264Config{}), 1792},
		{"HEVCConfig", unsafe.Sizeof(HEVCConfig{}), 1560},
		{"AV1Config", unsafe.Sizeof(AV1Config{}), 1552},
		{"EncodeConfig", unsafe.Sizeof(EncodeConfig{}), 3584},
		{"H264Config.Usability", unsafe.Offsetof(H264Config{}.Usability), 72},
		{"H264Config.TemporalFilter", unsafe.Offsetof(H264Config{}.TemporalFilter), 220},
		{"HEVCConfig.Usability", unsafe.Offsetof(HEVCConfig{}.Usability), 64},
		{"HEVCConfig.Depths", unsafe.Offsetof(HEVCConfig{}.Depths), 200},
		{"AV1Config.tileSizes", unsafe.Offsetof(AV1Config{}.tileSizes), 48},
		{"AV1Config.filmGrain", unsafe.Offsetof(AV1Config{}.filmGrain), 96},
		{"AV1Config.TemporalFilter", unsafe.Offsetof(AV1Config{}.TemporalFilter), 128},
		{"EncodeConfig.Rate", unsafe.Offsetof(EncodeConfig{}.Rate), 40},
		{"EncodeConfig.codec", unsafe.Offsetof(EncodeConfig{}.codec), 168},
		{"EncodeSettings", unsafe.Sizeof(EncodeSettings{}), 1800},
		{"EncodeSettings.private", unsafe.Offsetof(EncodeSettings{}.private), 80},
		{"EncodeSettings.Tuning", unsafe.Offsetof(EncodeSettings{}.Tuning), 136},
		{"EncodeSettings.statistics", unsafe.Offsetof(EncodeSettings{}.statistics), 148},
		{"presetConfig", unsafe.Sizeof(presetConfig{}), 5128},
		{"presetConfig.config", unsafe.Offsetof(presetConfig{}.config), 8},
		{"Message", unsafe.Sizeof(Message{}), 16},
		{"TimeCode", unsafe.Sizeof(TimeCode{}), 32},
		{"H264Source", unsafe.Sizeof(H264Source{}), 1536},
		{"H264Source.Messages", unsafe.Offsetof(H264Source{}.Messages), 40},
		{"H264Source.Slices", unsafe.Offsetof(H264Source{}.Slices), 48},
		{"H264Source.TimeCode", unsafe.Offsetof(H264Source{}.TimeCode), 208},
		{"HEVCSource", unsafe.Sizeof(HEVCSource{}), 1536},
		{"HEVCSource.Slices", unsafe.Offsetof(HEVCSource{}.Slices), 36},
		{"HEVCSource.Messages", unsafe.Offsetof(HEVCSource{}.Messages), 64},
		{"HEVCSource.view", unsafe.Offsetof(HEVCSource{}.view), 108},
		{"HEVCSource.Mastering", unsafe.Offsetof(HEVCSource{}.Mastering), 128},
		{"AV1Source", unsafe.Sizeof(AV1Source{}), 1544},
		{"AV1Source.TileColumns", unsafe.Offsetof(AV1Source{}.TileColumns), 20},
		{"AV1Source.Messages", unsafe.Offsetof(AV1Source{}.Messages), 56},
		{"AV1Source.Mastering", unsafe.Offsetof(AV1Source{}.Mastering), 96},
		{"Source", unsafe.Sizeof(Source{}), 3360},
		{"Source.codec", unsafe.Offsetof(Source{}.codec), 80},
		{"Source.quantizerMap", unsafe.Offsetof(Source{}.quantizerMap), 1712},
		{"Coded", unsafe.Sizeof(Coded{}), 1544},
		{"Coded.data", unsafe.Offsetof(Coded{}.data), 56},
		{"Coded.displayNumber", unsafe.Offsetof(Coded{}.displayNumber), 128},
		{"Coded.Quantizer", unsafe.Offsetof(Coded{}.Quantizer), 72},
		{"lockedInput", unsafe.Sizeof(lockedInput{}), 1544},
		{"mappedInput", unsafe.Sizeof(mappedInput{}), 1544},
		{"registeredInput", unsafe.Sizeof(registeredInput{}), 1536},
		{"headerRequest", unsafe.Sizeof(headerRequest{}), 1544},
		{"sessionRequest", unsafe.Sizeof(sessionRequest{}), 1552},
		{"functionList", unsafe.Sizeof(functionList{}), 2552},
		{"registeredInput.format", unsafe.Offsetof(registeredInput{}.format), 40},
		{"Mastering", unsafe.Sizeof(Mastering{}), 24},
	} {
		if test.got != test.want {
			t.Errorf("%s: %d instead of %d", test.name, test.got, test.want)
		}
	}
}
