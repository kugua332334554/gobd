package layerx

import (
	"fmt"

	"github.com/gotd/td/bin"
)

// AdmitExact admits a request requiring the exact layer profile. A nested
// invokeWithLayer selecting a different profile conflicts.
func (t *Table) AdmitExact(l Layer, body *bin.Buffer, o Opts) (*Taken, error) {
	return t.admitMode(l, body, o, true, true)
}

// AdmitDefault admits a request against an inherited/default profile; an
// explicit invokeWithLayer wrapper may override it.
func (t *Table) AdmitDefault(l Layer, body *bin.Buffer, o Opts) (*Taken, error) {
	return t.admit(l, body, o, true)
}

// AdmitUnprofiled admits a request without an inherited profile. An explicit
// invokeWithLayer must select a supported profile; otherwise a known RPC method
// fails with ErrProfileRequired and an unknown method with ErrUnknownRPCMethod.
func (t *Table) AdmitUnprofiled(body *bin.Buffer, o Opts) (*Taken, error) {
	if body == nil {
		return nil, ErrNil
	}
	lim := o.Lim.Default()
	if len(body.Buf) > lim.Bytes {
		return nil, ErrLimit
	}
	probe := bin.Buffer{Buf: append([]byte(nil), body.Buf...)}
	st := newExpandState(o)
	defer st.releaseAll()
	cur, eff, wraps, fixed, err := t.unwrap(&probe, Canon, st)
	if err != nil {
		return nil, err
	}
	if fixed {
		// Reuse the single unwrap/expansion result instead of unpacking the
		// original wire a second time (which would duplicate gzip work,
		// release callbacks and budget accounting).
		return t.admitUnwrapped(cur, eff, wraps, fixed, o, lim, true)
	}
	id, err := cur.PeekID()
	if err != nil {
		return nil, err
	}
	if s, ok := t.symOf(Canon, id); ok {
		if t.Has(s) {
			return nil, fmt.Errorf("%w: wire %#08x", ErrProfileRequired, id)
		}
		if canon, _, hasCanon := CanonicalOf(s); hasCanon && t.Has(canon) {
			return nil, fmt.Errorf("%w: wire %#08x", ErrProfileRequired, id)
		}
	}
	return nil, fmt.Errorf("%w: wire %#08x", ErrUnknownRPCMethod, id)
}

// TakeUnprofiled is AdmitUnprofiled with default options.
func (t *Table) TakeUnprofiled(body *bin.Buffer) (*Taken, error) {
	return t.AdmitUnprofiled(body, Opts{})
}
