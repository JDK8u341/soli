package eval

import (
	"encoding/binary"
	"math"
	"strings"
)

// Each compiledDef belongs to one runtime. Start with a single recent result.
// A second live evaluation of the same definition (including mutual recursion)
// promotes it to the runtime's bounded table. Tail jumps stay in computeOutput
// and do not create a table entry for each iteration.
type memoProfile struct {
	active    bool
	recursive bool
	last      *memoEntry
}

type memoEntry struct {
	key   resultKey
	value Value
}

const resultLimit = 4096

type resultCache struct {
	values map[resultKey]Value
	fifo   []resultKey
	next   int
}

func (rt *Runtime) remember(key resultKey, val Value) {
	c := &rt.results
	if c.values == nil {
		c.values = make(map[resultKey]Value)
	}
	if _, found := c.values[key]; found {
		return
	}
	if len(c.fifo) < resultLimit {
		c.fifo = append(c.fifo, key)
	} else {
		delete(c.values, c.fifo[c.next])
		c.fifo[c.next] = key
		c.next = (c.next + 1) % resultLimit
		rt.Stats.AutoEvictions++
	}
	c.values[key] = val
}

// No references to activations, argument slices or string backing stores.
// Parent IDs identify a lexical activation, not the address of a pooled frame.
type resultKey struct {
	def    *compiledDef
	parent uint64
	record *compiledDef
	data   [64]byte
}

// Keys are exact, not language equality keys. Only inspect already evaluated
// fields. In particular, never force a slot, walk a graph or flatten a rope.
func makeResultKey(node *NodeInstance) (resultKey, bool) {
	k := resultKey{def: node.Compiled}
	if node.Parent != nil {
		k.parent = node.Parent.ID
		if k.parent == 0 {
			return resultKey{}, false
		}
	}
	args := node.ArgList
	if len(args) == 1 {
		if r, ok := args[0].(*NodeInstance); ok {
			if r.Compiled == nil || r.Parent != nil || !r.Compiled.IsDataDef || r.Compiled.SlotCount != 0 {
				return resultKey{}, false
			}
			k.record = r.Compiled
			args = r.ArgList
		}
	}
	// Nonzero type tags, fixed-width numbers and length-prefixed strings
	// keep the zero-padded encoding injective within the key budget.
	i := 0
	for _, arg := range args {
		if i == len(k.data) {
			return resultKey{}, false
		}
		switch x := arg.(type) {
		case NilVal:
			k.data[i] = 'n'
			i++
		case BoolVal:
			k.data[i] = 'f'
			if x.V {
				k.data[i] = 't'
			}
			i++
		case IntVal:
			if i+9 > len(k.data) {
				return resultKey{}, false
			}
			k.data[i] = 'i'
			binary.LittleEndian.PutUint64(k.data[i+1:], uint64(x.V))
			i += 9
		case FloatVal:
			if i+9 > len(k.data) || math.IsNaN(x.V) {
				return resultKey{}, false
			}
			k.data[i] = 'd'
			binary.LittleEndian.PutUint64(k.data[i+1:], math.Float64bits(x.V))
			i += 9
		case StrVal:
			if len(x.V) > len(k.data)-i-2 {
				return resultKey{}, false
			}
			k.data[i], k.data[i+1] = 's', byte(len(x.V))
			i += 2
			i += copy(k.data[i:], x.V)
		default:
			return resultKey{}, false
		}
	}
	return k, true
}

// The default output on a retained node still owns cycle detection and
// call-by-need. This optional layer shares only completed scalar results.
// Host commands, callbacks, errors and partially evaluated graphs never enter it.
func (rt *Runtime) evalOutput(node *NodeInstance) (Value, error) {
	if len(node.ArgList) == 0 {
		return rt.computeOutput(node)
	}
	key, ok := makeResultKey(node)
	if !ok {
		return rt.computeOutput(node)
	}

	p := &key.def.memo
	if p.active && !p.recursive {
		p.recursive = true
		p.last = nil
	}
	var hit Value
	if p.recursive {
		hit = rt.results.values[key]
	} else if p.last != nil && p.last.key == key {
		hit = p.last.value
	}
	if hit != nil {
		rt.Stats.AutoHits++
		rt.Stats.MemoHits++
		return hit, nil
	}
	rt.Stats.AutoMisses++
	rt.Stats.MemoMisses++
	p.active = true
	val, err := rt.computeOutput(node)
	p.active = false
	if err != nil {
		return nil, err
	}
	switch v := val.(type) {
	case IntVal, BoolVal, NilVal:
	case FloatVal:
		if math.IsNaN(v.V) {
			return val, nil
		}
	case StrVal:
		if len(v.V) > 64 {
			return val, nil
		}
		val = StrVal{V: strings.Clone(v.V)}
	default:
		return val, nil
	}
	if p.recursive {
		rt.remember(key, val)
	} else {
		if p.last == nil {
			p.last = &memoEntry{}
		}
		*p.last = memoEntry{key, val}
	}
	return val, nil
}
