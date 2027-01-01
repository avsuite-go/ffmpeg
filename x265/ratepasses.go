// The statistics for multiple passes of the x265 encoder
// Copyright (C) 2013-2020 MulticoreWare, Inc
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from encoder/ratecontrol.cpp in x265 4.2, commit e444744c.

package x265

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/avsuite-go/ffmpeg/internal/libm"
)

const defaultStatFile = "x265_2pass.log"

// passes has the statistics that one pass writes and that a subsequent pass reads.
type passes struct {
	saved        []passEntry // The data of an earlier pass in the sequence of the encoder.
	encodeOrders []int       // The position in the sequence of the encoder for each frame.
	expectedSum  float64     // The number of bits that the rate control expected for the complete frames.

	frames     *statFile // The file for the numbers of each frame, or nil.
	tree       *statFile // The file for the changes of the quantizers from the lookahead, or nil.
	savedTree  *os.File
	treeReader *bufio.Reader
	treeData   [2][]uint16 // A stack of two frames, because B frames change the sequence of the frames.
	treeCount  int         // The number of frames in the stack.
}

// statFile is a file that gets its final name when it is complete.
type statFile struct {
	file   *os.File
	writer *bufio.Writer
	name   string
}

// createStatFile opens a new file with a temporary name.
//
// Parameters:
//   - name: The final name.
func createStatFile(name string) (*statFile, error) {
	file, err := os.Create(name + ".temp")
	if err != nil {
		return nil, fmt.Errorf("x265: can't open stats file %s.temp: %w", name, err)
	}
	return &statFile{file, bufio.NewWriter(file), name}, nil
}

// close writes the last data and gives the file its final name.
func (s *statFile) close() error {
	if s == nil {
		return nil
	}
	if err := errors.Join(s.writer.Flush(), s.file.Close()); err != nil {
		return err
	}
	return os.Rename(s.file.Name(), s.name)
}

// open starts the rate control. It reads the statistics of an earlier pass and creates the files for the next pass.
//
// Parameters:
//   - sps: The parameters of the sequence.
func (c *rateControl) open(sps *sequenceParameterSet) (err error) {
	p, rate := c.params, &c.params.Rate
	if c.buffered {
		c.startBuffer(sps)
	}
	c.reset()
	name := rate.StatFile
	if name == "" {
		name = defaultStatFile
	}
	if rate.StatRead {
		if err = c.readStatistics(name); err != nil {
			return err
		}
		if rate.CUTree {
			if c.savedTree, err = os.Open(name + ".cutree"); err != nil {
				return fmt.Errorf("x265: can't open stats file %s.cutree: %w", name, err)
			}
			c.treeReader = bufio.NewReader(c.savedTree)
		}
		if rate.Method == rateABR {
			if err = c.planPass(); err != nil {
				return err
			}
		}
	}
	if rate.StatWrite {
		if c.frames, err = createStatFile(name); err != nil {
			return err
		}
		fmt.Fprintf(c.frames.writer, "#options: %s\n", p.describe())
		if rate.CUTree && !rate.StatRead {
			if c.tree, err = createStatFile(name + ".cutree"); err != nil {
				return err
			}
		}
	}
	for i := range c.treeData {
		c.treeData[i] = make([]uint16, c.treeSize())
	}
	return nil
}

// treeSize returns the number of blocks that have their own quantizer.
func (c *rateControl) treeSize() int {
	if c.params.Rate.QuantGroupSize == 8 {
		return c.blocks * 4
	}
	return c.blocks
}

// close completes the files.
func (c *rateControl) close() error {
	if c.savedTree != nil {
		c.savedTree.Close()
	}
	return errors.Join(c.frames.close(), c.tree.close())
}

// checkOption compares a setting with the same setting of the earlier pass.
//
// Parameters:
//   - options: The settings of the earlier pass.
//   - name: The name of the setting.
//   - value: The value for this pass.
func checkOption(options, name string, value int) error {
	first, text, found := 0, "", false
	if _, text, found = strings.Cut(options, name+"="); found {
		fmt.Sscanf(text, "%d", &first)
	}
	off := strings.Contains(options, "no-"+name+" ")
	if found && first != value || value == 0 && !off && !found || value != 0 && (off || !strings.Contains(options, name)) {
		return fmt.Errorf("x265: different %s setting than first pass (%d vs %d)", name, value, first)
	}
	return nil
}

// checkOptions compares the settings with the settings of the earlier pass, and copies the settings that must be equal.
//
// Parameters:
//   - options: The settings of the earlier pass.
func (c *rateControl) checkOptions(options string) error {
	p := c.params
	var width, height, numerator, denominator, number int
	scan := func(name, format string, values ...any) bool {
		_, text, found := strings.Cut(options, name+"=")
		n, _ := fmt.Sscanf(text, format, values...)
		return found && n == len(values)
	}
	switch {
	case !strings.HasPrefix(options, "#options:"):
		return errors.New("x265: options list in stats file not valid")
	case !scan(" input-res", "%dx%d", &width, &height):
		return errors.New("x265: Resolution specified in stats file not valid")
	case !scan(" fps", "%d/%d", &numerator, &denominator):
		return errors.New("x265: fps specified in stats file not valid")
	case !scan(" vbv-maxrate", "%d", &number) && p.Rate.Method == rateCRF:
		return errors.New("x265: Constant rate-factor is incompatible with 2pass without vbv-maxrate in the previous pass")
	case numerator != p.FrameRateNum || denominator != p.FrameRateDen:
		return fmt.Errorf("x265: fps mismatch with 1st pass (%d/%d vs %d/%d)", p.FrameRateNum, p.FrameRateDen, numerator, denominator)
	}
	type setting struct {
		name  string
		value int
	}
	settings := []setting{
		{"bitdepth", p.BitDepth}, {"weightp", toInt(p.WeightedP)}, {"bframes", p.BFrames}, {"b-pyramid", toInt(p.BPyramid)},
		{"open-gop", toInt(p.OpenGOP)}, {" keyint", p.KeyframeMax}, {"scenecut", p.SceneCut},
		{"intra-refresh", toInt(p.IntraRefresh)}, {"frame-dup", 0},
	}
	if p.MultiPassReferenceSet {
		settings = append(settings, setting{"multi-pass-opt-rps", 1}, setting{"repeat-headers", toInt(p.RepeatHeaders)},
			setting{"min-keyint", p.KeyframeMin})
	}
	for _, s := range settings {
		if err := checkOption(options, s.name, s.value); err != nil {
			return err
		}
	}
	if scan("b-adapt", "%d", &number) && number >= adaptNone && number <= adaptTrellis {
		p.BAdapt = number
	} else if p.BFrames != 0 {
		return errors.New("x265: b-adapt method specified in stats file not valid")
	}
	if scan("rc-lookahead", "%d", &number) {
		p.Lookahead = number
	}
	return nil
}

// readStatistics reads the file with the numbers of each frame.
//
// Parameters:
//   - name: The name of the file.
func (c *rateControl) readStatistics(name string) error {
	p := c.params
	data, err := os.ReadFile(name)
	if err != nil {
		return fmt.Errorf("x265: can't open stats file: %w", err)
	}
	options, text, found := strings.Cut(string(data), "\n")
	if !found {
		return errors.New("x265: Malformed stats file")
	}
	if err := c.checkOptions(options); err != nil {
		return err
	}
	lines := strings.Split(text, ";")
	lines = lines[:len(lines)-1]
	count := len(lines)
	switch {
	case count == 0:
		return errors.New("x265: empty stats file")
	case p.TotalFrames > count:
		return fmt.Errorf("x265: 2nd pass has more frames than 1st pass (%d vs %d)", p.TotalFrames, count)
	case p.TotalFrames < count && p.TotalFrames > 0:
		p.log(LogWarning, "2nd pass has fewer frames than 1st pass (%d vs %d)", p.TotalFrames, count)
	}
	c.saved, c.encodeOrders = make([]passEntry, count), make([]int, count)
	for i := range c.saved {
		scale := qpToScale(20)
		c.saved[i] = passEntry{kind: sliceP, scale: scale, newScale: scale, otherBits: c.blocks + 10}
	}
	for i, line := range lines {
		if err := c.readFrame(line); err != nil {
			return fmt.Errorf("x265: statistics are damaged at line %d: %w", i, err)
		}
	}
	return nil
}

// readFrame reads the numbers of one frame.
//
// Parameters:
//   - line: The text with the numbers.
func (c *rateControl) readFrame(line string) (err error) {
	values := map[string]string{}
	for _, field := range strings.Fields(line) {
		name, value, _ := strings.Cut(field, ":")
		values[name] = value
	}
	real := func(name string) float64 {
		v, e := strconv.ParseFloat(values[name], 64)
		if e != nil {
			err = e
		}
		return v
	}
	integer := func(name string) int {
		v, e := strconv.Atoi(values[name])
		if e != nil {
			err = e
		}
		return v
	}
	order, encodeOrder := integer("in"), integer("out")
	if err == nil && (min(order, encodeOrder) < 0 || max(order, encodeOrder) >= len(c.saved)) {
		err = fmt.Errorf("bad frame number (%d)", order)
	}
	if err != nil {
		return err
	}
	c.encodeOrders[order] = encodeOrder
	e := &c.saved[encodeOrder]
	kind := values["type"]
	e.isReference, e.isIDR = kind != "b" && kind != "p", kind == "I"
	switch kind {
	case "I", "i":
		e.kind = sliceI
	case "P", "p":
		e.kind = sliceP
	case "B", "b":
		e.kind = sliceB
	default:
		return fmt.Errorf("the type %q is not known", kind)
	}
	e.scale = qpToScale(real("q"))
	e.newScale, e.unlimitedQP, e.complexity = e.scale, real("q-noVbv"), real("q-Rceq")
	e.coefficientBits, e.vectorBits, e.otherBits = integer("tex"), integer("mv"), integer("misc")
	e.intraCount, e.interCount, e.skipCount = real("icu"), real("pcu"), real("scu")
	if !c.params.MultiPassReferenceSet {
		return err
	}
	set := &e.set
	set.pictures, set.negative, set.positive = integer("nump"), integer("numnegp"), integer("numposp")
	if set.pictures < 0 || set.pictures > maxReferencePictures {
		return errors.New("bad number of references")
	}
	split := func(name string) []string {
		return strings.FieldsFunc(values[name], func(r rune) bool { return r == '~' })
	}
	for i, text := range split("deltapoc")[:set.pictures] {
		set.delta[i], _ = strconv.Atoi(text)
	}
	for i, text := range split("bused")[:set.pictures] {
		set.used[i] = text == "1"
	}
	e.setIndex = -1
	return err
}

// writeFrame writes the numbers of a frame and the changes of its quantizers for a subsequent pass.
//
// Parameters:
//   - f: The frame.
//   - e: The entry of the frame.
func (c *rateControl) writeFrame(f *frameInfo, e *rateEntry) error {
	if c.frames == nil {
		return nil
	}
	kind, d, s := "B", f.data, &f.data.stats
	switch {
	case e.kind == sliceI && f.low.kind == typeIDR:
		kind = "I"
	case e.kind == sliceI:
		kind = "i"
	case e.kind == sliceP:
		kind = "P"
	case f.low.kind == typeB:
		kind = "b"
	}
	w, blocks := c.frames.writer, float64(c.blocks)
	fmt.Fprintf(w, "in:%d out:%d type:%s q:%.2f q-aq:%.2f q-noVbv:%.2f q-Rceq:%.2f tex:%d mv:%d misc:%d icu:%.2f pcu:%.2f scu:%.2f ",
		e.order, e.encodeOrder, kind, d.rateQP, d.meanQP, e.unlimitedQP, e.complexity, s.coefficientBits, s.vectorBits,
		s.otherBits, s.intraShare*blocks, s.interShare*blocks, s.skipShare*blocks)
	var err error
	if set := &d.slice.set; c.params.MultiPassReferenceSet {
		delta, used := "deltapoc:~", "bused:~"
		for i := range set.pictures {
			delta += strconv.Itoa(set.delta[i]) + "~"
			used += strconv.Itoa(toInt(set.used[i])) + "~"
		}
		_, err = fmt.Fprintf(w, "nump:%d numnegp:%d numposp:%d %s %s ;\n", set.pictures, set.negative, set.positive, delta, used)
	} else {
		_, err = fmt.Fprintf(w, "sc:%d ;\n", toInt(f.low.sceneCut))
	}
	if c.tree != nil && f.low.kind != typeB {
		data := c.treeData[0]
		for i := range data {
			data[i] = uint16(int16(int32(f.low.treeOffsets[i] * 256)))
		}
		err = errors.Join(err, c.tree.writer.WriteByte(byte(e.kind)), binary.Write(c.tree.writer, binary.LittleEndian, data))
	}
	if err != nil {
		return fmt.Errorf("x265: stats file write failure: %w", err)
	}
	return nil
}

// readTree reads the changes of the quantizers for a frame from the file of the earlier pass.
//
// Parameters:
//   - f: The frame.
func (c *rateControl) readTree(f *frameInfo) error {
	if f.order >= len(c.encodeOrders) {
		return nil
	}
	e := &c.saved[c.encodeOrders[f.order]]
	if !e.isReference {
		return nil
	}
	// A frame of a different type is the reference after the current frame. Keep it for later.
	for found := c.treeCount > 0; !found; {
		kind, err := c.treeReader.ReadByte()
		if err == nil {
			err = binary.Read(c.treeReader, binary.LittleEndian, c.treeData[c.treeCount])
		}
		if err != nil {
			return fmt.Errorf("x265: Incomplete CU-tree stats file: %w", err)
		}
		c.treeCount++
		if found = int(kind) == e.kind; !found && c.treeCount == 2 {
			return fmt.Errorf("x265: CU-tree frametype %d doesn't match actual frametype %d", kind, e.kind)
		}
	}
	c.treeCount--
	for i, v := range c.treeData[c.treeCount] {
		f.low.treeOffsets[i] = float64(int16(v)) / 256
		f.low.inverseScales[i] = inverseStep(f.low.treeOffsets[i])
	}
	return nil
}

// savedType returns the type of a frame in the earlier pass.
//
// Parameters:
//   - order: The position of the frame in the display order.
func (c *rateControl) savedType(order int) int {
	p, rate := c.params, &c.params.Rate
	if !rate.StatRead {
		return typeAuto
	}
	if order >= len(c.saved) {
		c.mutex.Lock()
		defer c.mutex.Unlock()
		if rate.QP = int(c.sumP + 0.5); c.sumP < 1 {
			rate.QP = largestStartQP
		}
		c.setConstant(rate.QP)
		p.log(LogError, "2nd pass has more frames than 1st pass (%d)", len(c.saved))
		p.log(LogError, "continuing anyway, at constant QP=%d", rate.QP)
		if p.BAdapt != 0 {
			p.log(LogError, "disabling adaptive B-frames")
		}
		c.average, c.secondRun, rate.Method, rate.StatRead = false, false, rateCQP, false
		p.BAdapt, p.SceneCut, rate.CUTree, p.BFrames = 0, 0, false, min(p.BFrames, 1)
		return typeAuto
	}
	e := &c.saved[c.encodeOrders[order]]
	switch {
	case e.kind == sliceI && e.isIDR:
		return typeIDR
	case e.kind == sliceI:
		return typeI
	case e.kind == sliceP:
		return typeP
	case e.isReference:
		return typeBRef
	}
	return typeB
}

// bitsAt returns the number of bits of a frame for a quantizer scale.
//
// Parameters:
//   - scale: The quantizer scale.
func (e *passEntry) bitsAt(scale float64) float64 {
	scale = max(scale, 0.1)
	return float64((float64(e.coefficientBits)+0.1)*libm.Pow(e.scale/scale, 1.1)) +
		float64(float64(e.vectorBits)*libm.Pow(max(e.scale, 1)/max(scale, 1), 0.5)) + float64(e.otherBits)
}

// planPass divides the bits between all frames of the video.
func (c *rateControl) planPass() error {
	p := c.params
	available := uint64(float64(p.Rate.Bitrate) * 1000 * float64(len(c.saved)) * c.frameTime)
	fixed := uint64(0)
	for i := range c.saved {
		fixed += uint64(c.saved[i].otherBits)
	}
	if available < fixed {
		return fmt.Errorf("x265: requested bitrate is too low. estimated minimum is %d kbps",
			int(float64(fixed)*c.frameRate/float64(len(c.saved))*1000))
	}
	c.blurComplexity()
	c.findFactor(float64(available))
	if c.buffered {
		c.planBuffer(float64(available))
	}
	c.checkPlan(float64(available))
	return nil
}

// blurComplexity calculates the mean complexity of the frames near each frame. Thus, one simple frame does not get a
// small quantizer between complex frames.
func (c *rateControl) blurComplexity() {
	blur, time := c.params.Rate.ComplexityBlur*2, limitDuration(c.frameTime)/normalDuration
	for i := range c.saved {
		weights, sum := 0.0, 0.0
		add := func(j int, weight float64) {
			e := &c.saved[j]
			distance := i - j
			factor := float64(weight * libm.Exp(float64(-distance*distance)/200))
			weights += factor
			sum += factor * (e.bitsAt(1) - float64(e.otherBits)) / time
		}
		// A frame with many intra blocks makes the frames after it less important.
		weightAfter := func(j int) float64 { return 1 - libm.Pow(c.saved[j].intraCount/float64(c.blocks), 2) }
		weight := 1.0
		for j := 1; float64(j) < blur && j < len(c.saved)-i; j++ {
			if weight *= weightAfter(i + j); weight < 0.0001 {
				break
			}
			add(i+j, weight)
		}
		weight = 1
		for j := 0; float64(j) <= blur && j <= i; j++ {
			add(i-j, weight)
			if weight *= weightAfter(i - j); weight < 0.0001 {
				break
			}
		}
		c.saved[i].blurredComplexity = sum / weights
	}
}

// findFactor searches for the factor of the quantizer scales that gives the correct number of bits.
//
// Parameters:
//   - available: The number of bits for all frames.
func (c *rateControl) findFactor(available float64) {
	blur := c.params.Rate.QBlur
	size := int(blur*4) | 1
	scales := make([]float64, len(c.saved))
	expected := 1.0
	for i := range c.saved {
		e := &c.saved[i]
		q := c.scaleOfPass(e, 1)
		expected += e.bitsAt(q)
		c.lastScale[e.kind] = q
	}
	start, factor := available/expected, 0.0
	for step := 1e4 * start; step > 1e-7*start; step *= 0.5 {
		factor += step
		c.lastKind, c.lastNormP, c.normP = -1, 1, 0
		first := libm.Pow(c.normalComplexity(), 1-c.compress) / factor
		c.lastScale = [3]float64{first, first, first}
		for i := range c.saved {
			scales[i] = c.scaleOfPass(&c.saved[i], factor)
			c.lastScale[c.saved[i].kind] = scales[i]
		}
		for i := range c.saved {
			scales[i] = c.limitDifference(&c.saved[i], scales[i])
		}
		expected = 0
		for i := range c.saved {
			e, q := &c.saved[i], scales[i]
			if size > 1 {
				q = c.smoothScale(scales, i, size, blur)
			}
			// Move the quantizer smoothly into the permitted range.
			low, high := libm.Log(c.leastScale), libm.Log(c.largestScale)
			q = (libm.Log(q)-low)/(high-low) - 0.5
			q = 1 / (1 + libm.Exp(-4*q))
			e.newScale = libm.Exp(float64(q*(high-low)) + low)
			expected += e.bitsAt(e.newScale)
		}
		if expected > available {
			factor -= step
		}
	}
}

// smoothScale returns the mean quantizer scale of the near frames with the same type.
//
// Parameters:
//   - scales: The quantizer scales of all frames.
//   - at: The number of the frame.
//   - size: The number of frames for the mean value.
//   - blur: The strength.
func (c *rateControl) smoothScale(scales []float64, at, size int, blur float64) float64 {
	q, sum := 0.0, 0.0
	for j := range size {
		index := at + j - size/2
		if index < 0 || index >= len(scales) || c.saved[index].kind != c.saved[at].kind {
			continue
		}
		factor, d := 1.0, float64(index-at)
		if blur != 0 {
			factor = libm.Exp(-d * d / (blur * blur))
		}
		q += float64(scales[index] * factor)
		sum += factor
	}
	return q / sum
}

// limitDifference returns the quantizer scale of a frame with the correct relation to the frames before it.
//
// Parameters:
//   - e: The data of the frame.
//   - q: The quantizer scale.
func (c *rateControl) limitDifference(e *passEntry, q float64) float64 {
	rate := &c.params.Rate
	switch {
	case e.kind == sliceI:
		mean, factor := qpToScale(c.sumP/c.normP), math.Abs(rate.IPFactor)
		switch {
		case c.normP <= 0: // The next frame is also an I frame.
		case rate.IPFactor < 0:
			q /= factor
		case c.normP >= 1:
			q = mean / factor
		default:
			q = float64(c.normP*mean/factor) + float64((1-c.normP)*q)
		}
	case e.kind == sliceB:
		if rate.PBFactor > 0 && c.lastKind >= 0 {
			q = c.lastScale[c.lastKind]
		}
		if !e.isReference {
			q *= math.Abs(rate.PBFactor)
		}
	case c.lastKind == sliceP && e.coefficientBits == 0:
		q = c.lastScale[sliceP]
	}
	if c.lastKind == e.kind && (e.kind != sliceI || c.lastNormP < 1) {
		q = clip3(c.lastScale[e.kind]/c.scaleStep, c.lastScale[e.kind]*c.scaleStep, q)
	}
	c.lastScale[e.kind] = q
	if e.kind != sliceB {
		c.lastKind = e.kind
	}
	switch e.kind {
	case sliceI:
		c.lastNormP, c.normP, c.sumP = c.normP, 0, 0
	case sliceP:
		mask := 1 - libm.Pow(e.intraCount/float64(c.blocks), 2)
		c.sumP = mask * (scaleToQP(q) + c.sumP)
		c.normP = mask * (1 + c.normP)
	}
	return q
}

// countBits returns the number of bits of all frames, and sets the number of bits before each frame.
func (c *rateControl) countBits() (sum float64) {
	for i := range c.saved {
		e := &c.saved[i]
		e.expectedBits = uint64(sum)
		sum += e.bitsAt(e.newScale)
	}
	return sum
}

// planBuffer changes the quantizer scales until the buffer of the decoder always has a correct number of bits. It first
// gives more bits to the parts where the buffer is full, and then removes bits from the parts where it is empty.
//
// Parameters:
//   - available: The number of bits for all frames.
func (c *rateControl) planBuffer(available float64) {
	fills := make([]float64, len(c.saved)+1) // The first element is the value before the first frame.
	expected, complete := 0.0, true
	for {
		before := expected
		if expected != 0 {
			change := max(min(expected/available, 0.999), 0.9)
			fills[0] = c.size * c.params.Rate.VBVBufferInit
			for start, ok := 0, true; ok; {
				var end int
				if start, end, ok = c.findUnderflow(fills, start, true); ok {
					ok = c.fixUnderflow(start, end, change)
					start = end
				}
			}
		}
		fills[0] = c.size * (1 - c.params.Rate.VBVBufferInit)
		complete = true
		for start := 0; complete; {
			var end int
			var found bool
			if start, end, found = c.findUnderflow(fills, start, false); !found {
				break
			}
			complete = c.fixUnderflow(start, end, 1.001)
		}
		expected = c.countBits()
		if expected >= 0.995*available || int64(expected+0.5) <= int64(before+0.5) {
			break
		}
	}
	if !complete {
		c.params.log(LogWarning, "vbv-maxrate issue, qpmax or vbv-maxrate too low")
	}
	for i := range c.saved {
		c.saved[i].expectedBuffer = c.size - fills[i+1]
	}
}

// findUnderflow searches for frames where the buffer becomes empty or full. It returns the first frame that can change
// the number of bits in the buffer, and the last frame.
//
// Parameters:
//   - fills: The number of bits in the buffer before the first frame and after each frame.
//   - first: The first frame of the search.
//   - over: True to find a full buffer.
func (c *rateControl) findUnderflow(fills []float64, first int, over bool) (start, end int, found bool) {
	low, high, sign := 0.1*c.size, 0.9*c.size, -1.0
	if over {
		sign = 1
	}
	start, end = -1, -1
	fill := fills[max(first, 0)]
	for i := max(first, 0); i < len(c.saved); i++ {
		e := &c.saved[i]
		fill = clip3(0, c.size, fill+float64((float64(c.frameTime*c.largestRate)-e.bitsAt(e.newScale))*sign))
		fills[i+1] = fill
		if fill <= low || i == 0 {
			if end >= 0 {
				break
			}
			start = i
		} else if fill >= high && start >= 0 {
			end = i
		}
	}
	return start, end, start >= 0 && end >= 0
}

// fixUnderflow changes the quantizer scales of a range of frames. It returns true if a value changed.
//
// Parameters:
//   - first, last: The range.
//   - factor: The factor for the quantizer scale.
func (c *rateControl) fixUnderflow(first, last int, factor float64) (changed bool) {
	if first > 0 {
		first++
	}
	for i := first; i <= last; i++ {
		before := clip3(c.leastScale, c.largestScale, c.saved[i].newScale)
		after := clip3(c.leastScale, c.largestScale, before*factor)
		c.saved[i].newScale = after
		changed = changed || after != before
	}
	return changed
}

// checkPlan sends messages if the number of bits for all frames is not correct.
//
// Parameters:
//   - available: The number of bits for all frames.
func (c *rateControl) checkPlan(available float64) {
	p, rate, expected, count := c.params, &c.params.Rate, c.countBits(), float64(len(c.saved))
	if math.Abs(expected/available-1) <= 0.01 {
		return
	}
	mean := 0.0
	for i := range c.saved {
		mean += c.saved[i].newScale
	}
	mean = scaleToQP(mean / count)
	if expected > available || !c.buffered {
		p.log(LogWarning, "Error: 2pass curve failed to converge")
	}
	p.log(LogWarning, "target: %.2f kbit/s, expected: %.2f kbit/s, avg QP: %.4f", float64(rate.Bitrate), expected*c.frameRate/(count*1000), mean)
	switch {
	case expected < available && mean < float64(rate.QPMin+2):
		if rate.QPMin > 0 {
			p.log(LogWarning, "try reducing target bitrate or reducing qp_min (currently %d)", rate.QPMin)
		} else {
			p.log(LogWarning, "try reducing target bitrate")
		}
	case expected > available && mean > float64(rate.QPMax-2):
		if rate.QPMax < maxQPMax {
			p.log(LogWarning, "try increasing target bitrate or increasing qp_max (currently %d)", rate.QPMax)
		} else {
			p.log(LogWarning, "try increasing target bitrate")
		}
	case !c.buffered:
		p.log(LogWarning, "internal error")
	}
}

// scaleOfSecondRun returns the quantizer scale of an I frame or a P frame with the data from an earlier pass.
//
// Parameters:
//   - f: The frame.
//   - e: The entry of the frame.
func (c *rateControl) scaleOfSecondRun(f *frameInfo, e *rateEntry) float64 {
	p, rate := c.params, &c.params.Rate
	buffer, count := 2*c.tolerance*c.bitRate, len(c.saved)
	if !c.buffered {
		frames := min(e.encodeOrder, p.FrameThreads)
		c.predicted = c.totalBits + int64(float64(frames)*c.bitRate/c.frameRate)
	}
	// The frames near the end of the video have less time to correct the bit rate.
	if count > e.encodeOrder {
		position := float64(e.expectedBits) / float64(c.saved[count-1].expectedBits)
		buffer *= 0.5 * max(math.Sqrt((1-position)*float64(count)), 0.5)
	}
	difference := c.predicted - int64(e.expectedBits)
	q := c.applyZone(e.newScale)
	if !p.LiveMultiPass {
		q /= clip3(0.5, 2, (buffer-float64(difference))/buffer)
	}
	if c.expectedSum > 0 {
		q *= libm.Pow(float64(c.totalBits)/c.expectedSum, clip3(0, 1, float64(e.encodeOrder)/float64(count)))
	}
	if c.framesDone == 0 && rate.Method == rateABR && rate.Grain {
		q = min(qpToScale(grainStartQP), q)
	}
	if c.kind == sliceI && p.KeyframeMax > 1 && c.lastKind != sliceI && !c.wasReset {
		c.meanP = 0
	}
	c.addMeanP(e, q)
	if c.buffered {
		if p.LiveMultiPass {
			q = c.limitScale(f, e, q)
		} else {
			q = c.avoidUnderflow(e, q)
		}
	}
	return clip3(c.leastScale, c.largestScale, q)
}

// avoidUnderflow increases the quantizer scale of a frame if the buffer has fewer bits than the plan.
//
// Parameters:
//   - e: The entry of the frame.
//   - q: The quantizer scale.
func (c *rateControl) avoidUnderflow(e *rateEntry, q float64) float64 {
	part, fill := e.expectedBuffer/c.size, c.expected+c.fillRate-e.bitsAt(q)
	high := max(q*(2-part), e.newScale)
	if part < 0.05 {
		high = c.largestScale
	}
	high = min(high, c.largestScale)
	for fill < e.expectedBuffer/(1+part) && q < high || fill < 0 && q < c.largestScale {
		q *= 1.05
		fill = c.expected + c.fillRate - e.bitsAt(q)
	}
	return q
}
