// Copyright 2026 chyinan and the contributors of OpenJOC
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

// Ported to Go from openjoc-joc/src/decoder.rs, openjoc-joc/src/reconstruction.rs and openjoc-joc/src/flat7_reconstruction.rs in
// OpenJOC 0.23.0.

package joc

// rearDelay is the number of blocks by which the carriers with rear channels are late. The factors have no delay.
const rearDelay = 10

// Timing selects the rules for the change of the factors in a frame. The two sets of rules have small differences.
type Timing int

const (
	TimingStandard Timing = iota // The rules of the ETSI standard.
	TimingDolby                  // The rules of the usual decoders. A decoder always uses them for carriers with rear channels.
)

// Decoder calculates the objects. The output has a delay, refer to [Decoder.Latency].
type Decoder struct {
	bank     *bank
	timing   Timing
	carriers int
	delay    int // The delay of the carriers, in blocks.
	sequence int // The number of the last frame.
	gain     float32

	analyses [maxCarriers]analysis
	// spectra contains the carriers for each block. The first blocks are from the last frame.
	spectra [maxCarriers][rearDelay + slotCount]spectrum
	objects []object
}

// object is the state of an object.
type object struct {
	synthesis synthesis
	factors   matrix // The last factors.
	isStarted bool   // There are last factors.
}

// NewDecoder makes a decoder. Call [Decoder.Reset] before the first frame.
func NewDecoder() (*Decoder, error) {
	b, err := newBank()
	return &Decoder{bank: b}, err
}

// Reset removes the effect of the frames before the next one.
//
// Parameters:
//   - f: the next frame.
//   - timing: the rules for the change of the factors.
func (d *Decoder) Reset(f *Frame, timing Timing) {
	*d = Decoder{bank: d.bank, timing: timing, carriers: len(f.Carriers()), sequence: f.Sequence - 1, objects: make([]object, f.Objects)}
	if f.Downmix == downmixRear {
		d.timing, d.delay = TimingDolby, rearDelay
	}
}

// Latency returns the number of samples by which the output is later than the input. It is smaller than [FrameSize].
func (d *Decoder) Latency() int { return bankDelay + d.delay*bandCount }

// Continues tells if a frame comes directly after the last frame. If not, a reset is necessary.
//
// Parameters:
//   - f: the frame.
func (d *Decoder) Continues(f *Frame) bool {
	next := d.sequence + 1
	if next == 1024 {
		next = 1
	}
	return f.Sequence != 0 && f.Sequence == next && f.Objects == len(d.objects) && len(f.Carriers()) == d.carriers &&
		(f.Downmix == downmixRear) == (d.delay != 0)
}

// Decode calculates the objects of a frame.
//
// Parameters:
//   - f: the data of the frame.
//   - dst: the samples of the objects. Each slice has [FrameSize] samples.
//   - src: the samples of the carriers in the order of [Frame.Carriers]. Each slice has FrameSize samples.
func (d *Decoder) Decode(f *Frame, dst, src [][]float32) {
	d.analyze(src)
	d.sequence, d.gain = f.Sequence, f.gain
	for i := range d.objects {
		o, change := &d.objects[i], &f.states[i]
		d.synthesize(o, change, dst[i])
		if change.count > 0 {
			o.factors, o.isStarted = change.points[change.count-1].factors, true
		}
	}
}

// Repeat calculates the objects of a frame that has no data, with the last factors. At the end of a stream, it gives the samples
// that are late.
//
// Parameters:
//   - dst: refer to [Decoder.Decode].
//   - src: refer to Decode. If it is nil, the carriers are silent.
func (d *Decoder) Repeat(dst, src [][]float32) {
	d.analyze(src)
	if d.sequence++; d.sequence == 1024 {
		d.sequence = 1
	}
	for i := range d.objects {
		d.synthesize(&d.objects[i], &objectFrame{}, dst[i])
	}
}

// analyze calculates the frequencies of the carriers.
//
// Parameters:
//   - src: refer to [Decoder.Repeat].
func (d *Decoder) analyze(src [][]float32) {
	for i := range d.carriers {
		spectra := &d.spectra[i]
		copy(spectra[:rearDelay], spectra[slotCount:])
		for slot := range slotCount {
			var samples []float32
			if src != nil {
				samples = src[i][slot*bandCount:][:bandCount]
			}
			d.analyses[i].run(d.bank, &spectra[rearDelay+slot], samples)
		}
	}
}

// synthesize calculates the samples of an object.
//
// Parameters:
//   - o: the object.
//   - change: the new factors.
//   - dst: the samples.
func (d *Decoder) synthesize(o *object, change *objectFrame, dst []float32) {
	for slot := range slotCount {
		from, to, part := change.factorsAt(slot, o, d.timing)
		var sum spectrum
		for i := range d.carriers {
			mix(&sum, &d.spectra[i][rearDelay-d.delay+slot], &from[i], &to[i], part)
		}
		o.synthesis.run(d.bank, dst[slot*bandCount:][:bandCount], &sum, d.gain)
	}
}

// mix multiplies the frequencies of a carrier by the factors and adds them to the frequencies of an object.
//
// Parameters:
//   - sum: the frequencies of the object.
//   - src: the frequencies of the carrier.
//   - from, to: the factors before and after the change.
//   - part: the part of the change that is complete, from 0 to 1.
func mix(sum, src *spectrum, from, to *[bandCount]float32, part float32) {
	rest := 1 - part
	for i := range sum {
		factor := float32(from[i]*rest) + float32(to[i]*part)
		sum[i].Re += float32(src[i].Re * factor)
		sum[i].Im += float32(src[i].Im * factor)
	}
}

// factorsAt returns the factors for a block as a mix of two sets of factors.
//
// Parameters:
//   - slot: the number of the block.
//   - o: the state of the object before the frame.
//   - timing: the rules for the change.
//
// The third result is the level of the second set, from 0 to 1.
func (c *objectFrame) factorsAt(slot int, o *object, timing Timing) (from, to *matrix, part float32) {
	last, first, second := &o.factors, &c.points[0].factors, &c.points[1].factors
	if c.count == 0 {
		return last, last, 1
	}
	if timing == TimingDolby && !o.isStarted {
		last = first // Without this, the first frame starts with silence.
	}
	position := slot + 1 // The change is complete at the end of the block.
	if c.isSteep {
		if timing == TimingStandard {
			position = slot
		}
		switch {
		case position < c.points[0].slot:
			return last, last, 1
		case c.count == 2 && position >= c.points[1].slot:
			return second, second, 1
		}
		return first, first, 1
	}
	if c.count == 1 {
		return last, first, float32(position) / slotCount
	}
	const half = slotCount / 2
	if position <= half {
		return last, first, float32(position) / half
	}
	if timing == TimingDolby { // The second part starts one block later.
		position--
	}
	return first, second, float32(position-half) / half
}
