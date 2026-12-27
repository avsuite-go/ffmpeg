// Sounds for the MIDI synthesizer
//
// Copyright (C) 2007 Rémi Denis-Courmont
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

// Ported to Go from modules/codec/fluidsynth.c in VLC 4.0.

package midi

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/avsuite-go/ffmpeg/avcodec"
	_ "github.com/avsuite-go/ffmpeg/avcodec/vorbis" // SoundFont files of version 3 contain Vorbis streams.
	"github.com/avsuite-go/ffmpeg/avcodec/xiph"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/soundfont"
)

// errNoSounds is the error if there is no SoundFont file.
var errNoSounds = errors.New(`MIDI music needs a SoundFont file with the sounds. Select it with the option "soundfont"`)

// lastFont is the last file that the program loaded. A program frequently opens a decoder two times: to examine a stream and to
// decode it.
var lastFont struct {
	sync.Mutex
	name string
	info os.FileInfo
	font *soundfont.Font
}

// loadSounds loads a SoundFont file.
//
// Parameters:
//   - name: the name of the file. If it is empty, the function searches the usual directories.
func loadSounds(name string) (*soundfont.Font, error) {
	if name != "" {
		return loadFont(name)
	}
	var problems []error
	for _, directory := range fontDirectories() {
		for _, extension := range []string{"sf2", "sf3"} {
			names, _ := filepath.Glob(filepath.Join(directory, extension, "*."+extension))
			more, _ := filepath.Glob(filepath.Join(directory, "*."+extension))
			for _, name := range append(names, more...) {
				font, err := loadFont(name)
				if err == nil {
					return font, nil
				}
				problems = append(problems, err)
			}
		}
	}
	return nil, errors.Join(append(problems, errNoSounds)...)
}

// fontDirectories returns the directories that can contain SoundFont files. The files can also be in the subdirectories sf2 and sf3.
func fontDirectories() (result []string) {
	data := os.Getenv("XDG_DATA_HOME")
	if home, err := os.UserHomeDir(); data == "" && err == nil {
		data = filepath.Join(home, ".local", "share")
	}
	for _, base := range []string{data, "/usr/local/share", "/usr/share"} {
		if base != "" {
			result = append(result, filepath.Join(base, "sounds"), filepath.Join(base, "soundfonts"))
		}
	}
	return result
}

// loadFont loads a SoundFont file, or returns the last one if it did not change.
//
// Parameters:
//   - name: the name of the file.
func loadFont(name string) (*soundfont.Font, error) {
	lastFont.Lock()
	defer lastFont.Unlock()
	info, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if old := lastFont.info; old != nil && lastFont.name == name && old.Size() == info.Size() && old.ModTime().Equal(info.ModTime()) {
		return lastFont.font, nil
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	font, err := soundfont.Load(data, decodeVorbis)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	lastFont.name, lastFont.info, lastFont.font = name, info, font
	return font, nil
}

// readOgg returns the packets of an Ogg file with one stream, and the number of samples.
//
// Parameters:
//   - file: the file.
func readOgg(file []byte) (packets [][]byte, samples int64) {
	const pageHeader, continued = 27, 1
	var packet []byte
	for len(file) >= pageHeader && string(file[:4]) == "OggS" {
		segments := int(file[26])
		if len(file) < pageHeader+segments {
			break
		}
		if position := int64(binary.LittleEndian.Uint64(file[6:])); position >= 0 {
			samples = position // The position -1 tells that no packet ends in the page.
		}
		if file[5]&continued == 0 {
			packet = nil
		}
		sizes, data := file[pageHeader:pageHeader+segments], file[pageHeader+segments:]
		for _, size := range sizes {
			size := min(int(size), len(data))
			packet, data = append(packet, data[:size]...), data[size:]
			if size < 255 {
				packets, packet = append(packets, packet), nil
			}
		}
		file = data
	}
	return packets, samples
}

// decodeVorbis decodes a sample in a SoundFont file of version 3.
//
// Parameters:
//   - file: an Ogg file with one Vorbis stream.
func decodeVorbis(file []byte) (result []float32, err error) {
	packets, samples := readOgg(bytes.TrimLeft(file, "\x00"))
	if len(packets) < 3 {
		return nil, fmt.Errorf("a compressed sample has no headers: %w", avutil.ErrInvalidData)
	}
	descriptor, err := avcodec.FindDecoder("vorbis")
	if err != nil {
		return nil, err
	}
	stream := avcodec.Parameters{Type: avcodec.Audio, ID: "vorbis", Extradata: xiph.Join([3][]byte(packets[:3]))}
	decoder, err := avcodec.OpenDecoder(descriptor, &stream, avutil.Rational{}, avutil.NewOptions(nil))
	if err != nil {
		return nil, err
	}
	defer avcodec.Close(decoder)
	for _, packet := range append(packets[3:], nil) {
		p := &avcodec.Packet{Data: packet, PTS: avutil.NoTimestamp, DTS: avutil.NoTimestamp}
		if packet == nil {
			p = nil
		}
		err := decoder.Decode(p, func(f *avutil.Frame) error {
			result = append(result, avutil.View[float32](f.Data[0])[:f.Samples]...)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return result[:min(int64(len(result)), samples)], nil
}
