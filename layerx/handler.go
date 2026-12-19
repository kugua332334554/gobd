package layerx

import (
	"context"
	"fmt"

	"github.com/gotd/td/bin"
)

// Invocation is the read-only view passed to new-style invocation handlers.
type Invocation struct {
	taken    *Taken
	prepared PreparedCall
	call     Call
	request  bin.Object
	wraps    []Wrap
}

// InvocationHandler serves one canonical request and returns a canonical result
// value encoded through Call.EncodeResult.
type InvocationHandler func(ctx context.Context, inv *Invocation) (any, error)

func (inv *Invocation) Call() Call {
	if inv == nil {
		return Call{}
	}
	return inv.call
}
func (inv *Invocation) Layer() Layer {
	if inv == nil {
		return 0
	}
	return inv.call.Layer()
}
func (inv *Invocation) Client() ClientID {
	if inv == nil {
		return ClientOfficial
	}
	return inv.call.Client()
}
func (inv *Invocation) Sym() Sym {
	if inv == nil {
		return 0
	}
	return inv.call.Sym()
}
func (inv *Invocation) Ctor() uint32 {
	if inv == nil {
		return 0
	}
	return inv.call.Ctor()
}
func (inv *Invocation) Request() bin.Object {
	if inv == nil {
		return nil
	}
	return inv.request
}

// RequestAs is a small typed-request convenience wrapper around Request.
func RequestAs[T any](inv *Invocation) (T, bool) {
	var zero T
	if inv == nil || inv.request == nil {
		return zero, false
	}
	v, ok := inv.request.(T)
	if !ok {
		return zero, false
	}
	return v, true
}
func (inv *Invocation) Wraps() []Wrap {
	if inv == nil {
		return nil
	}
	return cloneWraps(inv.wraps)
}
func (inv *Invocation) Wrap(i int) (Wrap, bool) {
	if inv == nil || i < 0 || i >= len(inv.wraps) {
		return Wrap{}, false
	}
	return inv.wraps[i], true
}
func (inv *Invocation) Prepare() (PreparedCall, error) {
	if inv == nil || inv.taken == nil {
		return PreparedCall{}, ErrNil
	}
	if inv.prepared.Call().Sym() != 0 {
		return inv.prepared, nil
	}
	return inv.taken.Prepared()
}

// AddInvocation registers a new-style invocation handler.
func (t *Table) AddInvocation(s Sym, h InvocationHandler) error {
	if h == nil {
		return ErrNil
	}
	if IsPriv(s) {
		if _, _, ok := CanonicalOf(s); !ok {
			return fmt.Errorf("%w: client-only private constructor %s has no canonical invocation", ErrNoPlan, PrivName(s))
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.h[s] != nil || t.ih[s] != nil {
		return ErrDuplicate
	}
	if t.ih == nil {
		t.ih = map[Sym]InvocationHandler{}
	}
	t.ih[s] = h
	return nil
}
