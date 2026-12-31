// dav1d, entropy decoder: processors without assembly code
// Copyright © 2018, VideoLAN and dav1d authors
// Copyright © 2018, Two Orioles, LLC
// The file COPYING has the licence.

//go:build purego || !(amd64 || arm64)

package dav1d

// symbol is [symbolReader.symbolPlain].
//
// Parameters: refer to symbolPlain.
func (r *symbolReader) symbol(list []uint16, last int) int { return r.symbolPlain(list, last) }

// adaptiveBit is [symbolReader.adaptiveBitPlain].
//
// Parameters: refer to adaptiveBitPlain.
func (r *symbolReader) adaptiveBit(list *[2]uint16) bool { return r.adaptiveBitPlain(list) }

// largeToken is [symbolReader.largeTokenPlain].
//
// Parameters: refer to largeTokenPlain.
func (r *symbolReader) largeToken(list *[4]uint16) int { return r.largeTokenPlain(list) }

// readFast does nothing.
func (s *squareTokens) readFast() {}

// readFast does nothing.
func (s *signedTokens) readFast() {}
