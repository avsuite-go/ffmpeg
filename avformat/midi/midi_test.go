// Tests for the demuxers of music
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

package midi

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avformat"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/formattest"
	"github.com/avsuite-go/ffmpeg/internal/testmedia"
)

// chunk returns a part of a Standard MIDI file.
//
// Parameters:
//   - name: the name.
//   - data: the contents.
func chunk(name, data string) string {
	return name + string(binary.BigEndian.AppendUint32(nil, uint32(len(data)))) + data
}

// file returns a Standard MIDI file with 100 pulses in a quarter note.
//
// Parameters:
//   - kind: the type of the file.
//   - tracks: the events of each track.
func file(kind byte, tracks ...string) []byte {
	result := chunk("MThd", string([]byte{0, kind, 0, byte(len(tracks)), 0, 100}))
	for _, track := range tracks {
		result += chunk("MTrk", track)
	}
	return []byte(result)
}

// doomFile returns a MUS file with 2 primary channels and 1 secondary channel.
//
// Parameters:
//   - events: the events.
func doomFile(events string) []byte {
	header := []byte(doomMagic)
	for _, v := range []uint16{uint16(len(events) + 18), 18, 2, 1, 1, 0} {
		header = binary.LittleEndian.AppendUint16(header, v)
	}
	return append(append(header, 7, 0), events...) // One instrument.
}

// messages describes the messages of a file. It does not show the clock messages.
//
// Parameters:
//   - t: the test.
//   - format: the name of the expected format.
//   - data: the file.
func messages(t *testing.T, format string, data []byte) (in *avformat.Input, result string) {
	t.Helper()
	in, packets := formattest.Read(t, "", data, nil)
	if in.Format.Name != format {
		t.Fatalf("the format is %s, want %s", in.Format.Name, format)
	}
	var out strings.Builder
	clocks, last := int64(0), int64(0)
	for _, p := range packets {
		if p.PTS < last {
			t.Errorf("the time %d is after %d", p.PTS, last)
		}
		last = p.PTS
		if p.Data[0] != clockMessage {
			fmt.Fprintf(&out, "%d:%x ", p.PTS, p.Data)
			continue
		}
		if p.PTS != clocks*clockInterval {
			t.Errorf("clock message %d has the time %d", clocks, p.PTS)
		}
		clocks++
	}
	return in, strings.TrimSpace(out.String())
}

// TestStandard reads files with different types of events.
func TestStandard(t *testing.T) {
	const end = "\x00\xFF\x2F\x00"
	riff := func(data []byte) []byte {
		result := binary.LittleEndian.AppendUint32([]byte("RIFF\x00\x00\x00\x00RMIDLIST\x02\x00\x00\x00abdata"), uint32(len(data)))
		return append(result, data...)
	}
	simple := file(0, "\x00\x90\x3C\x40\x64\x3C\x00"+end)
	for name, test := range map[string]struct {
		data     []byte
		want     string
		duration int64
	}{
		"usual speed":    {simple, "0:903c40 500000:903c00", 500_000},
		"RIFF":           {riff(simple), "0:903c40 500000:903c00", 500_000},
		"tempo":          {file(0, "\x00\xFF\x51\x03\x0F\x42\x40\x64\xC1\x05\x32\xD1\x06"+end), "1000000:c105 1500000:d106", 1_500_000},
		"slow tempo":     {file(0, "\x00\xFF\x51\x03\xFF\xFF\xFF\x64\xC1\x05"+end), "3000000:c105", 3_000_000},
		"two tracks":     {file(1, "\x0A\xB0\x07\x01"+end, "\x05\x81\x01\x02\x0A\x03\x04"+end), "25000:810102 50000:b00701 75000:810304", 75_000},
		"long number":    {file(0, "\x81\x00\xE2\x01\x02"+end), "640000:e20102", 640_000},
		"exclusive":      {file(0, "\x00\xF0\x03\x7E\x7F\xF7\x00\xF7\x01\x05"+end), "0:f07e7ff7 0:f705", 0},
		"clock and song": {file(0, "\x00\x90\x01\x02\x00\xF8\x00\x03\x04\x00\xF2\x05\x06\x00\xF3\x07"+end), "0:900102 0:f8 0:900304 0:f20506 0:f307", 0},
		"other chunks": {[]byte(chunk("MThd", "\x00\x00\x00\x01\x00\x64") + chunk("abcd", "1234") + chunk("MTrk", "\x00\xA0\x01\x02"+end)),
			"0:a00102", 0},
	} {
		t.Run(name, func(t *testing.T) {
			in, got := messages(t, "midi", test.data)
			if duration := in.Streams[0].Duration; got != test.want || duration != test.duration {
				t.Errorf("got %s with the duration %d, want %s with %d", got, duration, test.want, test.duration)
			}
		})
	}
}

// TestMetadata reads the names in a file.
func TestMetadata(t *testing.T) {
	in, _ := messages(t, "midi", file(1, "\x00\xFF\x03\x05Gr\xFC\xDFe\x00\xFF\x02\x02Me", "\x00\xFF\x03\x01x"))
	for key, want := range map[string]string{"title": "Grüße", "copyright": "Me"} {
		if got, _ := in.Metadata.Get(key); got != want {
			t.Errorf("%s is %q, want %q", key, got, want)
		}
	}
}

// TestDoom reads a file with all types of events.
func TestDoom(t *testing.T) {
	const events = "\x40\x00\x05" + // A program.
		"\x10\xBC\x50" + // A note with a volume.
		"\x90\x3D\x0E" + // A note with the previous volume, and a time of 100 ms.
		"\x81\x3C\x81\x0C" + // The end of a note, and a long time of 1 s.
		"\x20\x81" + // The pitch.
		"\x40\x03\x64\x40\x01\x02" + // The volume, and a controller that has no effect.
		"\x30\x0B\x50" + // A controller without a value, and the end of a measure.
		"\x1A\x01\x15\x02" + // Notes on a secondary channel, and on the channel for drums.
		"\x60"
	in, got := messages(t, "mus", doomFile(events))
	const want = "0:c005 0:903c50 0:903d50 100000:813c 1100000:e04040 1100000:b00764 1100000:b07b00 1100000:9a0100 1100000:990200"
	if duration := in.Streams[0].Duration; got != want || duration != 1_100_000 {
		t.Errorf("got %s with the duration %d, want %s", got, duration, want)
	}
}

// TestSeek goes to a time and checks that the messages for the instruments are not missing.
func TestSeek(t *testing.T) {
	for name, data := range map[string][]byte{
		"midi": file(0, "\x00\xC0\x05\x00\x90\x3C\x40\x64\xB0\x07\x11\x64\x90\x3D\x40\x64\x80\x3D\x00"),
		"mus":  doomFile("\x40\x00\x05\x90\xBC\x40\x46\xC0\x03\x11\x46\x90\xBD\x40\x46\x00\x3D\x60"),
	} {
		in, err := avformat.NewInput(&testmedia.Memory{Data: data}, "", avformat.InputOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if err := in.Seek(nil, 734_567, 0); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		first, second, third := formattest.Next(t, in), formattest.Next(t, in), formattest.Next(t, in)
		if first.Data[0] != 0xC0 || second.Data[0] != 0xB0 || third.Data[0] != 0x90 && third.Data[0] != clockMessage {
			t.Errorf("%s: got the messages %x, %x and %x", name, first.Data, second.Data, third.Data)
		}
		in.Close()
	}
}

// TestIncorrect opens files that are not correct.
func TestIncorrect(t *testing.T) {
	change := func(at int, value byte) []byte {
		data := file(0, "\x00\xFF\x2F\x00")
		data[at] = value
		return data
	}
	for name, test := range map[string]struct {
		data []byte
		want error
	}{
		"type 2":        {change(9, 2), avutil.ErrUnsupported},
		"SMPTE":         {change(12, 0xE8), avutil.ErrUnsupported},
		"no resolution": {change(13, 0), avutil.ErrInvalidData},
		"many tracks":   {change(11, 2), avutil.ErrInvalidData},
		"no music":      {[]byte("RIFF\x00\x00\x00\x00RMID\x01\x02"), avutil.ErrInvalidData},
		"MUS header":    {doomFile("")[:12], io.ErrUnexpectedEOF},
	} {
		format := "midi"
		if name == "MUS header" {
			format = "mus"
		}
		demuxer, err := avformat.DemuxerByName(format)
		if err != nil {
			t.Fatal(err)
		}
		in, err := avformat.NewInput(&testmedia.Memory{Data: test.data}, "", avformat.InputOptions{Format: demuxer})
		if err == nil {
			in.Close()
		}
		if !errors.Is(err, test.want) {
			t.Errorf("%s: got the error %v, want %v", name, err, test.want)
		}
	}
}

// FuzzDemuxers reads damaged files. A small file can have many packets, because the demuxers send a clock message each 10 ms.
func FuzzDemuxers(f *testing.F) {
	f.Add(file(1, "\x00\xFF\x51\x03\x0F\x42\x40\x64\xC1\x05\x00\xF0\x02\x01\x02", "\x05\x81\x01\x02\x0A\x03\x04"))
	f.Add(doomFile("\x40\x00\x05\x90\xBC\x40\x46\xC0\x03\x11\x46\x90\xBD\x40\x46\x00\x3D\x60"))
	f.Fuzz(func(t *testing.T, data []byte) {
		in, err := avformat.NewInput(&testmedia.Memory{Data: data}, "", avformat.InputOptions{})
		if err != nil {
			return
		}
		defer in.Close()
		for _, time := range []int64{0, 1_000_000, 0, 100_000} {
			if time != 0 && in.SeekTo(time) != nil {
				continue
			}
			last := int64(0)
			for range 1000 {
				p := &avcodec.Packet{}
				if in.ReadPacket(p) != nil {
					break
				}
				if in.Format.Name == "midi" && p.PTS < last {
					t.Fatalf("the time %d is after %d", p.PTS, last)
				}
				last = p.PTS
			}
		}
	})
}
