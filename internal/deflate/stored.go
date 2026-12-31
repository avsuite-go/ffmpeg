// compress data with the deflate method
// Copyright (C) 1995-2023 Jean-loup Gailly and Mark Adler
//
// This software is provided 'as-is', without any express or implied warranty. In no event will the authors be held liable for
// any damages arising from the use of this software.
//
// Permission is granted to anyone to use this software for any purpose, including commercial applications, and to alter it and
// redistribute it freely, subject to the following restrictions:
//
//  1. The origin of this software must not be misrepresented; you must not claim that you wrote the original software. If you
//     use this software in a product, an acknowledgment in the product documentation would be appreciated but is not required.
//  2. Altered source versions must be plainly marked as such, and must not be misrepresented as being the original software.
//  3. This notice may not be removed or altered from any source distribution.

// Ported to Go from deflate.c in zlib 1.3. This is an altered version of the original software.

package deflate

// These are the limits of the blocks without compression.
const (
	storedHeader  = 5     // The number of bytes before the data of a block.
	largestStored = 65535 // The largest number of bytes in a block.
	pendingSize   = 1 << 16
)

// store writes the input without compression. This is for the level 0.
//
// If the output has sufficient memory, the bytes go directly to it. If it does not, they wait in the window until there are
// sufficient bytes for a block.
//
// Parameters:
//   - mode: tells what to do after the last byte.
func (w *Writer) store(mode mode) {
	for isDone := false; !isDone; {
		var isWaiting bool
		if isDone, isWaiting = w.storeStep(mode); mode != keep && !isWaiting && len(w.out) > 0 {
			w.flush() // The C version gives each part to the program at the end of the stream, also if it is not full.
		}
	}
}

// storeStep does the work of one call of the C version.
//
// Parameters:
//   - mode: refer to [Writer.store].
//
// The result isDone is false if there is more work. The result isWaiting is true if the start of the next part of the output is
// ready, but the C version adds it to the output only later.
func (w *Writer) storeStep(mode mode) (isDone, isWaiting bool) {
	const worthy = windowSize // Do not write smaller blocks directly, unless this is the end.
	before := w.input
	for {
		if w.room() < storedHeader {
			break
		}
		waiting := w.start - w.blockStart
		all := waiting + len(w.input)
		size := min(largestStored, all, w.room()-storedHeader)
		if size < worthy && (mode == keep || size != all || mode == sync && size == 0) {
			break
		}
		last := mode == finish && size == all
		w.out = appendStoredHeader(w.out, size, last)
		fromWindow := min(waiting, size)
		w.out = append(w.out, w.window[w.blockStart:][:fromWindow]...)
		w.blockStart += fromWindow
		end := len(w.out) + size - fromWindow
		w.read(w.out[len(w.out):end])
		w.out = w.out[:end]
		if last {
			if w.room() == 0 {
				w.flush()
			}
			return true, true
		}
	}
	w.remember(before[:len(before)-len(w.input)])
	if mode == sync && len(w.input) == 0 && w.start == w.blockStart {
		return true, false
	}

	// Put the other input in the window.
	if len(w.input) > bufferSize-w.start && w.blockStart >= windowSize {
		w.blockStart -= windowSize
		w.start -= windowSize
		copy(w.window[:w.start], w.window[windowSize:])
	}
	w.start += w.read(w.window[w.start:])

	const most = pendingSize - storedHeader
	waiting := w.start - w.blockStart
	if waiting >= windowSize || mode != keep && len(w.input) == 0 && waiting <= most {
		size := min(waiting, most)
		last := mode == finish && len(w.input) == 0 && size == waiting
		block := appendStoredHeader(nil, size, last)
		isWaiting = w.put(append(block, w.window[w.blockStart:][:size]...))
		w.blockStart += size
		return last || mode == keep && len(w.input) == 0, isWaiting
	}
	return mode == keep && len(w.input) == 0, false
}

// remember adds the input that went directly to the output to the window.
//
// Parameters:
//   - used: the input.
func (w *Writer) remember(used []byte) {
	if len(used) == 0 {
		return
	}
	if len(used) >= windowSize {
		w.start = copy(w.window[:], used[len(used)-windowSize:])
	} else {
		if bufferSize-w.start <= len(used) {
			w.start -= windowSize
			copy(w.window[:w.start], w.window[windowSize:])
		}
		w.start += copy(w.window[w.start:], used)
	}
	w.blockStart = w.start
}

// appendStoredHeader adds the header of a block without compression.
//
// Parameters:
//   - out: the output. It must be at the start of a byte.
//   - size: the number of bytes in the block.
//   - last: this is the last block of the stream.
func appendStoredHeader(out []byte, size int, last bool) []byte {
	kind := byte(0)
	if last {
		kind = 1
	}
	return append(out, kind, byte(size), byte(size>>8), byte(^size), byte(^size>>8))
}
