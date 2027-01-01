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

package colorprofile

import (
	"encoding/binary"
	"hash/crc32"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// profileCase is a color space and the checksum of its profile. The checksums are those of FFmpeg in C with Little CMS 2.20.
type profileCase struct {
	primaries avutil.ColorPrimaries
	transfer  avutil.ColorTransfer
	checksum  uint32
	found     avutil.ColorTransfer // The transfer function that Detect finds. Some functions have the same curve.
}

var profileCases = []profileCase{
	{avutil.PrimariesBT709, avutil.TransferIEC6196621, 0x19fa4f67, avutil.TransferIEC6196621},
	{avutil.PrimariesBT2020, avutil.TransferLinear, 0x98898c69, avutil.TransferLinear},
	{avutil.PrimariesFilm, avutil.TransferSMPTE240M, 0xf742e246, avutil.TransferSMPTE240M},
	{avutil.PrimariesBT470BG, avutil.TransferGamma28, 0x5cd9ddff, avutil.TransferGamma28},
	{avutil.PrimariesBT470M, avutil.TransferGamma22, 0x50014398, avutil.TransferGamma22},
	{avutil.PrimariesSMPTE432, avutil.TransferBT202010, 0x52c7d7fb, avutil.TransferBT709},
}

// TestProfiles compares the profiles with the checksums, and finds their colors again.
func TestProfiles(t *testing.T) {
	const dateStart, dateEnd = 24, 36 // The position of the time at which the program made the profile.
	e, err := NewEngine()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range profileCases {
		profile, err := e.Generate(c.primaries, c.transfer)
		if err != nil {
			t.Fatal(err)
		}
		primaries, transfer, err := e.Detect(profile)
		if err != nil || primaries != c.primaries || transfer != c.found {
			t.Errorf("%v, %v: found %v, %v and the error %v", c.primaries, c.transfer, primaries, transfer, err)
		}
		clear(profile[dateStart:dateEnd])
		if got := crc32.ChecksumIEEE(profile); got != c.checksum {
			t.Errorf("%v, %v: the checksum is %08x, not %08x", c.primaries, c.transfer, got, c.checksum)
		}
	}
}

// TestErrors makes sure that the engine refuses incorrect data and color spaces that a profile cannot describe.
func TestErrors(t *testing.T) {
	e, err := NewEngine()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.Detect([]byte("no profile")); err == nil {
		t.Error("no error for a damaged profile")
	}
	if _, err := e.Generate(avutil.PrimariesBT2020, avutil.TransferSMPTE2084); err == nil {
		t.Error("no error for a function that has no curve")
	}
	if _, err := e.Generate(avutil.PrimariesUnspecified, avutil.TransferBT709); err == nil {
		t.Error("no error for unknown primaries")
	}
}

// TestBlackProfile makes sure that a profile with only black gives no color primaries.
func TestBlackProfile(t *testing.T) {
	e, err := NewEngine()
	if err != nil {
		t.Fatal(err)
	}
	profile, err := e.Generate(avutil.PrimariesBT709, avutil.TransferBT709)
	if err != nil {
		t.Fatal(err)
	}
	const tableStart, entrySize, valueStart, valueSize = 132, 12, 8, 12
	for i := range binary.BigEndian.Uint32(profile[tableStart-4:]) {
		entry := profile[tableStart+entrySize*i:]
		if name := string(entry[:4]); name == "rXYZ" || name == "gXYZ" || name == "bXYZ" {
			start := binary.BigEndian.Uint32(entry[4:]) + valueStart
			clear(profile[start:][:valueSize])
		}
	}
	if primaries, _, err := e.Detect(profile); err != nil || primaries != avutil.PrimariesUnspecified {
		t.Errorf("got the primaries %v and the error %v", primaries, err)
	}
}

// FuzzDetect gives damaged profiles to the engine.
func FuzzDetect(f *testing.F) {
	e, err := NewEngine()
	if err != nil {
		f.Fatal(err)
	}
	profile, err := e.Generate(avutil.PrimariesBT709, avutil.TransferBT709)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(profile)
	f.Fuzz(func(_ *testing.T, data []byte) { _, _, _ = e.Detect(data) })
}
