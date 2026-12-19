package layerx

import (
	"fmt"

	"github.com/gotd/td/bin"
)

// AdaptPrivateOverlayWithLimits adapts one boxed client-private request in in
// to its canonical request wire encoding for layer l. The client must name a
// registered private-overlay dialect. handled is false when the wire id is not
// owned by that overlay. The input cursor is advanced only on success.
func AdaptPrivateOverlayWithLimits(l Layer, client ClientID, in *bin.Buffer, lim Lim) (out *bin.Buffer, handled bool, err error) {
	if in == nil {
		return nil, false, ErrNil
	}
	if !Known(l) {
		return nil, false, ErrLayer
	}
	def, ok := ClientDefOf(client)
	if !ok || def.Kind != ClientKindPrivateOverlay {
		return nil, false, fmt.Errorf("layerx: unknown private client overlay %q", client)
	}
	cursor := bin.Buffer{Buf: append([]byte(nil), in.Buf...)}
	id, err := cursor.PeekID()
	if err != nil {
		return nil, false, err
	}
	ps, ok := PrivSym(id)
	if !ok {
		return nil, false, nil
	}
	if owner, ok := ClientOfSym(ps); !ok || owner != client {
		return nil, false, nil
	}
	lim = lim.Default()
	if len(cursor.Buf) > lim.Bytes {
		return nil, true, ErrLimit
	}
	check := bin.Buffer{Buf: append([]byte(nil), cursor.Buf...)}
	if err := Check(&check, l, lim); err != nil {
		return nil, true, err
	}
	if len(check.Buf) != 0 {
		return nil, true, ErrLimit
	}
	if _, err := cursor.Uint32(); err != nil {
		return nil, true, err
	}
	v, err := getAt(&cursor, l, ps)
	if err != nil {
		return nil, true, err
	}
	if len(cursor.Buf) != 0 {
		return nil, true, ErrLimit
	}
	canon, _, ok := CanonicalOf(ps)
	if !ok {
		return nil, true, ErrNoPlan
	}
	sym, obj, err := AdaptPrivateRequest(ps, v)
	if err != nil {
		return nil, true, err
	}
	if sym != canon {
		return nil, true, ErrMismatch
	}
	if _, ok := Ctor(l, sym); !ok {
		return nil, true, ErrAbsent
	}
	var exact bin.Buffer
	if err := Put(&exact, l, obj); err != nil {
		return nil, true, err
	}
	decBuf := bin.Buffer{Buf: append([]byte(nil), exact.Buf...)}
	dec, err := Get(&decBuf, l)
	if err != nil {
		return nil, true, err
	}
	if len(decBuf.Buf) != 0 {
		return nil, true, ErrMismatch
	}
	dt, dok := dec.(typeIDer)
	ot, ook := obj.(typeIDer)
	if !dok || !ook || dt.TypeID() != ot.TypeID() {
		return nil, true, ErrMismatch
	}
	in.Skip(in.Len())
	return &exact, true, nil
}
