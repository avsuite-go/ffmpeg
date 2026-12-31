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

package ffmpeg

import (
	"fmt"
	"strings"
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/testmedia"
)

// audioEncoderOptions has the options for each encoder in [TestAudioEncodersAgainstFFmpeg]. The first two words are the sample rate
// and the number of channels of the input.
var audioEncoderOptions = map[string][]string{
	"tta": {"44100 2", "48000 6", "44100 2 -sample_fmt u8", "44100 2 -sample_fmt s32", "8000 1 -af volume=0", "44100 1 -t 0.01"},
	"wavpack": {
		"44100 2", "48000 6", "44100 2 -compression_level 1", "48000 6 -compression_level 2", "44100 2 -compression_level 3",
		"44100 2 -compression_level 8 -t 0.3", "44100 1 -compression_level 6 -t 0.5", "44100 2 -sample_fmt fltp",
		"44100 2 -sample_fmt s32p -compression_level 1", "44100 2 -sample_fmt u8p", "44100 2 -joint_stereo 1",
		"44100 2 -af pan=stereo|c0=c0|c1=c0 -optimize_mono 1", "7000 3",
	},
	"anull":        {"48000 2", "8000 1 -sample_fmt fltp"},
	"aptx":         {"48000 2 -strict -2"},
	"aptx_hd":      {"48000 2 -strict -2"},
	"sbc":          {"44100 2", "32000 2 -b:a 200k", "16000 1 -msbc 1", "48000 2 -sbc_delay 0.004"},
	"pcm_dvd":      {"48000 2", "96000 2 -sample_fmt s32", "48000 6 -af aformat=channel_layouts=5.1(side)"},
	"pcm_bluray":   {"48000 2", "96000 1 -sample_fmt s32", "48000 8"},
	"s302m":        {"48000 2 -strict -2", "48000 8 -strict -2 -sample_fmt s32 -af asetnsamples=1000"},
	"dfpwm":        {"48000 2", "32768 1"},
	"roq_dpcm":     {"22050 2", "22050 1"},
	"comfortnoise": {"8000 1", "8000 1 -b:a 3200"},
	"nellymoser":   {"8000 1", "22050 1 -trellis 1"},
	"real_144":     {"8000 1", "8000 1 -af volume=0"},
	"g723_1":       {"8000 1", "8000 1 -af volume=5"},
	"wmav1":        {"44100 2", "16000 1 -b:a 32k", "8000 2 -b:a 48k"},
	"wmav2":        {"44100 2", "44100 2 -b:a 48k", "11025 1 -b:a 24k", "48000 2 -b:a 256k"},
}

// TestAudioEncodersAgainstFFmpeg compares the packets of the smaller audio encoders. The vector instructions of FFmpeg round some
// numbers in the transforms differently. Thus FFmpeg does not use them.
func TestAudioEncodersAgainstFFmpeg(t *testing.T) {
	input := t.TempDir()
	inputs := map[string]bool{}
	// sound makes a file for a sample rate and a number of channels.
	sound := func(rate, channels int) string {
		name := fmt.Sprintf("%d_%d.wav", rate, channels)
		if !inputs[name] {
			inputs[name] = true
			samples := testmedia.Audio(rate, channels)
			write(t, input, name, testmedia.WAVE(rate, channels, samples[:min(len(samples), 2*rate*channels*2)]))
		}
		return name
	}
	var all []comparison
	for encoder, list := range audioEncoderOptions {
		for _, options := range list {
			var rate, channels int
			if _, err := fmt.Sscan(options, &rate, &channels); err != nil {
				t.Fatal(err)
			}
			options := strings.Join(strings.Fields(options)[2:], " ")
			all = append(all, comparison{
				args: "-i " + sound(rate, channels) + " -c:a " + encoder + " " + options + " -bitexact -f framecrc -", plain: true,
			})
		}
	}
	many, stereo, voice := sound(48000, 6), sound(44100, 2), sound(8000, 1)
	for _, c := range []struct{ input, options, name string }{
		{stereo, "", "a.tta"}, {stereo, "", "a.wv"}, {many, "-compression_level 1", "a.wv"}, {stereo, "", "a.sbc"},
		{stereo, "", "a.dfpwm"}, {voice, "-c:a real_144", "a.rm"}, {stereo, "", "a.wma"}, {stereo, "-c:a wmav1", "a.asf"},
		{stereo, "-c:a wavpack", "a.mkv"}, {voice, "-c:a g723_1", "a.wav"}, {stereo, "-c:a wmav2", "a.wav"},
	} {
		all = append(all, comparison{args: "-i " + c.input + " " + c.options + " -bitexact OUT/" + c.name, out: c.name, plain: true})
	}
	for _, options := range []string{
		stereo + " -c:a g723_1", voice + " -c:a g723_1 -b:a 5300", many + " -c:a wmav2", stereo + " -c:a wmav2 -b:a 20k",
		stereo + " -c:a wavpack -frame_size 50", stereo + " -c:a s302m",
	} {
		all = append(all, comparison{args: "-i " + options + " -f null -", failure: true})
	}
	compareAll(t, input, all)
}
