package webshell

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

var (
	ctxType = reflect.TypeOf((*context.Context)(nil)).Elem()
	errType = reflect.TypeOf((*error)(nil)).Elem()
)

// dispatcher calls exported methods of a service by name, the way the Wails
// runtime does for Call.ByName: JSON arguments in, JSON result (or error) out.
type dispatcher struct {
	methods map[string]reflect.Value
}

func newDispatcher(service any) *dispatcher {
	v := reflect.ValueOf(service)
	t := v.Type()
	d := &dispatcher{methods: make(map[string]reflect.Value, t.NumMethod())}
	for i := 0; i < t.NumMethod(); i++ {
		name := t.Method(i).Name
		// Lifecycle hooks (ServiceStartup, ServiceShutdown, ...) are not callable.
		if strings.HasPrefix(name, "Service") {
			continue
		}
		d.methods[name] = v.Method(i)
	}
	return d
}

// has reports whether the service exposes method.
func (d *dispatcher) has(method string) bool {
	_, ok := d.methods[method]
	return ok
}

// call runs method with the JSON-encoded args. It follows the Wails desktop binding
// (pkg/application/bindings.go) rule for rule, so the browser build rejects exactly what
// the desktop build rejects and a mismatch shows up in a browser test, not on a user's PC:
//   - the argument count must equal the number of parameters (a leading context.Context
//     is injected and not counted); a variadic parameter is one argument, a JSON array;
//   - each argument is json.Unmarshal-ed into its parameter type, and a failure is
//     reported as "could not parse argument #N: ..." (N counts from 0) before the
//     method body runs — the frontend self-heal depends on that wording and ordering.
//
// A panic in the service becomes an error so one bad call cannot take the shell down.
func (d *dispatcher) call(ctx context.Context, method string, args []json.RawMessage) (result any, err error) {
	m, ok := d.methods[method]
	if !ok {
		return nil, fmt.Errorf("unknown method %q", method)
	}
	defer func() {
		if r := recover(); r != nil {
			result, err = nil, fmt.Errorf("%s panicked: %v", method, r)
		}
	}()

	mt := m.Type()
	first := 0
	if mt.NumIn() > 0 && mt.In(0) == ctxType {
		first = 1
	}
	want := mt.NumIn() - first
	if len(args) != want {
		return nil, fmt.Errorf("%s expects %d arguments, got %d", method, want, len(args))
	}
	in := make([]reflect.Value, 0, mt.NumIn())
	if first == 1 {
		in = append(in, reflect.ValueOf(ctx))
	}
	for i, raw := range args {
		pv := reflect.New(mt.In(first + i))
		if err := json.Unmarshal(raw, pv.Interface()); err != nil {
			return nil, fmt.Errorf("could not parse argument #%d: %s", i, err)
		}
		in = append(in, pv.Elem())
	}

	var out []reflect.Value
	if mt.IsVariadic() {
		out = m.CallSlice(in)
	} else {
		out = m.Call(in)
	}
	for _, o := range out {
		if o.Type() == errType {
			if !o.IsNil() {
				return nil, o.Interface().(error)
			}
			continue
		}
		if result == nil {
			result = o.Interface()
		}
	}
	return result, nil
}
