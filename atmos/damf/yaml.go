// Copyright 2025-2026 Rainbaby
//
// This file is part of ffmpeg-go.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Ported to Go from src/damf.rs in truehdd 0.8.0.

package damf

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/avsuite-go/ffmpeg/atmos/oamd"
	"github.com/avsuite-go/ffmpeg/avformat"
	"github.com/avsuite-go/ffmpeg/avutil"
)

const (
	audioExtension    = "." + extension + ".audio"
	metadataExtension = "." + extension + ".metadata"

	version     = "0.5.1" // The version of the format.
	firstObject = 10      // The number of the first object. The smaller numbers are for the usual bed.
)

var (
	warpModes = [4]string{"normal", "warping", "ProLogicIIx", "LoRo"}
	// trimNames has the name of each group of loudspeaker layouts. Refer to [oamd.TrimCount].
	trimNames = [oamd.TrimCount]string{
		"NoSurroundsNoHeights", "SomeSurroundsNoHeights", "ManySurroundsNoHeights",
		"NoSurroundsSomeHeights", "SomeSurroundsSomeHeights", "ManySurroundsSomeHeights",
		"NoSurroundsManyHeights", "SomeSurroundsManyHeights", "ManySurroundsManyHeights",
	}
	zones = [8]string{"all", "no back", "no sides", "center back", "screen only", "surround only", "all", "all"}
)

// speakerID returns the number of a loudspeaker in the files.
//
// Parameters:
//   - s: the loudspeaker.
func speakerID(s oamd.Speaker) int {
	switch {
	case s < oamd.SpeakerLfh:
		return int(s)
	case s == oamd.SpeakerLts, s == oamd.SpeakerRts: // The usual bed has these channels.
		return int(s) - 2
	case s < oamd.SpeakerLts:
		return int(s) + 122
	}
	return int(s) + 120
}

// plainText matches a text that needs no quotation marks in a YAML file.
var plainText = regexp.MustCompile(`^[\pL_][\pL\pN_./()-]*( [\pL\pN_./()-]+)*$`)

// quote prepares a text for a YAML file.
//
// Parameters:
//   - text: the text.
func quote(text string) string {
	if plainText.MatchString(text) {
		return text
	}
	return "'" + strings.ReplaceAll(text, "'", "''") + "'"
}

// number writes a number that always has a decimal point.
//
// Parameters:
//   - v: the number.
func number(v float64) string {
	text := short(v)
	if !strings.Contains(text, ".") {
		text += ".0"
	}
	return text
}

// short writes a number with the smallest number of digits.
//
// Parameters:
//   - v: the number.
func short(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// describe returns the contents of the first file.
//
// Parameters:
//   - metadata: the first metadata of the stream.
func (m *muxer) describe(metadata *oamd.Metadata) string {
	var b strings.Builder
	line := func(indent int, format string, values ...any) {
		b.WriteString(strings.Repeat("  ", indent))
		fmt.Fprintf(&b, format+"\n", values...)
	}
	line(0, "version: %s", version)
	line(0, "presentations:")
	line(1, "- type: home")
	line(2, "simplified: false")
	line(2, "metadata: %s", quote(m.name+metadataExtension))
	line(2, "audio: %s", quote(m.name+audioExtension))
	line(2, "offset: 0.0")
	line(2, "fps: %s", m.frameRate)
	bed := metadata.Program.Speakers()
	if len(metadata.Program.Beds) > 0 {
		list := make([]string, len(bed))
		for i, s := range bed {
			list[i] = strconv.Itoa(int(s))
		}
		line(2, "scBedConfiguration: [%s]", strings.Join(list, ", "))
	}
	line(2, "creationTool: ffmpeg-go")
	if !m.out.BitExact {
		line(2, "creationToolVersion: %s", quote(avutil.Version))
	}
	if t := metadata.Trim; t != nil {
		line(2, "warpMode: %s", warpModes[t.Warp])
		describeTrim(line, t)
	}
	if len(bed) == 0 {
		line(2, "bedInstances: []")
	} else {
		line(2, "bedInstances:")
		line(3, "- channels:")
	}
	for _, s := range bed {
		line(5, "- channel: %v", s)
		line(6, "ID: %d", speakerID(s))
	}
	if metadata.Program.Dynamic == 0 {
		line(2, "objects: []")
	} else {
		line(2, "objects:")
	}
	for i := range metadata.Program.Dynamic {
		line(3, "- ID: %d", firstObject+i)
	}
	return b.String()
}

// describeTrim writes the changes of the levels for other loudspeaker layouts.
//
// Parameters:
//   - line: the function that writes a line.
//   - t: the changes.
func describeTrim(line func(indent int, format string, values ...any), t *oamd.Trim) {
	var isUsed bool
	for i, levels := range t.List {
		if !levels.IsCustom {
			continue
		}
		if !isUsed {
			line(2, "trimMode:")
			isUsed = true
		}
		isEmpty := true
		for _, field := range []struct {
			name  string
			value *float64
		}{
			{"centerTrim", levels.Center}, {"surroundTrim", levels.Surround}, {"heightTrim", levels.Height},
			{"frontBackBalanceOverheadFloor", levels.OverheadBalance}, {"frontBackBalanceListener", levels.ListenerBalance},
		} {
			if field.value == nil {
				continue
			}
			if isEmpty {
				line(4, "%s:", trimNames[i])
				isEmpty = false
			}
			line(6, "%s: %s", field.name, number(*field.value))
		}
		if isEmpty {
			line(4, "%s: {}", trimNames[i])
		}
	}
	if !isUsed {
		line(2, "trimMode: {}")
	}
}

// These are the properties of an event. The constants are in the order of the file.
const (
	propertyActive = iota
	propertyPosition
	propertySnap
	propertyElevation
	propertyZones
	propertySize
	propertyImportance
	propertyGain
	propertyRamp
	propertyTrimBypass
	propertyDialog
	propertyMusic
	propertyScreenFactor
	propertyDepthFactor
	propertyHeadTracking
	propertyBinaural
	propertyCount
)

// propertyNames has the name of each property in the file.
var propertyNames = [propertyCount]string{
	"active", "pos", "snap", "elevation", "zones", "size", "importance", "gain", "rampLength", "trimBypass", "dialog", "music",
	"screenFactor", "depthFactor", "headTrackMode", "binauralRenderMode",
}

// event is a new state of an object.
type event struct {
	id         int
	properties [propertyCount]string // A property is empty if the event does not have it.
}

// newEvent makes an event with all properties.
//
// Parameters:
//   - metadata: the state of all objects.
//   - object: the index of the object.
//   - update: the index of the update.
func newEvent(metadata *oamd.Metadata, object, update int) (e event) {
	block := &metadata.Objects.Blocks[object][update]
	p := &e.properties
	p[propertyActive] = strconv.FormatBool(block.Active)
	p[propertyImportance] = number(block.Priority)
	if p[propertyGain] = strconv.Itoa(block.Gain); block.Gain == oamd.MinusInfinity {
		p[propertyGain] = "-inf"
	}
	p[propertyRamp] = strconv.Itoa(metadata.Objects.Updates[update].Ramp)
	p[propertyTrimBypass] = strconv.FormatBool(metadata.Trim.IsTrimDisabled(object))
	p[propertyHeadTracking] = "undefined"
	bed := metadata.Program.Speakers()
	if block.Anchored {
		e.id, p[propertyBinaural] = speakerID(bed[object]), "off"
		return e
	}
	e.id, p[propertyBinaural] = firstObject+object-len(bed), "undefined"
	position := metadata.Positions(object)[update]
	p[propertyPosition] = fmt.Sprintf("[%s, %s, %s]", short(position[0]), short(position[1]), short(position[2]))
	p[propertySnap] = strconv.FormatBool(block.Snap)
	p[propertyElevation] = strconv.FormatBool(block.Elevation)
	p[propertyZones] = zones[block.Zone]
	p[propertySize] = number(block.Size[0])
	p[propertyDialog], p[propertyMusic] = "-1", "-1" // The metadata does not have these values.
	p[propertyScreenFactor], p[propertyDepthFactor] = number(block.ScreenFactor), number(block.DepthFactor)
	return e
}

// difference returns an event with the properties that are different.
//
// Parameters:
//   - last: the state before the event.
func (e event) difference(last event) event {
	for i := range e.properties {
		if e.properties[i] == last.properties[i] {
			e.properties[i] = ""
		}
	}
	return e
}

// eventWriter writes the file with the metadata.
type eventWriter struct {
	writer     *avformat.Writer
	sampleRate int
	last       []event // The last state of each object, or nil if there is none.
}

// write writes the changes of the objects.
//
// Parameters:
//   - metadata: the state of all objects.
//   - position: the number of samples before the frame that has the metadata.
func (w *eventWriter) write(metadata *oamd.Metadata, position int64) {
	position += int64(metadata.Offset) + int64(metadata.Objects.Offset)
	for i, update := range metadata.Objects.Updates {
		isFirst := w.last == nil
		if isFirst {
			w.writer.Printf("sampleRate: %d\nevents:\n", w.sampleRate)
			w.last = make([]event, metadata.ObjectCount)
		}
		// Some encoders regularly repeat the state for programs that start in the middle of the stream. The new length of the
		// ramp has no effect then.
		isRepeated := !isFirst && metadata.Objects.Offset == 0 && update == oamd.Update{}
		for object := range w.last {
			next := newEvent(metadata, object, i)
			changes := next.difference(w.last[object])
			w.last[object] = next
			if isRepeated && changes.properties == (event{properties: [propertyCount]string{propertyRamp: "0"}}).properties {
				continue
			}
			w.writeEvent(changes, position+int64(update.Offset))
		}
	}
}

// writeEvent writes one event. It writes nothing if the event has no properties.
//
// Parameters:
//   - e: the event.
//   - position: the time of the event in samples.
func (w *eventWriter) writeEvent(e event, position int64) {
	if e.properties == (event{}).properties {
		return
	}
	w.writer.Printf("  - ID: %d\n    samplePos: %d\n", e.id, position)
	for i, value := range e.properties {
		if value != "" {
			w.writer.Printf("    %s: %s\n", propertyNames[i], value)
		}
	}
}
