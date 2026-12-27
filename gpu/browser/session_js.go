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
	"fmt"
	"syscall/js"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// queueLimit is the number of inputs that can wait in a codec. The codec then always has work, and the inputs use little memory.
const queueLimit = 8

// output is one result of a codec.
type output struct {
	value    js.Value // A VideoFrame or an EncodedVideoChunk.
	metadata js.Value // Only from an encoder.
}

// close releases the memory of a VideoFrame. It has no effect on other values.
func (o output) close() {
	if o.value.Get("close").Type() == js.TypeFunction {
		o.value.Call("close")
	}
}

// session connects Go to a VideoDecoder or a VideoEncoder. The browser gives the results at any time. The session keeps them until the
// program asks for them, because a codec of the port gives its results only during a call.
type session struct {
	codec     js.Value
	queue     string // The property with the number of inputs that wait.
	outputs   []output
	failure   error
	wake      chan struct{} // It has a value if something changed.
	functions []js.Func
}

// newSession makes a codec of the browser.
//
// Parameters:
//   - class: "VideoDecoder" or "VideoEncoder".
//   - queue: refer to [session].
//   - config: the configuration for the codec.
//
// The error is [avutil.ErrUnsupported] if the browser does not support the configuration.
func newSession(class, queue string, config map[string]any) (*session, error) {
	codec, err := constructor(class)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", err, avutil.ErrUnsupported)
	}
	support, err := await(func() js.Value { return codec.Call("isConfigSupported", config) })
	if err != nil || !support.Get("supported").Bool() {
		return nil, fmt.Errorf("the browser does not support the codec %v with this size and these options: %w", config["codec"], avutil.ErrUnsupported)
	}
	s := &session{queue: queue, wake: make(chan struct{}, 1)}
	err = guard(func() {
		s.codec = codec.New(map[string]any{
			"output": s.callback(func(values []js.Value) {
				o := output{value: values[0]}
				if len(values) > 1 {
					o.metadata = values[1]
				}
				s.outputs = append(s.outputs, o)
			}),
			"error": s.callback(func(values []js.Value) { s.fail(toError(values[0])) }),
		})
		s.codec.Set("ondequeue", s.callback(func([]js.Value) {}))
		s.codec.Call("configure", config)
	})
	if err != nil {
		s.close()
		return nil, fmt.Errorf("%w: %w", err, avutil.ErrUnsupported)
	}
	return s, nil
}

// callback makes a function that the browser can call. The session releases it.
//
// Parameters:
//   - f: the function. After it, the program examines the session again.
func (s *session) callback(f func(values []js.Value)) js.Func {
	function := js.FuncOf(func(_ js.Value, values []js.Value) any {
		f(values)
		s.signal()
		return nil
	})
	s.functions = append(s.functions, function)
	return function
}

// signal continues a call that waits.
func (s *session) signal() {
	select {
	case s.wake <- struct{}{}:
	default: // The channel already has a value.
	}
}

// fail keeps the first error.
//
// Parameters:
//   - err: the error, or nil.
func (s *session) fail(err error) {
	if s.failure == nil {
		s.failure = err
	}
}

// send gives an input to the codec and then the results to the program. It waits if too many inputs are in the queue.
//
// Parameters:
//   - method: "decode" or "encode".
//   - input: the arguments of the method.
//   - emit: gets the results, which then belong to the function.
func (s *session) send(method string, input []any, emit func(output) error) error {
	if s.failure == nil {
		s.fail(guard(func() { s.codec.Call(method, input...) }))
	}
	return s.drain(func() bool { return s.codec.Get(s.queue).Int() <= queueLimit }, emit)
}

// flush waits for all results.
//
// Parameters:
//   - emit: refer to send.
func (s *session) flush(emit func(output) error) error {
	done := false
	if s.failure == nil {
		s.fail(guard(func() {
			settle(s.codec.Call("flush"), func(_ js.Value, err error) {
				done = true
				s.fail(err)
				s.signal()
			})
		}))
	}
	return s.drain(func() bool { return done }, emit)
}

// drain gives the results to the program until a condition is true. It also continues while it waits, because a decoder can stop if
// the program keeps too many frames.
//
// Parameters:
//   - ready: the condition.
//   - emit: refer to send.
func (s *session) drain(ready func() bool, emit func(output) error) error {
	for {
		for len(s.outputs) > 0 {
			o := s.outputs[0]
			s.outputs = s.outputs[1:]
			if err := emit(o); err != nil {
				return err
			}
		}
		if s.failure != nil {
			return codecError{s.failure}
		}
		if ready() {
			return nil
		}
		<-s.wake
	}
}

// codecError is an error from the codec of the browser. It is different from the errors of the program that gets the results.
type codecError struct{ error }

// Unwrap returns the original error.
func (e codecError) Unwrap() error { return e.error }

// close stops the codec and releases the results that remain.
func (s *session) close() {
	for _, o := range s.outputs {
		o.close()
	}
	s.outputs = nil
	if s.codec.Truthy() {
		s.codec.Set("ondequeue", nil)
		if s.codec.Get("state").String() != "closed" {
			s.codec.Call("close")
		}
	}
	for _, f := range s.functions {
		f.Release()
	}
	s.functions = nil
}
