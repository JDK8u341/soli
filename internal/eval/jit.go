package eval

// A trace starts immediately after opTailSelf, when caller temporaries and
// lazy slots are dead. It advances only *entire* self iterations. At every
// exit the VM resumes at pc=0 and retains ownership of returns, errors,
// result caching, and any operations outside the compiled path.
const (
	jitWarmup   = 1024
	jitBatch    = 4096
	jitMaxArgs  = 4
	jitMaxLoops = 32
)

type jitLoop struct {
	entry    uintptr
	warm     uint16
	floats   uint8 // bit i is set when argument i is binary64
	rejected bool
}

type jitRuntime struct {
	disabled bool
	live     []*jitLoop
}

// DisableJIT keeps this runtime on the bytecode interpreter.
func (rt *Runtime) DisableJIT() {
	rt.jit.disabled = true
}

// RunEntry defers this even when the native loop exits to a failing VM path.
func (rt *Runtime) releaseJIT() {
	for _, loop := range rt.jit.live {
		freeNativeLoop(loop.entry)
		*loop = jitLoop{}
	}
	rt.jit.live = nil
}

func (rt *Runtime) runJIT(fn *vmFunc, args []vmVal) {
	loop := &fn.jit
	if loop.warm < jitWarmup {
		loop.warm++
		if loop.warm < jitWarmup {
			return
		}
	}
	if len(args) > jitMaxArgs || len(args) == 0 || fn.needsOwner {
		loop.rejected = true
		return
	}

	// This is the only data native code can access. No pointers, VM tags or
	// user memory addresses cross the boundary. Recheck at every entry since
	// the same def can be called with values from several type domains.
	var words [jitMaxArgs]int64
	var floats uint8
	for i, arg := range args {
		switch arg.tag {
		case vmInt:
		case vmFloat:
			if nonfiniteBits(arg.i) {
				loop.warm = 0
				return
			}
			floats |= 1 << i
		default:
			loop.warm = 0
			return
		}
		words[i] = arg.i
	}

	if loop.entry == 0 {
		if len(rt.jit.live) == jitMaxLoops {
			loop.warm = 0
			return
		}
		loop.floats = floats
		candidate := fn
		expandable := fn.numSlots != 0 || len(fn.callSites) != 0
		if expandable && floats == 0 {
			if shadow := rt.fusedNumericLoop(fn); shadow != nil {
				candidate = shadow
			}
		}
		loop.entry = installNativeLoop(candidate)
		if loop.entry == 0 {
			// Integer expansion may still succeed on a later invocation.
			if expandable && floats != 0 {
				loop.warm = 0
				return
			}
			loop.rejected = true
			return
		}
		rt.jit.live = append(rt.jit.live, loop)
		rt.Stats.JITCompiles++
	} else if loop.floats != floats {
		// The compiled trace is monomorphic. A later call can legitimately
		// use the same def with different argument types.
		loop.warm = 0
		return
	}

	n := callNativeLoop(loop.entry, &words)
	if floats != 0 {
		// Do not commit any part of a batch producing NaN or infinity.
		// Replaying the pure loop in the VM preserves its NaN payload rules.
		for i := range args {
			if floats&(1<<i) != 0 && nonfiniteBits(words[i]) {
				loop.warm = 0
				return
			}
		}
	}
	rt.Stats.JITIterations += int64(n)
	for i := range args {
		args[i].i = words[i]
	}
	// Avoid repeated foreign calls for def invocations that do little work.
	if n < 16 {
		loop.warm = 0
	}
}

func nonfiniteBits(word int64) bool { return (word>>52)&0x7ff == 0x7ff }
