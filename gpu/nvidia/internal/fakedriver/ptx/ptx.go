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

// Package ptx runs programs for graphics cards on the processor. PTX is the text form of these programs.
//
// The package has only the instructions that the programs of the port use. It is for tests, thus it is slow. It is not as exact
// as a card for the instructions with an approximate result.
package ptx

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Machine is the part of the card that a program uses.
type Machine interface {
	// Memory returns the bytes at an address.
	//
	// Parameters:
	//   - address: the address.
	//   - size: the number of bytes.
	Memory(address uint64, size int) ([]byte, error)
	// Sample reads a pixel of a texture. The result has the bits of 4 integers or of 4 floating-point numbers.
	//
	// Parameters:
	//   - texture: the texture.
	//   - x, y: the position. The center of the first pixel is 0.5.
	//   - integer: the program needs integers.
	Sample(texture uint64, x, y float32, integer bool) ([4]uint32, error)
}

// Program is a program that is ready to run.
type Program struct {
	registers int
	code      []instruction
}

// thread is the state of one thread. A register has the bits of its value, and the unused high bits are zero.
type thread struct {
	machine    Machine
	registers  []uint64
	parameters []byte
	next       int // The index of the next instruction.
	err        error
}

// instruction changes the state of a thread.
type instruction func(t *thread)

// These are the registers with a meaning. The compiler gives the other registers the indices after them.
var special = []string{"%tid.x", "%tid.y", "%ntid.x", "%ntid.y", "%ctaid.x", "%ctaid.y"}

var entryPattern = regexp.MustCompile(`(?s)\.visible \.entry (\w+)\((.*?)\)\s*\{\n(.*?)\n\}`)

// Compile reads all programs in a text.
//
// Parameters:
//   - text: the text.
func Compile(text string) (map[string]*Program, error) {
	programs := map[string]*Program{}
	for _, entry := range entryPattern.FindAllStringSubmatch(text, -1) {
		c := &compiler{registers: map[string]int{}, labels: map[string]int{}, parameter: entry[1] + "_param_0"}
		for i, name := range special {
			c.registers[name] = i
		}
		code, err := c.compile(entry[3])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", entry[1], err)
		}
		programs[entry[1]] = &Program{len(c.registers), code}
	}
	if len(programs) == 0 {
		return nil, fmt.Errorf("the text has no program")
	}
	return programs, nil
}

// Run runs a program for all threads. The threads cannot wait for each other, thus their order has no effect.
//
// Parameters:
//   - m: the card.
//   - blocks: the number of blocks in each direction.
//   - threads: the number of threads of a block in each direction.
//   - parameters: the bytes of the parameters.
func (p *Program) Run(m Machine, blocks, threads [2]int, parameters []byte) error {
	t := &thread{machine: m, registers: make([]uint64, p.registers), parameters: parameters}
	for i := range blocks[0] * blocks[1] * threads[0] * threads[1] {
		x, y := i%(blocks[0]*threads[0]), i/(blocks[0]*threads[0])
		for j, value := range []int{x % threads[0], y % threads[1], threads[0], threads[1], x / threads[0], y / threads[1]} {
			t.registers[j] = uint64(value)
		}
		for t.next = 0; t.next < len(p.code); {
			t.next++
			p.code[t.next-1](t)
			if t.err != nil {
				return fmt.Errorf("instruction %d of the thread (%d, %d): %w", t.next, x, y, t.err)
			}
		}
	}
	return nil
}

// compiler changes the text of one program to instructions.
type compiler struct {
	registers map[string]int
	labels    map[string]int
	parameter string // The name of the parameter.
}

// compile returns the instructions.
//
// Parameters:
//   - body: the text between the braces.
func (c *compiler) compile(body string) (code []instruction, err error) {
	var lines []string
	for line := range strings.Lines(body) {
		line, _, _ = strings.Cut(line, "//")
		line = strings.TrimSpace(line)
		switch {
		case line == "" || strings.HasPrefix(line, ".reg"):
		case strings.HasSuffix(line, ":"):
			c.labels[strings.TrimSuffix(line, ":")] = len(lines)
		default:
			lines = append(lines, strings.TrimSuffix(line, ";"))
		}
	}
	for _, line := range lines {
		i, err := c.instruction(line)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", line, err)
		}
		code = append(code, i)
	}
	return code, nil
}

// register returns the index of a register. A register that is not known gets a new index.
//
// Parameters:
//   - name: the name.
func (c *compiler) register(name string) int {
	index, found := c.registers[name]
	if !found {
		index = len(c.registers)
		c.registers[name] = index
	}
	return index
}

// instruction reads one instruction.
//
// Parameters:
//   - line: the text without the semicolon.
func (c *compiler) instruction(line string) (instruction, error) {
	guard := ""
	if line[0] == '@' {
		guard, line, _ = strings.Cut(line[1:], " ")
	}
	name, rest, _ := strings.Cut(strings.Replace(line, "\t", " ", 1), " ")
	parts := strings.Split(name, ".")
	i, err := c.operation(parts[0], parts[1:], splitOperands(rest))
	if err != nil || guard == "" {
		return i, err
	}
	condition, opposite := strings.CutPrefix(guard, "!")
	index := c.register(condition)
	return func(t *thread) {
		if t.registers[index] != 0 != opposite {
			i(t)
		}
	}, nil
}

// splitOperands divides the operands at the commas. A group with braces or brackets is one operand.
//
// Parameters:
//   - text: the operands.
func splitOperands(text string) (operands []string) {
	depth, start := 0, 0
	for i, r := range text + "," {
		switch r {
		case '{', '[':
			depth++
		case '}', ']':
			depth--
		case ',':
			if depth == 0 {
				operands = append(operands, strings.TrimSpace(text[start:i]))
				start = i + 1
			}
		}
	}
	return operands
}

// operation makes the instruction for a name.
//
// Parameters:
//   - name: the first part of the name, such as "add".
//   - types: the other parts, such as "f32".
//   - operands: the operands.
func (c *compiler) operation(name string, types, operands []string) (instruction, error) {
	switch name {
	case "ret":
		return func(t *thread) { t.next = 1 << 30 }, nil
	case "bra":
		target, found := c.labels[operands[0]]
		if !found {
			return nil, fmt.Errorf("unknown label")
		}
		return func(t *thread) { t.next = target }, nil
	case "ld", "st":
		return c.access(name == "ld", types, operands)
	case "tex":
		return c.texture(types, operands)
	case "mov":
		if strings.HasPrefix(operands[1], "{") {
			return c.join(operands)
		}
	}
	last := len(types) - 1
	key, kind, size := name, types[last], sizeOf(types[last])
	switch {
	case name == "cvt": // The last type is the one of the source.
		key, kind = name+"."+strings.Join(types, "."), ""
		size = sizeOf(types[last-1])
	case name == "mul" || name == "mad" || name == "setp":
		key += "." + strings.Join(types[:last], ".")
	}
	if name == "setp" || types[0] == "wide" {
		size = 8
	}
	calculate, found := operations[key+"."+kind]
	if !found {
		if calculate, found = operations[key]; !found {
			return nil, fmt.Errorf("the instruction is not one of %v", slices.Sorted(maps.Keys(operations)))
		}
	}
	var arguments [5]operand
	for i, text := range operands[1:] {
		var err error
		if arguments[i], err = c.operand(text); err != nil {
			return nil, err
		}
	}
	count := len(operands) - 1
	dst, mask := c.register(operands[0]), ^uint64(0)>>(64-8*size)
	return func(t *thread) {
		var values [5]uint64
		for i := range count {
			values[i] = arguments[i].value(t)
		}
		t.registers[dst] = calculate(&values) & mask
	}, nil
}

// sizeOf returns the number of bytes of a type, or zero if the text is not a type.
//
// Parameters:
//   - name: the name of the type, such as "u32".
func sizeOf(name string) int {
	switch strings.TrimLeft(name, "sufb") {
	case "8":
		return 1
	case "16":
		return 2
	case "32":
		return 4
	case "64":
		return 8
	case "pred":
		return 8
	}
	return 0
}

// operand is a source of an instruction: a register, or a constant if the index is negative.
type operand struct {
	register int
	constant uint64
}

// value returns the bits of an operand.
//
// Parameters:
//   - t: the thread.
func (o *operand) value(t *thread) uint64 {
	if o.register < 0 {
		return o.constant
	}
	return t.registers[o.register]
}

// operand reads an operand.
//
// Parameters:
//   - text: the text.
func (c *compiler) operand(text string) (operand, error) {
	switch {
	case strings.HasPrefix(text, "%"):
		return operand{register: c.register(text)}, nil
	case text == c.parameter:
		return operand{register: -1}, nil // The parameters start at the address zero of their own memory.
	}
	var bits uint64
	format := "%v"
	if hex, ok := strings.CutPrefix(text, "0f"); ok {
		text, format = hex, "%x"
	}
	if _, err := fmt.Sscanf(text, format, &bits); err != nil {
		var signed int64
		if _, err := fmt.Sscan(text, &signed); err != nil {
			return operand{}, fmt.Errorf("the operand %q: %w", text, err)
		}
		bits = uint64(signed)
	}
	return operand{-1, bits}, nil
}

// list reads the registers of a group with braces, or one register.
//
// Parameters:
//   - text: the text.
func (c *compiler) list(text string) (indices []int) {
	for name := range strings.SplitSeq(strings.Trim(text, "{}"), ",") {
		indices = append(indices, c.register(strings.TrimSpace(name)))
	}
	return indices
}

// join makes the instruction that puts two registers with 16 bits into one with 32 bits.
//
// Parameters:
//   - operands: the operands.
func (c *compiler) join(operands []string) (instruction, error) {
	dst, src := c.register(operands[0]), c.list(operands[1])
	return func(t *thread) { t.registers[dst] = t.registers[src[0]] | t.registers[src[1]]<<16 }, nil
}

// access makes an instruction that reads or writes memory.
//
// Parameters:
//   - load: the instruction reads.
//   - types: the parts of the name after the first one: the memory, possibly the number of values, and the type.
//   - operands: the operands.
func (c *compiler) access(load bool, types, operands []string) (instruction, error) {
	data, place := operands[0], operands[len(operands)-1]
	if !load {
		data, place = place, operands[0]
	}
	base, offset, found := strings.Cut(strings.Trim(place, "[]"), "+")
	if !found {
		offset = "0"
	}
	address, err := c.operand(base)
	if err != nil {
		return nil, err
	}
	distance, err := c.operand(offset)
	if err != nil {
		return nil, err
	}
	registers, size, parameters := c.list(data), sizeOf(types[len(types)-1]), types[0] == "param"
	return func(t *thread) {
		var memory []byte
		start := address.value(t) + distance.constant
		if !parameters {
			memory, t.err = t.machine.Memory(start, size*len(registers))
		} else if end := start + uint64(size*len(registers)); end <= uint64(len(t.parameters)) {
			memory = t.parameters[start:end]
		} else {
			t.err = fmt.Errorf("there is no parameter at the position %d", start)
		}
		if t.err != nil {
			return
		}
		for i, r := range registers {
			if load {
				t.registers[r] = 0
			}
			for j := range size {
				if load {
					t.registers[r] |= uint64(memory[i*size+j]) << (8 * j)
				} else {
					memory[i*size+j] = byte(t.registers[r] >> (8 * j))
				}
			}
		}
	}, nil
}

// texture makes an instruction that reads a texture.
//
// Parameters:
//   - types: the parts of the name after the first one.
//   - operands: the operands.
func (c *compiler) texture(types, operands []string) (instruction, error) {
	name, position, _ := strings.Cut(strings.Trim(operands[1], "[]"), ",")
	dst, texture, at := c.list(operands[0]), c.register(name), c.list(strings.TrimSpace(position))
	integer := types[2] == "u32"
	return func(t *thread) {
		pixel, err := t.machine.Sample(t.registers[texture], float(t.registers[at[0]]), float(t.registers[at[1]]), integer)
		for i, r := range dst {
			t.registers[r] = uint64(pixel[i])
		}
		t.err = err
	}, nil
}
