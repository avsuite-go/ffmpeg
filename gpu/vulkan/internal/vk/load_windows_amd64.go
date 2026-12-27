// Loads the Vulkan driver on Windows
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

package vk

import (
	"fmt"
	"syscall"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// Load finds the Vulkan driver. It searches only the system directory of Windows, thus a file with the same name in a different
// directory cannot replace the library. The table contains only the commands that need no instance.
func Load() (*Table, error) {
	const searchSystem32 = 0x800
	const name = "vulkan-1.dll"
	path, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	load := syscall.NewLazyDLL("kernel32.dll").NewProc("LoadLibraryExW")
	handle, _, err := load.Call(uintptr(unsafe.Pointer(path)), 0, searchSystem32)
	if handle == 0 {
		return nil, fmt.Errorf("the computer has no Vulkan driver: %s: %w: %w", name, err, avutil.ErrUnsupported)
	}
	get, err := syscall.GetProcAddress(syscall.Handle(handle), "vkGetInstanceProcAddr")
	if err != nil {
		return nil, err
	}
	t := &Table{}
	t.addresses[commandGetInstanceProcAddr] = get
	t.FindInstanceCommands(0)
	return t, nil
}

// invoke calls a function of the driver.
//
// Parameters:
//   - address: the address of the function.
//   - arguments: the arguments.
//
//go:uintptrescapes
func invoke(address uintptr, arguments ...uintptr) uintptr {
	result, _, _ := syscall.SyscallN(address, arguments...)
	return result
}
