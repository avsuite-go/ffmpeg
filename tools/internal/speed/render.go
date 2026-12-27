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
	"fmt"
	"math"
	"slices"
	"strings"
)

// The limits for the colors. A factor of 2 means that the port needs two times as long as the original.
const (
	sameLimit = 1.10 // Smaller differences can come from the measurement.
	slowLimit = 2.00
)

// The marks for the colors. GitHub removes colors from Markdown, so the dashboard uses characters that have a color.
const (
	markFaster     = "🟢"
	markSame       = "⚪"
	markSlower     = "🟠"
	markMuchSlower = "🔴"
)

const introduction = `# Speed dashboard

This page compares the speed of the Go ports with the speed of the original programs: FFmpeg and ImageMagick. Both programs do the same work on the same computer.

| Mark | Meaning |
| --- | --- |
| 🟢 | The port is more than 10% better |
| ⚪ | The difference is 10% or less |
| 🟠 | The port is worse, but by less than two times |
| 🔴 | The port is two times worse, or more |

**Speed** is the work in each second. More is better. **CPU time** is the time that all processor cores together need for the full work. Less is better.
`

const footer = `
[DETAILS.md](DETAILS.md) tells you how we measure, and how to bring this page up to date.
`

// modeTexts gives each mode its heading and its explanation.
var modeTexts = []struct {
	mode              Mode
	heading, contents string
}{
	{OneCore, "One core", "Each program can use only one processor core."},
	{AllCores, "Four cores", "Each program can use all four processor cores."},
	{Graphics, "Graphics card", "The graphics card does the work, and the frames stay in its memory. PictureMagic does not use graphics cards. " +
		"\"Not possible\" shows that the program cannot do the work with this graphics driver."},
}

// Render writes the dashboard as Markdown.
//
// Parameters:
//   - results: the results.
func Render(results []Result) string {
	var text strings.Builder
	text.WriteString(introduction)
	writeSummary(&text, results)
	for _, mode := range modeTexts {
		if !slices.ContainsFunc(results, func(r Result) bool { return r.Mode == mode.mode }) {
			continue
		}
		fmt.Fprintf(&text, "\n## %s\n\n%s %s\n", mode.heading, mode.contents, origin(results, mode.mode))
		for _, group := range Groups {
			writeGroup(&text, results, group, mode.mode)
		}
	}
	text.WriteString(footer)
	return text.String()
}

// writeSummary writes the table with the mean speed of each group.
//
// Parameters:
//   - text: receives the table.
//   - results: the results.
func writeSummary(text *strings.Builder, results []Result) {
	text.WriteString("\n## Summary\n\nThis is the mean speed of the port in each group, compared with the original.\n\n| Work |")
	for _, mode := range modeTexts {
		fmt.Fprintf(text, " %s |", mode.heading)
	}
	text.WriteString("\n| --- |" + strings.Repeat(" --- |", len(modeTexts)) + "\n")
	for _, group := range Groups {
		row, measured := "| "+group.Name+" |", false
		for _, mode := range modeTexts {
			factor := meanFactor(results, group, mode.mode)
			row += " " + speedText(factor) + " |"
			measured = measured || factor > 0
		}
		if measured {
			text.WriteString(row + "\n")
		}
	}
}

// meanFactor gives the geometric mean of the time factors in a group, or 0 without results. With a geometric mean, "two times
// faster" and "two times slower" cancel each other.
//
// Parameters:
//   - results: the results.
//   - group: the group.
//   - mode: the mode.
func meanFactor(results []Result, group Group, mode Mode) float64 {
	sum, count := 0.0, 0
	for _, c := range Cases {
		if result, found := find(results, c.ID, mode); found && c.Group == group.Name {
			if factor := ratio(result.Port.Wall, result.Original.Wall); factor > 0 {
				sum += math.Log(factor)
				count++
			}
		}
	}
	if count == 0 {
		return 0
	}
	return math.Exp(sum / float64(count))
}

// writeGroup writes the table of a group for one mode. It writes nothing if there are no results.
//
// Parameters:
//   - text: receives the table.
//   - results: the results.
//   - group: the group.
//   - mode: the mode.
func writeGroup(text *strings.Builder, results []Result, group Group, mode Mode) {
	started := false
	for _, c := range Cases {
		result, found := find(results, c.ID, mode)
		if !found || c.Group != group.Name {
			continue
		}
		if !started {
			started = true
			fmt.Fprintf(text, "\n### %s\n\n| Work | %s, %s | Go, %[3]s | Speed of the port | %[2]s, CPU time | Go, CPU time | CPU time of the port |\n",
				group.Name, group.Original, group.Unit)
			text.WriteString("| --- | ---: | ---: | --- | ---: | ---: | --- |\n")
		}
		fmt.Fprintf(text, "| %s | %s | %s | %s | %s | %s | %s |\n", c.Name,
			rate(c.Units, result.Original), rate(c.Units, result.Port), speedText(ratio(result.Port.Wall, result.Original.Wall)),
			seconds(result.Original), seconds(result.Port), processorText(ratio(result.Port.Processor, result.Original.Processor)))
	}
}

// origin tells where and when the results of a mode were measured.
//
// Parameters:
//   - results: the results.
//   - mode: the mode.
func origin(results []Result, mode Mode) string {
	var machines, dates []string
	for _, r := range results {
		if r.Mode == mode {
			machines = append(machines, r.Machine)
			dates = append(dates, r.Date)
		}
	}
	slices.Sort(machines)
	slices.Sort(dates)
	date := dates[0]
	if last := dates[len(dates)-1]; last != date {
		date += " to " + last
	}
	return fmt.Sprintf("Measured on %s: %s.", date, strings.Join(slices.Compact(machines), "; "))
}

// ratio gives the quotient of two times, or 0 if one of them is not known.
//
// Parameters:
//   - port, original: the times.
func ratio(port, original float64) float64 {
	if port <= 0 || original <= 0 {
		return 0
	}
	return port / original
}

// mark gives the color for a time factor.
//
// Parameters:
//   - factor: the time of the port, divided by the time of the original.
func mark(factor float64) string {
	switch {
	case factor*sameLimit < 1:
		return markFaster
	case factor <= sameLimit:
		return markSame
	case math.Round(factor*10)/10 < slowLimit: // The dashboard shows one decimal. The color must agree with it.
		return markSlower
	}
	return markMuchSlower
}

// describe gives the color and the text for a time factor.
//
// Parameters:
//   - factor: the time of the port, divided by the time of the original. 0 if it is not known.
//   - better, worse: the words for a factor below and above 1.
func describe(factor float64, better, worse string) string {
	if factor == 0 {
		return "–"
	}
	color := mark(factor)
	switch {
	case color == markSame:
		return color + " same"
	case factor < 1:
		return fmt.Sprintf("%s %.1f× %s", color, 1/factor, better)
	}
	return fmt.Sprintf("%s %.1f× %s", color, factor, worse)
}

// speedText describes the speed for a time factor.
//
// Parameters:
//   - factor: the time factor.
func speedText(factor float64) string { return describe(factor, "faster", "slower") }

// processorText describes the CPU time for a time factor.
//
// Parameters:
//   - factor: the time factor.
func processorText(factor float64) string { return describe(factor, "less", "more") }

// rate gives the work in each second as text.
//
// Parameters:
//   - units: the quantity of work.
//   - usage: the time.
func rate(units int, usage Usage) string {
	if usage.Wall <= 0 {
		return "not possible"
	}
	value := float64(units) / usage.Wall
	if value < 10 {
		return fmt.Sprintf("%.1f", value)
	}
	return fmt.Sprintf("%.0f", value)
}

// seconds gives the CPU time as text.
//
// Parameters:
//   - usage: the time.
func seconds(usage Usage) string {
	if usage.Wall <= 0 {
		return "–"
	}
	return fmt.Sprintf("%.2f s", usage.Processor)
}
