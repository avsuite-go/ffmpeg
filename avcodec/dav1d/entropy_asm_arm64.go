// dav1d, entropy decoder: assembly code
// Copyright © 2018, VideoLAN and dav1d authors
// Copyright © 2018, Two Orioles, LLC
// The file COPYING has the licence.

//go:build !purego

package dav1d

// adaptiveBit is [symbolReader.adaptiveBitPlain]. Assembly is not faster for one bit on an ARM processor.
//
// Parameters: refer to adaptiveBitPlain.
func (r *symbolReader) adaptiveBit(list *[2]uint16) bool { return r.adaptiveBitPlain(list) }
