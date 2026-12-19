package layerx

import (
	"context"
	"encoding/binary"
	"fmt"
	"sync/atomic"

	"github.com/gotd/td/bin"
)

// AdmissionView is a bounded immutable view of the terminal wire prefix seen
// before materialization.
type AdmissionView struct {
	layer  Layer
	wireID uint32
	raw    []byte
}

func (v AdmissionView) Layer() Layer   { return v.layer }
func (v AdmissionView) WireID() uint32 { return v.wireID }
func (v AdmissionView) WireSize() int  { return len(v.raw) }
func (v AdmissionView) Raw() []byte    { return append([]byte(nil), v.raw...) }
func (v AdmissionView) ByteAt(offset int) (byte, error) {
	if offset < 0 || offset >= len(v.raw) {
		return 0, fmt.Errorf("layerx: byte offset %d outside wire size %d", offset, len(v.raw))
	}
	return v.raw[offset], nil
}
func (v AdmissionView) Uint32At(offset int) (uint32, error) {
	if offset < 0 || offset > len(v.raw)-4 {
		return 0, fmt.Errorf("layerx: uint32 offset %d outside wire size %d", offset, len(v.raw))
	}
	return binary.LittleEndian.Uint32(v.raw[offset:]), nil
}
func (v AdmissionView) ReadAt(offset, length int) ([]byte, error) {
	if offset < 0 || length < 0 || offset > len(v.raw)-length {
		return nil, fmt.Errorf("layerx: range [%d,%d) outside wire size %d", offset, offset+length, len(v.raw))
	}
	return append([]byte(nil), v.raw[offset:offset+length]...), nil
}

// AdmissionPreflight runs on the prefix view before request decoding.
type AdmissionPreflight func(AdmissionView) error

// FieldID identifies one canonical top-level request field across layers.
type FieldID uint64

const (
	fnvOffset64 uint64 = 14695981039346656037
	fnvPrime64  uint64 = 1099511628211
)

func fieldIDForSym(s Sym, name string) FieldID {
	h := fnvOffset64
	var idb [4]byte
	binary.LittleEndian.PutUint32(idb[:], uint32(s))
	for _, b := range idb {
		h ^= uint64(b)
		h *= fnvPrime64
	}
	h ^= 0
	h *= fnvPrime64
	for i := 0; i < len(name); i++ {
		h ^= uint64(name[i])
		h *= fnvPrime64
	}
	return FieldID(h)
}

// FieldIDOf returns the stable field ID for a canonical request field.
func FieldIDOf(s Sym, field string) (FieldID, bool) {
	if field == "" {
		return 0, false
	}
	for _, l := range Layers() {
		for _, n := range scanNamesFor(l, s) {
			if n == field {
				return fieldIDForSym(s, field), true
			}
		}
	}
	for _, n := range scanNamesCanon[s] {
		if n == field {
			return fieldIDForSym(s, field), true
		}
	}
	return 0, false
}

type fieldMetric uint8

const (
	fieldMetricNone fieldMetric = iota
	fieldMetricVectorLength
	fieldMetricBytesLength
	fieldMetricInt32
)

// FieldView is an immutable observation of one top-level request field.
type FieldView struct {
	layer   Layer
	wireID  uint32
	field   FieldID
	name    string
	present bool
	metric  fieldMetric
	value   int64
}

func (v FieldView) Layer() Layer   { return v.layer }
func (v FieldView) WireID() uint32 { return v.wireID }
func (v FieldView) Field() FieldID { return v.field }
func (v FieldView) Name() string   { return v.name }
func (v FieldView) Present() bool  { return v.present }
func (v FieldView) VectorLength() (int, bool) {
	return int(v.value), v.present && v.metric == fieldMetricVectorLength
}
func (v FieldView) BytesLength() (int, bool) {
	return int(v.value), v.present && v.metric == fieldMetricBytesLength
}
func (v FieldView) Int32() (int32, bool) {
	return int32(v.value), v.present && v.metric == fieldMetricInt32
}

// FieldPreflight runs for one observed top-level field before materialization.
type FieldPreflight func(FieldView) error

// observeRequestFields scans canonical top-level fields under shared limits.
func observeRequestFields(raw []byte, l Layer, s Sym, lim Lim) (map[string]FieldView, error) {
	lim = lim.Default()
	if len(raw) > lim.Bytes {
		return nil, ErrLimit
	}
	st := &scanState{lim: lim, depth: 1}
	cursor := bin.Buffer{Buf: raw}
	wireID, err := cursor.Uint32()
	if err != nil {
		return nil, err
	}
	fields := scanFor(l, s)
	names := scanNamesFor(l, s)
	if fields == nil || len(names) != len(fields) {
		return nil, fmt.Errorf("%w: no field plan for %s", ErrNoPlan, SymName(s))
	}
	var fl [2]uint32
	out := map[string]FieldView{}
	for i, f := range fields {
		st.agg++
		if st.agg > st.lim.Agg {
			return nil, ErrLimit
		}
		name := names[i]
		fv := FieldView{layer: l, wireID: wireID, field: fieldIDForSym(s, name), name: name}
		if f.bit >= 0 {
			if f.word >= 2 {
				return nil, ErrLimit
			}
			if fl[f.word]&(1<<uint(f.bit)) == 0 {
				if name != "" {
					out[name] = fv
				}
				continue
			}
		}
		fv.present = true
		switch f.kind {
		case scFlags:
			if f.word >= 2 {
				return nil, ErrLimit
			}
			v, err := cursor.Uint32()
			if err != nil {
				return nil, err
			}
			fl[f.word] = v
		case scPrim:
			switch f.prim {
			case pInt:
				x, err := cursor.Int32()
				if err != nil {
					return nil, err
				}
				fv.metric = fieldMetricInt32
				fv.value = int64(x)
			case pString:
				x, err := cursor.String()
				if err != nil {
					return nil, err
				}
				fv.metric = fieldMetricBytesLength
				fv.value = int64(len(x))
			case pBytes:
				x, err := cursor.Bytes()
				if err != nil {
					return nil, err
				}
				fv.metric = fieldMetricBytesLength
				fv.value = int64(len(x))
			default:
				if err := scanPrim(&cursor, f.prim); err != nil {
					return nil, err
				}
			}
		case scObj:
			if err := scanObj(&cursor, l, st); err != nil {
				return nil, err
			}
		case scVecPrim:
			n, err := scanHead(&cursor, st)
			if err != nil {
				return nil, err
			}
			fv.metric = fieldMetricVectorLength
			fv.value = int64(n)
			for j := 0; j < n; j++ {
				if err := scanPrim(&cursor, f.prim); err != nil {
					return nil, err
				}
			}
		case scVecObj:
			n, err := scanHead(&cursor, st)
			if err != nil {
				return nil, err
			}
			fv.metric = fieldMetricVectorLength
			fv.value = int64(n)
			for j := 0; j < n; j++ {
				if err := scanObj(&cursor, l, st); err != nil {
					return nil, err
				}
			}
		case scVecVecPrim:
			n, err := scanHead(&cursor, st)
			if err != nil {
				return nil, err
			}
			fv.metric = fieldMetricVectorLength
			fv.value = int64(n)
			for j := 0; j < n; j++ {
				m, err := scanHead(&cursor, st)
				if err != nil {
					return nil, err
				}
				for k := 0; k < m; k++ {
					if err := scanPrim(&cursor, f.prim); err != nil {
						return nil, err
					}
				}
			}
		case scVecVecObj:
			n, err := scanHead(&cursor, st)
			if err != nil {
				return nil, err
			}
			fv.metric = fieldMetricVectorLength
			fv.value = int64(n)
			for j := 0; j < n; j++ {
				m, err := scanHead(&cursor, st)
				if err != nil {
					return nil, err
				}
				for k := 0; k < m; k++ {
					if err := scanObj(&cursor, l, st); err != nil {
						return nil, err
					}
				}
			}
		default:
			return nil, ErrNoPlan
		}
		if name != "" {
			out[name] = fv
		}
	}
	if len(cursor.Buf) != 0 {
		return nil, ErrLimit
	}
	return out, nil
}

// OutboundCall is an opaque, validated exact-profile request produced by an
// unknown-method adapter or private overlay conversion.
type OutboundCall struct {
	layer  Layer
	sym    Sym
	client ClientID
	obj    bin.Object
}

func (c OutboundCall) Layer() Layer { return c.layer }
func (c OutboundCall) Sym() Sym     { return c.sym }
func (c OutboundCall) Client() ClientID {
	if c.client == "" {
		return ClientOfficial
	}
	return c.client
}
func (c OutboundCall) WireID() (uint32, bool) {
	if c.obj == nil || !Known(c.layer) {
		return 0, false
	}
	return Ctor(c.layer, c.sym)
}
func (c OutboundCall) Encode(out *bin.Buffer) error {
	if out == nil {
		return ErrNil
	}
	if c.obj == nil {
		return ErrNil
	}
	return Put(out, c.layer, c.obj)
}

func makeOutboundCall(l Layer, client ClientID, obj bin.Object) (OutboundCall, error) {
	if obj == nil {
		return OutboundCall{}, ErrNil
	}
	if !Known(l) {
		return OutboundCall{}, ErrLayer
	}
	t, ok := obj.(interface{ TypeID() uint32 })
	if !ok {
		return OutboundCall{}, ErrNoPlan
	}
	sym := Sym(t.TypeID())
	if !SymValid(sym) {
		return OutboundCall{}, ErrNoPlan
	}
	if _, ok := Ctor(l, sym); !ok {
		return OutboundCall{}, ErrAbsent
	}
	var exact bin.Buffer
	if err := Put(&exact, l, obj); err != nil {
		return OutboundCall{}, err
	}
	check := bin.Buffer{Buf: append([]byte(nil), exact.Buf...)}
	dec, err := Get(&check, l)
	if err != nil {
		return OutboundCall{}, err
	}
	if len(check.Buf) != 0 {
		return OutboundCall{}, ErrMismatch
	}
	dt, ok := dec.(interface{ TypeID() uint32 })
	if !ok || dt.TypeID() != t.TypeID() {
		return OutboundCall{}, ErrMismatch
	}
	if client == "" {
		client = ClientOfficial
	}
	return OutboundCall{layer: l, sym: sym, client: client, obj: obj}, nil
}

type unknownMethodState struct {
	layer   Layer
	wireID  uint32
	raw     []byte
	lim     Lim
	claimed atomic.Bool
}

func (s *unknownMethodState) claim() error {
	if s == nil {
		return ErrNil
	}
	if !s.claimed.CompareAndSwap(false, true) {
		return fmt.Errorf("layerx: unknown-method adapter may produce only one outbound call")
	}
	return nil
}

// UnknownMethodView is a one-shot view of an unknown terminal request.
type UnknownMethodView struct {
	state *unknownMethodState
}

func newUnknownMethodView(l Layer, wireID uint32, raw []byte, lim Lim) UnknownMethodView {
	return UnknownMethodView{state: &unknownMethodState{
		layer:  l,
		wireID: wireID,
		raw:    append([]byte(nil), raw...),
		lim:    lim.Default(),
	}}
}

func (v UnknownMethodView) Layer() Layer {
	if v.state == nil {
		return 0
	}
	return v.state.layer
}
func (v UnknownMethodView) WireID() uint32 {
	if v.state == nil {
		return 0
	}
	return v.state.wireID
}
func (v UnknownMethodView) WireSize() int {
	if v.state == nil {
		return 0
	}
	return len(v.state.raw)
}
func (v UnknownMethodView) Buffer() (*bin.Buffer, error) {
	if v.state == nil {
		return nil, ErrNil
	}
	return &bin.Buffer{Buf: append([]byte(nil), v.state.raw...)}, nil
}

// AdaptCanonical converts a canonical wire request into a validated outbound
// call for this view's layer.
func (v UnknownMethodView) AdaptCanonical(canonical *bin.Buffer) (OutboundCall, error) {
	if v.state == nil {
		return OutboundCall{}, ErrNil
	}
	if canonical == nil {
		return OutboundCall{}, ErrNil
	}
	if err := v.state.claim(); err != nil {
		return OutboundCall{}, err
	}
	cursor := bin.Buffer{Buf: append([]byte(nil), canonical.Buf...)}
	obj, err := Get(&cursor, Canon)
	if err != nil {
		return OutboundCall{}, err
	}
	if len(cursor.Buf) != 0 {
		return OutboundCall{}, ErrMismatch
	}
	return makeOutboundCall(v.state.layer, ClientOfficial, obj)
}

// AdaptPrivateOverlay converts a client-private overlay request into a
// validated outbound call. handled is false when the wire id is not owned by
// the named overlay.
func (v UnknownMethodView) AdaptPrivateOverlay(client ClientID) (OutboundCall, bool, error) {
	if v.state == nil {
		return OutboundCall{}, true, ErrNil
	}
	in := bin.Buffer{Buf: append([]byte(nil), v.state.raw...)}
	wire, handled, err := AdaptPrivateOverlayWithLimits(v.state.layer, client, &in, v.state.lim)
	if !handled {
		return OutboundCall{}, false, err
	}
	if err != nil {
		return OutboundCall{}, true, err
	}
	if err := v.state.claim(); err != nil {
		return OutboundCall{}, true, err
	}
	cursor := bin.Buffer{Buf: append([]byte(nil), wire.Buf...)}
	obj, err := Get(&cursor, v.state.layer)
	if err != nil {
		return OutboundCall{}, true, err
	}
	if len(cursor.Buf) != 0 {
		return OutboundCall{}, true, ErrMismatch
	}
	call, err := makeOutboundCall(v.state.layer, client, obj)
	if err != nil {
		return OutboundCall{}, true, err
	}
	return call, true, nil
}

// UnknownMethodAdapter may turn an unknown terminal into an outbound call.
type UnknownMethodAdapter func(UnknownMethodView) (OutboundCall, bool, error)

// Next continues dispatch inside a wrapper consumer. It may be called once,
// synchronously.
type Next func(context.Context) error

// WrapperConsumer owns non-layer wrapper side effects around dispatch.
type WrapperConsumer func(context.Context, *Taken, Next) error
