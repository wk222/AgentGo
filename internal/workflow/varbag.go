package workflow

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// VarBag is the variable store one workflow run writes into ({{var.x}} in
// templates, "<nodeID>.<output>" published by nodes).
//
// It replaces the plain map RunContext used to carry. Parallel branches each get
// their own bag (Clone), so two branches can no longer write one map at the same
// time; what they wrote is merged back into the parent in branch order through a
// reducer (see mergeBranchVars). A checkpoint still serializes the bag as one
// plain map (Snapshot), so nothing about the persisted shape changes.
//
// Every method tolerates a nil bag: reads return zero values and Set is a no-op,
// which is what a nil Vars map used to mean.
type VarBag struct {
	mu         sync.Mutex
	values     map[string]string
	written    []string
	writtenSet map[string]struct{}
}

// NewVarBag returns an empty bag.
func NewVarBag() *VarBag {
	return &VarBag{values: map[string]string{}, writtenSet: map[string]struct{}{}}
}

// NewVarBagFrom seeds a bag with existing values. Seeded keys count as inherited,
// not as written, so a branch clone never reports them as its own changes.
func NewVarBagFrom(m map[string]string) *VarBag {
	b := NewVarBag()
	for k, v := range m {
		b.values[k] = v
	}
	return b
}

// Get returns the value of key.
func (b *VarBag) Get(key string) (string, bool) {
	if b == nil {
		return "", false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	v, ok := b.values[key]
	return v, ok
}

// Set writes key and records it as written by this bag.
func (b *VarBag) Set(key, value string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.values == nil {
		b.values = map[string]string{}
	}
	if b.writtenSet == nil {
		b.writtenSet = map[string]struct{}{}
	}
	b.values[key] = value
	if _, ok := b.writtenSet[key]; !ok {
		b.writtenSet[key] = struct{}{}
		b.written = append(b.written, key)
	}
}

// Len reports how many keys the bag holds.
func (b *VarBag) Len() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.values)
}

// Snapshot returns a copy of every value. This is what templates read and what a
// checkpoint serializes.
func (b *VarBag) Snapshot() map[string]string {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make(map[string]string, len(b.values))
	for k, v := range b.values {
		out[k] = v
	}
	return out
}

// Clone returns an independent bag holding the same values. Writes to the clone
// never touch the original, and the clone starts with nothing recorded as written.
func (b *VarBag) Clone() *VarBag {
	if b == nil {
		return NewVarBag()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	c := NewVarBag()
	for k, v := range b.values {
		c.values[k] = v
	}
	return c
}

// Written returns the keys this bag wrote itself, in first-write order.
func (b *VarBag) Written() []string {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.written...)
}

// Reducers decide what a parallel node does when more than one branch writes the
// same variable. They are configured per key on the parallel node:
//
//	"var_reducers": {"<nodeID>.<output>": "last" | "first" | "append" | "error"}
//
// The default is "last", which is what the shared map used to do (some branch's
// value survived) except that it is now deterministic: the last branch in
// declaration order wins instead of whichever goroutine finished last.
//
// Every reducer folds only what the branches wrote: "append" collects those
// values as a JSON array in branch order, and a value the parent already held
// before the node is not part of it.
const (
	reduceLast   = "last"
	reduceFirst  = "first"
	reduceAppend = "append"
	reduceError  = "error"
)

// parseVarReducers reads the parallel node's var_reducers config. It accepts an
// object or JSON text, and rejects an unknown reducer name up front so a typo
// fails the node instead of silently falling back to "last".
func parseVarReducers(cfg map[string]any) (map[string]string, error) {
	out := map[string]string{}
	if cfg == nil {
		return out, nil
	}
	raw, ok := cfg["var_reducers"]
	if !ok || raw == nil {
		return out, nil
	}
	switch v := raw.(type) {
	case map[string]any:
		for k, val := range v {
			s, ok := val.(string)
			if !ok {
				return nil, fmt.Errorf("var_reducers[%q] must be a string, got %s", k, valueKind(val))
			}
			out[k] = s
		}
	case map[string]string:
		for k, s := range v {
			out[k] = s
		}
	case string:
		if strings.TrimSpace(v) == "" {
			return out, nil
		}
		var m map[string]string
		if err := json.Unmarshal([]byte(v), &m); err != nil {
			return nil, fmt.Errorf("var_reducers is not a JSON object: %v", err)
		}
		for k, s := range m {
			out[k] = s
		}
	default:
		return nil, fmt.Errorf("var_reducers must be an object or JSON text, got %s", valueKind(raw))
	}
	for k, name := range out {
		norm := strings.ToLower(strings.TrimSpace(name))
		switch norm {
		case reduceLast, reduceFirst, reduceAppend, reduceError:
			out[k] = norm
		default:
			return nil, fmt.Errorf("var_reducers[%q] = %q is unknown (want last, first, append or error)", k, name)
		}
	}
	return out, nil
}

// mergeBranchVars applies what each branch wrote into parent, walking the
// branches in declaration order so the outcome does not depend on scheduling.
// Keys no branch wrote are left alone.
func mergeBranchVars(parent *VarBag, branches []*VarBag, reducers map[string]string) error {
	if parent == nil {
		return nil
	}
	var keys []string
	seen := map[string]struct{}{}
	values := map[string][]string{}
	for _, b := range branches {
		for _, k := range b.Written() {
			v, _ := b.Get(k)
			values[k] = append(values[k], v)
			if _, ok := seen[k]; !ok {
				seen[k] = struct{}{}
				keys = append(keys, k)
			}
		}
	}
	for _, k := range keys {
		name := reducers[k]
		if strings.TrimSpace(name) == "" {
			name = reduceLast
		}
		out, err := applyVarReducer(name, k, values[k])
		if err != nil {
			return err
		}
		parent.Set(k, out)
	}
	return nil
}

// applyVarReducer folds the per-branch values of one key. vs is in branch order
// and always holds at least one value.
func applyVarReducer(name, key string, vs []string) (string, error) {
	switch name {
	case reduceLast:
		return vs[len(vs)-1], nil
	case reduceFirst:
		return vs[0], nil
	case reduceAppend:
		b, err := json.Marshal(vs)
		if err != nil {
			return "", err
		}
		return string(b), nil
	case reduceError:
		for _, v := range vs[1:] {
			if v != vs[0] {
				return "", fmt.Errorf("variable %q was written by parallel branches with different values and its reducer is \"error\"", key)
			}
		}
		return vs[0], nil
	default:
		return "", fmt.Errorf("variable %q has unknown reducer %q (want last, first, append or error)", key, name)
	}
}
