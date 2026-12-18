package dscope

import (
	"reflect"
	"unsafe"
)

// TheoryOfModuleMethodDiscovery documents how Methods expands a module object
// into provider functions and which inputs are rejected.
const TheoryOfModuleMethodDiscovery = `
dscope module method discovery theory:
- Each root object has its own discovery state: distinct roots of the same type
  each contribute bound methods, while pointer levels and module fields inside
  one root share one visit set.
- A method promoted into an enclosing type by an embedded module is collected
  once: discovery descends into the embedded module only for the module-typed
  fields it holds, skipping every method already collected with the same name
  and signature. Composing modules by embedding therefore never provides the
  same type twice.
- A struct passed by value is made addressable first so methods with pointer
  receivers are discovered; a typed nil pointer on a chain is materialised
  unless the chain ends in an interface.
- Pointer levels of one object are visited once, so recursive module fields do
  not collect the same intermediate pointer method set twice.
- A terminal non-nil interface follows its dynamic value; methods are
  discovered from that receiver, not from the interface wrapper. A nil terminal
  interface, or a nil interface at the end of a pointer chain, is a bad
  argument naming the original pointer type.
- Discovery accepts finite pointer chains; recursive pointer types are invalid
  inputs because they have no concrete terminal value from which module fields
  can be discovered.
- Invalid discovery inputs produce structured dscope errors and must never
  cause unbounded traversal.
`

func validateFiniteMethodsPointerChain(typ reflect.Type) {
	if typ.Kind() != reflect.Pointer {
		return
	}
	next := typ.Elem()
	if next.Kind() != reflect.Pointer {
		return
	}
	slow := next
	fast := next.Elem()
	for fast.Kind() == reflect.Pointer {
		if slow == fast {
			panic(errWith(ErrBadArgument, "recursive pointer type %v", slow))
		}
		nextFast := fast.Elem()
		if nextFast.Kind() != reflect.Pointer {
			return
		}
		slow = slow.Elem()
		fast = nextFast.Elem()
	}
}

// sameMethodSignature reports whether two method types describe the same
// receiver-free signature. A method type carries its receiver as the first
// parameter, and a promoted method changes the receiver while keeping its
// signature, so the receiver must be excluded from the comparison.
func sameMethodSignature(a, b reflect.Type) bool {
	if a.NumIn() != b.NumIn() || a.NumOut() != b.NumOut() || a.IsVariadic() != b.IsVariadic() {
		return false
	}
	for i := 1; i < a.NumIn(); i++ {
		if a.In(i) != b.In(i) {
			return false
		}
	}
	for i := range a.NumOut() {
		if a.Out(i) != b.Out(i) {
			return false
		}
	}
	return true
}

// collectMethods appends the methods of v that are not already collected from
// an enclosing embedded type, and records every method name and signature of
// this level into names. A method with the same name and signature as a
// collected one is a Go-promoted duplicate of the same logical provider;
// a method with a different signature is shadowed, not promoted, and is kept.
func collectMethods(v reflect.Value, skip map[string]reflect.Type, names map[string]reflect.Type) []any {
	if v.Kind() == reflect.Pointer && v.Type().Name() != "" {
		// A defined pointer type has no methods of its own. Discover the
		// method set of the unnamed pointer to its element instead.
		v = v.Convert(reflect.PtrTo(v.Type().Elem()))
	}
	v = materializeNilEmbeddedModules(v)
	t := v.Type()
	var ret []any
	for i := range v.NumMethod() {
		method := t.Method(i)
		names[method.Name] = method.Type
		if typ, ok := skip[method.Name]; ok && sameMethodSignature(typ, method.Type) {
			continue
		}
		ret = append(ret, v.Method(i).Interface())
	}
	return ret
}

func materializeNilEmbeddedModules(v reflect.Value) reflect.Value {
	copied, _ := materializeEmbeddedModuleValue(v, make(map[reflect.Type]bool))
	return copied
}

// materializeAccessibleValue makes an addressable value obtained through an
// unexported field usable by reflection without changing the original value.
func materializeAccessibleValue(v reflect.Value) reflect.Value {
	if v.IsValid() && !v.CanInterface() && v.CanAddr() {
		return reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem()
	}
	return v
}

func setMaterializedField(dst, src reflect.Value) {
	dst = materializeAccessibleValue(dst)
	src = materializeAccessibleValue(src)
	dst.Set(src)
}

func materializeEmbeddedModuleValue(v reflect.Value, active map[reflect.Type]bool) (reflect.Value, bool) {
	if !v.IsValid() {
		return v, false
	}
	v = materializeAccessibleValue(v)
	if v.Kind() == reflect.Pointer {
		t := v.Type()
		if t.Elem().Kind() != reflect.Struct {
			return v, false
		}
		if active[t] {
			if v.IsNil() {
				return reflect.New(t.Elem()), true
			}
			return v, false
		}
		active[t] = true
		defer delete(active, t)
		nilPointer := v.IsNil()
		if nilPointer {
			v = reflect.New(t.Elem())
		}
		elem, changed := materializeEmbeddedModuleValue(v.Elem(), active)
		if !nilPointer && !changed {
			return v, false
		}
		result := reflect.New(t.Elem())
		setMaterializedField(result.Elem(), elem)
		return result, true
	}
	if v.Kind() != reflect.Struct {
		return v, false
	}
	if !v.CanAddr() {
		ptr := reflect.New(v.Type())
		setMaterializedField(ptr.Elem(), v)
		v = ptr.Elem()
	}
	var result reflect.Value
	changed := false
	for i := range v.NumField() {
		fieldType := v.Type().Field(i)
		if !fieldType.Anonymous || !fieldType.Type.Implements(isModuleType) {
			continue
		}
		field, fieldChanged := materializeEmbeddedModuleValue(v.Field(i), active)
		if !fieldChanged {
			continue
		}
		if !changed {
			result = reflect.New(v.Type()).Elem()
			setMaterializedField(result, v)
			changed = true
		}
		setMaterializedField(result.Field(i), field)
	}
	if !changed {
		return v, false
	}
	return result, true
}

func methodReceiver(v reflect.Value) reflect.Value {
	if !v.IsValid() || v.Kind() != reflect.Struct {
		return v
	}
	if v.CanAddr() {
		return v.Addr()
	}
	ptr := reflect.New(v.Type())
	ptr.Elem().Set(v)
	return ptr
}

func makeMethodNames(v reflect.Value, skip map[string]reflect.Type) map[string]reflect.Type {
	names := make(map[string]reflect.Type, len(skip)+v.NumMethod())
	for name, typ := range skip {
		names[name] = typ
	}
	return names
}

type _MethodDiscovery struct {
	visitedTypes map[reflect.Type]bool
	ret          []any
}

func (d *_MethodDiscovery) extend(v reflect.Value, skip map[string]reflect.Type) {
	d.extendWithOuter(v, skip, nil)
}

func (d *_MethodDiscovery) extendInterface(v reflect.Value, skip map[string]reflect.Type) {
	d.extend(methodReceiver(v.Elem()), skip)
}

func (d *_MethodDiscovery) extendStruct(v reflect.Value, t reflect.Type, names map[string]reflect.Type) {
	if t.Kind() != reflect.Struct {
		return
	}
	for i := range t.NumField() {
		field := t.Field(i)
		if field.PkgPath != "" {
			continue
		}
		if !field.Type.Implements(isModuleType) {
			continue
		}
		var skip map[string]reflect.Type
		if field.Anonymous {
			skip = names
		}
		d.extend(methodReceiver(v.Field(i)), skip)
	}
}

func (d *_MethodDiscovery) extendPointerChain(
	v reflect.Value,
	t reflect.Type,
	skip map[string]reflect.Type,
	names map[string]reflect.Type,
	outerType reflect.Type,
) {
	base := t
	for base.Kind() == reflect.Pointer {
		base = base.Elem()
	}
	endsInInterface := base.Kind() == reflect.Interface

	for t.Kind() == reflect.Pointer {
		t = t.Elem()
		if v.IsNil() {
			if endsInInterface {
				panic(errWith(ErrBadArgument, "nil pointer to interface %v", outerType))
			}
			v = reflect.New(t).Elem()
		} else {
			v = v.Elem()
		}
		if v.Kind() == reflect.Pointer && v.IsNil() {
			if endsInInterface {
				panic(errWith(ErrBadArgument, "nil pointer to interface %v", outerType))
			}
			v = reflect.New(v.Type().Elem())
		}
		if t.Kind() == reflect.Pointer {
			collected := collectMethods(v, skip, names)
			if !d.visitedTypes[v.Type()] {
				d.visitedTypes[v.Type()] = true
				d.ret = append(d.ret, collected...)
			}
			continue
		}
		if t.Kind() == reflect.Interface {
			if v.IsNil() {
				panic(errWith(ErrBadArgument, "nil pointer to interface %v", outerType))
			}
			d.extendInterface(v, names)
			return
		}
	}
	d.extendStruct(v, t, names)
}

func (d *_MethodDiscovery) extendWithOuter(
	v reflect.Value,
	skip map[string]reflect.Type,
	outerType reflect.Type,
) {
	if !v.IsValid() {
		panic(errWith(ErrBadArgument, "invalid value"))
	}
	if v.Kind() == reflect.Interface {
		if v.IsNil() {
			if outerType != nil {
				panic(errWith(ErrBadArgument, "nil pointer to interface %v", outerType))
			}
			panic(errWith(ErrBadArgument, "invalid value: nil interface %v", v.Type()))
		}
		d.extendInterface(v, skip)
		return
	}

	t := v.Type()
	validateFiniteMethodsPointerChain(t)
	if d.visitedTypes[t] {
		return
	}
	d.visitedTypes[t] = true
	if outerType == nil {
		outerType = t
	}
	if t.Kind() == reflect.Pointer && v.IsNil() {
		base := t
		for base.Kind() == reflect.Pointer {
			base = base.Elem()
		}
		if base.Kind() == reflect.Interface {
			panic(errWith(ErrBadArgument, "nil pointer to interface %v", outerType))
		}
		v = reflect.New(t.Elem())
	}

	names := makeMethodNames(v, skip)
	d.ret = append(d.ret, collectMethods(v, skip, names)...)
	d.extendPointerChain(v, t, skip, names, outerType)
}

func Methods(objects ...any) (ret []any) {
	for _, object := range objects {
		discovery := &_MethodDiscovery{
			visitedTypes: make(map[reflect.Type]bool),
		}
		discovery.extend(methodReceiver(reflect.ValueOf(object)), nil)
		ret = append(ret, discovery.ret...)
	}
	return
}
