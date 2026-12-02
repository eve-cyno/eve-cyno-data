//go:build js && wasm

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
			// The callback returns at once; the work runs in a goroutine.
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
