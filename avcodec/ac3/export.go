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

package ac3

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// NewWithMetadata makes the decoder eac3, which also gives the data that is not for its samples. The decoder for Dolby Atmos in the
// module atmos uses it, because the data of the objects is there.
//
// Parameters:
//   - stream: the format of the stream.
//   - options: the options of the decoder.
//   - onMetadata: gets the data before the decoder sends the frame. The decoder calls it for the skip field of each block and for the
//     auxiliary data at the end of each frame. The data is valid only during the call.
func NewWithMetadata(stream *avcodec.Parameters, options *avutil.Options, onMetadata func(data []byte)) (avcodec.Decoder, error) {
	d, err := newDecoder[float32, float32](stream, options)
	if err != nil {
		return nil, err
	}
	d.(*decoder[float32, float32]).onMetadata = onMetadata
	return d, nil
}

// NewEncoderWithMetadata makes the encoder eac3 for frames that can also contain other data. The tests of the module atmos make their
// streams with it. The frames tell the decoder not to use noise, so that all decoders give the same samples.
//
// Parameters:
//   - frames: the format of the frames.
//   - options: the options of the encoder. Information about the mix is not possible in dependent frames.
//   - channelMap: the channels of a dependent frame, or zero for independent frames. Refer to [Header].
//   - skipField: returns the skip field of a block, or nil. It must give the same data if the encoder calls it again for a frame.
func NewEncoderWithMetadata(frames *avcodec.Parameters, options *avutil.Options, channelMap uint16, skipField func(block int) []byte) (avcodec.Encoder, error) {
	e, err := newEncoder(avcodec.EAC3, frames, options, newAnalysis[float32, float32])
	if err != nil {
		return nil, err
	}
	enhanced := e.(*encoder)
	enhanced.channelMap, enhanced.skipField, enhanced.isExact = channelMap, skipField, true
	return e, nil
}

// readSkipField reads the data that an encoder can put after the parameters of a block.
//
// Parameters:
//   - size: the number of bytes.
func (d *decoder[T, O]) readSkipField(size int) {
	if d.onMetadata == nil || size*8 > d.bits.Left() {
		d.bits.Skip(8 * size)
		return
	}
	d.onMetadata(readBytes(&d.bits, size))
}

// readAuxiliary reads the auxiliary data at the end of a frame.
//
// Parameters:
//   - frame: the frame.
func (d *decoder[T, O]) readAuxiliary(frame []byte) {
	const (
		checkSize = 1 + 16 // The bits after the flag for the auxiliary data.
		sizeBits  = 14
	)
	if d.onMetadata == nil {
		return
	}
	r := bitio.NewReader(frame)
	end := len(frame)*8 - checkSize - 1 - sizeBits // The position of the size, which comes after the data.
	if end < 0 {
		return
	}
	r.SetPosition(end)
	size := int(r.Bits(sizeBits))
	if !r.Flag() || size > end {
		return
	}
	r.SetPosition(end - size)
	d.onMetadata(readBytes(&r, size/8))
}

// readBytes reads bytes that can start at any bit.
//
// Parameters:
//   - r: the source.
//   - size: the number of bytes.
func readBytes(r *bitio.Reader, size int) []byte {
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(r.Bits(8))
	}
	return data
}
