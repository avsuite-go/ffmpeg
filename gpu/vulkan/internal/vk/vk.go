// Access to the Vulkan driver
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

// Package vk calls the Vulkan driver of the computer. It uses no cgo.
//
// The structures and commands in the file api.go come from the registry of Vulkan. After the first use of a different name of
// the interface in this module, run tools/cmd/vulkanapi again.
package vk

import (
	"fmt"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// Table contains the addresses of the commands.
type Table struct{ addresses [len(commandNames)]uintptr }

// find gets the addresses of the commands. A command that the driver does not have gives the error
// [ErrorExtensionNotPresent].
//
// Parameters:
//   - get: gives the address for a name, or zero.
func (t *Table) find(get func(name *byte) uintptr) {
	for i, name := range commandNames {
		if address := get(Text(name)); address != 0 {
			t.addresses[i] = address
		}
	}
}

// call calls a command. The directive keeps the memory behind each pointer in the arguments at its address during the call.
//
// Parameters:
//   - command: the number of the command.
//   - arguments: the arguments.
//
//go:uintptrescapes
func (t *Table) call(command int, arguments ...uintptr) uintptr {
	address := t.addresses[command]
	if address == 0 {
		missing := ErrorExtensionNotPresent
		return uintptr(uint32(missing))
	}
	return invoke(address, arguments...)
}

// FindInstanceCommands gets the commands of an instance.
//
// Parameters:
//   - instance: the instance, or zero for the commands that need no instance.
func (t *Table) FindInstanceCommands(instance Instance) {
	t.find(func(name *byte) uintptr {
		return t.call(commandGetInstanceProcAddr, uintptr(instance), uintptr(unsafe.Pointer(name)))
	})
}

// ForDevice returns a table with the direct addresses of the commands of a device.
//
// Parameters:
//   - device: the device.
func (t *Table) ForDevice(device Device) *Table {
	direct := *t
	direct.find(func(name *byte) uintptr {
		return t.call(commandGetDeviceProcAddr, uintptr(device), uintptr(unsafe.Pointer(name)))
	})
	return &direct
}

// Text converts a text to the form of C.
//
// Parameters:
//   - text: the text.
func Text(text string) *byte { return unsafe.SliceData(append([]byte(text), 0)) }

// First returns the address of the first element of a list, or nil for an empty list.
//
// Parameters:
//   - list: the list.
func First[T any](list []T) *T {
	if len(list) == 0 {
		return nil
	}
	return &list[0]
}

// Bool converts a value to the type of Vulkan.
//
// Parameters:
//   - value: the value.
func Bool(value bool) Bool32 {
	if value {
		return 1
	}
	return 0
}

// Error is an error of the driver.
type Error struct {
	Operation string
	Result    Result
}

// Error implements the interface error.
func (e *Error) Error() string {
	if text := descriptions[e.Result]; text != "" {
		return e.Operation + ": " + text
	}
	return fmt.Sprintf("%s: error %d of the Vulkan driver", e.Operation, e.Result)
}

// Unwrap shows that a missing part of the driver is an operation without support.
func (e *Error) Unwrap() error {
	switch e.Result {
	case ErrorExtensionNotPresent, ErrorFeatureNotPresent, ErrorFormatNotSupported, ErrorIncompatibleDriver, ErrorLayerNotPresent,
		ErrorImageUsageNotSupportedKHR, ErrorVideoPictureLayoutNotSupportedKHR, ErrorVideoProfileCodecNotSupportedKHR,
		ErrorVideoProfileFormatNotSupportedKHR, ErrorVideoProfileOperationNotSupportedKHR, ErrorVideoStdVersionNotSupportedKHR:
		return avutil.ErrUnsupported
	}
	return nil
}

// descriptions explains the errors that a user can get.
var descriptions = map[Result]string{
	ErrorOutOfHostMemory:      "the computer has not sufficient memory",
	ErrorOutOfDeviceMemory:    "the graphics card has not sufficient memory",
	ErrorInitializationFailed: "the Vulkan driver cannot start",
	ErrorDeviceLost:           "the graphics card stopped",
	ErrorLayerNotPresent:      "a layer of Vulkan is not installed",
	ErrorExtensionNotPresent:  "the Vulkan driver does not have a necessary extension",
	ErrorFeatureNotPresent:    "the graphics card does not have a necessary function",
	ErrorIncompatibleDriver:   "the computer has no Vulkan driver for this program",
	ErrorFormatNotSupported:   "the graphics card does not support the format",

	ErrorVideoPictureLayoutNotSupportedKHR:    "the graphics card does not support interlaced video",
	ErrorVideoProfileCodecNotSupportedKHR:     "the graphics card does not support the profile of the video",
	ErrorVideoProfileFormatNotSupportedKHR:    "the graphics card does not support the pixel format of the video",
	ErrorVideoProfileOperationNotSupportedKHR: "the graphics card does not support this type of video",
}

// Check converts the result of a command to an error.
//
// Parameters:
//   - operation: tells what the program did.
//   - result: the result.
func Check(operation string, result Result) error {
	if result >= 0 {
		return nil
	}
	return &Error{operation, result}
}
