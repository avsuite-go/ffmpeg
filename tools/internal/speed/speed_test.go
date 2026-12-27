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
	"path/filepath"
	"strings"
	"testing"
)

// sample gives a result with a time factor of 1.5 for the wall time and 3 for the CPU time.
func sample() Result {
	return Result{Case: "decode-h264", Mode: OneCore, Original: Usage{2, 2}, Port: Usage{3, 6},
		Date: "2026-01-02", Commit: "abc", Machine: "computer, with a comma"}
}

// TestCases makes sure that each case has a different name, a group and work to do.
func TestCases(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range Cases {
		if seen[c.ID] {
			t.Errorf("%s occurs two times", c.ID)
		}
		seen[c.ID] = true
		FindGroup(c.Group)
		if c.Units <= 0 || c.Args == "" {
			t.Errorf("%s is not complete", c.ID)
		}
	}
}

// TestFile writes results, reads them again and replaces one.
func TestFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "results.csv")
	if results, err := Read(path); err != nil || results != nil {
		t.Fatalf("a missing file gives %v, %v", results, err)
	}
	second := sample()
	second.Mode = AllCores
	if err := Write(path, []Result{second, sample()}); err != nil {
		t.Fatal(err)
	}
	results, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0] != sample() || results[1] != second {
		t.Fatalf("got %+v", results)
	}
	changed := sample()
	changed.Port.Wall = 1
	merged := Merge(results, []Result{changed})
	if got, _ := find(merged, changed.Case, OneCore); len(merged) != 2 || got != changed {
		t.Fatalf("got %+v", merged)
	}
}

// TestUnknownCase makes sure that a result without a place in the dashboard is an error.
func TestUnknownCase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "results.csv")
	result := sample()
	result.Mode = Graphics
	if err := Write(path, []Result{result}); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path); err == nil {
		t.Fatal("no error")
	}
}

// TestDescribe examines the limits of the colors.
func TestDescribe(t *testing.T) {
	for _, test := range []struct {
		factor float64
		want   string
	}{
		{0, "–"}, {0.5, "🟢 2.0× faster"}, {0.9, "🟢 1.1× faster"}, {0.92, "⚪ same"}, {1.1, "⚪ same"}, {1.2, "🟠 1.2× slower"}, {1.94, "🟠 1.9× slower"}, {1.96, "🔴 2.0× slower"}, {2, "🔴 2.0× slower"},
	} {
		if got := speedText(test.factor); got != test.want {
			t.Errorf("%v: got %q, want %q", test.factor, got, test.want)
		}
	}
}

// TestRender examines the lines of the dashboard, also for work that the original cannot do.
func TestRender(t *testing.T) {
	missing := sample()
	missing.Case, missing.Original = "decode-hevc", Usage{}
	text := Render([]Result{sample(), missing})
	for _, want := range []string{
		"| Read video | 🟠 1.5× slower | – | – |",
		"| H.264 | 120 | 80 | 🟠 1.5× slower | 2.00 s | 6.00 s | 🔴 3.0× more |",
		"| HEVC | not possible | 80 | – | – | 6.00 s | – |",
		"Measured on 2026-01-02: computer, with a comma.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the dashboard does not contain %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "## Four cores") {
		t.Error("the dashboard has a part without results")
	}
}
