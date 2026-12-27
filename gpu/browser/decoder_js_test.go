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

package browser

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall/js"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	_ "github.com/avsuite-go/ffmpeg/avcodec/dav1d"
	_ "github.com/avsuite-go/ffmpeg/avcodec/h264"
	_ "github.com/avsuite-go/ffmpeg/avcodec/hevc"
	_ "github.com/avsuite-go/ffmpeg/avcodec/vp9"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// testBase is the time base of the packets in the tests.
var testBase = avutil.Rational{Num: 1, Den: 25}

// testClips lists the streams of the tests. Each one is the directory of a decoder in Go and the name of a file.
var testClips = []struct {
	id     avcodec.ID
	path   string
	format avutil.PixelFormat // The usual format, or PixelNone if no browser must support the stream.
}{
	{avcodec.H264, "h264/testdata/baseline.h264", avutil.PixelFormatYUV420P},
	{avcodec.H264, "h264/testdata/cabac.h264", avutil.PixelFormatYUV420P},
	{avcodec.H264, "h264/testdata/cavlc.h264", avutil.PixelFormatYUV420P},
	{avcodec.H264, "h264/testdata/high10.h264", avutil.PixelFormatYUV420P10LE},
	{avcodec.H264, "h264/testdata/high422.h264", avutil.PixelFormatYUV422P10LE},
	{avcodec.HEVC, "hevc/testdata/main.hevc", avutil.PixelNone},
	{avcodec.HEVC, "hevc/testdata/main10.hevc", avutil.PixelNone},
	{avcodec.VP9, "vp9/testdata/altref.ivf", avutil.PixelFormatYUV420P},
	{avcodec.VP9, "vp9/testdata/high422.ivf", avutil.PixelFormatYUV422P},
	{avcodec.VP9, "vp9/testdata/high444ten.ivf", avutil.PixelFormatYUV444P10LE},
	{avcodec.AV1, "dav1d/testdata/hdr.ivf", avutil.PixelFormatYUV420P10LE},
	{avcodec.AV1, "dav1d/testdata/layers.ivf", avutil.PixelFormatYUV420P},
}

// testAcceleration returns the options for the use of hardware. To test only the hardware, set the environment variable
// BROWSER_ACCELERATION to "prefer-hardware".
func testAcceleration() map[string]string {
	if value := os.Getenv("BROWSER_ACCELERATION"); value != "" {
		return map[string]string{accelerationOption: value}
	}
	return map[string]string{}
}

// openDevice connects to the browser for one test.
//
// Parameters:
//   - tb: the test.
func openDevice(tb testing.TB) *avutil.Device {
	tb.Helper()
	kind, err := avutil.DeviceTypeByName(deviceType)
	if err != nil {
		tb.Fatal(err)
	}
	device, err := kind.OpenDevice("", testAcceleration())
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(device.Release)
	return device
}

// readPackets returns the packets of a file. The times are the positions in the file, thus they are not the times of the display.
//
// Parameters:
//   - tb: the test.
//   - id: the codec.
//   - path: the path relative to the directory avcodec.
func readPackets(tb testing.TB, id avcodec.ID, path string) (packets []*avcodec.Packet) {
	tb.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "avcodec", filepath.FromSlash(path)))
	if err != nil {
		tb.Fatal(err)
	}
	for i, p := range codectest.Packets(tb, id, data) {
		packets = append(packets, &avcodec.Packet{Data: p, PTS: int64(i), Duration: 1, Key: i == 0})
	}
	return packets
}

// image is a decoded frame in the memory of the program.
type image struct {
	format avutil.PixelFormat
	pts    int64
	pixels []byte
}

// splitChroma changes an image from the format NV12, which much video hardware uses, to YUV420P.
func (i *image) splitChroma() {
	luma := len(i.pixels) * 2 / 3
	planar := slices.Clone(i.pixels[:luma])
	for first := range 2 {
		for at := luma + first; at < len(i.pixels); at += 2 {
			planar = append(planar, i.pixels[at])
		}
	}
	i.format, i.pixels = avutil.PixelFormatYUV420P, planar
}

// collect returns a function that adds frames to a list. It copies the frames from the device.
//
// Parameters:
//   - tb: the test.
//   - images: the list.
func collect(tb testing.TB, images *[]image) func(*avutil.Frame) error {
	return func(f *avutil.Frame) error {
		if f.Surface() != nil {
			copied, err := f.Download(avutil.PixelNone)
			if err != nil {
				return err
			}
			defer copied.Release()
			f = copied
		}
		*images = append(*images, image{f.PixelFormat, f.PTS, codectest.AppendImage(nil, f)})
		return nil
	}
}

// decode decodes packets.
//
// Parameters:
//   - tb: the test.
//   - d: the decoder.
//   - packets: the packets.
func decode(tb testing.TB, d avcodec.Decoder, packets []*avcodec.Packet) (images []image, err error) {
	for _, p := range append(packets, nil) {
		if err := d.Decode(p, collect(tb, &images)); err != nil {
			return images, err
		}
	}
	return images, nil
}

// open makes a decoder for a stream.
//
// Parameters:
//   - tb: the test.
//   - stream: the stream. If it has a device, the browser decodes it.
func open(tb testing.TB, stream avcodec.Parameters) avcodec.Decoder {
	tb.Helper()
	descriptor, err := avcodec.FindDecoder(stream.ID)
	if stream.Device != nil {
		descriptor = avcodec.AcceleratorsFor(stream.ID)[0]
	}
	if err != nil {
		tb.Fatal(err)
	}
	d, err := avcodec.OpenDecoder(descriptor, &stream, testBase, avutil.NewOptions(nil))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { avcodec.Close(d) })
	return d
}

// compare examines if two lists have the same images.
//
// Parameters:
//   - t: the test.
//   - got, want: the lists.
func compare(t *testing.T, got, want []image) {
	t.Helper()
	if len(got) != len(want) || len(want) == 0 {
		t.Fatalf("%d frames instead of %d", len(got), len(want))
	}
	for i := range got {
		if got[i].format == avutil.PixelFormatNV12 && want[i].format == avutil.PixelFormatYUV420P {
			got[i].splitChroma()
		}
		if got[i].format != want[i].format || got[i].pts != want[i].pts {
			t.Fatalf("frame %d has the format %s and the time %d instead of %s and %d", i, got[i].format, got[i].pts, want[i].format, want[i].pts)
		}
		if !bytes.Equal(got[i].pixels, want[i].pixels) {
			t.Fatalf("the pixels of frame %d are different", i)
		}
	}
}

// TestDecode compares the frames of the browser with those of the decoders in Go.
func TestDecode(t *testing.T) {
	device := openDevice(t)
	for _, clip := range testClips {
		t.Run(filepath.Base(clip.path), func(t *testing.T) {
			packets := readPackets(t, clip.id, clip.path)
			stream := avcodec.Parameters{Type: avcodec.Video, ID: clip.id, Device: device}
			d := open(t, stream)
			got, err := decode(t, d, packets)
			if errors.Is(err, avutil.ErrUnsupported) && (clip.format == avutil.PixelNone || len(testAcceleration()) > 0) {
				t.Skip(err)
			}
			if err != nil {
				t.Fatal(err)
			}
			if d.(*decoder).usual != nil {
				t.Log("the decoder in Go decoded a part of the stream")
			}
			stream.Device = nil
			want, err := decode(t, open(t, stream), packets)
			if err != nil {
				t.Fatal(err)
			}
			compare(t, got, want)
		})
	}
}

// TestSupport shows what the browser supports. It is information for a person, and it cannot fail.
func TestSupport(t *testing.T) {
	for _, class := range []string{"VideoDecoder", "VideoEncoder"} {
		for _, codec := range []string{
			"avc1.640028", "avc1.6e0028", "hvc1.1.6.L120.B0", "hvc1.2.4.L120.B0", "vp09.00.40.08", "vp09.02.40.10", "av01.0.08M.08", "av01.0.08M.10",
		} {
			for _, acceleration := range []string{"prefer-hardware", "prefer-software"} {
				support, err := await(func() js.Value {
					return js.Global().Get(class).Call("isConfigSupported", map[string]any{
						"codec": codec, "codedWidth": 1920, "codedHeight": 1080, "width": 1920, "height": 1080, accelerationProperty: acceleration,
					})
				})
				t.Log(class, codec, acceleration, err == nil && support.Get("supported").Bool())
			}
		}
	}
}

// TestReplace damages the browser in the middle of a stream. The program must get all frames one time.
func TestReplace(t *testing.T) {
	device := openDevice(t)
	for _, clip := range testClips {
		if clip.format != avutil.PixelFormatYUV420P || strings.HasSuffix(clip.path, "layers.ivf") {
			continue
		}
		t.Run(filepath.Base(clip.path), func(t *testing.T) {
			packets := readPackets(t, clip.id, clip.path)
			stream := avcodec.Parameters{Type: avcodec.Video, ID: clip.id}
			want, err := decode(t, open(t, stream), packets)
			if err != nil {
				t.Fatal(err)
			}
			for stop := 1; stop <= len(packets); stop += 3 {
				d, err := newDecoder(&avcodec.Parameters{Type: avcodec.Video, ID: clip.id, Device: device, TimeBase: testBase}, avutil.NewOptions(nil))
				if err != nil {
					t.Fatal(err)
				}
				var got []image
				emit := collect(t, &got)
				for i, p := range append(packets, nil) {
					// The browser can also stop without this test.
					if session := d.(*decoder).session; i == stop && session != nil {
						// Some frames are complete at this time.
						err := session.drain(func() bool { return len(got) > 0 || stop < 8 }, d.(*decoder).receiver(emit))
						if _, ok := errors.AsType[codecError](err); err != nil && !ok {
							t.Fatal(err)
						}
						session.fail(errors.New("test"))
					}
					if err := d.Decode(p, emit); err != nil {
						t.Fatal(err)
					}
				}
				if d.(*decoder).usual == nil {
					t.Error("the decoder in Go did not start")
				}
				avcodec.Close(d)
				compare(t, got, want)
			}
		})
	}
}

// TestHidden hides the pixels of some frames, as browsers do for some video hardware. The program must get all frames one time.
func TestHidden(t *testing.T) {
	browser := openDevice(t)
	// Real video hardware can hide the pixels of more frames than the test.
	browser.Driver.(*device).acceleration = softwareAcceleration
	packets := readPackets(t, avcodec.AV1, "dav1d/testdata/hdr.ivf")
	stream := avcodec.Parameters{Type: avcodec.Video, ID: avcodec.AV1}
	want, err := decode(t, open(t, stream), packets)
	if err != nil {
		t.Fatal(err)
	}
	stream.Device = browser
	object, prototype := js.Global().Get("Object"), js.Global().Get("VideoFrame").Get("prototype")
	original := object.Call("getOwnPropertyDescriptor", prototype, "format")
	defer object.Call("defineProperty", prototype, "format", original)
	for _, test := range []struct {
		name         string
		first, count int // The frames without pixels.
		usual        bool
	}{
		{"first", 0, 1, false}, {"later", 3, 1, false}, {"all", 0, 1000, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := -1
			hidden := js.FuncOf(func(frame js.Value, _ []js.Value) any {
				calls++
				if calls >= test.first && calls < test.first+test.count {
					return nil
				}
				return original.Get("get").Call("call", frame)
			})
			defer hidden.Release()
			object.Call("defineProperty", prototype, "format", map[string]any{"get": hidden, "configurable": true})
			d := open(t, stream)
			images := []image{}
			for _, p := range append(packets, nil) {
				err := d.Decode(p, func(f *avutil.Frame) error {
					// The copy reads the format again. This is not a part of the test.
					object.Call("defineProperty", prototype, "format", original)
					defer object.Call("defineProperty", prototype, "format", map[string]any{"get": hidden, "configurable": true})
					return collect(t, &images)(f)
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			if usual := d.(*decoder).usual != nil; usual != test.usual {
				t.Errorf("the use of the decoder in Go is %t", usual)
			}
			compare(t, images, want)
		})
	}
}

// TestUnsupported examines the streams that the decoder in Go must decode.
func TestUnsupported(t *testing.T) {
	device := openDevice(t)
	for name, change := range map[string]func(*avcodec.Parameters){
		"fields": func(p *avcodec.Parameters) { p.FieldOrder = avcodec.FieldTopTop },
		"rgb":    func(p *avcodec.Parameters) { p.Color.Space = avutil.SpaceRGB },
		"times":  func(p *avcodec.Parameters) { p.VideoDelay = 1 },
		"record": func(p *avcodec.Parameters) { p.Extradata = []byte{1, 2, 3} },
	} {
		t.Run(name, func(t *testing.T) {
			stream := avcodec.Parameters{Type: avcodec.Video, ID: avcodec.H264, Device: device}
			change(&stream)
			d, err := newDecoder(&stream, avutil.NewOptions(nil))
			if err == nil {
				defer avcodec.Close(d)
				err = d.Decode(&avcodec.Packet{Data: []byte{0, 0, 0, 1, 0x65}, PTS: avutil.NoTimestamp}, nil)
			}
			if !errors.Is(err, avutil.ErrUnsupported) {
				t.Errorf("the error is %v", err)
			}
		})
	}
}

// TestTransfer copies random pixels to the browser and back.
func TestTransfer(t *testing.T) {
	device := openDevice(t)
	for _, f := range frameFormats {
		t.Run(f.name, func(t *testing.T) {
			frame := &avutil.Frame{PixelFormat: f.format, Width: 34, Height: 18}
			if err := frame.AllocateImage(); err != nil {
				t.Fatal(err)
			}
			defer frame.Release()
			depth := f.format.Descriptor().Component[0].Depth
			for _, plane := range frame.Data {
				for i := range plane {
					if plane[i] = byte(i * 31); depth > 8 && i%2 == 1 {
						plane[i] = byte(i) & (1<<(depth-8) - 1)
					}
				}
			}
			pool, err := device.NewPool(avutil.SurfaceFormat{Format: avutil.PixelFormatWEBCODECS, Contents: f.format, Width: 34, Height: 18}, 1)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Release()
			copied, err := pool.Upload(frame)
			if err != nil {
				t.Skip(err) // The browser does not have the format.
			}
			defer copied.Release()
			back, err := copied.Download(avutil.PixelNone)
			if err != nil {
				t.Fatal(err)
			}
			defer back.Release()
			if !bytes.Equal(codectest.AppendImage(nil, back), codectest.AppendImage(nil, frame)) {
				t.Error("the pixels are different")
			}
		})
	}
}
