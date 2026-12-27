// Copyright 2025-2026 Rainbaby
//
// This file is part of ffmpeg-go.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package damf

import (
	"fmt"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// codecID is the codec for packets that contain an audio frame. The muxer needs the frame, because it has the object metadata.
const codecID avcodec.ID = "wrapped_atmos"

func init() {
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor: avcodec.Descriptor{
			Name: string(codecID), LongName: "Audio frames with Dolby Atmos objects", ID: codecID, Type: avcodec.Audio,
		},
		SampleFormats: []avutil.SampleFormat{avutil.SampleS32}, New: newEncoder,
	})
}

// encoder puts each frame in a packet without a change.
type encoder struct{ parameters avcodec.Parameters }

// newEncoder makes an encoder.
//
// Parameters:
//   - frames: the format of the frames.
func newEncoder(frames *avcodec.Parameters, _ *avutil.Options) (avcodec.Encoder, error) {
	if frames.SampleFormat != avutil.SampleS32 {
		return nil, fmt.Errorf("%s: the sample format must be %v", codecID, avutil.SampleS32)
	}
	e := &encoder{*frames}
	e.parameters.ID = codecID
	return e, nil
}

// Parameters returns the format of the stream.
func (e *encoder) Parameters() *avcodec.Parameters { return &e.parameters }

// Encode puts a frame in a packet.
func (e *encoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	if frame == nil {
		return nil
	}
	packet := avcodec.Packet{Frame: frame.Share(), Key: true}
	defer packet.Release()
	packet.SetTimes(frame)
	return emit(&packet)
}
