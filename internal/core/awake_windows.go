package core

import (
	"runtime"
	"sync"

	"golang.org/x/sys/windows"
)

var setThreadExecutionState = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")

const (
	esContinuous     = 0x80000000
	esSystemRequired = 0x00000001
)

// osInhibitSleep calls SetThreadExecutionState(ES_CONTINUOUS|
// ES_SYSTEM_REQUIRED). The state belongs to the calling thread, so a
// goroutine locked to its thread holds it until stop.
func osInhibitSleep() (func(), error) {
	done := make(chan struct{})
	errc := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if r, _, err := setThreadExecutionState.Call(uintptr(esContinuous | esSystemRequired)); r == 0 {
			errc <- err
			return
		}
		errc <- nil
		<-done
		setThreadExecutionState.Call(uintptr(esContinuous))
	}()
	if err := <-errc; err != nil {
		return nil, err
	}
	var once sync.Once
	return func() { once.Do(func() { close(done) }) }, nil
}

func osNotify(title, msg string) {}
