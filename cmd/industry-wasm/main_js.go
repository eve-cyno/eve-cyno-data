//go:build js && wasm && industrypack

// An untagged js/wasm build has no main and fails: the module must embed the pack.

package main

import (
	"syscall/js"

	"eve-cyno.dev/go/data/industry"
)

func main() {
	h := newHandler(defaultLoad, industry.Plan)
	fn := js.FuncOf(func(this js.Value, args []js.Value) any {
		line := ""
		if len(args) > 0 {
			line = args[0].String()
		}
		var executor js.Func
		executor = js.FuncOf(func(_ js.Value, pa []js.Value) any {
			resolve := pa[0]
			// A Go callback that blocks on a channel or a Promise deadlocks the JS event loop, so the
			// executor returns at once and the work runs in a goroutine that resolves the Promise.
			go func() {
				defer executor.Release()
				resolve.Invoke(string(h.handle([]byte(line))))
			}()
			return nil
		})
		return js.Global().Get("Promise").New(executor)
	})
	js.Global().Set("industryHandle", fn)
	if ready := js.Global().Get("industryReady"); ready.Type() == js.TypeFunction {
		ready.Invoke()
	}
	select {}
}
