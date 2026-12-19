// Package layerx is a multi-layer TL projection runtime.
package layerx

import (
	"fmt"

	"github.com/gotd/td/bin"
)

// Layer is TL layer number.
type Layer uint16

// Sym is canonical type id.
type Sym uint32

// putWithID writes layer ctor id.
func putWithID(b *bin.Buffer, l Layer, s Sym) error {
	id, ok := Ctor(l, s)
	if !ok {
		return fmt.Errorf("%w: %s in layer %d", ErrAbsent, SymName(s), l)
	}
	b.PutID(id)
	return nil
}

// typeIDer exposes canonical id.
type typeIDer interface {
	TypeID() uint32
}

// putObj writes one object.
func putObj(b *bin.Buffer, l Layer, v bin.Object) error {
	if isNilObject(v) {
		return ErrNil
	}
	if !Known(l) {
		return ErrLayer
	}
	t, ok := v.(typeIDer)
	if !ok {
		return ErrNoPlan
	}
	if s, ok := PrivSym(t.TypeID()); ok {
		return putAt(b, l, s, v)
	}
	s := Sym(t.TypeID())
	if !SymValid(s) {
		return fmt.Errorf("%w: id %08x", ErrNoPlan, uint32(t.TypeID()))
	}
	if handled, err := applyPutDecision(b, l, s, v); handled {
		return err
	}
	return putAt(b, l, s, v)
}

// getObj reads one object.
func getObj(b *bin.Buffer, l Layer) (bin.Object, error) {
	id, err := b.Uint32()
	if err != nil {
		return nil, err
	}
	s, ok := SymOf(l, id)
	if !ok {
		if s, ok = legacyWireSym(l, id); !ok {
			if s, ok = PrivSym(id); !ok {
				return nil, fmt.Errorf("%w: id %08x layer %d", ErrNoPlan, id, l)
			}
		}
	}
	if handled, v, err := applyGetDecision(b, l, id, s); handled {
		return v, err
	}
	v, err := getAt(b, l, s)
	if err != nil {
		return nil, err
	}
	// Generated per-layer decoders keep the raw flag word local (bit meanings
	// differ between layers), so the canonical Flags bitmap would stay empty
	// and every Get*/Flags.Has accessor would lie. Rebuild it from the decoded
	// field values.
	if f, ok := v.(interface{ SetFlags() }); ok {
		f.SetFlags()
	}
	return v, nil
}

// Put encodes v for layer. On error the output buffer is rolled back to its
// length before the call.
func Put(b *bin.Buffer, l Layer, v bin.Object) (err error) {
	if b == nil {
		return ErrNil
	}
	start := len(b.Buf)
	defer func() {
		if recover() != nil {
			err = ErrMismatch
		}
		if err != nil {
			b.Buf = b.Buf[:start]
		}
	}()
	return putObj(b, l, v)
}

// Get decodes one object for layer. The input cursor advances only on success.
func Get(b *bin.Buffer, l Layer) (v bin.Object, err error) {
	if b == nil {
		return nil, ErrNil
	}
	defer func() {
		if recover() != nil {
			v, err = nil, ErrMismatch
		}
	}()
	if !Known(l) {
		return nil, ErrLayer
	}
	cursor := bin.Buffer{Buf: b.Buf}
	v, err = getObj(&cursor, l)
	if err != nil {
		return nil, err
	}
	b.Buf = cursor.Buf
	return v, nil
}

// PutVec appends vector-encoded items. On error the output buffer is rolled
// back to its length before the call.
func PutVec(b *bin.Buffer, l Layer, items []bin.Object) (err error) {
	if b == nil {
		return ErrNil
	}
	if !Known(l) {
		return ErrLayer
	}
	start := len(b.Buf)
	defer func() {
		if recover() != nil {
			err = ErrMismatch
		}
		if err != nil {
			b.Buf = b.Buf[:start]
		}
	}()
	b.PutVectorHeader(len(items))
	for _, v := range items {
		if err := putObj(b, l, v); err != nil {
			return err
		}
	}
	return nil
}

// GetVec decodes vector items. The input cursor advances only on success.
func GetVec(b *bin.Buffer, l Layer) (out []bin.Object, err error) {
	if b == nil {
		return nil, ErrNil
	}
	if !Known(l) {
		return nil, ErrLayer
	}
	defer func() {
		if recover() != nil {
			out, err = nil, ErrMismatch
		}
	}()
	cursor := bin.Buffer{Buf: b.Buf}
	n, err := cursor.VectorHeader()
	if err != nil {
		return nil, err
	}
	if n < 0 {
		return nil, ErrLimit
	}
	out = make([]bin.Object, 0, n%bin.PreallocateLimit)
	for i := 0; i < n; i++ {
		v, err := getObj(&cursor, l)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	b.Buf = cursor.Buf
	return out, nil
}

// skipPrim discards a primitive.
func skipPrim(b *bin.Buffer, name string) error {
	var err error
	switch name {
	case "int", "int32":
		_, err = b.Int32()
	case "int53":
		_, err = b.Int53()
	case "long", "int64":
		_, err = b.Long()
	case "int128":
		_, err = b.Int128()
	case "int256":
		_, err = b.Int256()
	case "double":
		_, err = b.Double()
	case "string":
		_, err = b.String()
	case "bytes":
		_, err = b.Bytes()
	case "Bool", "bool":
		_, err = b.Bool()
	case "true", "false":
		return fmt.Errorf("%w: skip %s", ErrNoPlan, name)
	default:
		return fmt.Errorf("%w: skip %s", ErrNoPlan, name)
	}
	return err
}
