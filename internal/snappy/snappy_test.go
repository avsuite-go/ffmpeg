// Tests of the compression format Snappy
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

package snappy

import "testing"

// TestDecode reads data with each type of code.
func TestDecode(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"no compression", "\x03\x08abc", "abc"},
		{"a length in the next byte", "\x03\xF0\x02abc", "abc"},
		{"a short distance", "\x07\x08abc\x01\x03", "abcabca"},
		{"a distance with 2 bytes", "\x05\x08abc\x06\x02\x00", "abcbc"},
		{"a distance with 4 bytes", "\x04\x08abc\x03\x03\x00\x00\x00", "abca"},
		{"data that are not complete", "\x04\x08ab", "ab\x00\x00"},
		{"a large distance", "\x05\x08abc\x06\x04\x00", ""},
		{"a large copy", "\x04\x08abc\x06\x02\x00", ""},
		{"a large size", "\xFF\xFF\xFF\xFF\xFF", ""},
	} {
		size, err := Size([]byte(c.in))
		dst := make([]byte, size)
		if err == nil {
			err = Decode(dst, []byte(c.in))
		}
		if (err != nil) != (c.want == "") || err == nil && string(dst) != c.want {
			t.Errorf("%s: got %q and the error %v, want %q", c.name, dst, err, c.want)
		}
	}
}
