// LADSPA effect support for sox
// (c) Reuben Thomas <rrt@sc3d.org> 2007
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

//go:build cgo && ffplugins && unix

// Ported to Go from src/ladspa.c in sox_ng 14.9.0.1.

package ladspa

import (
	"errors"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/avsuite-go/ffmpeg/internal/libm"
	"github.com/avsuite-go/ffmpeg/sox/effect"
)

const (
	// blockSize is the maximum number of frames in one call of a plugin.
	blockSize = 4096

	// maxLatency is the limit for the number of frames that a plugin can announce as its latency.
	maxLatency = math.MaxInt32
)

// ladspa is the effect.
type ladspa struct {
	*plugin
	inputs, outputs []int // The audio ports.
	controls        []control
	latency         int // The port that gives the latency, or -1.
	clone           bool
}

// control is a control port and its value.
type control struct {
	port       int
	value      float32
	useDefault bool // The plugin gives the value, which can depend on the sample rate.
}

// newLADSPA implements the function New of [effect.Descriptor].
//
// Parameters:
//   - args: refer to the usage.
func newLADSPA(args []string) (effect.Effect, error) {
	l, compensate := &ladspa{latency: -1}, false
	a := &effect.Arguments{List: args}
	for letter := byte(1); letter != 0; {
		switch letter, _ = a.Option("rl"); letter {
		case 'r':
			l.clone = true
		case 'l':
			compensate = true
		}
	}
	if err := a.Err(); err != nil {
		return nil, err
	}
	if len(a.List) == 0 {
		return nil, effect.ErrUsage
	}
	file, err := openLibrary(a.List[0])
	if err != nil {
		return nil, err
	}
	if l.plugin, a.List, err = selectPlugin(file, a.List[1:]); err != nil {
		return nil, err
	}
	if err := l.readPorts(a, compensate); err != nil {
		return nil, err
	}
	return l, a.Finish()
}

// selectPlugin finds a plugin in a library. It returns the plugin and the arguments after its name.
//
// Parameters:
//   - file: the library.
//   - args: the arguments. The first one can be the name of the plugin. The name is optional if the library has only one.
func selectPlugin(file *library, args []string) (*plugin, []string, error) {
	first := file.plugin(0)
	if first == nil {
		return nil, nil, errors.New("the library has no plugins")
	}
	if len(args) == 0 {
		return first, nil, nil
	}
	if _, _, number := effect.ScanNumber(args[0]); number && file.plugin(1) == nil {
		return first, args, nil
	}
	var labels []string
	for i := 0; ; i++ {
		p := file.plugin(i)
		if p == nil {
			return nil, nil, fmt.Errorf("the library has no plugin %q. It has: %s", args[0], strings.Join(labels, ", "))
		}
		if p.label() == args[0] {
			return p, args[1:], nil
		}
		labels = append(labels, p.label())
	}
}

// readPorts makes the lists of ports, and reads a value for each control port.
//
// Parameters:
//   - a: the arguments that remain.
//   - compensate: true to look for the port that gives the latency.
func (l *ladspa) readPorts(a *effect.Arguments, compensate bool) error {
	for i, p := range l.ports() {
		switch {
		case p.is(portInput | portOutput):
			return fmt.Errorf("the port %d is an input and an output", i)
		case p.is(portControl | portAudio):
			return fmt.Errorf("the port %d is for sound and for control", i)
		case p.is(portAudio | portInput):
			l.inputs = append(l.inputs, i)
		case p.is(portAudio | portOutput):
			l.outputs = append(l.outputs, i)
		case p.is(portAudio):
			// The direction is not known.
		case compensate && p.is(portControl|portOutput) && p.name == "latency":
			l.latency = i
		case len(a.List) > 0: // As in SoX, a control port also uses an argument if it is an output.
			value, err := effect.ParseNumber("argument "+p.name, a.List[0])
			if err != nil {
				return err
			}
			a.List = a.List[1:]
			l.controls = append(l.controls, control{port: i, value: float32(value)})
		case p.hints&hintDefaultMask == 0:
			return fmt.Errorf("the control port %q needs an argument", p.name)
		default:
			l.controls = append(l.controls, control{port: i, useDefault: true})
		}
	}
	return nil
}

// usual returns the default value of a control port.
//
// Parameters:
//   - rate: the sample rate.
func (p port) usual(rate float64) float32 {
	low, high := float64(p.low), float64(p.high)
	if p.hints&hintSampleRate != 0 {
		low, high = low*rate, high*rate
	}
	// between returns a value between the limits.
	between := func(lowPart, highPart float64) float32 {
		if p.hints&hintLogarithmic != 0 {
			return float32(libm.Exp(float64(libm.Log(low)*lowPart) + float64(libm.Log(high)*highPart)))
		}
		return float32(float64(low*lowPart) + float64(high*highPart))
	}
	switch p.hints & hintDefaultMask {
	case hintDefault0:
		return 0
	case hintDefault1:
		return 1
	case hintDefault100:
		return 100
	case hintDefault440:
		return 440
	case hintDefaultMinimum:
		return float32(low)
	case hintDefaultMaximum:
		return float32(high)
	case hintDefaultLow:
		return between(.75, .25)
	case hintDefaultMiddle:
		return between(.5, .5)
	case hintDefaultHigh:
		return between(.25, .75)
	}
	return .1 // The hint is not in the standard. This value prevents a division by zero.
}

// Start implements [effect.Effect].
func (l *ladspa) Start(c *effect.Context) ([]effect.Processor, error) {
	in, out := c.In.Channels, len(l.outputs)
	count := 1 // The number of instances.
	switch {
	case out == 0:
		return nil, errors.New("the plugin has no output for sound")
	case len(l.inputs) == 1 && out == 1:
		if in > 1 && !l.clone {
			return nil, fmt.Errorf("the plugin has 1 channel, but the sound has %d. The option -r uses the plugin for each channel", in)
		}
		count, in = in, 1
	case len(l.inputs) > 0 && len(l.inputs) < in:
		return nil, fmt.Errorf("the plugin has %d input channels, but the sound has %d", len(l.inputs), in)
	case len(l.inputs) > in:
		c.Warn("the plugin has %d input channels, but the sound has %d. The other channels are silent", len(l.inputs), in)
	}

	var list []effect.Processor
	for range count {
		p, err := l.newProcessor(c, in)
		if err != nil {
			for _, p := range list {
				p.(*processor).close()
			}
			return nil, err
		}
		list = append(list, p)
	}
	c.Out.Channels = count * out
	return list, nil
}

// processor operates one instance of a plugin.
type processor struct {
	*instance
	channels        int         // The number of channels in the input of the effect.
	inputs, outputs [][]float32 // The buffers of the audio ports.
	latency         *float32    // The port that gives the latency. It is nil if this is not necessary, or not again.
	skip            int         // The number of frames to remove from the output that comes next.
	owed            int         // The number of removed frames, which Drain replaces at the end.
	clips           *int64
}

// newProcessor makes an instance of the plugin and connects its ports.
//
// Parameters:
//   - c: the context of the effect.
//   - channels: the number of channels in the input of this instance.
func (l *ladspa) newProcessor(c *effect.Context, channels int) (*processor, error) {
	i, err := l.instantiate(c.In.Rate)
	if err != nil {
		return nil, err
	}
	p := &processor{instance: i, channels: channels, clips: &c.Clips}
	for _, port := range l.inputs {
		p.inputs = append(p.inputs, i.connect(port, blockSize))
	}
	for _, port := range l.outputs {
		p.outputs = append(p.outputs, i.connect(port, blockSize))
	}
	ports := l.ports()
	for _, control := range l.controls {
		value := control.value
		if control.useDefault {
			value = ports[control.port].usual(c.In.Rate)
		}
		i.connect(control.port, 1)[0] = value
	}
	if l.latency >= 0 {
		p.latency = &i.connect(l.latency, 1)[0]
	}
	i.activate()
	return p, nil
}

// Flow implements [effect.Processor].
func (p *processor) Flow(in, out []int32) (int, int, error) {
	frames := min(blockSize, len(in)/p.channels, len(out)/len(p.outputs)+p.skip)
	if frames == 0 {
		return 0, 0, nil
	}
	in = in[:frames*p.channels]
	for channel, buffer := range p.inputs[:min(len(p.inputs), p.channels)] {
		for i := range buffer[:frames] {
			buffer[i] = effect.ToFloat32(in[i*p.channels+channel], p.clips)
		}
	}
	written, err := p.process(frames, out)
	p.owed += frames - written/len(p.outputs)
	return len(in), written, err
}

// Drain implements [effect.Drainer]. It sends silence to the plugin to get the sound that remains because of the latency.
func (p *processor) Drain(out []int32) (written int, err error) {
	for _, buffer := range p.inputs {
		clear(buffer)
	}
	for written == 0 && p.owed > 0 && err == nil {
		written, err = p.process(min(blockSize, p.skip+min(p.owed, len(out)/len(p.outputs))), out)
		p.owed -= written / len(p.outputs)
	}
	if err == nil && p.owed == 0 {
		err = io.EOF
	}
	return written, err
}

// process calls the plugin and writes its output. It returns the number of samples.
//
// Parameters:
//   - frames: the number of frames.
//   - out: gets the samples.
func (p *processor) process(frames int, out []int32) (int, error) {
	p.run(frames)
	if p.latency != nil {
		latency := math.Floor(float64(*p.latency))
		if !(latency >= 0 && latency <= maxLatency) {
			return 0, fmt.Errorf("the plugin gives an incorrect latency of %g frames", latency)
		}
		p.skip, p.latency = int(latency), nil
	}
	skipped := min(p.skip, frames)
	p.skip -= skipped
	for channel, buffer := range p.outputs {
		for i, value := range buffer[skipped:frames] {
			out[i*len(p.outputs)+channel] = effect.FromFloat32(value, p.clips)
		}
	}
	return (frames - skipped) * len(p.outputs), nil
}

// Stop implements [effect.Stopper].
func (p *processor) Stop() error {
	p.close()
	return nil
}
