package eval

import "github.com/JDK8u341/soli/internal/token"

// listLoop describes a counted tail loop whose only data dependency on
// the list is an append into the next accumulator. For example
//
//	def build(i, end, a) { i < end ? build(i+1,end,list.push(a,i):): : a }
//
// The VM executes the first iteration normally. At opTailSelf, push has
// produced a new ListVal header, and no argument, closure or expression
// can see that header until the next batch returns to the interpreter.
// All other forms (in particular a nested use of a) keep the original VM.
type listLoop struct {
	counter, acc, bound int
	limit, step         int64
	cmp                 token.Type
	recurseIf           bool
}

func listParam(x fastExpr) int {
	if p, ok := x.(*irDefParam); ok && p.up == 0 {
		return p.idx
	}
	return -1
}

func listIntLit(x fastExpr) (int64, bool) {
	if lit, ok := x.(*irLit); ok {
		v, ok := lit.val.(IntVal)
		return v.V, ok
	}
	return 0, false
}

func (c *vmCompiler) compileListLoop() *listLoop {
	f := c.fn
	if f.needsOwner || f.numSlots != 0 || f.numParams < 2 || f.numParams > 3 {
		return nil
	}
	t, ok := f.cd.OutputIR.(*irTernary)
	if !ok {
		return nil
	}
	cond, ok := t.cond.(*irBinary)
	if !ok {
		return nil
	}
	switch cond.op {
	case token.LT, token.LTE, token.GT, token.GTE, token.EQ, token.NEQ:
	default:
		return nil
	}
	p := listLoop{counter: listParam(cond.left), acc: listParam(t.then), cmp: cond.op, bound: listParam(cond.right)}
	branch := t.els
	if p.acc < 0 {
		branch, p.acc, p.recurseIf = t.then, listParam(t.els), true
	}
	if p.counter < 0 || p.acc < 0 || p.counter == p.acc {
		return nil
	}
	if p.bound < 0 {
		if f.numParams != 2 {
			return nil
		}
		p.limit, ok = listIntLit(cond.right)
		if !ok {
			return nil
		}
	} else if p.bound == p.counter || p.bound == p.acc || f.numParams != 3 {
		return nil
	}
	tr, ok := branch.(*irTrigger)
	if !ok {
		return nil
	}
	call, ok := tr.target.(*irDirectDefCall)
	if !ok || call.subCD != f.cd || (call.up != -1 && call.up != 1) || len(call.args) != f.numParams {
		return nil
	}
	if p.bound >= 0 && listParam(call.args[p.bound]) != p.bound {
		return nil
	}
	push, ok := call.args[p.acc].(*irDirectBuiltinCall)
	if !ok || push.b == nil || push.b != c.listPrims["push"] || len(push.args) != 2 || listParam(push.args[0]) != p.acc || listParam(push.args[1]) != p.counter {
		return nil
	}
	update, ok := call.args[p.counter].(*irBinary)
	if !ok || listParam(update.left) != p.counter || (update.op != token.PLUS && update.op != token.MINUS) {
		return nil
	}
	p.step, ok = listIntLit(update.right)
	if !ok || p.step == 0 {
		return nil
	}
	if update.op == token.MINUS {
		p.step = -p.step
	}
	return &p
}

func (p *listLoop) continues(i, end int64) bool {
	var cond bool
	switch p.cmp {
	case token.LT:
		cond = i < end
	case token.LTE:
		cond = i <= end
	case token.GT:
		cond = i > end
	case token.GTE:
		cond = i >= end
	case token.EQ:
		cond = i == end
	case token.NEQ:
		cond = i != end
	}
	return cond == p.recurseIf
}

// run starts only on a back edge. Recheck the input domains for each
// invocation. Never speculate a division, callback, allocation size or
// slot demand. Signed wraparound is the VM's ordinary Int behavior.
func (p *listLoop) run(args []vmVal) int {
	if args[p.counter].tag != vmInt || args[p.acc].tag != vmObj {
		return 0
	}
	out, ok := args[p.acc].obj.(*ListVal)
	if !ok || out == nil {
		return 0
	}
	end := p.limit
	if p.bound >= 0 {
		if args[p.bound].tag != vmInt {
			return 0
		}
		end = args[p.bound].i
	}
	i := args[p.counter].i
	privateSpine := false
	n := 0
	// Leave length overflow to the ordinary push for its source diagnostic.
	limit := min(4096, int(^uint(0)>>1)-out.Len())
	for n < limit && p.continues(i, end) {
		if len(out.tail) == pvecWidth {
			out.root, out.shift = out.promoteTail(privateSpine)
			privateSpine = true
			out.tail = make([]Value, 0, pvecWidth)
		}
		// The prior push transferred the write right on any spare capacity.
		// Only the unpublished prefix of this new version may be extended.
		out.tail = append(out.tail, boxInt(i))
		out.cnt++
		i += p.step
		n++
	}
	args[p.counter].i = i
	return n
}
