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

package driver

import (
	"fmt"
	"math"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// open implements [Load].
func open() (*Libraries, error) {
	memory, err := openLibrary("nvcuda.dll", "cuInit", "cuDeviceGet", "cuDeviceGetAttribute", "cuCtxCreate_v2",
		"cuCtxDestroy_v2", "cuCtxPushCurrent_v2", "cuCtxPopCurrent_v2", "cuMemAlloc_v2", "cuMemFree_v2",
		"cuMemcpy2DAsync_v2", "cuStreamSynchronize", "cuGetErrorString", "cuModuleLoadData",
		"cuModuleUnload", "cuModuleGetFunction", "cuTexObjectCreate", "cuTexObjectDestroy", "cuLaunchKernel")
	if err != nil {
		return nil, err
	}
	video, err := openLibrary("nvcuvid.dll", "cuvidGetDecoderCaps", "cuvidCreateDecoder", "cuvidDestroyDecoder",
		"cuvidDecodePicture", "cuvidMapVideoFrame64", "cuvidUnmapVideoFrame64", "cuvidCreateVideoParser",
		"cuvidParseVideoData", "cuvidDestroyVideoParser")
	if err != nil {
		return nil, err
	}
	c := &cudaLibrary{memory}
	if err := c.check("cuInit", c.call("cuInit", 0)); err != nil {
		return nil, fmt.Errorf("%w: %w", err, avutil.ErrUnsupported)
	}
	return &Libraries{CUDA: c, Compute: c, Video: &videoLibrary{library: video, cuda: c}, Encoding: loadEncoding}, nil
}

// library is an open library with the addresses of its functions.
type library map[string]*syscall.Proc

// openLibrary loads a library of the driver. It searches only the system directory of Windows, thus a file with the same name
// in a different directory cannot replace the library.
//
// Parameters:
//   - name: the name of the file.
//   - functions: the names of the necessary functions.
func openLibrary(name string, functions ...string) (library, error) {
	const searchSystem32 = 0x800
	path, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	load := syscall.NewLazyDLL("kernel32.dll").NewProc("LoadLibraryExW")
	handle, _, err := load.Call(uintptr(unsafe.Pointer(path)), 0, searchSystem32)
	if handle == 0 {
		return nil, fmt.Errorf("%w: %s: %w", errNoDriver, name, err)
	}
	dll := &syscall.DLL{Name: name, Handle: syscall.Handle(handle)}
	l := library{}
	for _, function := range functions {
		if l[function], err = dll.FindProc(function); err != nil {
			return nil, fmt.Errorf("the NVIDIA driver is too old: %w: %w", err, avutil.ErrUnsupported)
		}
	}
	return l, nil
}

// call calls a function. The directive keeps the memory behind each pointer in the arguments at its address during the call.
//
// Parameters:
//   - function: the name.
//   - arguments: the arguments.
//
//go:uintptrescapes
func (l library) call(function string, arguments ...uintptr) Status {
	result, _, _ := l[function].Call(arguments...)
	return Status(result)
}

// cudaLibrary implements [CUDA] and [Compute].
type cudaLibrary struct{ library }

// check converts the result of a function to an error.
//
// Parameters:
//   - function: the name of the function.
//   - status: its result.
func (c *cudaLibrary) check(function string, status Status) error {
	if status == 0 {
		return nil
	}
	var text *byte
	c.call("cuGetErrorString", uintptr(status), uintptr(unsafe.Pointer(&text)))
	return &Error{Function: function, Status: status, Description: textAt(text)}
}

// textAt copies a text of the driver.
//
// Parameters:
//   - start: the first character, or nil.
func textAt(start *byte) string {
	const longest = 1024
	var text []byte
	for start != nil && *start != 0 && len(text) < longest {
		text = append(text, *start)
		start = (*byte)(unsafe.Add(unsafe.Pointer(start), 1))
	}
	return string(text)
}

// Open implements [CUDA].
func (c *cudaLibrary) Open(index int) (card Hardware, err error) {
	err = c.check("cuDeviceGet", c.call("cuDeviceGet", uintptr(unsafe.Pointer(&card)), uintptr(index)))
	return card, err
}

// TextureAlignment implements [CUDA].
func (c *cudaLibrary) TextureAlignment(card Hardware) (int, error) {
	const textureAlignment = 14
	var value int32
	status := c.call("cuDeviceGetAttribute", uintptr(unsafe.Pointer(&value)), textureAlignment, uintptr(card))
	return int(value), c.check("cuDeviceGetAttribute", status)
}

// NewContext implements [CUDA].
func (c *cudaLibrary) NewContext(card Hardware) (created Context, err error) {
	const waitWithoutPolling = 4
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	status := c.call("cuCtxCreate_v2", uintptr(unsafe.Pointer(&created)), waitWithoutPolling, uintptr(card))
	if err := c.check("cuCtxCreate_v2", status); err != nil {
		return 0, err
	}
	return created, c.pop() // The function also makes the context active.
}

// DeleteContext implements [CUDA].
func (c *cudaLibrary) DeleteContext(old Context) error {
	return c.check("cuCtxDestroy_v2", c.call("cuCtxDestroy_v2", uintptr(old)))
}

// pop makes the previous context active again.
func (c *cudaLibrary) pop() error {
	var old Context
	return c.check("cuCtxPopCurrent_v2", c.call("cuCtxPopCurrent_v2", uintptr(unsafe.Pointer(&old))))
}

// Do implements [CUDA]. The active context belongs to a thread of the system, thus the goroutine must stay on it.
func (c *cudaLibrary) Do(active Context, work func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := c.check("cuCtxPushCurrent_v2", c.call("cuCtxPushCurrent_v2", uintptr(active))); err != nil {
		return err
	}
	err := work()
	if popErr := c.pop(); err == nil {
		err = popErr
	}
	return err
}

// Allocate implements [CUDA].
func (c *cudaLibrary) Allocate(size int) (p Pointer, err error) {
	err = c.check("cuMemAlloc_v2", c.call("cuMemAlloc_v2", uintptr(unsafe.Pointer(&p)), uintptr(size)))
	return p, err
}

// Free implements [CUDA].
func (c *cudaLibrary) Free(p Pointer) error {
	return c.check("cuMemFree_v2", c.call("cuMemFree_v2", uintptr(p)))
}

// StartCopy implements [CUDA].
func (c *cudaLibrary) StartCopy(description *Copy) error {
	return c.check("cuMemcpy2DAsync_v2", c.call("cuMemcpy2DAsync_v2", uintptr(unsafe.Pointer(description)), 0))
}

// Wait implements [CUDA].
func (c *cudaLibrary) Wait() error {
	return c.check("cuStreamSynchronize", c.call("cuStreamSynchronize", 0))
}

// LoadModule implements [Compute].
func (c *cudaLibrary) LoadModule(code string) (m Module, err error) {
	text, err := syscall.BytePtrFromString(code)
	if err != nil {
		return 0, err
	}
	err = c.check("cuModuleLoadData", c.call("cuModuleLoadData", uintptr(unsafe.Pointer(&m)), uintptr(unsafe.Pointer(text))))
	return m, err
}

// UnloadModule implements [Compute].
func (c *cudaLibrary) UnloadModule(m Module) error {
	return c.check("cuModuleUnload", c.call("cuModuleUnload", uintptr(m)))
}

// Function implements [Compute].
func (c *cudaLibrary) Function(m Module, name string) (f Function, err error) {
	text, err := syscall.BytePtrFromString(name)
	if err != nil {
		return 0, err
	}
	status := c.call("cuModuleGetFunction", uintptr(unsafe.Pointer(&f)), uintptr(m), uintptr(unsafe.Pointer(text)))
	return f, c.check("cuModuleGetFunction", status)
}

// NewTexture implements [Compute].
func (c *cudaLibrary) NewTexture(source *TextureSource, mode *TextureMode) (t Texture, err error) {
	source.kind = resourcePitch2D
	status := c.call("cuTexObjectCreate", uintptr(unsafe.Pointer(&t)), uintptr(unsafe.Pointer(source)), uintptr(unsafe.Pointer(mode)), 0)
	return t, c.check("cuTexObjectCreate", status)
}

// DeleteTexture implements [Compute].
func (c *cudaLibrary) DeleteTexture(t Texture) error {
	return c.check("cuTexObjectDestroy", c.call("cuTexObjectDestroy", uintptr(t)))
}

// Launch implements [Compute].
func (c *cudaLibrary) Launch(f Function, blocks, threads [2]int, parameters unsafe.Pointer) error {
	list := &[1]unsafe.Pointer{parameters}
	status := c.call("cuLaunchKernel", uintptr(f), uintptr(blocks[0]), uintptr(blocks[1]), 1, uintptr(threads[0]), uintptr(threads[1]), 1,
		0, 0, uintptr(unsafe.Pointer(list)), 0)
	runtime.KeepAlive(parameters)
	return c.check("cuLaunchKernel", status)
}

// videoLibrary implements [Video].
type videoLibrary struct {
	library
	cuda *cudaLibrary

	lock    sync.Mutex
	parsers map[Parser]uintptr // The keys of the parsers in activeParsers.
}

// run calls a function and returns its error.
//
// Parameters:
//   - function: the name.
//   - arguments: the arguments.
//
//go:uintptrescapes
func (v *videoLibrary) run(function string, arguments ...uintptr) error {
	return v.cuda.check(function, v.call(function, arguments...))
}

// Query implements [Video].
func (v *videoLibrary) Query(c *Capabilities) error {
	return v.run("cuvidGetDecoderCaps", uintptr(unsafe.Pointer(c)))
}

// NewDecoder implements [Video].
func (v *videoLibrary) NewDecoder(s *DecoderSettings) (d Decoder, err error) {
	err = v.run("cuvidCreateDecoder", uintptr(unsafe.Pointer(&d)), uintptr(unsafe.Pointer(s)))
	return d, err
}

// DeleteDecoder implements [Video].
func (v *videoLibrary) DeleteDecoder(d Decoder) error {
	return v.run("cuvidDestroyDecoder", uintptr(d))
}

// Decode implements [Video].
func (v *videoLibrary) Decode(d Decoder, p *Picture) error {
	return v.run("cuvidDecodePicture", uintptr(d), uintptr(unsafe.Pointer(p)))
}

// Map implements [Video].
func (v *videoLibrary) Map(d Decoder, index int, how *Processing) (address Pointer, pitch int, err error) {
	var bytes uint32
	err = v.run("cuvidMapVideoFrame64", uintptr(d), uintptr(index), uintptr(unsafe.Pointer(&address)),
		uintptr(unsafe.Pointer(&bytes)), uintptr(unsafe.Pointer(how)))
	return address, int(bytes), err
}

// Unmap implements [Video].
func (v *videoLibrary) Unmap(d Decoder, address Pointer) error {
	return v.run("cuvidUnmapVideoFrame64", uintptr(d), uintptr(address))
}

// parserState is the memory that a parser in the library uses.
type parserState struct {
	events ParserEvents
	format *extendedFormat
}

// activeParsers finds the state of a parser. The library gets the key, because it must not keep a Go pointer.
var activeParsers struct {
	sync.RWMutex
	states map[uintptr]*parserState
	last   uintptr
}

// eventsOf returns the receiver for the events of a parser.
//
// Parameters:
//   - key: the key of the parser.
func eventsOf(key uintptr) ParserEvents {
	activeParsers.RLock()
	defer activeParsers.RUnlock()
	return activeParsers.states[key].events
}

// result converts a Boolean value to the result of a callback.
func result(ok bool) uintptr {
	if ok {
		return 1
	}
	return 0
}

// callbacks makes the functions that the library calls. Windows never releases them, so all parsers use the same ones.
var callbacks = sync.OnceValue(func() (f struct{ start, decode, show uintptr }) {
	f.start = syscall.NewCallback(func(key uintptr, format *VideoFormat) uintptr { return uintptr(eventsOf(key).Start(format)) })
	f.decode = syscall.NewCallback(func(key uintptr, p *Picture) uintptr { return result(eventsOf(key).Decode(p)) })
	f.show = syscall.NewCallback(func(key uintptr, s *Shown) uintptr { return result(s == nil || eventsOf(key).Show(s)) })
	return f
})

// NewParser implements [Video].
func (v *videoLibrary) NewParser(codec Codec, delay int, header []byte, events ParserEvents) (Parser, error) {
	// The memory for the header can be larger than the usual size.
	memory := make([]uint64, (unsafe.Sizeof(extendedFormat{})+uintptr(max(len(header)-maxHeader, 0))+7)/8)
	format := (*extendedFormat)(unsafe.Pointer(&memory[0]))
	copy(unsafe.Slice(&format.header[0], max(len(header), maxHeader)), header)
	format.headerSize = uint32(len(header))

	activeParsers.Lock()
	if activeParsers.states == nil {
		activeParsers.states = map[uintptr]*parserState{}
	}
	activeParsers.last++
	key := activeParsers.last
	activeParsers.states[key] = &parserState{events, format}
	activeParsers.Unlock()

	f := callbacks()
	settings := &parserSettings{codec: codec, surfaces: 1, delay: uint32(delay), user: key,
		start: f.start, decode: f.decode, show: f.show, format: format}
	var p Parser
	if err := v.run("cuvidCreateVideoParser", uintptr(unsafe.Pointer(&p)), uintptr(unsafe.Pointer(settings))); err != nil {
		forget(key)
		return 0, err
	}
	v.lock.Lock()
	defer v.lock.Unlock()
	if v.parsers == nil {
		v.parsers = map[Parser]uintptr{}
	}
	v.parsers[p] = key
	return p, nil
}

// forget releases the state of a parser.
//
// Parameters:
//   - key: the key of the parser.
func forget(key uintptr) {
	activeParsers.Lock()
	defer activeParsers.Unlock()
	delete(activeParsers.states, key)
}

// Parse implements [Video].
func (v *videoLibrary) Parse(p Parser, data []byte, flags PacketFlags, time int64) error {
	if len(data) > math.MaxInt32 {
		return fmt.Errorf("a packet of %d bytes is too large: %w", len(data), avutil.ErrUnsupported)
	}
	source := &packet{flags: flags, size: long(len(data)), data: unsafe.Pointer(unsafe.SliceData(data)), time: time}
	err := v.run("cuvidParseVideoData", uintptr(p), uintptr(unsafe.Pointer(source)))
	runtime.KeepAlive(data)
	return err
}

// DeleteParser implements [Video].
func (v *videoLibrary) DeleteParser(p Parser) error {
	err := v.run("cuvidDestroyVideoParser", uintptr(p))
	v.lock.Lock()
	defer v.lock.Unlock()
	forget(v.parsers[p])
	delete(v.parsers, p)
	return err
}
