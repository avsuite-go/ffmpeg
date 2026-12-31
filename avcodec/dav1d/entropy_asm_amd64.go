// dav1d, entropy decoder: assembly code
// Copyright © 2018, VideoLAN and dav1d authors
// Copyright © 2018, Two Orioles, LLC
// The file COPYING has the licence.

//go:build !purego

package dav1d

// adaptiveBitAsm is [symbolReader.adaptiveBitPlain] in assembly.
//
//go:noescape
func adaptiveBitAsm(r *symbolReader, list *[2]uint16) bool

// adaptiveBit is [symbolReader.adaptiveBitPlain] in assembly, if the processor supports it.
//
// Parameters: refer to adaptiveBitPlain.
func (r *symbolReader) adaptiveBit(list *[2]uint16) bool {
	if !hasSymbolAssembly {
		return r.adaptiveBitPlain(list)
	}
	return adaptiveBitAsm(r, list)
}
