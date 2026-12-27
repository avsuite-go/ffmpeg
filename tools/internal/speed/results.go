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

package speed

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Usage is the time that a command needs.
type Usage struct {
	Wall      float64 // The time from the start to the end, in seconds.
	Processor float64 // The time of all processor cores together, in seconds.
}

// Result is the measurement of one case in one mode.
type Result struct {
	Case     string
	Mode     Mode
	Original Usage
	Port     Usage // Zero if the port cannot do the work. The same applies to Original.
	Date     string
	Commit   string // The commit of the port.
	Machine  string
}

var header = []string{
	"case", "mode", "original_seconds", "original_cpu_seconds", "port_seconds", "port_cpu_seconds", "date", "commit", "machine",
}

// Read reads the results file. A file that does not exist has no results.
//
// Parameters:
//   - path: the path of the file.
func Read(path string) ([]Result, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	reader := csv.NewReader(bytes.NewReader(data))
	reader.FieldsPerRecord = len(header)
	rows, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(rows) == 0 || !slices.Equal(rows[0], header) {
		return nil, fmt.Errorf("%s: the first line must be %s", path, strings.Join(header, ","))
	}
	var results []Result
	for i, row := range rows[1:] {
		result, err := parse(row)
		if err != nil {
			return nil, fmt.Errorf("%s, result %d: %w", path, i+1, err)
		}
		results = append(results, result)
	}
	return results, nil
}

// parse reads one line of the results file.
//
// Parameters:
//   - row: the fields of the line.
func parse(row []string) (Result, error) {
	result := Result{Case: row[0], Mode: Mode(row[1]), Date: row[6], Commit: row[7], Machine: row[8]}
	for i, field := range []*float64{&result.Original.Wall, &result.Original.Processor, &result.Port.Wall, &result.Port.Processor} {
		value, err := strconv.ParseFloat(row[2+i], 64)
		if err != nil {
			return result, err
		}
		*field = value
	}
	if position(result) < 0 {
		return result, fmt.Errorf("unknown case %q in mode %q", result.Case, result.Mode)
	}
	return result, nil
}

// Write writes the results file in the sequence of the dashboard.
//
// Parameters:
//   - path: the path of the file.
//   - results: the results.
func Write(path string, results []Result) error {
	results = slices.Clone(results)
	slices.SortFunc(results, func(a, b Result) int { return position(a) - position(b) })
	var buffer bytes.Buffer
	writer := csv.NewWriter(&buffer)
	rows := [][]string{header}
	number := func(value float64) string { return strconv.FormatFloat(value, 'f', 3, 64) }
	for _, r := range results {
		rows = append(rows, []string{
			r.Case, string(r.Mode), number(r.Original.Wall), number(r.Original.Processor), number(r.Port.Wall), number(r.Port.Processor),
			r.Date, r.Commit, r.Machine,
		})
	}
	if err := writer.WriteAll(rows); err != nil {
		return err
	}
	return os.WriteFile(path, buffer.Bytes(), 0o644)
}

// Merge puts new results in the place of the old results for the same case and mode.
//
// Parameters:
//   - old, new: the results.
func Merge(old, new []Result) []Result {
	merged := slices.Clone(new)
	for _, result := range old {
		if _, found := find(new, result.Case, result.Mode); !found {
			merged = append(merged, result)
		}
	}
	return merged
}

// find gives the result for a case and a mode.
//
// Parameters:
//   - results: the results.
//   - id: the case.
//   - mode: the mode.
func find(results []Result, id string, mode Mode) (Result, bool) {
	i := slices.IndexFunc(results, func(r Result) bool { return r.Case == id && r.Mode == mode })
	if i < 0 {
		return Result{}, false
	}
	return results[i], true
}

// position gives the place of a result in the dashboard, or -1 if the dashboard does not have it.
//
// Parameters:
//   - result: the result.
func position(result Result) int {
	i := slices.IndexFunc(Cases, func(c Case) bool { return c.ID == result.Case })
	if i < 0 {
		return -1
	}
	mode := slices.Index(FindGroup(Cases[i].Group).Modes, result.Mode)
	if mode < 0 {
		return -1
	}
	return i*3 + mode
}
