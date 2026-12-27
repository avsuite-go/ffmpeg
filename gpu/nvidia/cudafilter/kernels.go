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

// Ported to Go from libavfilter/cuda/load_helper.c in FFmpeg 9.1.

package cudafilter

import (
	"compress/gzip"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/cuda"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/driver"
)

// scaleSource has the compressed programs from kernels/vf_scale_cuda.cu.
//
//go:embed kernels/vf_scale_cuda.ptx.gz
var scaleSource string

// programText contains the text of the programs of one source file.
type programText struct {
	header  string            // The lines that each module needs.
	entries map[string]string // The text of each program.
}

// scalePrograms returns the programs that change the size and the format of a picture.
var scalePrograms = sync.OnceValues(func() (*programText, error) { return readPrograms(scaleSource) })

// readPrograms divides a source file into its programs.
//
// Parameters:
//   - compressed: the compressed text.
func readPrograms(compressed string) (*programText, error) {
	r, err := gzip.NewReader(strings.NewReader(compressed))
	if err != nil {
		return nil, err
	}
	text, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	const start = ".visible .entry "
	parts := strings.Split(string(text), start)
	p := &programText{header: parts[0], entries: map[string]string{}}
	for _, part := range parts[1:] {
		name, _, _ := strings.Cut(part, "(")
		p.entries[name] = start + part
	}
	return p, nil
}

// kernels gives access to the programs on one card. It compiles a program at its first use, because the driver needs much time
// to compile all of them.
type kernels struct {
	*cuda.Device
	text      *programText
	modules   []driver.Module
	functions map[string]driver.Function
}

// newKernels makes the access to the programs.
//
// Parameters:
//   - d: the card.
//   - text: the programs.
func newKernels(d *cuda.Device, text *programText) *kernels {
	return &kernels{Device: d, text: text, functions: map[string]driver.Function{}}
}

// find returns a program. The context of the device must be active.
//
// Parameters:
//   - name: the name.
func (k *kernels) find(name string) (driver.Function, error) {
	if f, found := k.functions[name]; found {
		return f, nil
	}
	entry, found := k.text.entries[name]
	if !found {
		return 0, fmt.Errorf("there is no program %s for the card: %w", name, avutil.ErrUnsupported)
	}
	m, err := k.Compute.LoadModule(k.text.header + entry)
	if err != nil {
		return 0, err
	}
	k.modules = append(k.modules, m)
	f, err := k.Compute.Function(m, name)
	if err == nil {
		k.functions[name] = f
	}
	return f, err
}

// close releases the programs. The context of the device must be active.
func (k *kernels) close() error {
	var errs []error
	for _, m := range k.modules {
		errs = append(errs, k.Compute.UnloadModule(m))
	}
	k.modules, k.functions = nil, nil
	return errors.Join(errs...)
}
