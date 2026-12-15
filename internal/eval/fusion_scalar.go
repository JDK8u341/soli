package eval

import (
	"math"

	"github.com/JDK8u341/soli/internal/token"
)

// Lower maps over a progression to finite differences. The source, type
// and arity checks still belong to fusionPlan. This also works without
// the native backend and needs no writable executable memory.
type scalarPipeline struct {
	poly         scalarPolynomial
	mask         int64
	guard        scalarGuard
	filtered     bool
	post, reduce fusedInt
	sink         scalarSink
}

type scalarSink uint8

const (
	scalarSum scalarSink = iota
	scalarProduct
	scalarFold
	scalarList
)

// q*x² + m*x + b over Z/(2^64). All coefficients and both loop differences
// intentionally use the same wrapping operations as Soli Int. A bit mask
// can be applied to the output, never to the induction variable itself.
type scalarPolynomial struct{ q, m, b int64 }

func polynomial(e fastExpr, x scalarPolynomial) (scalarPolynomial, bool) {
	switch t := e.(type) {
	case *irDefParam:
		return x, t.up == 0 && t.idx == 0
	case *irLit:
		n, ok := literalInt(e)
		return scalarPolynomial{b: n}, ok
	case *irUnary:
		p, ok := polynomial(t.right, x)
		if ok && (t.op == token.MINUS || t.op == token.TILDE) {
			p = scalarPolynomial{-p.q, -p.m, -p.b}
			if t.op == token.TILDE {
				p.b--
			}
			return p, true
		}
	case *irBinary:
		l, lok := polynomial(t.left, x)
		r, rok := polynomial(t.right, x)
		if !lok || !rok {
			break
		}
		switch t.op {
		case token.PLUS:
			return scalarPolynomial{l.q + r.q, l.m + r.m, l.b + r.b}, true
		case token.MINUS:
			return scalarPolynomial{l.q - r.q, l.m - r.m, l.b - r.b}, true
		case token.STAR:
			if l.q != 0 && (r.q != 0 || r.m != 0) || r.q != 0 && l.m != 0 {
				break
			}
			return scalarPolynomial{l.q*r.b + l.m*r.m + l.b*r.q, l.m*r.b + l.b*r.m, l.b * r.b}, true
		}
	}
	return scalarPolynomial{}, false
}

// For x=start+i*step a quadratic has constant second difference.
// Iterating exactly count times also works at signed wrap boundaries.
func (p scalarPolynomial) differences(r intRange) (value, delta, second int64) {
	x, h := r.start, r.step
	return (p.q*x+p.m)*x + p.b, (p.q*(2*x+h) + p.m) * h, 2 * p.q * h * h
}

// x passes iff ((x & mask) in [lo, hi]) != invert. The zero guard accepts
// every input. Subtracting lo maps the signed interval to [0, hi-lo] in
// unsigned order without requiring a signed increment at MaxInt64.
type scalarGuard struct {
	mask, lo, hi int64
	invert       bool
}

func (g scalarGuard) accepts(x int64) bool {
	x &= g.mask
	return (uint64(x-g.lo) <= uint64(g.hi-g.lo)) != g.invert
}

func splitMask(e fastExpr) (fastExpr, int64) {
	if b, ok := e.(*irBinary); ok && b.op == token.BIT_AND {
		if n, ok := literalInt(b.right); ok {
			return b.left, n
		}
		if n, ok := literalInt(b.left); ok {
			return b.right, n
		}
	}
	return e, -1
}

func (rt *Runtime) scalarFilter(e fastExpr) (scalarGuard, bool) {
	g := scalarGuard{mask: -1, lo: math.MinInt64, hi: math.MaxInt64}
	switch t := e.(type) {
	case *irUnary:
		if t.op == token.BANG {
			g, ok := rt.scalarFilter(t.right)
			g.invert = !g.invert
			return g, ok
		}
	case *irDirectBuiltinCall:
		if len(t.args) == 1 && listParam(t.args[0]) == 0 {
			ints := rt.Builtins["int"].Nested
			if t.b == ints["is_even"] || t.b == ints["is_odd"] {
				return scalarGuard{mask: 1, invert: t.b == ints["is_odd"]}, true
			}
		}
	case *irBinary:
		k, ok := literalInt(t.right)
		if !ok {
			break
		}
		v, mask := splitMask(t.left)
		if b, ok := v.(*irBinary); ok && b.op == token.PERCENT && mask == -1 && k == 0 && (t.op == token.EQ || t.op == token.NEQ) {
			// x % ±2^k == 0 is a divisibility test even for negative x.
			d, ok := literalInt(b.right)
			if d < 0 {
				d = -d
			}
			if !ok || d == 0 || d&(d-1) != 0 {
				break
			}
			v, mask = b.left, d-1
		}
		if listParam(v) != 0 {
			break
		}
		g.mask = mask
		switch t.op {
		case token.EQ, token.NEQ:
			g.lo, g.hi, g.invert = k, k, t.op == token.NEQ
		case token.GTE, token.LT:
			g.lo, g.invert = k, t.op == token.LT
		case token.LTE, token.GT:
			g.hi, g.invert = k, t.op == token.GT
		default:
			return scalarGuard{}, false
		}
		return g, true
	}
	return scalarGuard{}, false
}

func (rt *Runtime) compileScalar(stages []fusedStage) *scalarPipeline {
	if len(stages) == 0 {
		return nil
	}
	last := stages[len(stages)-1]
	p := scalarPipeline{poly: scalarPolynomial{m: 1}, mask: -1}
	switch last.op {
	case rt.Builtins["sum"]:
		p.sink = scalarSum
	case rt.Builtins["product"]:
		p.sink = scalarProduct
	case rt.Builtins["fold"]:
		p.sink = scalarFold
	case rt.Builtins["map"], rt.Builtins["filter"]:
		p.sink = scalarList
	default:
		return nil
	}
	if p.sink != scalarList {
		stages = stages[:len(stages)-1]
		// The ordinary collector already has loops for plain reductions.
		if len(stages) == 0 {
			return nil
		}
	}

	for _, s := range stages {
		var ok bool
		switch {
		case s.op == rt.Builtins["filter"] && !p.filtered:
			p.guard, ok = rt.scalarFilter(s.body)
			p.filtered = true
		case s.op == rt.Builtins["map"] && !p.filtered && p.mask == -1:
			var expr fastExpr
			expr, p.mask = splitMask(s.body)
			p.poly, ok = polynomial(expr, p.poly)
		case s.op == rt.Builtins["map"] && p.filtered && p.post == nil:
			// This map observes only accepted elements. Never move it
			// across the filter or through an earlier bit mask.
			p.post = s.transform
			ok = p.post != nil
		}
		if !ok {
			return nil
		}
	}
	if p.sink == scalarFold {
		p.reduce = integerExpr(last.body)
		if p.reduce == nil {
			return nil
		}
	}
	return &p
}

func (p *scalarPipeline) run(_ *Runtime, r intRange, acc int64) Value {
	v, d, dd := p.poly.differences(r)
	out := newIntListBuilder(r.count)
	if p.sink == scalarList && !p.filtered {
		for n := r.count; n > 0; {
			dst := out.reserve(n)
			for j := range dst {
				dst[j] = v & p.mask
				v += d
				d += dd
			}
			n -= len(dst)
		}
		return out.finish()
	}
	if p.sink == scalarSum && p.post == nil {
		// Keep indirect calls and sink selection out of this loop.
		for range r.count {
			y := v & p.mask
			if p.guard.accepts(y) {
				acc += y
			}
			v += d
			d += dd
		}
		return boxInt(acc)
	}
	for range r.count {
		y := v & p.mask
		v += d
		d += dd
		if !p.guard.accepts(y) {
			continue
		}
		if p.post != nil {
			y = p.post(y, 0)
		}
		switch p.sink {
		case scalarList:
			out.append(y)
		case scalarFold:
			acc = p.reduce(acc, y)
		case scalarProduct:
			acc *= y
		case scalarSum:
			acc += y
		}
	}
	if p.sink == scalarList {
		return out.finish()
	}
	return boxInt(acc)
}
