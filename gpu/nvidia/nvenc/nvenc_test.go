// Tests of the encoders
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

package nvenc_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/driver"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/fakedriver"
	_ "github.com/avsuite-go/ffmpeg/gpu/nvidia/nvenc"
)

var rate = avutil.Rational{Num: 25, Den: 1}

// result has the packets of an encoder and its properties.
type result struct {
	packets    []*avcodec.Packet
	parameters avcodec.Parameters
	warnings   []string
}

// encode encodes gray frames with the simulated card.
//
// Parameters:
//   - t: the current test.
//   - card: the card.
//   - name: the name of the encoder without its suffix.
//   - options: the options, with an equal sign between the name and the value.
//   - change: changes the format of the frames and each frame, or nil. The frame is nil when the call is for the format.
func encode(t *testing.T, card *fakedriver.Card, name, options string, change func(p *avcodec.Parameters, f *avutil.Frame)) (r result, err error) {
	t.Helper()
	const count = 10
	d, err := avcodec.EncoderByName(name + "_nvenc")
	if err != nil {
		t.Fatal(err)
	}
	if change == nil {
		change = func(*avcodec.Parameters, *avutil.Frame) {}
	}
	p := &avcodec.Parameters{Type: avcodec.Video, Width: 64, Height: 48, PixelFormat: avutil.PixelFormatYUV420P, FrameRate: rate}
	change(p, nil)
	o := avutil.NewOptions(map[string]string{})
	for option := range strings.FieldsSeq(options) {
		key, value, _ := strings.Cut(option, "=")
		o.Set(key, value)
	}
	defer func() {
		r.warnings = o.Warnings
		if leak := card.Leaks(); leak != nil {
			t.Error(leak)
		}
	}()
	e, err := avcodec.OpenEncoder(d, p, rate.Inverse(), o)
	if err != nil {
		return r, err
	}
	defer avcodec.Close(e)
	keep := func(p *avcodec.Packet) error {
		r.packets = append(r.packets, p.Share())
		return nil
	}
	for i := range count {
		f := &avutil.Frame{Width: p.Width, Height: p.Height, PixelFormat: p.PixelFormat, PTS: int64(i), Duration: int64(i + 1)}
		if err := f.AllocateImage(); err != nil {
			t.Fatal(err)
		}
		change(p, f)
		err := e.Encode(f, keep)
		f.Release()
		if err != nil {
			return r, err
		}
	}
	err = e.Encode(nil, keep)
	r.parameters = *e.Parameters()
	return r, err
}

// TestOrder examines the times of the packets.
func TestOrder(t *testing.T) {
	for _, test := range []struct{ codec, options, want string }{
		{"h264", "", "K0/0+1 P1/1+2 P2/2+3 P3/3+4 P4/4+5 P5/5+6 P6/6+7 P7/7+8 P8/8+9 P9/9+10"},
		{"h264", "bf=2", "K0/-2+1 P3/-1+4 B1/0+2 B2/1+3 P6/2+7 B4/3+5 B5/4+6 P9/5+10 B7/6+8 B8/7+9"},
		{"hevc", "bf=1 surfaces=8 delay=0", "K0/-1+1 P2/0+3 B1/1+2 P4/2+5 B3/3+4 P6/4+7 B5/5+6 P8/6+9 B7/7+8 P9/8+10"},
		{"av1", "bf=1", "K0/0+1 B1/1+2 P2/2+3 B3/3+4 P4/4+5 B5/5+6 P6/6+7 B7/7+8 P8/8+9 P9/9+10"},
	} {
		r, err := encode(t, fakedriver.Install(), test.codec, test.options, nil)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, p := range r.packets {
			kind := "?IPB"[p.SideData.Get(avcodec.SideQualityStats)[4]:][:1]
			if p.Key {
				kind = "K"
			}
			got = append(got, fmt.Sprintf("%s%d/%d+%d", kind, p.PTS, p.DTS, p.Duration))
		}
		if text := strings.Join(got, " "); text != test.want {
			t.Errorf("%s %s:\n%s instead of\n%s", test.codec, test.options, text, test.want)
		}
	}
}

// TestSettings examines the settings that the driver gets for the options.
func TestSettings(t *testing.T) {
	type settings = driver.EncodeSettings
	rgb := func(f avutil.PixelFormat) func(*avcodec.Parameters, *avutil.Frame) {
		return func(p *avcodec.Parameters, _ *avutil.Frame) { p.PixelFormat = f }
	}
	for _, test := range []struct {
		codec, options string
		change         func(*avcodec.Parameters, *avutil.Frame)
		value          func(s *settings) any
		want           string
	}{
		{"h264", "", nil, func(s *settings) any {
			r := &s.Config.Rate
			return []any{s.Codec == driver.EncodeH264, s.Preset == driver.Presets[3], s.Tuning, s.Config.Profile == driver.H264High, r.Mode, r.Average, r.BufferSize, r.Initial}
		}, "[true true 1 true 1 2000000 4000000 {26 34 21}]"},
		{"h264", "preset=slow", nil, func(s *settings) any {
			r := &s.Config.Rate
			return []any{s.Preset == driver.Presets[6], r.Passes, r.LookaheadDepth, s.Config.Interval}
		}, "[true 2 8 4]"},
		{"h264", "qp=20", nil, func(s *settings) any { return []any{s.Config.Rate.Mode, s.Config.Rate.Constant} }, "[0 {20 26 16}]"},
		{"av1", "rc=constqp init_qpP=100 init_qpB=110 init_qpI=90", nil, func(s *settings) any { return s.Config.Rate.Constant }, "{100 110 90}"},
		{"hevc", "cq=30.5 maxrate=5000000", nil, func(s *settings) any {
			r := &s.Config.Rate
			return []any{r.Quality, r.Average, r.BufferSize, r.Maximum}
		}, "[[30 128] 0 0 5000000]"},
		{"hevc", "qmin=10 qmax=40", nil, func(s *settings) any {
			r := &s.Config.Rate
			return []any{r.Min, r.Max, r.Initial.P, r.Flags & 7}
		}, "[{10 10 10} {40 40 40} 17 7]"},
		{"hevc", "rc=cbr cbr_padding=1", nil, func(s *settings) any {
			return []any{s.Config.Rate.Mode, s.Config.HEVC().Flags&driver.HEVCFiller != 0}
		}, "[2 true]"},
		{"h264", "rc-lookahead=20 spatial-aq=1 aq-strength=5 no-scenecut=1", nil, func(s *settings) any {
			r := &s.Config.Rate
			return []any{r.LookaheadDepth, r.Flags&driver.RateSpatialAQ != 0, r.Flags & driver.RateStrengthMask >> driver.RateStrengthShift,
				r.Flags&driver.RateNoSceneCut != 0, r.Flags&driver.RateNoBAdapt != 0}
		}, "[20 true 5 true false]"},
		{"h264", "g=0", nil, func(s *settings) any { return []any{s.Config.GOPLength, s.Config.Interval} }, "[1 0]"},
		{"h264", "g=50 intra-refresh=1", nil, func(s *settings) any {
			return []any{s.Config.GOPLength, s.Config.H264().Refresh, s.Config.H264().Flags&driver.H264IntraRefresh != 0}
		}, "[4294967295 {50 49} true]"},
		{"h264", "level=4.1 profile=baseline bf=2 coder=cavlc slices=4", nil, func(s *settings) any {
			c := s.Config.H264()
			return []any{c.Level, s.Config.Interval, c.EntropyCoder, c.Slices, c.Usability.HasRestrictions}
		}, "[41 1 2 {3 4} 1]"},
		{"h264", "level=1b flags=+global_header", nil, func(s *settings) any {
			return []any{s.Config.H264().Level, s.Config.H264().Flags & (driver.H264NoHeaders | driver.H264RepeatHeaders) >> 7}
		}, "[9 1]"},
		{"hevc", "level=5.1 tier=high", nil, func(s *settings) any { return []any{s.Config.HEVC().Level, s.Config.HEVC().Tier} }, "[153 1]"},
		{"hevc", "bluray-compat=1 bf=6", func(p *avcodec.Parameters, _ *avutil.Frame) {}, func(s *settings) any { return s.Config.Interval }, ""},
		{"av1", "level=5.3 tile-columns=2", nil, func(s *settings) any { return []any{s.Config.AV1().Level, s.Config.AV1().TileColumns} }, "[15 2]"},
		{"av1", "", nil, func(s *settings) any { return s.Config.AV1().Level }, "24"},
		{"hevc", "split_encode_mode=2 weighted_pred=1", nil, func(s *settings) any { return s.Flags }, "80"},
		{"hevc", "", rgb(avutil.PixelFormatP010LE), func(s *settings) any {
			return []any{s.Config.Profile == driver.HEVCMain10, s.Config.HEVC().Depths, s.Config.HEVC().Flags & driver.HEVCChromaMask >> 9}
		}, "[true {10 10} 1]"},
		{"hevc", "highbitdepth=1", nil, func(s *settings) any { return s.Config.HEVC().Depths }, "{10 8}"},
		{"h264", "", rgb(avutil.PixelFormatGBRP), func(s *settings) any {
			return []any{s.Config.Profile == driver.H264High444, s.Config.H264().ChromaFormat, s.Config.H264().Usability.Matrix, s.Config.H264().Usability.HasSignal}
		}, "[true 3 0 1]"},
		{"h264", "", rgb(avutil.PixelFormatBGRA), func(s *settings) any {
			return []any{s.Config.H264().ChromaFormat, s.Config.H264().Usability.Matrix}
		}, "[1 5]"},
		{"h264", "tune=lossless", nil, func(s *settings) any {
			return []any{s.Tuning, s.Config.Rate.Mode, s.Config.H264().Flags&driver.H264Lossless != 0, s.Config.Profile == driver.GUID{}}
		}, "[4 0 true true]"},
		{"h264", "", func(p *avcodec.Parameters, _ *avutil.Frame) { p.SampleAspect = avutil.Rational{Num: 4, Den: 3} },
			func(s *settings) any {
				return []any{s.DisplayWidth, s.DisplayHeight, s.RateNumerator, s.RateDenominator}
			}, "[16 9 25 1]"},
		{"av1", "", func(p *avcodec.Parameters, _ *avutil.Frame) { p.SampleAspect = avutil.Rational{Num: 4, Den: 3} },
			func(s *settings) any { return []any{s.DisplayWidth, s.DisplayHeight} }, "[85 48]"},
	} {
		card := fakedriver.Install()
		card.Features = map[driver.Feature]int{driver.MaxBFrames: 6}
		_, err := encode(t, card, test.codec, test.options, test.change)
		if err != nil {
			t.Errorf("%s %s: %v", test.codec, test.options, err)
			continue
		}
		if test.want == "" {
			test.want = "4" // The largest number of B-pictures on a disc is three.
		}
		if got := fmt.Sprint(test.value(card.Settings)); got != test.want {
			t.Errorf("%s %s: %s instead of %s", test.codec, test.options, got, test.want)
		}
	}
}

// TestErrors examines the errors and the warnings for options that have no effect or that the card does not support.
func TestErrors(t *testing.T) {
	for _, test := range []struct {
		codec, options string
		feature        driver.Feature // The card does not have this property.
		format         avutil.PixelFormat
		want           string
	}{
		{codec: "h264", options: "bf=5", want: "Max B-frames 5 exceeds 4"},
		{codec: "h264", feature: driver.MaxWidth, want: "Width 64 exceeds 0"},
		{codec: "h264", options: "highbitdepth=1", feature: driver.Supports10Bit, want: "10 bit encode not supported"},
		{codec: "h264", options: "b_ref_mode=middle", feature: driver.SupportsBReferences, want: "the option b_ref_mode"},
		{codec: "h264", options: "tf_level=3", want: "Invalid temporal filtering level"},
		{codec: "h264", options: "tune=uhq", want: "tune"},
		{codec: "h264", options: "global_quality=5", want: "Use qp instead"},
		{codec: "h264", options: "gpu=3", want: "invalid device ordinal"},
		{codec: "hevc", options: "tier=low", want: "tier"},
		{codec: "hevc", format: avutil.PixelFormatYUV444P, feature: driver.Supports444, want: "YUV444P not supported"},
		{codec: "hevc", format: avutil.PixelFormatBGRA, options: "rgb_mode=disabled", want: "RGB support is disabled"},
		{codec: "av1", format: avutil.PixelFormatYUV444P, want: "AV1 High Profile not supported"},
		{codec: "h264", options: "bf=2 surfaces=5", want: "increasing used surfaces 5 -> 12"},
		{codec: "h264", options: "rc-lookahead=20 delay=3", want: "Lookahead not enabled"},
		{codec: "h264", options: "tf_level=4", want: "Temporal filtering needs at least 4 B-Frames"},
		{codec: "h264", options: "bf=2 profile=baseline", want: "B-frames are not supported by H.264 Baseline profile"},
		{codec: "h264", options: "bf=2 intra-refresh=1", want: "disabling B-frames"},
		{codec: "av1", options: "qp_cr_offset=2", want: "only qp_cb_offset takes effect"},
	} {
		card := fakedriver.Install()
		card.Features = map[driver.Feature]int{}
		if test.feature != 0 {
			card.Features[test.feature] = 0
		}
		r, err := encode(t, card, test.codec, test.options, func(p *avcodec.Parameters, _ *avutil.Frame) {
			if test.format != 0 {
				p.PixelFormat = test.format
			}
		})
		if text := fmt.Sprint(err, r.warnings); !strings.Contains(text, test.want) {
			t.Errorf("%s %s: %s\ndoes not contain %q", test.codec, test.options, text, test.want)
		}
	}
}

// TestMetadata examines the information that the driver gets with each picture.
func TestMetadata(t *testing.T) {
	display := avcodec.NewMasteringDisplay()
	display.Primaries[0][0] = avcodec.SideRational{Num: 1, Den: 2}
	display.MaxLuminance = avcodec.SideRational{Num: 1000, Den: 1}
	light := avcodec.ContentLight{Max: 1000, MaxAverage: 400}
	codes := avcodec.FrameTimecodes{Count: 1}
	codes.Codes[0] = avutil.NewBinaryTimecode(rate, false, 1, 2, 3, 4)
	change := func(p *avcodec.Parameters, f *avutil.Frame) {
		if f == nil {
			p.SideData.Set(avcodec.SideMasteringDisplay, avcodec.PackSideData(display))
			return
		}
		f.SideData = avutil.FrameDataList{avcodec.FrameCaptions{Data: "\xFC\x94\x20"}, codes, avcodec.FrameUserData{Data: "0123456789abcdefuser"}}
		if f.PTS == 1 {
			f.SideData = append(f.SideData, avcodec.FrameContentLight{ContentLight: light})
			f.Picture = avutil.PictureI
		}
	}
	for _, test := range []struct {
		codec, options string
		types          []uint32
		flags          uint32 // The flags of the second picture.
		red, luminance int
	}{
		{"h264", "udu_sei=1", []uint32{4, 5}, driver.SourceForceIntra, 0, 0},
		{"hevc", "udu_sei=1 forced-idr=1", []uint32{4, 136, 5}, driver.SourceForceKey, 25000, 10_000_000},
		{"av1", "a53cc=0", []uint32{5}, driver.SourceForceIntra, 32768, 256_000},
		{"hevc", "extra_sei=0 forced-idr=-1", nil, 0, 25000, 10_000_000},
	} {
		card := fakedriver.Install()
		if _, err := encode(t, card, test.codec, test.options, change); err != nil {
			t.Fatal(err)
		}
		p := card.Pictures[1]
		var types []uint32
		for _, m := range p.Messages {
			types = append(types, m.Type)
		}
		if !slices.Equal(types, test.types) || p.Flags != test.flags {
			t.Errorf("%s %s: the messages %v instead of %v, and the flags %d instead of %d", test.codec, test.options, types, test.types, p.Flags, test.flags)
		}
		if int(p.Mastering.Red.X) != test.red || int(p.Mastering.MaxLuminance) != test.luminance {
			t.Errorf("%s: the display is %+v", test.codec, p.Mastering)
		}
		if test.codec != "h264" && (p.Light != driver.LightLevel{Content: 1000, Average: 400}) {
			t.Errorf("%s: the light level is %+v", test.codec, p.Light)
		}
		if c := p.H264().TimeCode; test.codec == "h264" && (c.Skip != 0 || c.Clocks[0] != driver.NewClock(false, 1, 2, 3, 4)) {
			t.Errorf("the time code is %+v", c)
		}
	}
}
