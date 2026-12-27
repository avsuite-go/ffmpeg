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
	"sync"
	"syscall"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// These are the positions of the functions in [functionList].
const (
	functionCodecCount   = 1
	functionCodecs       = 4
	functionFeature      = 7
	functionStart        = 11
	functionNewInput     = 12
	functionFreeInput    = 13
	functionNewOutput    = 14
	functionFreeOutput   = 15
	functionEncode       = 16
	functionLockOutput   = 17
	functionUnlockOutput = 18
	functionLockInput    = 19
	functionUnlockInput  = 20
	functionHeader       = 22
	functionMap          = 25
	functionUnmap        = 26
	functionClose        = 27
	functionOpen         = 29
	functionRegister     = 30
	functionUnregister   = 31
	functionLastError    = 37
	functionSetStreams   = 38
	functionPreset       = 39
)

// These are other values of the interface.
const (
	statusNeedsMoreInput  = 17 // The encoder has no output yet. This is not an error.
	sessionForCUDA        = 1
	inputInDevice         = 1
	largestHeader         = 512
	largestCodecCount     = 64
	oldestDriverForEncode = "570.0"
)

// encodeStatus has the description of each error of the encoder.
var encodeStatus = [...]string{"success", "no encode device", "unsupported device", "invalid encoder device", "invalid device",
	"device does not exist", "invalid ptr", "invalid event", "invalid param", "invalid call", "out of memory",
	"encoder not initialized", "unsupported param", "lock busy", "not enough buffer", "invalid version", "map failed",
	"need more input", "encoder busy", "event not registered", "generic error", "incompatible client key", "unimplemented",
	"resource register failed", "resource not registered", "resource not mapped", "need more output"}

// openEncoding loads the library for the encoder.
func openEncoding() (Encoding, error) {
	l, err := openLibrary("nvEncodeAPI64.dll", "NvEncodeAPIGetMaxSupportedVersion", "NvEncodeAPICreateInstance")
	if err != nil {
		return nil, err
	}
	var newest uint32
	if status := l.call("NvEncodeAPIGetMaxSupportedVersion", uintptr(unsafe.Pointer(&newest))); status != 0 {
		return nil, &Error{Function: "NvEncodeAPIGetMaxSupportedVersion", Status: status}
	}
	if newest < apiMajor<<4|apiMinor {
		return nil, fmt.Errorf("the NVIDIA driver supports version %d.%d of the encoder interface, but version %d.%d is necessary. "+
			"Install the driver %s or a later one: %w", newest>>4, newest&15, apiMajor, apiMinor, oldestDriverForEncode, avutil.ErrUnsupported)
	}
	e := &encodeLibrary{version: versionList}
	if status := l.call("NvEncodeAPICreateInstance", uintptr(unsafe.Pointer(e))); status != 0 {
		return nil, &Error{Function: "NvEncodeAPICreateInstance", Status: status}
	}
	return e, nil
}

// loadEncoding is openEncoding with only one call.
var loadEncoding = sync.OnceValues(openEncoding)

// encodeLibrary implements [Encoding].
type encodeLibrary functionList

// OpenSession implements [Encoding].
func (l *encodeLibrary) OpenSession(c Context) (Session, error) {
	s := &session{functions: &l.functions}
	request := &sessionRequest{version: versionSession, deviceType: sessionForCUDA, context: c, apiVersion: apiVersion}
	status, _, _ := syscall.SyscallN(l.functions[functionOpen], uintptr(unsafe.Pointer(request)), uintptr(unsafe.Pointer(&s.handle)))
	if status != 0 {
		err := s.failure("NvEncOpenEncodeSessionEx", Status(status))
		if s.handle != 0 {
			s.Close() // The interface needs this also after an error.
		}
		return nil, err
	}
	return s, nil
}

// session implements [Session].
type session struct {
	functions *[318]uintptr
	handle    uintptr
}

// call calls a function with the handle of the session as the first argument.
//
// Parameters:
//   - function: the position of the function.
//   - arguments: the other arguments.
//
//go:uintptrescapes
func (s *session) call(function int, arguments ...uintptr) Status {
	all := [6]uintptr{s.handle}
	n := copy(all[1:], arguments)
	result, _, _ := syscall.SyscallN(s.functions[function], all[:n+1]...)
	return Status(result)
}

// check calls a function and returns its error.
//
// Parameters:
//   - name: the name of the function for the error.
//   - function, arguments: refer to call.
//
//go:uintptrescapes
func (s *session) check(name string, function int, arguments ...uintptr) error {
	return s.failure(name, s.call(function, arguments...))
}

// failure makes the error for a status, or nil.
//
// Parameters:
//   - name: the name of the function.
//   - status: the status.
func (s *session) failure(name string, status Status) error {
	if status == 0 {
		return nil
	}
	e := &Error{Function: name, Status: status}
	if int(status) < len(encodeStatus) {
		e.Description = encodeStatus[status]
	}
	if s.handle != 0 {
		address, _, _ := syscall.SyscallN(s.functions[functionLastError], s.handle)
		if text := textAt(*(**byte)(unsafe.Pointer(&address))); text != "" {
			e.Description += ": " + text
		}
	}
	return e
}

// Codecs implements [Session].
func (s *session) Codecs() ([]GUID, error) {
	var count uint32
	if err := s.check("NvEncGetEncodeGUIDCount", functionCodecCount, uintptr(unsafe.Pointer(&count))); err != nil {
		return nil, err
	}
	list := make([]GUID, min(max(count, 1), largestCodecCount))
	err := s.check("NvEncGetEncodeGUIDs", functionCodecs, uintptr(unsafe.Pointer(&list[0])), uintptr(len(list)), uintptr(unsafe.Pointer(&count)))
	return list[:min(int(count), len(list))], err
}

// Feature implements [Session].
func (s *session) Feature(codec GUID, f Feature) int {
	var value int32
	request := &featureRequest{version: versionFeature, feature: f}
	status := s.call(functionFeature, uintptr(unsafe.Pointer(&codec)), uintptr(unsafe.Pointer(request)), uintptr(unsafe.Pointer(&value)))
	if status != 0 {
		return 0
	}
	return int(value)
}

// Preset implements [Session].
func (s *session) Preset(codec, preset GUID, t Tuning) (*EncodeConfig, error) {
	p := &presetConfig{version: versionPreset}
	p.config.version = versionConfig
	err := s.check("NvEncGetEncodePresetConfigEx", functionPreset, uintptr(unsafe.Pointer(&codec)), uintptr(unsafe.Pointer(&preset)),
		uintptr(t), uintptr(unsafe.Pointer(p)))
	p.config.version = versionConfig
	return &p.config, err
}

// Start implements [Session].
func (s *session) Start(e *EncodeSettings) error {
	e.version, e.Config.version = versionSettings, versionConfig
	if err := s.check("NvEncInitializeEncoder", functionStart, uintptr(unsafe.Pointer(e))); err != nil {
		return err
	}
	// The encoder must wait for the copies in the usual stream.
	stream := new(uintptr)
	return s.check("NvEncSetIOCudaStreams", functionSetStreams, uintptr(unsafe.Pointer(stream)), uintptr(unsafe.Pointer(stream)))
}

// Header implements [Session].
func (s *session) Header() ([]byte, error) {
	data, size := make([]byte, largestHeader), new(uint32)
	request := &headerRequest{version: versionHeader, capacity: largestHeader, data: unsafe.Pointer(&data[0]), size: size}
	err := s.check("NvEncGetSequenceParams", functionHeader, uintptr(unsafe.Pointer(request)))
	return data[:min(*size, largestHeader)], err
}

// NewInput implements [Session].
func (s *session) NewInput(width, height int, f SurfaceFormat) (Input, error) {
	request := &newInput{version: versionInput, width: uint32(width), height: uint32(height), format: f}
	err := s.check("NvEncCreateInputBuffer", functionNewInput, uintptr(unsafe.Pointer(request)))
	return request.input, err
}

// Write implements [Session].
func (s *session) Write(i Input, fill func(data unsafe.Pointer, pitch int) error) error {
	request := &lockedInput{version: versionLockInput, input: i}
	if err := s.check("NvEncLockInputBuffer", functionLockInput, uintptr(unsafe.Pointer(request))); err != nil {
		return err
	}
	err := fill(request.data, int(request.pitch))
	if unlockErr := s.check("NvEncUnlockInputBuffer", functionUnlockInput, uintptr(i)); err == nil {
		err = unlockErr
	}
	return err
}

// FreeInput implements [Session].
func (s *session) FreeInput(i Input) error {
	return s.check("NvEncDestroyInputBuffer", functionFreeInput, uintptr(i))
}

// Register implements [Session].
func (s *session) Register(address Pointer, width, height, pitch int, f SurfaceFormat) (Registration, error) {
	request := &registeredInput{version: versionRegister, kind: inputInDevice, address: address,
		width: uint32(width), height: uint32(height), pitch: uint32(pitch), format: f}
	err := s.check("NvEncRegisterResource", functionRegister, uintptr(unsafe.Pointer(request)))
	return request.registration, err
}

// Unregister implements [Session].
func (s *session) Unregister(r Registration) error {
	return s.check("NvEncUnregisterResource", functionUnregister, uintptr(r))
}

// MapInput implements [Session].
func (s *session) MapInput(r Registration) (Input, SurfaceFormat, error) {
	request := &mappedInput{version: versionMap, registration: r}
	err := s.check("NvEncMapInputResource", functionMap, uintptr(unsafe.Pointer(request)))
	return request.input, request.format, err
}

// UnmapInput implements [Session].
func (s *session) UnmapInput(i Input) error {
	return s.check("NvEncUnmapInputResource", functionUnmap, uintptr(i))
}

// NewOutput implements [Session].
func (s *session) NewOutput() (Output, error) {
	request := &newOutput{version: versionOutput}
	err := s.check("NvEncCreateBitstreamBuffer", functionNewOutput, uintptr(unsafe.Pointer(request)))
	return request.output, err
}

// FreeOutput implements [Session].
func (s *session) FreeOutput(o Output) error {
	return s.check("NvEncDestroyBitstreamBuffer", functionFreeOutput, uintptr(o))
}

// Encode implements [Session].
func (s *session) Encode(source *Source) (ready bool, err error) {
	source.version = versionSource
	status := s.call(functionEncode, uintptr(unsafe.Pointer(source)))
	if status == statusNeedsMoreInput {
		return false, nil
	}
	return status == 0, s.failure("NvEncEncodePicture", status)
}

// Read implements [Session].
func (s *session) Read(o Output, receive func(c *Coded, data []byte) error) error {
	c := &Coded{version: versionLockOutput, output: o}
	if err := s.check("NvEncLockBitstream", functionLockOutput, uintptr(unsafe.Pointer(c))); err != nil {
		return err
	}
	err := receive(c, unsafe.Slice((*byte)(c.data), c.size))
	if unlockErr := s.check("NvEncUnlockBitstream", functionUnlockOutput, uintptr(o)); err == nil {
		err = unlockErr
	}
	return err
}

// Close implements [Session].
func (s *session) Close() error {
	status, _, _ := syscall.SyscallN(s.functions[functionClose], s.handle)
	s.handle = 0 // The function for the last error needs an open session.
	return s.failure("NvEncDestroyEncoder", Status(status))
}
