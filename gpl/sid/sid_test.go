// Tests for the player for music of the Commodore 64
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

package sid

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/avsuite-go/ffmpeg/avformat"
	_ "github.com/avsuite-go/ffmpeg/avformat/file"
	"github.com/avsuite-go/ffmpeg/internal/formattest"
)

// The archive has tunes with random programs. They use all instructions, the timers, the interrupts and the sprites of the
// computer, and some of them have more than one sound chip. The file referenceFile has the options, the size and the checksum
// of the samples from libsidplayfp. A program that is an example for the language BASIC uses a small operating system, which is
// also in the archive.
const (
	archive       = "tunes.zip"
	referenceFile = "reference.txt"
	basicTune     = "basic.sid"
)

// reference is a line of the file with the correct results.
type reference struct {
	name     string
	options  map[string]string
	size     int
	checksum uint32
}

// load returns the tunes and the correct results.
//
// Parameters:
//   - tb: the test.
func load(tb testing.TB) (files map[string][]byte, references []reference) {
	tb.Helper()
	files = formattest.Archive(tb, archive)
	for line := range strings.Lines(string(files[referenceFile])) {
		var r reference
		var song, model, standard string
		if _, err := fmt.Sscanf(line, "%s %s %s %s %d %x", &r.name, &song, &model, &standard, &r.size, &r.checksum); err != nil {
			tb.Fatal(err)
		}
		r.options = map[string]string{"track_index": song, "sid_model": model, "video_standard": standard, "song_duration": "1"}
		if r.name == basicTune {
			addROM(tb, files, r.options)
		}
		references = append(references, r)
	}
	return files, references
}

// addROM writes the images of the ROM chips to files and adds the options for them.
//
// Parameters:
//   - tb: the test.
//   - files: the files of the archive.
//   - options: the options.
func addROM(tb testing.TB, files map[string][]byte, options map[string]string) {
	tb.Helper()
	directory := tb.TempDir()
	for option, name := range map[string]string{"kernal_rom": "kernal.rom", "basic_rom": "basic.rom", "character_rom": "characters.rom"} {
		options[option] = filepath.Join(directory, name)
		if err := os.WriteFile(options[option], files[name], 0o600); err != nil {
			tb.Fatal(err)
		}
	}
}

// samples returns the samples of a song.
//
// Parameters:
//   - tb: the test.
//   - file: the tune.
//   - options: the options.
func samples(tb testing.TB, file []byte, options map[string]string) []byte {
	tb.Helper()
	_, packets := formattest.Read(tb, "", file, options)
	var data []byte
	for _, p := range packets {
		data = append(data, p.Data...)
	}
	return data
}

// TestTunes compares the samples with those of libsidplayfp.
func TestTunes(t *testing.T) {
	files, references := load(t)
	for _, r := range references {
		t.Run(r.name, func(t *testing.T) {
			t.Parallel()
			data := samples(t, files[r.name], r.options)
			if len(data) < r.size {
				t.Fatalf("got %d bytes, want %d", len(data), r.size)
			}
			if got := crc32.ChecksumIEEE(data[:r.size]); got != r.checksum {
				t.Errorf("got the checksum %08x, want %08x", got, r.checksum)
			}
		})
	}
}

// TestSeek goes to a time and back. The samples must be the same as without a seek operation.
func TestSeek(t *testing.T) {
	files, references := load(t)
	r := references[0]
	file := files[r.name]
	want := samples(t, file, r.options)
	in, _ := formattest.Read(t, "", file, r.options)
	block := in.Streams[0].BlockAlign
	for _, time := range []int64{500_000, 100_000, 900_000, 0} {
		if err := in.SeekTo(time); err != nil {
			t.Fatal(err)
		}
		p := formattest.Next(t, in)
		start := int(p.PTS) * block
		if p.PTS != time*usualRate/1_000_000 || !bytes.Equal(p.Data, want[start:start+len(p.Data)]) {
			t.Errorf("the packet after a seek operation to %d µs has the time %d and the incorrect samples", time, p.PTS)
		}
	}
}

// image is a file for the tests of the header.
type image struct {
	magic                                          string
	version, load, init, play, songs, first, flags int
	speeds                                         uint32
	bytes                                          [4]byte // The free area of the memory, and the addresses of the sound chips.
	texts                                          string
	program                                        []byte
}

// encode writes the file.
func (i image) encode() []byte {
	file := []byte(i.magic)
	word := func(values ...int) {
		for _, value := range values {
			file = binary.BigEndian.AppendUint16(file, uint16(value))
		}
	}
	size := oldHeaderSize
	if i.version > 1 {
		size = fullHeaderSize
	}
	word(i.version, size, i.load, i.init, i.play, i.songs, i.first)
	file = binary.BigEndian.AppendUint32(file, i.speeds)
	texts := make([]byte, textCount*textSize)
	copy(texts, i.texts)
	file = append(file, texts...)
	if i.version > 1 {
		word(i.flags)
		file = append(file, i.bytes[:]...)
	}
	return append(file, i.program...)
}

// halt is a program that stops the processor.
var halt = []byte{0x02, 0x02}

// TestMetadata reads the texts, which can use one area together in version 5.
func TestMetadata(t *testing.T) {
	long := strings.Repeat("long ", 8)
	for _, c := range []struct {
		file                    image
		title, author, released string
	}{
		{image{texts: "Title" + strings.Repeat("\x00", 27) + "J\xfcrgen \x80" + strings.Repeat("\x00", 24) + "1987", version: 2},
			"Title", "Jürgen €", "1987"},
		{image{texts: long[:33] + "a", version: 1}, long[:32], "na", ""},
		{image{texts: long + "\x00b\x00\x00c", version: 5, bytes: [4]byte{2: 1}}, long, "b", "c"},
		{image{texts: "a\x00b", version: 5, bytes: [4]byte{2: 1}}, "a", "", ""},
	} {
		c.file.magic, c.file.load, c.file.program = magicPSID, 0x1000, halt
		got, err := parse(c.file.encode())
		if err != nil {
			t.Fatal(err)
		}
		if got.title != c.title || got.author != c.author || got.released != c.released {
			t.Errorf("got %q, %q, %q, want %q, %q, %q", got.title, got.author, got.released, c.title, c.author, c.released)
		}
	}
}

// TestDurations reads the durations of the songs. An incorrect duration is 0.
func TestDurations(t *testing.T) {
	file := image{
		magic: magicPSID, version: 5, load: 0x1000, songs: 4, flags: flagDurations, bytes: [4]byte{2: 1},
		program: append(halt[:2:2], 0x12, 0x34, 0x05, 0x67, 0x00, 0x60, 0x00, 0x00, 0x00, 0x0a, 0x00, 0x00, 0x00, 0x01, 0x10, 0x00),
	}
	got, err := parse(file.encode())
	if err != nil {
		t.Fatal(err)
	}
	if want := []int64{754567, 0, 0, 0}; fmt.Sprint(got.durations) != fmt.Sprint(want) || len(got.program) != len(halt) {
		t.Errorf("got %v and a program of %d bytes, want %v and %d bytes", got.durations, len(got.program), want, len(halt))
	}
	in, _ := formattest.Read(t, "sid", file.encode(), nil)
	if got := in.Streams[0].Duration; got != 754567*usualRate/1000 {
		t.Errorf("the stream has the duration %d", got)
	}
}

// TestErrors reads files that libsidplayfp also refuses.
func TestErrors(t *testing.T) {
	correct := image{magic: magicRSID, version: 2, program: []byte{0x00, 0x10, 0x02}}
	if _, err := parse(correct.encode()); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*image){
		"an unknown version":           func(i *image) { i.version = 6 },
		"an old RSID version":          func(i *image) { i.version = 1 },
		"an address in an RSID header": func(i *image) { i.load = 0x1000 },
		"a play function in RSID":      func(i *image) { i.play = 0x1000 },
		"a speed in RSID":              func(i *image) { i.speeds = 1 },
		"no program":                   func(i *image) { i.program = i.program[:2] },
		"a program at the screen":      func(i *image) { i.program = []byte{0, 4, 2} },
		"a start before the program":   func(i *image) { i.init = 0x0fff },
		"a start after the program":    func(i *image) { i.init = 0x1001 },
		"a program in a ROM":           func(i *image) { i.program = []byte{0, 0xe0, 2} },
		"a program that is too large":  func(i *image) { i.program = append([]byte{0, 0x10}, make([]byte, 0xf001)...) },
		"BASIC with an address":        func(i *image) { i.flags, i.init = flagSpecific, 0x1000 },
		"a player that is missing":     func(i *image) { i.flags = flagMUS },
		"a free area in the program":   func(i *image) { i.bytes = [4]byte{0x10, 1} },
		"a free area at the screen":    func(i *image) { i.bytes = [4]byte{3, 1} },
		"a free area in a ROM":         func(i *image) { i.bytes = [4]byte{0x9f, 2} },
		"a free area without an end":   func(i *image) { i.bytes = [4]byte{0xc0, 0x80} },
		"unknown chip addresses":       func(i *image) { i.version, i.bytes = 5, [4]byte{2: 0x72} },
		"too many chips":               func(i *image) { i.version, i.bytes = 5, [4]byte{2: 0x6f} },
		"no table with the durations":  func(i *image) { i.version, i.flags, i.songs = 5, flagDurations, 2 },
	} {
		file := correct
		if change(&file); parseError(file) == nil {
			t.Errorf("no error for %s", name)
		}
	}
	if _, err := parse(correct.encode()[:oldHeaderSize]); err == nil {
		t.Error("no error for a file without a complete header")
	}
}

// parseError returns the error for a file.
//
// Parameters:
//   - file: the file.
func parseError(file image) error {
	_, err := parse(file.encode())
	return err
}

// TestArrange compares the positions of the sound chips with those of libsidplayfp, for all layouts and up to 15 chips.
func TestArrange(t *testing.T) {
	const want = 0xe065f39a
	var text []byte
	for mode := modeDirect; mode <= modeSpread; mode++ {
		for layout := layoutSides; layout <= layoutCenter; layout++ {
			for count := 1; count <= 15; count++ {
				for _, position := range arrange(count, layout, mode) {
					text = append(text, "CLR"[position])
				}
				text = append(text, '\n')
			}
		}
	}
	if got := crc32.ChecksumIEEE(text); got != want {
		t.Errorf("got the checksum %08x, want %08x", got, want)
	}
}

// FuzzDemuxer reads files that the fuzzer makes. A song has no end, thus the test reads only some packets.
func FuzzDemuxer(f *testing.F) {
	files, references := load(f)
	for _, r := range references {
		f.Add(files[r.name])
	}
	f.Fuzz(func(_ *testing.T, data []byte) {
		t, err := parse(data)
		if err != nil {
			return
		}
		p, err := newPlayer(t, t.first, &configuration{rate: 8000, usualStandard: needsFirst, usualModel: needsSecond})
		for range 4 {
			if err == nil {
				err = p.read(packetSamples/8, func(size int) []uint8 { return make([]uint8, size) })
			}
		}
	})
}

// BenchmarkPlay measures the time for one second of music.
func BenchmarkPlay(b *testing.B) {
	files, references := load(b)
	for _, r := range references[:4] {
		t, err := parse(files[r.name])
		if err != nil {
			b.Fatal(err)
		}
		for name, model := range map[string]requirement{"6581": needsFirst, "8580": needsSecond} {
			b.Run(fmt.Sprintf("%s/%d chips/%s", r.name, len(t.extra)+1, name), func(b *testing.B) {
				p, err := newPlayer(t, t.first, &configuration{rate: usualRate, usualStandard: needsFirst, forcedModel: model})
				if err != nil {
					b.Fatal(err)
				}
				data := make([]uint8, 2*bytesPerSample*usualRate)
				for b.Loop() {
					if err := p.read(usualRate, func(size int) []uint8 { return data[:size] }); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

var _ avformat.Seeker = (*demuxer)(nil)
