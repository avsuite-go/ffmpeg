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

package ladspa

/*
#cgo linux LDFLAGS: -ldl
#include <dlfcn.h>
#include <stdlib.h>
#include <string.h>

// These types have the same layout as in ladspa.h 1.1.
typedef struct {
	int hints;
	float low, high;
} port_range;

typedef struct descriptor {
	unsigned long id;
	const char *label;
	int properties;
	const char *name, *maker, *copyright;
	unsigned long port_count;
	const int *ports;
	const char *const *port_names;
	const port_range *port_ranges;
	void *data;
	void *(*instantiate)(const struct descriptor *, unsigned long rate);
	void (*connect_port)(void *, unsigned long port, float *);
	void (*activate)(void *);
	void (*run)(void *, unsigned long frames);
	void (*run_adding)(void *, unsigned long frames);
	void (*set_run_adding_gain)(void *, float);
	void (*deactivate)(void *);
	void (*cleanup)(void *);
} descriptor;

typedef const descriptor *(*descriptor_function)(unsigned long index);

// Go cannot call a pointer to a C function, so each of these functions does one call.

// open_library returns the function of a library that gives its plugins, or an error message that the caller releases.
// dlerror must be in the same call, because Go can change the thread between two calls.
static descriptor_function open_library(const char *path, char **error) {
	void *handle = dlopen(path, RTLD_NOW | RTLD_LOCAL);
	void *function = handle ? dlsym(handle, "ladspa_descriptor") : NULL;
	if (!function) {
		const char *text = dlerror();
		*error = strdup(text ? text : "the function ladspa_descriptor does not exist");
	}
	return (descriptor_function)function;
}
static const descriptor *get_descriptor(descriptor_function f, unsigned long index) { return f(index); }
static void *instantiate(const descriptor *d, unsigned long rate) { return d->instantiate(d, rate); }
static void connect_port(const descriptor *d, void *h, unsigned long port, float *p) { d->connect_port(h, port, p); }
static void run(const descriptor *d, void *h, unsigned long frames) { d->run(h, frames); }
static void activate(const descriptor *d, void *h) {
	if (d->activate) d->activate(h);
}
static void finish(const descriptor *d, void *h) {
	if (d->deactivate) d->deactivate(h);
	if (d->cleanup) d->cleanup(h);
}
*/
import "C"

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unsafe"
)

// These are the properties of a port.
const (
	portInput = 1 << iota
	portOutput
	portControl
	portAudio
)

// These are the hints for the value of a control port.
const (
	hintSampleRate  = 0x8 // The limits are factors for the sample rate.
	hintLogarithmic = 0x10

	hintDefaultMask    = 0x3c0
	hintDefaultMinimum = 0x40
	hintDefaultLow     = 0x80
	hintDefaultMiddle  = 0xc0
	hintDefaultHigh    = 0x100
	hintDefaultMaximum = 0x140
	hintDefault0       = 0x200
	hintDefault1       = 0x240
	hintDefault100     = 0x280
	hintDefault440     = 0x2c0
)

// library is an open library with plugins. It stays open until the program ends, as in SoX.
type library struct{ descriptors C.descriptor_function }

// openLibrary opens a library.
//
// Parameters:
//   - name: the path of the library, or its name in one of the directories for plugins. The extension is optional.
func openLibrary(name string) (*library, error) {
	path, err := findLibrary(name)
	if err != nil {
		return nil, err
	}
	text := C.CString(path)
	defer C.free(unsafe.Pointer(text))
	var message *C.char
	descriptors := C.open_library(text, &message)
	if descriptors == nil {
		defer C.free(unsafe.Pointer(message))
		return nil, fmt.Errorf("cannot open the library %s: %s", path, C.GoString(message))
	}
	return &library{descriptors}, nil
}

// findLibrary returns the path of a library.
//
// Parameters: refer to [openLibrary].
func findLibrary(name string) (string, error) {
	names := []string{name}
	if extension := filepath.Ext(name); extension != ".so" && extension != ".dylib" {
		names = []string{name + ".so"}
		if runtime.GOOS == "darwin" {
			names = append(names, name+".dylib")
		}
	}
	directories := []string{""}
	if !strings.ContainsRune(name, filepath.Separator) {
		directories = searchPath()
	}
	for _, directory := range directories {
		for _, name := range names {
			path := filepath.Join(directory, name)
			if info, err := os.Stat(path); err != nil || info.IsDir() {
				continue
			}
			// With only a name, dlopen would look in the directories of the system.
			return filepath.Abs(path)
		}
	}
	if directories[0] == "" {
		return "", fmt.Errorf("the library %q does not exist", name)
	}
	return "", fmt.Errorf("the library %q is not in %s. The variable LADSPA_PATH can give other directories", name,
		strings.Join(directories, ", "))
}

// searchPath returns the directories for plugins. The variable LADSPA_PATH has priority.
func searchPath() []string {
	list := []string{"/usr/local/lib/ladspa", "/usr/lib64/ladspa"}
	if value, ok := os.LookupEnv("LADSPA_PATH"); ok {
		list = slices.DeleteFunc(filepath.SplitList(value), func(directory string) bool { return directory == "" })
	}
	more := []string{"/usr/lib/ladspa"}
	if runtime.GOOS == "darwin" {
		more = append(more, "/Library/Audio/Plug-Ins/LADSPA")
	}
	for _, directory := range more {
		if !slices.Contains(list, directory) {
			list = append(list, directory)
		}
	}
	return list
}

// plugin returns a plugin of the library, or nil if there are not so many.
//
// Parameters:
//   - index: the number of the plugin.
func (l *library) plugin(index int) *plugin {
	if d := C.get_descriptor(l.descriptors, C.ulong(index)); d != nil {
		return &plugin{c: d}
	}
	return nil
}

// plugin is a type of effect in a library.
type plugin struct{ c *C.descriptor }

// port is an input or an output of a plugin, for sound or for one control value.
type port struct {
	name      string
	flags     int
	hints     int
	low, high float32 // The limits of a control value.
}

// is tells if a port has all of some properties.
//
// Parameters:
//   - flags: the properties.
func (p port) is(flags int) bool { return p.flags&flags == flags }

// label returns the name of the plugin for programs.
func (p *plugin) label() string { return C.GoString(p.c.label) }

// ports returns the ports of the plugin.
func (p *plugin) ports() []port {
	d := p.c
	if d.port_count == 0 {
		return nil
	}
	flags, names := unsafe.Slice(d.ports, d.port_count), unsafe.Slice(d.port_names, d.port_count)
	ranges := unsafe.Slice(d.port_ranges, d.port_count)
	list := make([]port, len(flags))
	for i := range list {
		r := ranges[i]
		list[i] = port{C.GoString(names[i]), int(flags[i]), int(r.hints), float32(r.low), float32(r.high)}
	}
	return list
}

// instance is a plugin that operates on a sound.
type instance struct {
	c      *C.descriptor
	handle unsafe.Pointer
	memory []unsafe.Pointer
}

// instantiate makes an instance.
//
// Parameters:
//   - rate: the sample rate. The function removes the fraction.
func (p *plugin) instantiate(rate float64) (*instance, error) {
	handle := C.instantiate(p.c, C.ulong(rate))
	if handle == nil {
		return nil, errors.New("the plugin does not start")
	}
	return &instance{c: p.c, handle: handle}, nil
}

// connect gives a buffer to a port, and returns the buffer. It is valid until close. A plugin keeps the pointer, so the
// buffer must not be in the memory of Go.
//
// Parameters:
//   - port: the number of the port.
//   - size: the number of values.
func (i *instance) connect(port, size int) []float32 {
	memory := C.malloc(C.size_t(size) * C.sizeof_float) // Go stops the program if there is no memory.
	buffer := unsafe.Slice((*float32)(memory), size)
	clear(buffer)
	i.memory = append(i.memory, memory)
	C.connect_port(i.c, i.handle, C.ulong(port), (*C.float)(memory))
	return buffer
}

// activate prepares the plugin for the first call of run.
func (i *instance) activate() { C.activate(i.c, i.handle) }

// run makes the output for the subsequent part of the sound.
//
// Parameters:
//   - frames: the number of values in the buffers.
func (i *instance) run(frames int) { C.run(i.c, i.handle, C.ulong(frames)) }

// close releases the instance and its buffers. A second call does nothing.
func (i *instance) close() {
	if i.handle == nil {
		return
	}
	C.finish(i.c, i.handle)
	for _, memory := range i.memory {
		C.free(memory)
	}
	i.handle, i.memory = nil, nil
}
