package layerx

import "github.com/gotd/td/bin"

// Frozen is an immutable value.
type Frozen struct {
	sym  Sym
	body []byte
}

// Freeze captures canonical bytes.
func Freeze(v bin.Object) (*Frozen, error) {
	if isNilObject(v) {
		return nil, ErrNil
	}
	t, ok := v.(typeIDer)
	if !ok {
		return nil, ErrNoPlan
	}
	var b bin.Buffer
	if err := v.Encode(&b); err != nil {
		return nil, err
	}
	if len(b.Buf) < bin.Word {
		return nil, ErrStale
	}
	body := append([]byte(nil), b.Buf[bin.Word:]...)
	sym := Sym(t.TypeID())
	if ps, ok := PrivSym(t.TypeID()); ok {
		sym = ps
	}
	return &Frozen{sym: sym, body: body}, nil
}

// Sym returns frozen sym.
func (f *Frozen) Sym() Sym {
	if f == nil {
		return 0
	}
	return f.sym
}

func (f *Frozen) decode() (bin.Object, error) {
	if f == nil {
		return nil, ErrNil
	}
	var v bin.Object
	if IsPriv(f.sym) {
		v = newPriv(f.sym)
	} else {
		v = newSym(f.sym)
	}
	if v == nil {
		return nil, ErrNoPlan
	}
	d, ok := v.(bin.BareDecoder)
	if !ok {
		return nil, ErrNoPlan
	}
	cursor := bin.Buffer{Buf: append([]byte(nil), f.body...)}
	if err := d.DecodeBare(&cursor); err != nil {
		return nil, ErrStale
	}
	if len(cursor.Buf) != 0 {
		return nil, ErrStale
	}
	return v, nil
}

// validCanonicalBody verifies that the cached canonical body decodes exactly
// as sym at l without trailing bytes. It is used by the fast path so corrupted
// or truncated frozen values cannot bypass validation.
func (f *Frozen) validCanonicalBody(l Layer) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	cursor := bin.Buffer{Buf: f.body}
	if _, err := getAt(&cursor, l, f.sym); err != nil {
		return false
	}
	return len(cursor.Buf) == 0
}

// Write encodes value for layer. On error the output buffer is rolled back to
// its length before the call.
func (f *Frozen) Write(b *bin.Buffer, l Layer) (err error) {
	if b == nil {
		return ErrNil
	}
	if f == nil {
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
	if !IsPriv(f.sym) && PutDecision(l, f.sym).Action == DecisionAllow && !customAt(l, f.sym) {
		if err := putWithID(b, l, f.sym); err != nil {
			return err
		}
		if !f.validCanonicalBody(l) {
			return ErrStale
		}
		b.Buf = append(b.Buf, f.body...)
		return nil
	}
	v, err := f.decode()
	if err != nil {
		return err
	}
	return putObj(b, l, v)
}

// Size returns encoded size.
func (f *Frozen) Size(l Layer) (int, error) {
	var b bin.Buffer
	if err := f.Write(&b, l); err != nil {
		return 0, err
	}
	return len(b.Buf), nil
}
