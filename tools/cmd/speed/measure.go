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

package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/avsuite-go/ffmpeg/tools/internal/speed"
)

// settings are the flags of the command "measure".
type settings struct {
	programs map[string][2]string // For "ffmpeg" and "magick", the paths of the original and of the port.
	clips    string
	runs     int
	date     string
	commit   string
	machine  string
}

// measure does the cases that the flags select, and adds the results to the results file.
//
// Parameters:
//   - args: the flags.
func measure(args []string) error {
	flags := flag.NewFlagSet("speed measure", flag.ContinueOnError)
	ffmpeg := flags.String("ffmpeg", "", "the original ffmpeg")
	ffmpegGo := flags.String("ffmpeg-go", "", "the ffmpeg of the port")
	magick := flags.String("magick", "", "the original magick")
	picmagic := flags.String("picmagic", "", "the picmagic of the port")
	s := settings{}
	flags.StringVar(&s.clips, "clips", "", "the directory from scripts/make-speed-clips.sh")
	flags.IntVar(&s.runs, "runs", 5, "the number of runs of each program")
	flags.StringVar(&s.commit, "commit", "", "the commit of the port")
	flags.StringVar(&s.machine, "machine", "", "a description of the computer")
	pattern := flags.String("cases", "", "a regular expression that selects the cases")
	mode := flags.String("mode", string(speed.OneCore)+","+string(speed.AllCores), "the modes, with commas between them")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if s.clips == "" || s.commit == "" || s.machine == "" {
		return errors.New("-clips, -commit and -machine are necessary")
	}
	selected, err := regexp.Compile(*pattern)
	if err != nil {
		return err
	}
	s.date = time.Now().UTC().Format(time.DateOnly)
	s.programs = map[string][2]string{"ffmpeg": {*ffmpeg, *ffmpegGo}, "magick": {*magick, *picmagic}}

	// Save after each case, so that an interruption does not lose the work.
	for _, c := range speed.Cases {
		group := speed.FindGroup(c.Group)
		for _, m := range group.Modes {
			if !selected.MatchString(c.ID) || !slices.Contains(strings.Split(*mode, ","), string(m)) {
				continue
			}
			result, err := s.compare(c, group.Program, m)
			if err != nil {
				return err
			}
			old, err := speed.Read(resultsPath)
			if err != nil {
				return err
			}
			if err := speed.Write(resultsPath, speed.Merge(old, []speed.Result{result})); err != nil {
				return err
			}
			fmt.Printf("%-20s %-9s original %7.3f s (CPU %7.3f), port %7.3f s (CPU %7.3f)\n", c.ID, m,
				result.Original.Wall, result.Original.Processor, result.Port.Wall, result.Port.Processor)
		}
	}
	return render()
}

// compare measures one case with both programs. The programs alternate, so that a change in the speed of the computer has the
// same effect on both.
//
// Parameters:
//   - c: the case.
//   - program: "ffmpeg" or "magick".
//   - mode: the mode.
func (s *settings) compare(c speed.Case, program string, mode speed.Mode) (speed.Result, error) {
	result := speed.Result{Case: c.ID, Mode: mode, Date: s.date, Commit: s.commit, Machine: s.machine}
	var usages [2][]speed.Usage
	var failures [2]error
	// The first run is not measured. It puts the files in the memory cache and finds work that a program cannot do.
	for run := range s.runs + 1 {
		for i, path := range s.programs[program] {
			if failures[i] != nil {
				continue
			}
			usage, err := s.execute(path, c, mode)
			if err != nil {
				failures[i] = err
				fmt.Fprintf(os.Stderr, "%s: %v\n", c.ID, err)
			} else if run > 0 {
				usages[i] = append(usages[i], usage)
			}
		}
	}
	if failures[0] != nil && failures[1] != nil {
		return result, fmt.Errorf("%s: the two programs failed", c.ID)
	}
	if failures[0] == nil {
		result.Original = median(usages[0])
	}
	if failures[1] == nil {
		result.Port = median(usages[1])
	}
	return result, nil
}

// execute does a case one time and gives the time that it needs. A program that writes an error message fails, because it possibly
// did only a part of the work.
//
// Parameters:
//   - path: the program.
//   - c: the case.
//   - mode: the mode.
func (s *settings) execute(path string, c speed.Case, mode speed.Mode) (speed.Usage, error) {
	out, err := os.MkdirTemp("", "speed")
	if err != nil {
		return speed.Usage{}, err
	}
	defer os.RemoveAll(out)
	path, err = filepath.Abs(path)
	if err != nil {
		return speed.Usage{}, err
	}
	arguments := append([]string{path}, strings.Fields(strings.ReplaceAll(c.Args, "{out}", filepath.ToSlash(out)))...)
	if mode == speed.OneCore {
		// Both programs find the number of permitted cores and start the correct number of threads.
		arguments = append([]string{"taskset", "--cpu-list", "1"}, arguments...)
	}
	command := exec.Command(arguments[0], arguments[1:]...)
	command.Dir = s.clips
	var messages bytes.Buffer
	command.Stderr = &messages
	start := time.Now()
	err = command.Run()
	wall := time.Since(start)
	if err != nil {
		return speed.Usage{}, fmt.Errorf("%s: %w: %s", path, err, &messages)
	}
	if messages.Len() > 0 {
		return speed.Usage{}, fmt.Errorf("%s: %s", path, &messages)
	}
	processor := command.ProcessState.UserTime() + command.ProcessState.SystemTime()
	return speed.Usage{Wall: wall.Seconds(), Processor: processor.Seconds()}, nil
}

// median gives the usage of the run with the median wall time.
//
// Parameters:
//   - usages: the runs.
func median(usages []speed.Usage) speed.Usage {
	slices.SortFunc(usages, func(a, b speed.Usage) int {
		if a.Wall < b.Wall {
			return -1
		}
		return 1
	})
	return usages[len(usages)/2]
}
