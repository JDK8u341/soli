//go:build !windows || !amd64

package eval

const jitSupported = false

func installNativeLoop(*vmFunc) uintptr              { return 0 }
func freeNativeLoop(uintptr)                         {}
func callNativeLoop(uintptr, *[jitMaxArgs]int64) int { return 0 }
