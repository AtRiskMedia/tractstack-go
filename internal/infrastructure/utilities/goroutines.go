package utilities

import (
	"fmt"
	"log/slog"
	"runtime/debug"
)

// Recover stops a panic in the goroutine that defers it: it logs "panic recovered" at
// Error with the name, the value and the stack, then calls onPanic (if not nil) with
// the value. It must be deferred directly, as in
//
//	defer utilities.Recover("worker pass", logger, nil)
//
// because recover only works in the deferred function itself: called from inside
// another deferred closure it returns nil and the panic goes on.
//
// In a loop, defer it around each iteration (a pass, a tenant, a job), not at the top
// of the goroutine, or the first panic ends the loop.
func Recover(name string, logger *slog.Logger, onPanic func(any)) {
	v := recover()
	if v == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	logger.Error("panic recovered", "goroutine", name, "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
	if onPanic != nil {
		onPanic(v)
	}
}

// Go runs fn in a new goroutine whose panic is recovered and logged by Recover.
func Go(name string, logger *slog.Logger, fn func()) {
	go func() {
		defer Recover(name, logger, nil)
		fn()
	}()
}
