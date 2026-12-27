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

// Command speed maintains the speed dashboard, which compares the ports with the original programs.
//
// Usage, from the repository root:
//
//	speed measure [flags]    measure, put the results in speed/results.csv and write the dashboard again
//	speed render             write the dashboard again from the results
//	speed check              check that the dashboard and the results agree
//	speed list               show the names of the cases
//
// "speed measure -h" shows the flags. speed/DETAILS.md describes the procedure.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/avsuite-go/ffmpeg/tools/internal/speed"
)

const (
	resultsPath   = "speed/results.csv"
	dashboardPath = "speed/README.md"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "speed:", err)
		os.Exit(1)
	}
}

// run does one command.
//
// Parameters:
//   - args: the command line without the program name.
func run(args []string) error {
	switch {
	case len(args) >= 1 && args[0] == "measure":
		return measure(args[1:])
	case len(args) == 1 && args[0] == "render":
		return render()
	case len(args) == 1 && args[0] == "check":
		return check()
	case len(args) == 1 && args[0] == "list":
		for _, c := range speed.Cases {
			fmt.Println(c.ID)
		}
		return nil
	}
	return errors.New("usage: speed measure [flags] | render | check | list")
}

// render writes the dashboard from the results file.
func render() error {
	results, err := speed.Read(resultsPath)
	if err != nil {
		return err
	}
	return os.WriteFile(dashboardPath, []byte(speed.Render(results)), 0o644)
}

// check makes sure that nobody changed only the dashboard or only the results.
func check() error {
	results, err := speed.Read(resultsPath)
	if err != nil {
		return err
	}
	dashboard, err := os.ReadFile(dashboardPath)
	if err != nil {
		return err
	}
	if string(dashboard) != speed.Render(results) {
		return fmt.Errorf("%s does not agree with %s: run \"go run ./tools/cmd/speed render\"", dashboardPath, resultsPath)
	}
	return nil
}
