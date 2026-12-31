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

// Package ffmpeg contains the ffmpeg command. The command has the same options as the ffmpeg command of FFmpeg.
//
// It converts several input files to several output files, with filters between them. This version has the options that
// its components need. The package has no components. Each command imports the packages with the components that it needs, and the
// package internal/components has those of the core module.
package ffmpeg

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/avsuite-go/ffmpeg/avformat"
	"github.com/avsuite-go/ffmpeg/internal/cmdutil"
)

// Main runs the command with the arguments of the process, and stops the process.
func Main() { os.Exit(Run(os.Args[1:], os.Stdout, os.Stderr)) }

// Run is the command without its effects on the process. The tests of other modules use it. Refer to run.
//
// Parameters:
//   - arguments: the arguments without the name of the program.
//   - stdout, stderr: the outputs.
func Run(arguments []string, stdout, stderr io.Writer) int { return run(arguments, stdout, stderr) }

// These are the exit codes of the command. They are the same as in FFmpeg.
const (
	exitOK          = 0
	exitError       = 1
	exitTooManyBad  = 69 // Refer to errTooManyBad.
	exitInterrupted = 255
)

// errTooManyBad tells that the input is damaged so much that the output is not useful.
var errTooManyBad = errors.New("too many packets are damaged")

// run is the command without its effects on the process.
//
// Parameters:
//   - arguments: the arguments without the name of the program.
//   - stdout: the output for lists and for the description of an RTP session.
//   - stderr: the output for messages.
//
// The result is the exit code.
func run(arguments []string, stdout, stderr io.Writer) int {
	// The first interrupt completes the output file. The second interrupt stops the program immediately.
	ctx, release := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer release()
	context.AfterFunc(ctx, release)

	log := &cmdutil.Logger{Level: cmdutil.LogInfo, Out: stderr}
	err := convert(ctx, arguments, stdout, log)
	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, context.Canceled) && ctx.Err() != nil:
		log.Print(cmdutil.LogInfo, "Exiting normally, received signal")
		return exitInterrupted
	}
	log.Print(cmdutil.LogError, "Error: %v", err)
	if err == errTooManyBad {
		return exitTooManyBad
	}
	return exitError
}

// Convert does the work of the command for a different program. It does not change how the process reacts to signals.
//
// Parameters:
//   - ctx: the context that stops the work. The outputs are then complete, but shorter.
//   - arguments: the arguments without the name of the program.
//   - messages: the output for all text.
func Convert(ctx context.Context, arguments []string, messages io.Writer) error {
	return convert(ctx, arguments, messages, &cmdutil.Logger{Level: cmdutil.LogInfo, Out: messages})
}

// convert reads the arguments and does the work.
//
// Parameters:
//   - ctx: the context that stops the work.
//   - arguments: the arguments without the name of the program.
//   - stdout: the output for lists and for the description of an RTP session.
//   - log: gets the messages. The function sets its level.
//
// The error is [context.Canceled] if the context stopped the work.
func convert(ctx context.Context, arguments []string, stdout io.Writer, log *cmdutil.Logger) error {
	c, err := parseArguments(arguments)
	if err != nil {
		return err
	}
	if c.show != "" {
		showList(stdout, c.show)
		return nil
	}
	log.Level = c.level()
	for _, warning := range c.warnings {
		log.Print(cmdutil.LogWarning, "%s", warning)
	}
	conversion := &conversion{command: c, log: log, context: ctx, stdout: stdout}
	err = conversion.run()
	switch {
	case err != nil && !(ctx.Err() != nil && errors.Is(err, context.Canceled)):
		return err
	case ctx.Err() != nil:
		return ctx.Err()
	case conversion.tooManyErrors():
		return errTooManyBad
	}
	return nil
}

const helpText = `Usage: ffmpeg [general options] {[input options] -i INPUT}... {[output options] OUTPUT}...

The name "-" is the standard input or output. The options of a file are before its name. To use an option for only
some streams, add a selection to its name. For example, -c:a is the codec for all audio, and -c:v:0 for the first video.

Options for the format of a file:
  -f FORMAT           the file format
  -c CODEC            the codec, or "copy" to keep the stream
  -an, -vn            no audio, no video
  -ss, -t, -to TIME   the start, the duration and the end, in seconds or as hours:minutes:seconds

Options for an output file:
  -map INPUT[:STREAM] use this stream of an input, for example 0:a:1; -map [LABEL] uses the output of a filter
  -af, -vf FILTERS    the filters for the audio or the video
  -ar RATE, -ac CHANNELS, -ch_layout LAYOUT, -sample_fmt FORMAT   change the format of the audio
  -s WIDTHxHEIGHT, -r RATE, -pix_fmt FORMAT, -aspect RATIO        change the format of the video
  -frames COUNT       the number of frames to write
  -shortest           stop at the end of the shortest stream
  -fs BYTES           the largest size of the file
  -metadata KEY=VALUE          a metadata tag of the output
  -map_metadata -1    do not copy the metadata of the input
  -keep_metadata KEY  keep a tag that describes the original encoder
  -bitexact           do not write the name of the program or the date

Options for an input file:
  -itsoffset TIME     add this time to all times of the file
  -stream_loop COUNT  read the file again this number of times; -1 has no limit
  -re                 read the file at its usual speed, for a live output; -readrate SPEED sets a different speed

Options for an input file that has no header:
  -ar RATE, -ac CHANNELS, -ch_layout LAYOUT   the format of the audio
  -s WIDTHxHEIGHT, -r RATE, -pix_fmt FORMAT   the format of the video

Options for a device, such as a graphics card:
  -hwaccel TYPE       before an input file: decode the video on a device of this type; "auto" uses any device
  -hwaccel_device NAME, -hwaccel_output_format FORMAT   the device, and the format of the decoded frames
  -init_hw_device TYPE[=NAME][:DEVICE][,KEY=VALUE...]   open a device; -init_hw_device list shows the types
  -filter_hw_device NAME                                the device for the filters

General options:
  -y                  replace an existing output file
  -filter_complex GRAPH   filters with several inputs or outputs, for example "[0:v][1:v]hstack[v]"
  -sdp_file FILE      write the description of the RTP outputs to a file instead of the standard output
  -v LEVEL            the messages to show: quiet, error, warning or info
  -version, -formats, -encoders, -decoders, -filters, -protocols, -pix_fmts, -sample_fmts, -hwaccels   show a list

Private options of the file formats:
`

// showList writes a list to the output.
//
// Parameters:
//   - w: the output.
//   - name: the name of the option, without "-".
func showList(w io.Writer, name string) {
	switch name {
	case "h":
		fmt.Fprint(w, helpText)
		private := map[string]bool{}
		for d := range avformat.Demuxers() {
			if len(d.Options) > 0 && !private[strings.Join(d.Options, " ")] {
				private[strings.Join(d.Options, " ")] = true
				fmt.Fprintf(w, "  input %s: -%s\n", d.Name, strings.Join(d.Options, ", -"))
			}
		}
		for m := range avformat.Muxers() {
			if len(m.Options) > 0 {
				fmt.Fprintf(w, "  output %s: -%s\n", m.Name, strings.Join(m.Options, ", -"))
			}
		}
	case "hwaccels":
		showDeviceTypes(w, "Hardware acceleration methods")
	case "init_hw_device":
		showDeviceTypes(w, "Supported hardware device types")
	default:
		cmdutil.ShowList(w, "ffmpeg", name)
	}
}
