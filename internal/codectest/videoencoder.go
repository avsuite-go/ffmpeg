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

package codectest

import (
	"bytes"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/lfg"
	"github.com/avsuite-go/ffmpeg/internal/reftest"
)

// Pictures returns raw frames. A picture with some noise moves, and a square moves in a different direction.
//
// Parameters:
//   - format: the pixel format.
//   - width, height: the size.
//   - count: the number of frames.
func Pictures(format avutil.PixelFormat, width, height, count int) (frames []*avutil.Frame) {
	random := lfg.New(1)
	noise := make([]byte, 1<<16)
	for i := range noise {
		noise[i] = byte(random.Next() >> 28)
	}
	widths, err := avutil.ImageLinesizes(format, width)
	if err != nil {
		panic(err)
	}
	d := format.Descriptor()
	for n := range count {
		f := &avutil.Frame{}
		f.PixelFormat, f.Width, f.Height = format, width, height
		if err := f.AllocateImage(); err != nil {
			panic(err)
		}
		for plane := range f.Data {
			if plane == 1 && d.Flags&avutil.PixelPalette != 0 {
				fillPalette(avutil.View[uint32](f.Data[1]))
				continue
			}
			w, h := widths[plane], d.PlaneHeight(plane, height)
			for y := range h {
				for x := range w {
					u, v := x+2*n, y+n
					value := 60 + u*v/64%97 + int(noise[(v*251+u)&0xFFFF])
					if x-5*n >= 8 && x-5*n < 30 && y >= 10 && y < 34 {
						value = 200 - 40*plane + x&3
					}
					if extra := d.Component[0].Depth - 8; extra > 0 && extra < 8 && x&1 == 1 {
						value &= 1<<extra - 1 // The high byte of a sample.
					}
					f.Data[plane][y*f.Linesize[plane]+x] = byte(value)
				}
			}
		}
		f.PTS = int64(n)
		frames = append(frames, f)
	}
	return frames
}

// fillPalette makes the colors for [Pictures]. Some colors are transparent.
//
// Parameters:
//   - palette: the colors.
func fillPalette(palette []uint32) {
	for i := range palette[:256] {
		alpha := uint32(0xFF)
		if i < 2 {
			alpha = uint32(i) * 0x40
		}
		palette[i] = alpha<<24 | uint32(i*0x03_07_01)&0xFFFFFF
	}
}

// StillPictures returns raw frames in which only the pixels of a small rectangle change.
//
// Parameters: refer to [Pictures].
func StillPictures(format avutil.PixelFormat, width, height, count int) []*avutil.Frame {
	frames := Pictures(format, width, height, count)
	first := frames[0]
	bytes := (format.Descriptor().BitsPerPixel() + 7) / 8
	for n, f := range frames[1:] {
		for y := range height {
			start, end := y*f.Linesize[0], (y+1)*f.Linesize[0]
			row, old := f.Data[0][start:end], first.Data[0][start:end]
			left, right := 0, 0
			if y >= 10+n && y < 20+3*n {
				left, right = (12+4*n)*bytes, (30+4*n)*bytes
			}
			copy(row[:left], old)
			copy(row[right:], old[right:])
		}
	}
	return frames
}

// EncodeVideo gives frames to an encoder and returns the packets. The encoder expects 25 frames in one second.
//
// Parameters:
//   - tb: the test.
//   - name: the name of the encoder.
//   - options: the options, as in the command.
//   - frames: the frames.
//
// The second result is the format of the stream.
func EncodeVideo(tb testing.TB, name, options string, frames []*avutil.Frame) ([]avcodec.Packet, *avcodec.Parameters) {
	tb.Helper()
	values, words := map[string]string{}, strings.Fields(options)
	for i := 0; i+1 < len(words); i += 2 {
		values[words[i][1:]] = words[i+1]
	}
	first := frames[0]
	format := &avcodec.Parameters{
		Type: avcodec.Video, PixelFormat: first.PixelFormat, Width: first.Width, Height: first.Height, SampleRate: 25,
		FrameRate: avutil.Rational{Num: 25, Den: 1}, SampleAspect: avutil.Rational{Num: 0, Den: 1}, Color: first.Color,
	}
	encode, packets := OpenEncoder(tb, name, format, values)
	for _, f := range append(frames[:len(frames):len(frames)], nil) {
		if err := encode(f); err != nil {
			tb.Fatal(err)
		}
	}
	return packets(), format
}

// DecodePictures decodes packets and returns the frames.
//
// Parameters:
//   - tb: the test.
//   - stream: the format of the stream.
//   - packets: the packets.
func DecodePictures(tb testing.TB, stream *avcodec.Parameters, packets []avcodec.Packet) (frames []*avutil.Frame) {
	tb.Helper()
	d, err := avcodec.FindDecoder(stream.ID)
	if err != nil {
		tb.Fatal(err)
	}
	decoder, err := avcodec.OpenDecoder(d, stream, avutil.Rational{Num: 1, Den: 25}, avutil.NewOptions(nil))
	if err != nil {
		tb.Fatal(err)
	}
	defer avcodec.Close(decoder)
	keep := func(f *avutil.Frame) error {
		frames = append(frames, f.Share())
		return nil
	}
	for i := range packets {
		if err := decoder.Decode(&packets[i], keep); err != nil {
			tb.Fatal(err)
		}
	}
	if err := decoder.Decode(nil, keep); err != nil {
		tb.Fatal(err)
	}
	return frames
}

// SamePixels tells if two frames have the same format and the same visible pixels.
//
// Parameters:
//   - a, b: the frames.
func SamePixels(a, b *avutil.Frame) bool {
	return a.PixelFormat == b.PixelFormat && bytes.Equal(AppendImage(nil, a), AppendImage(nil, b))
}

// videoEncoderCase is a line of the list for [CheckVideoEncoders].
type videoEncoderCase struct {
	name, options string
	format        avutil.PixelFormat
	width, height int
	want          uint32
}

// parseVideoEncoders reads the list for [CheckVideoEncoders].
//
// Parameters:
//   - tb: the test.
//   - list: the list.
func parseVideoEncoders(tb testing.TB, list string) (cases []videoEncoderCase) {
	tb.Helper()
	for line := range strings.Lines(strings.TrimSpace(list)) {
		var c videoEncoderCase
		arguments, want, _ := strings.Cut(strings.TrimSpace(line), " = ")
		fields := strings.Fields(arguments)
		if len(fields) < 3 {
			tb.Fatalf("the line %q is not correct", line)
		}
		c.name, c.options = fields[0], strings.Join(fields[3:], " ")
		var err error
		if c.format, err = avutil.ParsePixelFormat(fields[1]); err != nil {
			tb.Fatal(err)
		}
		if c.width, c.height, err = avutil.ParseImageSize(fields[2]); err != nil {
			tb.Fatal(err)
		}
		if _, err := fmt.Sscanf(want, "%x", &c.want); err != nil {
			tb.Fatalf("the line %q: %v", line, err)
		}
		cases = append(cases, c)
	}
	return cases
}

// CheckVideoEncoders encodes frames from [Pictures] for each line of a list. A line has the encoder, the pixel format, the size and
// the options as in the command. The checksum of all packets follows after " = " as a hexadecimal number. If the C version is
// available, the function also compares all bytes with it, if the result does not depend on the processor.
//
// Parameters:
//   - t: the test.
//   - list: the list.
//   - count: the number of frames.
func CheckVideoEncoders(t *testing.T, list string, count int) {
	for _, c := range parseVideoEncoders(t, list) {
		t.Run(fmt.Sprintf("%s %s %dx%d %s", c.name, c.format, c.width, c.height, c.options), func(t *testing.T) {
			t.Parallel()
			frames := Pictures(c.format, c.width, c.height, count)
			packets, _ := EncodeVideo(t, c.name, c.options, frames)
			var got []byte
			for i := range packets {
				got = append(got, packets[i].Data...)
			}
			if checksum := crc32.ChecksumIEEE(got); checksum != c.want {
				t.Errorf("the checksum is %08x, not %08x", checksum, c.want)
			}
			if len(packets) != count {
				t.Errorf("got %d packets, want %d", len(packets), count)
			}
			hasHalfFloats := c.name == "phm" || strings.Contains(c.options, "-format half")
			if os.Getenv(reftest.EnvFFmpeg) != "" && !(hasHalfFloats && reftest.RoundsHalfFloats()) {
				compareVideoEncoder(t, &c, frames, got)
			}
		})
	}
}

// compareVideoEncoder compares packets with those of the C version.
//
// Parameters:
//   - t: the test.
//   - c: the encoder and its options.
//   - frames: the frames.
//   - got: the bytes of all packets.
func compareVideoEncoder(t *testing.T, c *videoEncoderCase, frames []*avutil.Frame, got []byte) {
	t.Helper()
	var raw []byte
	for _, f := range frames {
		raw = AppendImage(raw, f)
	}
	input := filepath.Join(t.TempDir(), "in.yuv")
	if err := os.WriteFile(input, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	filter := "null"
	if d, err := avcodec.EncoderByName(c.name); err == nil && len(d.VideoSupport.Alphas) > 0 {
		filter = "setparams=alpha_mode=" + d.VideoSupport.Alphas[0].String() // The program does not change the pixels.
	}
	args := strings.Fields(fmt.Sprintf("-cpuflags 0 -f rawvideo -s %dx%d -r 25 -pix_fmt %s -i %s -vf %s -c:v %s %s -map 0 -f data -",
		c.width, c.height, c.format, input, filter, c.name, strings.NewReplacer("-b ", "-b:v ", "-q ", "-q:v ").Replace(c.options)))
	if want := reftest.FFmpeg(t, args...); !bytes.Equal(got, want) {
		t.Errorf("got %d bytes with the checksum %08x, but FFmpeg gives %d bytes with the checksum %08x",
			len(got), crc32.ChecksumIEEE(got), len(want), crc32.ChecksumIEEE(want))
	}
}

// BenchmarkVideoEncoders measures the speed of each encoder of a list for pictures with 1280x720 pixels and one thread.
//
// Parameters:
//   - b: the benchmark.
//   - list: refer to [CheckVideoEncoders]. The function ignores the sizes and the checksums.
func BenchmarkVideoEncoders(b *testing.B, list string) {
	for _, c := range parseVideoEncoders(b, list) {
		b.Run(fmt.Sprintf("%s %s %s", c.name, c.format, c.options), func(b *testing.B) {
			const width, height, count = 1280, 720, 4
			frames := Pictures(c.format, width, height, count)
			b.SetBytes(int64(count * len(AppendImage(nil, frames[0]))))
			options := c.options
			if d, err := avcodec.EncoderByName(c.name); err == nil && slices.Contains(d.Options, "threads") {
				options += " -threads 1"
			}
			for b.Loop() {
				EncodeVideo(b, c.name, options, frames)
			}
		})
	}
}
