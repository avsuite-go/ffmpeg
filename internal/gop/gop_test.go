// Tests for the sequence of the pictures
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

package gop

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// frameTime is the time from one test frame to the next.
const frameTime = 10

// mostRemaining is much smaller than the number of pictures in the test streams.
const mostRemaining = 16

// run sends frames through a queue as an encoder does. The result contains the pictures in the order of the output.
//
// Parameters:
//   - t: the test.
//   - s: the structure of the groups.
//   - count: the number of frames.
//   - busy: the number of pictures that the encoder can have at the same time.
//   - forced: the numbers of the frames that must be key pictures.
func run(t *testing.T, s Structure, count, busy int, forced ...int) (all []*Picture[int]) {
	t.Helper()
	q := NewQueue[int](s)
	var active []*Picture[int]
	last := int64(avutil.NoTimestamp)
	released := map[*Picture[int]]bool{}
	step := func(keep int) {
		for p := q.Next(); p != nil; p = q.Next() {
			for _, r := range slices.Concat(p.Backward, p.Forward, p.Kept) {
				if released[r] || r != p && r.Order >= p.Order {
					t.Fatalf("the picture %d uses the picture %d, which is not available", p.Display, r.Display)
				}
			}
			for _, r := range slices.Concat(p.Backward, p.Forward) {
				if !slices.Contains(all[len(all)-1].Kept, r) {
					t.Fatalf("the picture %d uses the picture %d, which the picture before it does not keep", p.Display, r.Display)
				}
			}
			active = append(active, p)
			all = append(all, p)
			if len(active) >= busy {
				break
			}
		}
		for len(active) > keep {
			p := active[0]
			active = active[1:]
			time := q.DecodingTime(p)
			if time <= last || time > p.PTS {
				t.Errorf("the picture %d with the time %d has the decoding time %d after %d", p.Display, p.PTS, time, last)
			}
			last = time
			for _, u := range q.Complete(p) {
				released[u] = true
			}
		}
	}
	for i := range count {
		f := &avutil.Frame{PTS: int64(i) * frameTime}
		if slices.Contains(forced, i) {
			f.Picture = avutil.PictureI
		}
		q.Add(f)
		step(busy - 1)
	}
	q.End()
	for before := -1; before != len(all); {
		before = len(all)
		step(0)
	}
	if len(all) != count {
		t.Errorf("%d of %d pictures", len(all), count)
	}
	if remaining := len(q.Pictures()); remaining > mostRemaining {
		t.Errorf("%d pictures stay in the queue", remaining)
	}
	return all
}

// describe writes the types and the input numbers of pictures.
//
// Parameters:
//   - all: the pictures.
func describe(all []*Picture[int]) string {
	text := []string{}
	for _, p := range all {
		text = append(text, fmt.Sprintf("%c%d", "KIPB"[p.Type], p.Display))
	}
	return strings.Join(text, " ")
}

// TestOrder compares the types and the order with the order of FFmpeg.
func TestOrder(t *testing.T) {
	full := Limits{Backward: 1, Forward: 1, KeepsB: true, IntraNotKey: true}
	for _, test := range []struct {
		name   string
		limits Limits
		choice Choice
		count  int
		forced []int
		want   string
	}{
		{"intra", Limits{}, Choice{Size: 10, B: 2}, 3, nil, "K0 K1 K2"},
		{"predicted", full, Choice{Size: 3}, 7, nil, "K0 P1 P2 K3 P4 P5 K6"},
		{"flat", full, Choice{Size: 30, B: 2}, 7, nil, "K0 P3 B1 B2 P6 B4 B5"},
		{"end", full, Choice{Size: 30, B: 2}, 6, nil, "K0 P3 B1 B2 P5 B4"},
		{"levels", full, Choice{Size: 30, B: 3, Depth: 2}, 5, nil, "K0 P4 B2 B1 B3"},
		{"forced", full, Choice{Size: 30, B: 2}, 6, []int{2}, "K0 P1 K2 P5 B3 B4"},
		{"keys", full, Choice{Size: 4, B: 2}, 8, nil, "K0 P3 B1 B2 K4 P7 B5 B6"},
		{"open", full, Choice{Size: 3, B: 2, KeyInterval: 1}, 7, nil, "K0 I3 B1 B2 P5 B4 K6"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := describe(run(t, NewStructure(test.limits, test.choice), test.count, 2, test.forced...)); got != test.want {
				t.Errorf("got %s, want %s", got, test.want)
			}
		})
	}
}

// TestReferences makes streams with many structures. It examines the memory for references of each picture.
func TestReferences(t *testing.T) {
	for _, many := range []bool{false, true} {
		for b := range 8 {
			for depth := 1; depth <= 4; depth++ {
				for _, size := range []int{1, 2, 5, 12, 100} {
					l := Limits{Backward: 1, Forward: 1, KeepsB: true, IntraNotKey: true, ManyBackwards: many}
					if many {
						l.Backward = 3
					}
					s := NewStructure(l, Choice{Size: size, B: b, Depth: depth, KeyInterval: 2})
					for _, p := range run(t, s, 60, 1+b%3, 17, 18, 40) {
						if most := s.Kept(); s.Size > 1 && len(p.Kept) > most {
							t.Errorf("%+v: the picture %d keeps %d pictures, more than %d", s, p.Display, len(p.Kept), most)
						}
						if p.Type == Key != (p.Previous == nil) {
							t.Errorf("%+v: the picture %d has an incorrect previous picture", s, p.Display)
						}
					}
				}
			}
		}
	}
}
