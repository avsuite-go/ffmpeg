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

package libx265

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/avsuite-go/ffmpeg/internal/components"
	"github.com/avsuite-go/ffmpeg/internal/ffmpeg"
	"github.com/avsuite-go/ffmpeg/x265/internal/x265test"
)

// envCommand makes the test program operate as the ffmpeg command.
const envCommand = "FFMPEG_GO_TEST_COMMAND"

// source is the video of the tests.
const source = "-f lavfi -i testsrc2=s=192x160:d=1"

// TestMain runs the tests, or the command if the environment variable is set.
func TestMain(m *testing.M) {
	if os.Getenv(envCommand) != "" {
		ffmpeg.Main()
	}
	os.Exit(m.Run())
}

// port prepares the ffmpeg command with the encoders of this package.
//
// Parameters:
//   - tb: the test.
//   - args: the arguments of the command.
func port(tb testing.TB, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(tb.Context(), os.Args[0], append([]string{"-v", "error"}, args...)...)
	cmd.Env = append(os.Environ(), envCommand+"=1")
	return cmd
}

// plain returns options with the addition that removes the message of x265 about its version, because the two versions differ there.
//
// Parameters:
//   - options: the options.
func plain(options string) string {
	const own = "-x265-params "
	if strings.Contains(options, own) {
		return strings.Replace(options, own, own+"info=0:", 1)
	}
	return options + " " + own + "info=0"
}

// checksums has the results of the C version of FFmpeg and x265 for some options. A result is the MD5 value of the list with the
// times, the sizes and the checksums of all packets.
var checksums = []struct{ options, want string }{
	{"", "7f7d109208817b2ea2a227ef51ab4037"},
	{"-preset ultrafast", "5b82cf39683056fa44b219a6c913ba20"},
	{"-preset slower -frames:v 8", "fe93674c1ebdb86403987c98015cb975"},
	{"tune grain -crf 20", "d41d8cd98f00b204e9800998ecf8427e"},
	{"-b:v 300k -threads 2", "25335fb34e4cd3b8ba86bd5b1db3a4c2"},
	{"-pix_fmt yuv422p10le", "8dcfd01ec4890b9c990d1760b9e48fd4"},
	{"-pix_fmt yuv444p12le -qp 24", "7131f917988bc7b71cf2d4cbaf3af4a8"},
	{"profile:v main-intra -x265-params no-wpp=1:slices=2", "d41d8cd98f00b204e9800998ecf8427e"},
	{"-x265-params lossless=1 -frames:v 10", "d41d8cd98f00b204e9800998ecf8427e"},
	{"-maxrate 400k -bufsize 400k -x265-params no-wpp=1", "0b7a8e307c00538413f4307806d25530"},
}

// TestChecksums compares the packets with the results of the C version. It does not need the C program.
func TestChecksums(t *testing.T) {
	for _, c := range checksums {
		t.Run(c.options, func(t *testing.T) {
			t.Parallel()
			args := source + ",noise=alls=10:allf=t -c:v libx265 -threads 1 " + plain(c.options) + " -f framemd5 -"
			out, err := port(t, strings.Fields(args)...).Output()
			if err != nil {
				t.Fatal(err)
			}
			sum := md5.Sum(out)
			if got := hex.EncodeToString(sum[:]); got != c.want {
				t.Errorf("got %s, want %s\n%s", got, c.want, out)
			}
		})
	}
}

// sameOptions has options that must give the same packets as the C version.
var sameOptions = []string{
	"", "-preset ultrafast", "-preset superfast", "-preset veryfast -crf 20", "-preset faster -qp 30", "-preset fast",
	"-preset slow", "-preset slower -frames:v 8", "-preset veryslow -frames:v 6", "-preset placebo -frames:v 3", "-preset 1",
	"-tune psnr", "-tune ssim", "-tune grain", "-tune zerolatency", "-tune fastdecode", "-tune animation",
	"-profile:v main", "-profile:v msp -frames:v 1", "-profile:v main-intra", "-flags +psnr",
	"-crf 17.25", "-crf 0", "-qp 0", "-qp 40", "-b:v 200k", "-b:v 200k -qmin 20 -qmax 40 -qdiff 3",
	"-qcomp 0.7 -qblur 0.9 -i_qfactor 1.2 -b_qfactor 1.5", "-g 5", "-g 5 -flags +cgop", "-g 20 -keyint_min 2", "-g 1", "-bf 0",
	"-bf 8", "-refs 1", "-refs 5", "-forced-idr 1", "-flags +global_header", "-udu_sei 1", "-a53cc 1", "-strict -2",
	"-threads 2", "-threads 3 -b:v 200k",
	"-b:v 200k -maxrate 200k -bufsize 200k -x265-params no-wpp=1", "-crf 25 -maxrate 300k -bufsize 200k -x265-params no-wpp=1:hrd=1",
	"-b:v 200k -maxrate 200k -bufsize 200k -rc_init_occupancy 100000 -x265-params no-wpp=1:strict-cbr=1",
	"-b:v 200k -x265-params const-vbv=1:vbv-maxrate=200:vbv-bufsize=200",
	"-x265-params keyint=10:min-keyint=2:bframes=1:ref=2", "-x265-params nonsense=3:keyint=5", "-x265-params crf=35:crf=20:ref=1",
	"-x265-params crf=abc", "-x265-params annexb=0", "-x265-params lossless=1", "-x265-params cu-lossless=1:qp=10",
	"-x265-params intra-refresh=1:keyint=8", "-x265-params ctu=16", "-x265-params ctu=32:min-cu-size=16",
	"-x265-params max-tu-size=8:tu-intra-depth=2:tu-inter-depth=2", "-x265-params limit-tu=4:tu-intra-depth=4:tu-inter-depth=4:rect=1",
	"-x265-params rect=1:amp=1:limit-modes=1:rd=5", "-x265-params rd=1", "-x265-params rd=6:rdoq-level=2:psy-rdoq=2",
	"-x265-params rd-refine=1:rd=5", "-x265-params ssim-rd=1", "-x265-params tskip=1:tskip-fast=1:qp=12", "-x265-params signhide=0",
	"-x265-params scaling-list=default", "-x265-params aq-mode=0", "-x265-params aq-mode=1", "-x265-params aq-mode=3:aq-strength=1.5",
	"-x265-params aq-mode=4", "-x265-params hevc-aq=1", "-x265-params aq-motion=1", "-x265-params qg-size=8",
	"-x265-params qg-size=64", "-x265-params cutree=0", "-x265-params me=dia:subme=0", "-x265-params me=umh:subme=7",
	"-x265-params me=star:subme=5", "-x265-params me=full:merange=8", "-x265-params weightb=1", "-x265-params weightp=0",
	"-x265-params b-adapt=0", "-x265-params b-adapt=1", "-x265-params no-b-pyramid=1", "-x265-params rc-lookahead=5",
	"-x265-params limit-refs=0", "-x265-params limit-refs=1:max-merge=5:temporal-mvp=0", "-x265-params b-intra=1:fast-intra=1",
	"-x265-params constrained-intra=1", "-x265-params strong-intra-smoothing=0:early-skip=0", "-x265-params rskip=0",
	"-x265-params rskip=2:rskip-edge-threshold=4", "-x265-params splitrd-skip=1", "-x265-params nr-intra=100:nr-inter=200",
	"-x265-params cbqpoffs=4:crqpoffs=-3", "-x265-params deblock=2,-3:sao=0", "-x265-params deblock=0",
	"-x265-params sao-non-deblock=1:limit-sao=1", "-x265-params selective-sao=2", "-x265-params hash=1", "-x265-params hash=2",
	"-x265-params hash=3", "-x265-params slices=2:ctu=16", "-x265-params temporal-layers=2:b-pyramid=1", "-x265-params aud=1",
	"-x265-params repeat-headers=0", "-x265-params opt-qp-pps=1:opt-ref-list-length-pps=1:keyint=6", "-x265-params opt-cu-delta-qp=1",
	"-x265-params zones=0,5,q=20/10,20,b=1.5", "-x265-params scenecut=0", "-x265-params fades=1", "-x265-params radl=2:open-gop=0:keyint=8",
	"-x265-params gop-lookahead=5:keyint=10", "-x265-params idr-recovery-sei=1:keyint=5", "-x265-params single-sei=1:hash=1",
	"-x265-params interlace=tff", "-x265-params field=1:interlace=bff", "-x265-params level-idc=3.1:high-tier=1",
	"-x265-params lookahead-slices=3", "-x265-params overscan=show:videoformat=pal:chromaloc=2",
	"-x265-params master-display=G(13250\\,34500)B(7500\\,3000)R(34000\\,16000)WP(15635\\,16450)L(10000000\\,1):max-cll=1000\\,400",
	"-pix_fmt yuv422p", "-pix_fmt yuv444p -preset fast", "-pix_fmt yuvj420p", "-pix_fmt yuvj444p", "-pix_fmt gbrp", "-pix_fmt gray",
	"-pix_fmt yuv420p10le", "-pix_fmt yuv422p10le -preset slow -frames:v 10", "-pix_fmt yuv444p10le -profile:v main444-10",
	"-pix_fmt gbrp10le", "-pix_fmt gray10le", "-pix_fmt yuv420p12le -profile:v main12", "-pix_fmt yuv422p12le", "-pix_fmt yuv444p12le",
	"-pix_fmt gbrp12le", "-pix_fmt gray12le", "-color_range pc", "-color_range tv -colorspace bt709 -color_primaries bt709 -color_trc bt709",
	"-colorspace bt2020nc -color_primaries bt2020 -color_trc smpte2084 -pix_fmt yuv420p10le -x265-params hdr10=1:hdr10-opt=1",
	"-colorspace bt2020nc -color_primaries bt2020 -color_trc arib-std-b67 -pix_fmt yuv420p10le", "-chroma_sample_location topleft",
	"-aspect 16:9", "-vf setsar=12/11", "-r 30000/1001", "-r 7.5", "-fps_mode vfr -vf select=not(mod(n\\,3))",
	"-vf addroi=x=0:y=0:w=64:h=64:qoffset=-1/5", "-vf addroi=x=0:y=0:w=64:h=64:qoffset=1/2,addroi=x=32:y=32:w=100:h=50:qoffset=-1/3",
	"-vf addroi=x=10:y=20:w=64:h=64:qoffset=-1/5 -x265-params aq-mode=0", "-vf addroi=x=10:y=20:w=64:h=64:qoffset=-1/5 -x265-params qg-size=8",
	"-s 102x68", "-s 66x34", "-s 32x32", "-s 16x16",
}

// badOptions has options that both versions must refuse.
var badOptions = []string{
	"-preset wrong", "-tune wrong", "-profile:v wrong", "-pix_fmt yuv444p -profile:v main", "-pix_fmt yuv420p10le -profile:v main",
	"-s 14x14", "-s 101x67", "-dolbyvision 1", "-crf 60", "-threads 20", "-x265-params slices=2:wpp=0", "-x265-params ctu=8",
}

// files has complete commands that must give the same file as the C version.
var files = []string{
	"-f mp4", "-f mov", "-f matroska", "-f mpegts", "-f hevc", "-f nut", "-f mp4 -tag:v hvc1", "-b:v 300k -f mp4",
	"-color_primaries bt2020 -color_trc smpte2084 -colorspace bt2020nc -pix_fmt yuv420p10le -f matroska",
	"-threads 2 -flags +psnr -f nut", "-pix_fmt gbrp -f matroska",
	"-b:v 300k -maxrate 400k -bufsize 400k -f mp4 -x265-params no-wpp=1",
}

// convert runs a command in a new directory, and returns the contents of all files that the command makes.
//
// Parameters:
//   - t: the test.
//   - command: makes the command.
//   - args: the arguments of each run.
//
// The second result is true if the command shows an error.
func convert(t *testing.T, command func(testing.TB, ...string) *exec.Cmd, args ...string) (contents []byte, failed bool) {
	t.Helper()
	dir := t.TempDir()
	for _, list := range args {
		cmd := command(t, strings.Fields(list)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			if exit := (*exec.ExitError)(nil); !errors.As(err, &exit) {
				t.Fatal(err)
			}
			t.Logf("%s", out)
			return nil, true
		}
	}
	names, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		contents = append(append(contents, filepath.Base(name)+"\n"...), data...)
	}
	return contents, false
}

// compare runs the C version and the port with the same arguments, and compares the results.
//
// Parameters:
//   - t: the test.
//   - fails: true if the two versions must show an error.
//   - args: the arguments of each run.
func compare(t *testing.T, fails bool, args ...string) {
	t.Helper()
	want, wantFailed := convert(t, x265test.Command, args...)
	got, gotFailed := convert(t, port, args...)
	switch {
	case wantFailed != fails || gotFailed != fails:
		t.Errorf("failure of the C version: %t, of the port: %t, want %t", wantFailed, gotFailed, fails)
	case !bytes.Equal(got, want):
		t.Errorf("the results are different: got %d bytes, want %d bytes", len(got), len(want))
	}
}

// TestAgainstFFmpeg compares packets and files with the C version.
func TestAgainstFFmpeg(t *testing.T) {
	run := func(args string, fails bool) {
		args = plain(args)
		t.Run(strings.ReplaceAll(args, "/", "_"), func(t *testing.T) {
			t.Parallel()
			compare(t, fails, source+" "+args+" -bitexact out")
		})
	}
	const packets = "-c:v libx265 -threads 1 "
	for _, options := range sameOptions {
		run(packets+options+" -f framemd5", false)
	}
	for _, options := range badOptions {
		run(packets+options+" -f framemd5", true)
	}
	for _, args := range files {
		run(packets+args, false)
	}
}

// TestPassesAgainstFFmpeg compares the statistics and the packets of several passes.
func TestPassesAgainstFFmpeg(t *testing.T) {
	for _, options := range []string{
		"", "-preset slow -x265-params slow-firstpass=1", "-x265-params cutree=0:aq-mode=0", "-preset veryfast -threads 3",
		"-maxrate 400k -bufsize 400k -x265-params no-wpp=1", "-x265-params multi-pass-opt-rps=1:keyint=8",
	} {
		t.Run(options, func(t *testing.T) {
			t.Parallel()
			// The statistics contain the level of the messages. The port always uses the level for warnings.
			args := "-v warning " + source + " -c:v libx265 -threads 1 -b:v 300k " + plain(options) + " -bitexact -f framemd5"
			compare(t, false, args+" -pass 1 out1", args+" -pass 3 out2", args+" -pass 2 out3")
		})
	}
}

// TestLightAgainstFFmpeg makes a file with the properties of a display for a high dynamic range, and encodes it again. The new
// stream must have the same properties.
func TestLightAgainstFFmpeg(t *testing.T) {
	const codec = " -c:v libx265 -threads 1 -bitexact "
	compare(t, false, source+codec+plain("-x265-params "+
		"master-display=G(13250\\,34500)B(7500\\,3000)R(34000\\,16000)WP(15635\\,16450)L(10000000\\,50):max-cll=1000\\,200")+" first.mkv",
		"-i first.mkv"+codec+plain("-crf 30")+" second.mp4")
}
