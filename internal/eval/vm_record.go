package eval

import "github.com/JDK8u341/soli/internal/token"

// Plain records have no output, slots, guards or nested definitions.
// Keep their small payload in a single object as it moves through VM
// frames. Only an escape to the public Value API needs the full node.
// All aliases publish the same node, including its original lexical parent.
type vmRecord struct {
	id     uint64
	def    *compiledDef
	parent *NodeInstance
	node   *NodeInstance
	fields [3]Value
}

func (r *vmRecord) values() []Value {
	n := len(r.def.Params)
	return r.fields[:n:n]
}

func (r *vmRecord) publish() *NodeInstance {
	if r.node == nil {
		r.node = &NodeInstance{ID: r.id, Name: r.def.Decl.Name, Compiled: r.def, Parent: r.parent, ArgList: r.values()}
	}
	return r.node
}

func (*vmRecord) TypeName() string               { return "Node" }
func (r *vmRecord) Display() string              { return r.publish().Display() }
func (r *vmRecord) CanonicalKey() (string, bool) { return r.publish().CanonicalKey() }
func (r *vmRecord) Equal(v Value) bool {
	if other, ok := v.(*vmRecord); ok {
		v = other.publish()
	}
	return r.publish().Equal(v)
}

// Keep lazy arguments on the ordinary constructor path. The VM normally
// resolves them before this point, but a host-supplied value can carry one.
func (rt *Runtime) smallRecord(cd *compiledDef, parent *NodeInstance, args []vmVal) *vmRecord {
	for _, v := range args {
		if _, lazy := v.obj.(LazySlot); lazy {
			return nil
		}
	}
	markEscaped(parent)
	r := &vmRecord{id: rt.allocID(), def: cd, parent: parent}
	for i, x := range args {
		r.fields[i] = unwrapOrMarkEscape(fromVMVal(x))
	}
	rt.Stats.SmallRecords++
	return r
}

// A projection site caches a layout, never a live value. A different
// definition may use the same name for a different parameter or a slot.
type vmProjection struct {
	name  string
	def   *compiledDef
	index int
}

func (site *vmProjection) get(d *compiledDef, args []Value) (vmVal, bool) {
	if d != site.def {
		i, ok := d.paramIndex(site.name)
		if !ok {
			return vmVal{}, false
		}
		site.def, site.index = d, i
	}
	x := args[site.index]
	if _, lazy := x.(LazySlot); lazy {
		return vmVal{}, false
	}
	return toVMVal(x), true
}

func (site *vmProjection) read(x vmVal) (vmVal, bool) {
	switch n := x.obj.(type) {
	case *vmRecord:
		return site.get(n.def, n.values())
	case *NodeInstance:
		if n.Compiled != nil {
			return site.get(n.Compiled, n.ArgList)
		}
	}
	return vmVal{}, false
}

func vmBoolVal(ok bool) vmVal {
	if ok {
		return vmVal{tag: vmBool, i: 1}
	}
	return vmVal{tag: vmBool}
}

func (x vmVal) typeName() string {
	switch x.tag {
	case vmNil:
		return "Nil"
	case vmInt:
		return "Int"
	case vmBool:
		return "Bool"
	case vmFloat:
		return "Float"
	default:
		return x.obj.TypeName()
	}
}

func vmBlueprint(v vmVal) (*compiledDef, *BuiltinDef, bool) {
	switch x := v.obj.(type) {
	case *vmRecord:
		return x.def, nil, true
	case *DefRefVal:
		return x.Compiled, x.Builtin, true
	case *NodeInstance:
		return x.Compiled, x.Builtin, true
	}
	return nil, nil, false
}

// Fuse a static type comparison without boxing its operand or the
// resulting string. Do not specialize an overridden type_of definition.
func (c *vmCompiler) compileTypeTest(e *irBinary, dst int) bool {
	if e.op != token.EQ && e.op != token.NEQ {
		return false
	}
	x, y := e.left, e.right
	if _, ok := x.(*irLit); ok {
		x, y = y, x
	}
	check, ok := x.(*irDirectBuiltinCall)
	if !ok || check.b != c.rt.Builtins["type_of"] || len(check.args) != 1 {
		return false
	}
	lit, ok := y.(*irLit)
	if !ok {
		return false
	}
	s, ok := lit.val.(StrVal)
	if !ok {
		return false
	}
	arg := c.compileToReg(check.args[0])
	var invert int32
	if e.op == token.NEQ {
		invert = 1
	}
	c.emit(vmInst{op: opTestType, a: uint16(dst), b: uint16(arg), c: c.addStr(s.V), imm: invert}, e.pos)
	return true
}
