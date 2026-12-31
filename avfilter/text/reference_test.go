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

package text_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/avsuite-go/ffmpeg/avfilter"
	_ "github.com/avsuite-go/ffmpeg/internal/components"
	"github.com/avsuite-go/ffmpeg/internal/filtertest"
)

// textFile makes a file with a text and returns its name.
//
// Parameters:
//   - text: the contents.
func textFile(t *testing.T, text string) string {
	name := filepath.Join(t.TempDir(), "text.txt")
	if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

// TestDrawtextReference compares the filter drawtext with FFmpeg.
func TestDrawtextReference(t *testing.T) {
	source := func(options string) string {
		return "testsrc2=s=320x240:r=10:d=0.4,drawtext=fontfile=testdata/letters.ttf:" + options
	}
	in := func(format, options string) string {
		return "testsrc2=s=161x121:r=10:d=0.2:alpha=130,format=" + format + ",drawtext=fontfile=testdata/letters.ttf:" + options
	}
	file := func(text, options string) string { return source("textfile=" + textFile(t, text) + ":" + options) }
	const style = "text='Agf':fontsize=60:x=9.3:y=7.8:borderw=3:bordercolor=red@0.6:shadowx=4:shadowy=-3:shadowcolor=blue@0.5:" +
		"box=1:boxcolor=yellow@0.4:boxborderw=3|5|7|9:fontcolor=white@0.8"
	for _, graph := range []string{
		source("text=Hello"),
		source("text='AVATAR fi %{n}':fontsize=24:x=20.3:y=30.7"),
		source("text='Wave To':x=(w-text_w)/2+n*1.3:y=(h-th)/2+t*7:fontsize=40+n*3:fontcolor=red@0.5"),
		source(style),
		source(style + ":alpha=0.3+t"),
		source(style + ":fix_bounds=1:x=-20:y=h"),
		source(style + ":x=250:y=210"),
		source(style + ":x=-30:y=-20:box=0"),
		source(style + ":x=w+5:y=3"),
		source("text='x':fontsize=1"),
		source("text='x':fontsize=0"),
		source("text='x':fontsize=0/0"),
		source("text=''"),
		source("text='':box=1:boxborderw=4:x=9:y=9"),
		source("text='a b':x=1/0:y=-1/0"),
		file("one\nthree lines\n\nend\n", "fontsize=20:line_spacing=-3:x=5:y=5:box=1"),
		file("one\ttwo\nab\tc\t\tdef\n\tx\t", "fontsize=20:tabsize=7:x=5:y=5:box=1"),
		file("é\ttwo\nöäü\tc\t\tdef", "fontsize=20:x=5:y=5:box=1:boxcolor=green:text_align=L"),
		file("a\r\nb\fc\vd", "fontsize=20:x=5:y=5:box=1:boxcolor=green"),
		file("wrong \xff\xc3 \xe2\x82 \xf0\x9f\x98\x80 \xed\xa0\x80 \xc0\x8a x \xc0\x89 y\xc3", "fontsize=20:x=5:y=5"),
		file("wrong \xff\xc3 \xe2\x82 \xf0\x9f\x98\x80 \xed\xa0\x80 \xc0\x8a x \xc0\x89 y\xc3", "fontsize=20:x=5:y=5:text_shaping=0"),
		file("before\x00after", "fontsize=20"),
		file("السلام عليكم abc 123\nשָׁלוֹם (one) لا ١٢٣", "fontsize=30:x=5:y=5"),
		file("السلام عليكم abc 123\nשָׁלוֹם (one) لا ١٢٣", "fontsize=30:x=5:y=5:text_shaping=0"),
		file("e\u0301a\u0302 \u202Eabc\u202C \u2067def\u2069 \u200Dx", "fontsize=30:x=5:y=5"),
		file("one\nthree lines\nend", "fontsize=20:x=5:y=5:box=1:boxw=200:boxh=150:text_align=C+M"),
		file("one\nthree lines\nend", "fontsize=20:x=5:y=5:box=1:boxw=200:boxh=150:text_align=right+bottom"),
		file("one\nthree lines\nend", "fontsize=20:x=5:y=5:box=1:boxw=50:boxh=30:text_align=T+R"),
		file("one\nthree lines\nend", "fontsize=20:x=25:y=35:y_align=baseline:box=1"),
		file("one\nthree lines\nend", "fontsize=20:x=25:y=35:y_align=font:box=1"),
		source(`text='a%{e\:n*2}|%{eif\:t*100\:x\:4}|%{expr_int_format\:-5\:u}|%{eif\:-5\:d\:6}|%{pict_type}|%{frame_num}':expansion=normal`),
		source(`text='%{pts}|%{pts\:hms}|%{pts\:hms24hh\:90000}|%{pts\:gmtime\:86400\:%Y %j}|%{pts\:flt\:-3}':fontsize=12`),
		source(`text='%{metadata\:none\:default} %{metadata\:none}\\% x':start_number=9`),
		source(`text='%{n} \\\\ %%':expansion=none`),
		source("text='%H.%M.%S %Y':expansion=strftime:basetime=1700000000000000"),
		source(`timecode='01\:02\:03\:04':r=25:text='TC '`),
		source(`timecode='23\:59\:59\;28':timecode_rate=30000/1001:tc24hmax=1`),
		source(`text='%{e\:text_w} %{e\:lh} %{e\:ascent} %{e\:descent} %{e\:font_a} %{e\:font_d} %{e\:top_a} %{e\:bottom_d}':fontsize=9`),
		source(`text='%{e\:max_glyph_w} %{e\:max_glyph_h} %{e\:duration} %{e\:sar} %{e\:dar} %{e\:hsub}':fontsize=9:y=x+3:x=y+2`),
		source(`text='colors':fontcolor_expr='%{eif\:clip(n*60\,0\,255)\:x\:2}8040':fontsize=50`),
		source("text='hints Ag':fontsize=17:ft_load_flags=no_hinting"),
		source("text='hints Ag':fontsize=17:ft_load_flags=force_autohint"),
		source("text='hints Ag':fontsize=17:ft_load_flags=65568"),
		source("text='hints Ag':fontsize=17:ft_load_flags=render+no_autohint"),
		source("text='hints Ag':fontsize=17:x=1.5:y=2.5:ft_load_flags=monochrome"),
		in("yuva420p", style),
		in("yuv422p10", style),
		in("yuva444p10", style),
		in("rgba", style),
		in("gbrap16", style),
		in("bgr24", style),
		in("ayuv64", style),
		in("nv12", style),
		in("ya8", style),
		in("gray16", style),
		in("p010", style),
		in("yuv410p", style),
	} {
		filtertest.Compare(t, graph, avfilter.Formats{})
	}
	// C does not define the integer for a position that is not a number. This package
	// always uses the result of x86.
	if runtime.GOARCH == "amd64" {
		filtertest.Compare(t, source("text='a':x=0/0:y=5"), avfilter.Formats{})
	}
}

// TestDrawtextCommandReference compares commands of the filter drawtext with FFmpeg.
func TestDrawtextCommandReference(t *testing.T) {
	for _, v := range [][2]string{
		{"0.3 drawtext x 50;0.7 drawtext fontsize 40;1 drawtext borderw 5", "text='Hello\tW %{n}':y=x+n:x=5+x/9"},
		{"0.3 drawtext text Newtext;0.7 drawtext fontcolor red@0.4;1 drawtext alpha 0.3;1.2 drawtext alpha 0/0",
			"text='Hello\tW %{n}':fontsize=30+text_w/10"},
		{"0.3 drawtext box 1;0.5 drawtext boxborderw 9|3;0.7 drawtext boxcolor yellow@0.5;0.9 drawtext boxw 100;1 drawtext boxborderw ",
			`text='Hello':fontsize=ld(0)*3+20+st(0\,ld(0)+1)`},
		{"0.3 drawtext shadowx 5;0.7 drawtext tabsize 9;1 drawtext y_align font;1.2 drawtext text_align C,drawtext line_spacing 30",
			"text='a\tb\nc':fontsize=30:boxw=200"},
		{`0.3 drawtext reinit text=other\:fontsize=33\:y=30;0.7 drawtext reinit x=20;1 drawtext reinit bad=3;1.1 drawtext reinit fontfile=none`,
			"text='Hello %{n}'"},
	} {
		filtertest.Compare(t, "testsrc2=s=320x240:r=10:d=1.5,sendcmd=c='"+v[0]+"',drawtext=fontfile=testdata/letters.ttf:"+v[1], avfilter.Formats{})
	}
}
