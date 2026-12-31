// Text with parts that a filter calculates for each frame
// Copyright (c) 2011 Stefano Sabatini
// Copyright (c) 2010 S.N. Hemanth Meenakshisundaram
// Copyright (c) 2003 Gustavo Sverzut Barbieri <gsbarbieri@yahoo.com.br>
//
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

// Ported to Go from libavfilter/textutils.c in FFmpeg 9.1.

package text

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/strftime"
)

// maxArguments is the largest number of parts in the braces of a template. A call ignores the parts after it.
const maxArguments = 15

// function is a function that a template can call.
type function struct {
	least, most int // The numbers of arguments that are permitted.
	call        func(name string, arguments []string) (string, error)
}

// expand replaces the calls of functions in a template, such as "%{pts:hms}", with their results. A backslash makes the
// next character a usual character.
//
// Parameters:
//   - template: the text.
//   - functions: the functions and their names.
func expand(template string, functions map[string]function) (string, error) {
	var out strings.Builder
	for template != "" {
		c := template[0]
		template = template[1:]
		switch {
		case c == '\\' && template != "":
			out.WriteByte(template[0])
			template = template[1:]
		case c == '%':
			text, rest, err := expandCall(template, functions)
			if err != nil {
				return "", err
			}
			out.WriteString(text)
			template = rest
		default:
			out.WriteByte(c)
		}
	}
	return out.String(), nil
}

// expandCall calculates the call of a function.
//
// Parameters:
//   - template: the text after the percent sign.
//   - functions: refer to [expand].
//
// The results are the text for the call, and the template after the call.
func expandCall(template string, functions map[string]function) (text, rest string, err error) {
	if !strings.HasPrefix(template, "{") {
		return "", "", fmt.Errorf("stray %% near '%s'", template)
	}
	var parts []string
	for rest = template; rest[0] != '}'; {
		var part string
		part, rest = avutil.NextToken(rest[1:], ":}")
		if rest == "" {
			return "", "", fmt.Errorf("unterminated %%{} near '%s'", template)
		}
		if parts = append(parts, part); len(parts) > maxArguments {
			parts = parts[:maxArguments]
		}
	}
	name, arguments := parts[0], parts[1:]
	f, ok := functions[name]
	switch {
	case !ok:
		return "", "", fmt.Errorf("%%{%s} is not known", name)
	case len(arguments) < f.least:
		return "", "", fmt.Errorf("%%{%s} requires at least %d arguments", name, f.least)
	case len(arguments) > f.most:
		return "", "", fmt.Errorf("%%{%s} requires at most %d arguments", name, f.most)
	}
	text, err = f.call(name, arguments)
	return text, rest[1:], err
}

// usualDate is the pattern for a date without a pattern.
const usualDate = "%Y-%m-%d %H:%M:%S"

// formatTime makes the text for the time of a frame.
//
// Parameters:
//   - seconds: the time. It can be NaN.
//   - format: the name of the format.
//   - delta: a duration that the function adds.
//   - pattern: the pattern for the formats "localtime" and "gmtime".
func formatTime(seconds float64, format, delta, pattern string) (string, error) {
	offset, err := avutil.ParseDuration(delta)
	if err != nil {
		return "", fmt.Errorf("invalid delta '%s'", delta)
	}
	seconds += float64(offset) / 1e6
	switch format {
	case "flt":
		return avutil.Format("%.6f", seconds), nil
	case "hms", "hms24hh":
		if math.IsNaN(seconds) {
			return " ??:??:??.???", nil
		}
		ms, sign := int64(math.RoundToEven(seconds*1000)), ' '
		if ms < 0 {
			ms, sign = -ms, '-'
		}
		if format == "hms24hh" {
			ms %= 24 * 60 * 60 * 1000
		}
		return fmt.Sprintf("%c%02d:%02d:%02d.%03d", sign, ms/(60*60*1000), ms/(60*1000)%60, ms/1000%60, ms%1000), nil
	case "localtime":
		return strftime.Format(pattern, time.Unix(int64(seconds), 0)), nil
	case "gmtime":
		return strftime.Format(pattern, time.Unix(int64(seconds), 0).UTC()), nil
	}
	return "", fmt.Errorf("invalid format '%s'", format)
}

// formatDate makes the text for a date. The conversion %N in the pattern gives the fraction of the second. A digit from 1
// to 6 before the N is the number of decimals.
//
// Parameters:
//   - pattern: the pattern.
//   - now: the date.
func formatDate(pattern string, now time.Time) string {
	var out strings.Builder
	for {
		before, after, found := strings.Cut(pattern, "%")
		out.WriteString(before)
		if !found {
			return strftime.Format(out.String(), now)
		}
		conversion := strings.TrimLeft(after, "0123456789")
		width := after[:len(after)-len(conversion)]
		switch {
		case strings.HasPrefix(conversion, "N"):
			decimals := 3
			if len(width) == 1 {
				decimals = min(max(int(width[0]-'0'), 1), 6)
			}
			out.WriteString(fmt.Sprintf("%06d", now.Nanosecond()/1000)[:decimals])
			pattern = conversion[1:]
		case strings.HasPrefix(after, "%"):
			out.WriteString("%%")
			pattern = after[1:]
		default:
			out.WriteString("%" + width)
			pattern = conversion
		}
	}
}

// formatInteger makes the text for the integer part of a number.
//
// Parameters:
//   - v: the number.
//   - format: the format: "x", "X", "d" or "u".
//   - digits: the smallest number of characters. Zeros fill the space.
func formatInteger(v float64, format string, digits int) (string, error) {
	if format == "" || !strings.Contains("xXdu", format[:1]) {
		return "", fmt.Errorf("invalid format '%.1s' specified, allowed values: 'x', 'X', 'd', 'u'", format)
	}
	if !(v > math.MinInt32-1 && v < math.MaxInt32+1) {
		return "", errors.New("conversion of floating-point result to int failed")
	}
	n := int32(v)
	switch format[0] {
	case 'd':
		return fmt.Sprintf("%0*d", digits, n), nil
	case 'u':
		return fmt.Sprintf("%0*d", digits, uint32(n)), nil
	}
	return fmt.Sprintf("%0*"+format[:1], digits, uint32(n)), nil
}

// parseDigits reads the number of characters for [formatInteger]. The function ignores the text after the number.
//
// Parameters:
//   - text: the number.
func parseDigits(text string) (int, error) {
	digits := strings.TrimLeft(text, " \t\n\r\f\v")
	end := len(digits) - len(strings.TrimLeft(digits, "0123456789"))
	n, err := strconv.Atoi(digits[:end])
	if err != nil {
		return 0, fmt.Errorf("invalid number of positions to print: '%s'", text)
	}
	const most = 1 << 16 // This limits the memory.
	return min(n, most), nil
}
