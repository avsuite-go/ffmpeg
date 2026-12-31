// dav1d, entropy decoder: tests of the stack of the assembly code
// Copyright © 2018, VideoLAN and dav1d authors
// Copyright © 2018, Two Orioles, LLC
// The file COPYING has the licence.

//go:build !purego && (amd64 || arm64)

package dav1d

import (
	"runtime"
	"sync/atomic"
	"testing"
)

// TestGarbageCollection makes sure that the garbage collector can examine the stack while the assembly code calls Go.
func TestGarbageCollection(t *testing.T) {
	list, token, bit := [16]uint16{16384, 8192, 4096}, [4]uint16{16384, 8192, 4096}, [2]uint16{16384}
	for name, read := range map[string]func(r *symbolReader){
		"symbol":       func(r *symbolReader) { r.symbol(list[:], 3) },
		"large token":  func(r *symbolReader) { r.largeToken(&token) },
		"adaptive bit": func(r *symbolReader) { r.adaptiveBit(&bit) },
	} {
		t.Run(name, func(t *testing.T) {
			var stop atomic.Bool
			done := make(chan struct{})
			go func() {
				defer close(done)
				r := newSymbolReader(nil, false)
				for !stop.Load() {
					r.size, r.count = 0x8000, 0 // The function must call Go to refill the window.
					read(&r)
				}
			}()
			for range 200 {
				runtime.GC()
			}
			stop.Store(true)
			<-done
		})
	}
}
