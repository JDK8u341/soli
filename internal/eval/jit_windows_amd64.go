package eval

import (
	"syscall"
	"unsafe"
)

const jitSupported = true

// These procedures are resolved lazily, only when a hot loop qualifies.
var (
	jitKernel  = syscall.NewLazyDLL("kernel32.dll")
	jitAlloc   = jitKernel.NewProc("VirtualAlloc")
	jitProtect = jitKernel.NewProc("VirtualProtect")
	jitFree    = jitKernel.NewProc("VirtualFree")
	jitCopy    = jitKernel.NewProc("RtlMoveMemory")
	jitFlush   = jitKernel.NewProc("FlushInstructionCache")
)

// Publish one small, private immutable code page per compiled loop. Dynamic
// code may be disallowed by the host. All failures leave the VM usable.
func installNativeLoop(fn *vmFunc) uintptr {
	code := compileNumericLoop(fn)
	if len(code) == 0 {
		return 0
	}
	for _, proc := range []*syscall.LazyProc{jitAlloc, jitProtect, jitFree, jitCopy, jitFlush} {
		if proc.Find() != nil {
			return 0
		}
	}
	const reserveCommit = 0x2000 | 0x1000
	size := uintptr(len(code))
	addr, _, _ := jitAlloc.Call(0, size, reserveCommit, syscall.PAGE_READWRITE)
	if addr == 0 {
		return 0
	}
	jitCopy.Call(addr, uintptr(unsafe.Pointer(&code[0])), size)
	var old uint32
	if ok, _, _ := jitProtect.Call(addr, size, syscall.PAGE_EXECUTE_READ, uintptr(unsafe.Pointer(&old))); ok == 0 {
		freeNativeLoop(addr)
		return 0
	}
	const currentProcess = ^uintptr(0)
	if ok, _, _ := jitFlush.Call(currentProcess, addr, size); ok == 0 {
		freeNativeLoop(addr)
		return 0
	}
	return addr
}

func freeNativeLoop(entry uintptr) {
	const release = 0x8000
	jitFree.Call(entry, 0, release)
}

// SyscallN supplies the Windows x64 ABI and keeps the pointer valid through
// the synchronous call. The leaf never calls Go or retains the argument.
func callNativeLoop(entry uintptr, words *[jitMaxArgs]int64) int {
	remaining, _, _ := syscall.SyscallN(entry, uintptr(unsafe.Pointer(words)), jitBatch)
	return jitBatch - int(remaining)
}
