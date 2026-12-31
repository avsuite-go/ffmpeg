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

package subtitles_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/internal/charset"
	_ "github.com/avsuite-go/ffmpeg/internal/components"
	"github.com/avsuite-go/ffmpeg/internal/filtertest"
	"github.com/avsuite-go/ffmpeg/internal/reftest"
)

// These are parts of graphs. The scripts have only fonts of the directory, because the reference does not use the fonts of the
// computer.
const (
	video = "testsrc2=s=320x240:r=10:d=2,"
	fonts = ":fontsdir=../text/testdata"
	words = "subtitles=testdata/words.srt" + fonts + ":force_style='FontName=Letters"
)

// writeFile makes a file and returns its name.
//
// Parameters:
//   - name: the last part of the name.
//   - contents: the contents.
func writeFile(t *testing.T, name, contents string) string {
	name = filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(name, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

// readFile returns the contents of a file.
//
// Parameters:
//   - name: the name of the file.
func readFile(t *testing.T, name string) string {
	contents, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(contents)
}

// TestReference compares the two filters with FFmpeg.
func TestReference(t *testing.T) {
	const effects = "ass=testdata/effects.ass" + fonts
	script := readFile(t, "testdata/effects.ass")
	in := func(format, filter string) string {
		return "testsrc2=s=161x121:r=5:d=1:alpha=130,format=" + format + "," + filter
	}
	graphs := []string{
		video + effects,
		video + effects + ":shaping=simple",
		video + effects + ":original_size=640x240",
		video + "subtitles=testdata/effects.ass" + fonts,
		video + "subtitles=testdata/effects.ass" + fonts + ":wrap_unicode=1:force_style='Default.FontSize=20,,Outline=5'",
		video + words + "'",
		video + words + ",FontSize=33,PlayResX=500':si=0:wrap_unicode=0",
		video + words + "':shaping=simple",
	}
	for _, format := range []string{"yuva420p", "yuv422p10", "yuva444p10", "rgba", "gbrap16", "bgr24", "nv12", "gray16", "yuv410p"} {
		graphs = append(graphs, in(format, effects), in(format, effects+":alpha=1"))
	}
	for _, matrix := range []string{"None", "PC.709", "TV.601", "PC.601", "TV.240M", "PC.240M", "TV.FCC", "PC.FCC", "other"} {
		name := writeFile(t, "script.ass", strings.Replace(script, "TV.709", matrix, 1))
		graphs = append(graphs, "testsrc2=s=160x120:d=0.1,ass="+name+fonts, "testsrc2=s=160x120:d=0.1,format=rgb24,ass="+name+fonts)
	}
	for _, graph := range graphs {
		filtertest.Compare(t, graph, avfilter.Formats{})
	}
}

// TestCharsetReference compares subtitles that are not in UTF-8 with FFmpeg.
func TestCharsetReference(t *testing.T) {
	text := "1\n00:00:00,000 --> 00:00:01,500\nW\xF6rld \xE9\n"
	if decoded, err := charset.Decode("latin1", []byte(text)); err != nil || !strings.Contains(decoded, "Wörld é") {
		t.Fatalf("the text is %q and the error is %v", decoded, err)
	}
	filtertest.Compare(t, video+"subtitles="+writeFile(t, "latin.srt", text)+fonts+
		":charenc=latin1:force_style='FontName=Letters'", avfilter.Formats{})
}

// TestFileReference compares a video file with two streams of subtitles and a font with FFmpeg.
func TestFileReference(t *testing.T) {
	name := filepath.Join(t.TempDir(), "video.mkv")
	reftest.FFmpeg(t, "-f", "lavfi", "-i", "color=d=2:r=5", "-i", "testdata/words.srt", "-i", "testdata/effects.ass",
		"-map", "0", "-map", "1", "-map", "2", "-attach", "../text/testdata/letters.ttf", "-metadata:s:t", "mimetype=font/ttf",
		"-c:v", "ffv1", "-c:s:0", "srt", "-c:s:1", "ass", name)
	for _, options := range []string{":force_style='FontName=Letters'", ":si=1", ":stream_index=0:force_style='FontName=Letters,Bold=1'"} {
		filtertest.Compare(t, video+"subtitles="+name+options, avfilter.Formats{})
	}
}

// TestCommandReference compares the command script with FFmpeg.
func TestCommandReference(t *testing.T) {
	const script = `[Script Info]
PlayResX: 100
[V4+ Styles]
Format: Name, Fontname, Fontsize
Style: Default,Letters,40
[Events]
Format: Start, End, Text
Dialogue: 0:00:00.00,0:00:02.00,`
	command := func(text string) string {
		return "0.5 ass script '" + strings.NewReplacer("\n", "\n", ",", `\,`).Replace(script+text) + "'"
	}
	commands := writeFile(t, "commands", command("New")+";\n1.0 ass filename other;\n1.2 "+command("Last")[4:]+";")
	filtertest.Compare(t, video+"sendcmd=f="+commands+",ass=testdata/effects.ass"+fonts, avfilter.Formats{})
}
