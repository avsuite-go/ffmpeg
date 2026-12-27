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

package browser

import (
	"errors"
	"fmt"
	"syscall/js"
)

// guard calls a function and returns the JavaScript exception that occurs in it.
//
// Parameters:
//   - f: the function.
func guard(f func()) (err error) {
	defer func() {
		switch e := recover().(type) {
		case nil:
		case js.Error:
			err = e
		default:
			panic(e)
		}
	}()
	f()
	return nil
}

// toError converts the reason of a failure to a Go error.
//
// Parameters:
//   - reason: the value from the browser. It is usually an Error object.
func toError(reason js.Value) error {
	if reason.Type() == js.TypeObject {
		return js.Error{Value: reason}
	}
	return errors.New(reason.String())
}

// settle calls a function when a promise has a result.
//
// Parameters:
//   - promise: the promise.
//   - done: gets the result or the error. It must not block.
func settle(promise js.Value, done func(js.Value, error)) {
	var resolved, rejected js.Func
	finish := func(result js.Value, err error) {
		resolved.Release()
		rejected.Release()
		done(result, err)
	}
	first := func(values []js.Value) js.Value {
		if len(values) == 0 {
			return js.Undefined()
		}
		return values[0]
	}
	resolved = js.FuncOf(func(_ js.Value, values []js.Value) any {
		finish(first(values), nil)
		return nil
	})
	rejected = js.FuncOf(func(_ js.Value, values []js.Value) any {
		finish(js.Undefined(), toError(first(values)))
		return nil
	})
	promise.Call("then", resolved, rejected)
}

// await waits for the result of an asynchronous function. The other goroutines and the browser continue.
//
// Parameters:
//   - start: calls the function and returns its promise.
func await(start func() js.Value) (result js.Value, err error) {
	var promise js.Value
	if err := guard(func() { promise = start() }); err != nil {
		return js.Undefined(), err
	}
	done := make(chan struct{})
	settle(promise, func(value js.Value, failure error) {
		result, err = value, failure
		close(done)
	})
	<-done
	return result, err
}

// constructor returns a class of the browser, such as "VideoDecoder".
//
// Parameters:
//   - name: the name of the class.
func constructor(name string) (js.Value, error) {
	class := js.Global().Get(name)
	if class.Type() != js.TypeFunction {
		return class, fmt.Errorf("this browser has no %s", name)
	}
	return class, nil
}

// toBytes copies a slice to a new Uint8Array.
//
// Parameters:
//   - data: the slice.
func toBytes(data []byte) js.Value {
	array := js.Global().Get("Uint8Array").New(len(data))
	js.CopyBytesToJS(array, data)
	return array
}

// fromBytes copies the contents of an ArrayBuffer, or of a view of one, to a new slice. The result is nil if there is no value.
//
// Parameters:
//   - source: the value.
func fromBytes(source js.Value) []byte {
	if !source.Truthy() {
		return nil
	}
	class := js.Global().Get("Uint8Array")
	array := source
	if buffer := source.Get("buffer"); buffer.Truthy() {
		array = class.New(buffer, source.Get("byteOffset"), source.Get("byteLength"))
	} else {
		array = class.New(source)
	}
	data := make([]byte, array.Length())
	js.CopyBytesToGo(data, array)
	return data
}
