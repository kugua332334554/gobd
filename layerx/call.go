package layerx

import (
	"crypto/sha256"
	"fmt"
	"reflect"
	"sync"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

// SemanticID is a stable method/type identity independent of layer wire ids.
type SemanticID uint64

func semanticHash(name string) uint64 {
	const offset64 uint64 = 14695981039346656037
	const prime64 uint64 = 1099511628211
	h := offset64
	for i := 0; i < len(name); i++ {
		h ^= uint64(name[i])
		h *= prime64
	}
	return h
}

var (
	semanticMu    sync.RWMutex
	semanticIndex map[SemanticID]Sym
)

func semanticTable() map[SemanticID]Sym {
	semanticMu.RLock()
	if semanticIndex != nil {
		m := semanticIndex
		semanticMu.RUnlock()
		return m
	}
	semanticMu.RUnlock()
	semanticMu.Lock()
	defer semanticMu.Unlock()
	if semanticIndex == nil {
		semanticIndex = make(map[SemanticID]Sym, len(symNames))
		for s := range symNames {
			if IsPriv(s) {
				continue
			}
			name := SymName(s)
			if name == "" {
				continue
			}
			id := SemanticID(semanticHash(name))
			if _, exists := semanticIndex[id]; !exists {
				semanticIndex[id] = s
			}
		}
	}
	return semanticIndex
}

// SemanticOf returns the stable semantic id of a canonical sym.
func SemanticOf(s Sym) (SemanticID, bool) {
	if !SymValid(s) || IsPriv(s) {
		return 0, false
	}
	name := SymName(s)
	if name == "" {
		return 0, false
	}
	return SemanticID(semanticHash(name)), true
}

// Sym resolves the canonical sym for a semantic id.
func (id SemanticID) Sym() (Sym, bool) {
	if id == 0 {
		return 0, false
	}
	s, ok := semanticTable()[id]
	return s, ok
}

// Name returns the canonical TL name of a semantic id.
func (id SemanticID) Name() (string, bool) {
	s, ok := id.Sym()
	if !ok {
		return "", false
	}
	return SymName(s), true
}

// ResultPlan binds a method result class check to an exact layer.
type ResultPlan struct {
	layer   Layer
	sym     Sym
	kind    resultKind
	prim    uint8
	checked bool
}

// Primitive kind codes returned by ResultPlan.Prim.
const (
	PrimitiveInt    uint8 = 1
	PrimitiveLong   uint8 = 2
	PrimitiveInt53  uint8 = 3
	PrimitiveInt128 uint8 = 4
	PrimitiveInt256 uint8 = 5
	PrimitiveDouble uint8 = 6
	PrimitiveString uint8 = 7
	PrimitiveBytes  uint8 = 8
	PrimitiveBool   uint8 = 9
)

func (p ResultPlan) Layer() Layer     { return p.layer }
func (p ResultPlan) Sym() Sym         { return p.sym }
func (p ResultPlan) Kind() ResultKind { return p.kind }
func (p ResultPlan) Prim() (uint8, bool) {
	return p.prim, p.checked && (p.kind == ResultPrimitive || p.kind == ResultVectorPrimitive)
}
func (p ResultPlan) Valid() bool { return Known(p.layer) && SymValid(p.sym) && p.checked }

// Call freezes call identity used for request/result encoding.
type Call struct {
	layer  Layer
	sym    Sym
	ctor   uint32
	client ClientID
	fixed  bool
}

func (c Call) Layer() Layer { return c.layer }
func (c Call) Sym() Sym     { return c.sym }
func (c Call) Ctor() uint32 { return c.ctor }
func (c Call) Client() ClientID {
	if c.client == "" {
		return ClientOfficial
	}
	return c.client
}
func (c Call) WireInvariant() bool { return c.fixed }
func (c Call) Method() SemanticID {
	id, _ := SemanticOf(c.sym)
	return id
}
func (c Call) Identity() CallIdentity {
	return CallIdentity{
		layer:         c.layer,
		method:        c.Method(),
		wireID:        c.ctor,
		resultPlan:    c.ResultPlan(),
		wireInvariant: c.fixed,
	}
}
func (c Call) ResultPlan() ResultPlan {
	sym := c.resultSym()
	plan := ResultPlan{layer: c.layer, sym: sym}
	if kind, prim, ok := resultPlanAt(c.layer, sym); ok {
		plan.kind = kind
		plan.prim = prim
		plan.checked = true
	}
	return plan
}

func (c Call) resultSym() Sym {
	if IsPriv(c.sym) {
		if canon, _, ok := CanonicalOf(c.sym); ok {
			return canon
		}
	}
	return c.sym
}

// validResultCall rejects zero or non-constructor call symbols instead of
// treating them as unchecked methods that accept arbitrary results.
func (c Call) validResultCall() error {
	if c.sym == 0 {
		return ErrNoPlan
	}
	if IsPriv(c.sym) {
		if _, _, ok := CanonicalOf(c.sym); !ok {
			return ErrNoPlan
		}
		return nil
	}
	if !SymValid(c.sym) {
		return ErrNoPlan
	}
	return nil
}

// ResultEncoder encodes a custom result value. Explicit result encoders are
// responsible for validating their own payload; Call.EncodeResult still
// provides transactional output rollback around them.
type ResultEncoder interface {
	EncodeResult(call Call, out *bin.Buffer) error
}

// CheckResultObject validates one boxed result object against this call's
// exact result class.
func (c Call) CheckResultObject(v bin.Object) error {
	if isNilObject(v) {
		return ErrNil
	}
	if !Known(c.layer) {
		return ErrLayer
	}
	if err := c.validResultCall(); err != nil {
		return err
	}
	sym := c.resultSym()
	kind, prim, ok := resultPlanAt(c.layer, sym)
	if !ok {
		return checkResultClass(c.layer, c.sym, v)
	}
	switch kind {
	case resultBoxed, resultVector:
		if resAny(sym) {
			return nil
		}
		t, ok := v.(typeIDer)//新增了类型断言
		if !ok || !resOKAt(c.layer, sym, t.TypeID()) {//如果失败 或typeid校验失败
			return ErrMismatch//返回ErrMismatch
		}
		return nil
	case resultPrimitive:
		// Legacy Handler returns Out = bin.Object; Bool is historically
		// represented as *tg.BoolTrue / *tg.BoolFalse on the wire and by old
		// handlers. Keep that object representation compatible while the new
		// handler contract uses bool.
		if prim == 9 && isBoolResultObject(v) {
			return nil
		}
		return ErrMismatch
	case resultUnchecked:
		return checkResultClass(c.layer, c.sym, v)
	default:
		return ErrMismatch
	}
}

func isBoolResultObject(v bin.Object) bool {
	if v == nil {
		return false
	}
	t, ok := v.(typeIDer)
	if !ok {
		return false
	}
	id := t.TypeID()
	return id == tg.BoolTrueTypeID || id == tg.BoolFalseTypeID
}

func normalizePrimValue(prim uint8, value any) (any, error) {
	if value == nil {
		return nil, ErrMismatch
	}
	rv := reflect.ValueOf(value)
	switch prim {
	case PrimitiveInt:
		switch rv.Kind() {
		case reflect.Int, reflect.Int32:
			v := rv.Int()
			if int64(int32(v)) != v {
				return nil, ErrMismatch
			}
			return int32(v), nil
		default:
			return nil, ErrMismatch
		}
	case PrimitiveLong, PrimitiveInt53:
		if rv.Kind() != reflect.Int64 {
			return nil, ErrMismatch
		}
		return rv.Int(), nil
	case PrimitiveDouble:
		if rv.Kind() != reflect.Float64 {
			return nil, ErrMismatch
		}
		return rv.Float(), nil
	case PrimitiveString:
		if rv.Kind() != reflect.String {
			return nil, ErrMismatch
		}
		return rv.String(), nil
	case PrimitiveBytes:
		if rv.Kind() != reflect.Slice || rv.Type().Elem().Kind() != reflect.Uint8 {
			return nil, ErrMismatch
		}
		b := make([]byte, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			b[i] = byte(rv.Index(i).Uint())
		}
		return b, nil
	case PrimitiveBool:
		if rv.Kind() != reflect.Bool {
			return nil, ErrMismatch
		}
		return rv.Bool(), nil
	case PrimitiveInt128, PrimitiveInt256:
		wantLen := 16
		if prim == PrimitiveInt256 {
			wantLen = 32
		}
		if rv.Kind() != reflect.Array || rv.Len() != wantLen || rv.Type().Elem().Kind() != reflect.Uint8 {
			return nil, ErrMismatch
		}
		raw := make([]byte, wantLen)
		for i := 0; i < wantLen; i++ {
			raw[i] = byte(rv.Index(i).Uint())
		}
		if prim == PrimitiveInt128 {
			var v bin.Int128
			copy(v[:], raw)
			return v, nil
		}
		var v bin.Int256
		copy(v[:], raw)
		return v, nil
	default:
		return nil, ErrMismatch
	}
}

func encodePrimNormalized(out *bin.Buffer, prim uint8, value any) {
	switch prim {
	case PrimitiveInt:
		out.PutInt32(value.(int32))
	case PrimitiveLong:
		out.PutLong(value.(int64))
	case PrimitiveInt53:
		out.PutInt53(value.(int64))
	case PrimitiveDouble:
		out.PutDouble(value.(float64))
	case PrimitiveString:
		out.PutString(value.(string))
	case PrimitiveBytes:
		out.PutBytes(value.([]byte))
	case PrimitiveBool:
		out.PutBool(value.(bool))
	case PrimitiveInt128:
		out.PutInt128(value.(bin.Int128))
	case PrimitiveInt256:
		out.PutInt256(value.(bin.Int256))
	}
}

func checkPrimValue(prim uint8, value any) error {
	_, err := normalizePrimValue(prim, value)
	return err
}

func encodePrimValue(out *bin.Buffer, prim uint8, value any) error {
	norm, err := normalizePrimValue(prim, value)
	if err != nil {
		return err
	}
	encodePrimNormalized(out, prim, norm)
	return nil
}

// CheckResult validates one result value without encoding it.
func (c Call) CheckResult(value any) error {
	if value == nil {
		return ErrNil
	}
	if !Known(c.layer) {
		return ErrLayer
	}
	if err := c.validResultCall(); err != nil {
		return err
	}
	if bc, ok := value.(interface{ checkBuiltinResult(Call) error }); ok {
		return bc.checkBuiltinResult(c)
	}
	plan := c.ResultPlan()
	if _, ok := value.(ResultEncoder); ok {
		// Custom ResultEncoder implementations validate their own payload;
		// EncodeResult still provides layer checks and output rollback.
		return nil
	}
	switch v := value.(type) {
	case bin.Object:
		if isNilObject(v) {
			return ErrNil
		}
		if plan.Valid() && plan.kind == resultVector {
			return ErrMismatch
		}
		return c.CheckResultObject(v)
	default:
		if !plan.Valid() || plan.kind != resultPrimitive {
			return ErrMismatch
		}
		return checkPrimValue(plan.prim, v)
	}
}

// EncodeResult validates and encodes one result value for this call. On error
// output is rolled back to its length before the call.
func (c Call) EncodeResult(value any, out *bin.Buffer) (err error) {
	if out == nil {
		return ErrNil
	}
	if !Known(c.layer) {
		return ErrLayer
	}
	if err := c.validResultCall(); err != nil {
		return err
	}
	if value == nil {
		return ErrNil
	}
	start := len(out.Buf)
	var prefix []byte
	if start > 0 {
		prefix = append([]byte(nil), out.Buf[:start]...)
	}
	defer func() {
		if r := recover(); r != nil {
			err = ErrMismatch
		}
		if err == nil {
			return
		}
		if start == 0 {
			out.Buf = out.Buf[:0]
			return
		}
		out.Buf = append(out.Buf[:0], prefix...)
	}()
	plan := c.ResultPlan()
	if re, ok := value.(ResultEncoder); ok {
		// Custom encoders own their payload validation; the outer call
		// validates the layer and guarantees transactional rollback.
		return re.EncodeResult(c, out)
	}
	if v, ok := value.(bin.Object); ok {
		if isNilObject(v) {
			return ErrNil
		}
		if plan.Valid() {
			switch plan.kind {
			case resultBoxed:
			case resultPrimitive:
				if !(plan.prim == PrimitiveBool && isBoolResultObject(v)) {
					return ErrMismatch
				}
			default:
				return ErrMismatch
			}
		}
		if err := c.CheckResultObject(v); err != nil {
			return err
		}
		return Put(out, c.layer, v)
	}
	if !plan.Valid() || plan.kind != resultPrimitive {
		return ErrMismatch
	}
	return encodePrimValue(out, plan.prim, value)
}

// EncodeObjectVector encodes a legacy vector of boxed result objects under
// this call's exact result plan. On error out is rolled back.
func (c Call) EncodeObjectVector(items []bin.Object, out *bin.Buffer) (err error) {
	if out == nil {
		return ErrNil
	}
	if !Known(c.layer) {
		return ErrLayer
	}
	if err := c.validResultCall(); err != nil {
		return err
	}
	plan := c.ResultPlan()
	if !plan.Valid() || plan.kind != resultVector {
		return ErrMismatch
	}
	start := len(out.Buf)
	var prefix []byte
	if start > 0 {
		prefix = append([]byte(nil), out.Buf[:start]...)
	}
	defer func() {
		if r := recover(); r != nil {
			err = ErrMismatch
		}
		if err == nil {
			return
		}
		if start == 0 {
			out.Buf = out.Buf[:0]
			return
		}
		out.Buf = append(out.Buf[:0], prefix...)
	}()
	out.PutVectorHeader(len(items))
	for i, item := range items {
		if isNilObject(item) {
			return fmt.Errorf("layerx: result vector[%d]: %w", i, ErrNil)
		}
		if err := c.CheckResultObject(item); err != nil {
			return fmt.Errorf("layerx: result vector[%d]: %w", i, err)
		}
		if err := Put(out, c.layer, item); err != nil {
			return fmt.Errorf("layerx: result vector[%d]: %w", i, err)
		}
	}
	return nil
}

// CallIdentity is comparable immutable call metadata.
type CallIdentity struct {
	layer         Layer
	method        SemanticID
	wireID        uint32
	resultPlan    ResultPlan
	wireInvariant bool
}

func (i CallIdentity) Layer() Layer           { return i.layer }
func (i CallIdentity) Method() SemanticID     { return i.method }
func (i CallIdentity) WireID() uint32         { return i.wireID }
func (i CallIdentity) ResultPlan() ResultPlan { return i.resultPlan }
func (i CallIdentity) WireInvariant() bool    { return i.wireInvariant }

// SemanticIdentity is comparable canonical request identity.
type SemanticIdentity struct {
	method          SemanticID
	canonicalSize   int
	canonicalDigest [32]byte
}

func (i SemanticIdentity) Method() SemanticID        { return i.method }
func (i SemanticIdentity) CanonicalSize() int        { return i.canonicalSize }
func (i SemanticIdentity) CanonicalDigest() [32]byte { return i.canonicalDigest }

// PreparedIdentity is comparable exact wire/canonical request identity.
type PreparedIdentity struct {
	layer           Layer
	method          SemanticID
	wireID          uint32
	wireSize        int
	wireDigest      [32]byte
	canonicalSize   int
	canonicalDigest [32]byte
}

func (i PreparedIdentity) Layer() Layer              { return i.layer }
func (i PreparedIdentity) Method() SemanticID        { return i.method }
func (i PreparedIdentity) WireID() uint32            { return i.wireID }
func (i PreparedIdentity) WireSize() int             { return i.wireSize }
func (i PreparedIdentity) WireDigest() [32]byte      { return i.wireDigest }
func (i PreparedIdentity) CanonicalSize() int        { return i.canonicalSize }
func (i PreparedIdentity) CanonicalDigest() [32]byte { return i.canonicalDigest }

// PreparedCall is immutable request admission metadata.
type PreparedCall struct {
	call       Call
	wireSize   int
	wireDigest [32]byte
	identity   PreparedIdentity
	semantic   SemanticIdentity
}

func (p PreparedCall) Call() Call                         { return p.call }
func (p PreparedCall) WireSize() int                      { return p.wireSize }
func (p PreparedCall) WireDigest() [32]byte               { return p.wireDigest }
func (p PreparedCall) Identity() PreparedIdentity         { return p.identity }
func (p PreparedCall) SemanticIdentity() SemanticIdentity { return p.semantic }

// Result binds a canonical handler value to its admission call.
type Result struct {
	prepared PreparedCall
	value    any
}

func NewResult(prepared PreparedCall, value any) *Result {
	return &Result{prepared: prepared, value: value}
}
func (r *Result) Prepared() PreparedCall {
	if r == nil {
		return PreparedCall{}
	}
	return r.prepared
}
func (r *Result) Call() Call {
	if r == nil {
		return Call{}
	}
	return r.prepared.call
}
func (r *Result) CanonicalValue() any {
	if r == nil {
		return nil
	}
	return r.value
}
func (r *Result) Encode(out *bin.Buffer) error {
	if r == nil {
		return ErrNil
	}
	return r.prepared.call.EncodeResult(r.value, out)
}
func (r *Result) WireInvariant() bool {
	if r == nil {
		return false
	}
	return r.prepared.call.WireInvariant()
}

// Prepare computes canonical and exact-layer wire identities for this call.
func (m *Mark) Prepare() (PreparedCall, error) {
	if m == nil || m.obj == nil {
		return PreparedCall{}, ErrNil
	}
	layer := m.layer
	sym := m.sym
	obj := m.obj
	if IsPriv(sym) {
		cs, co, err := AdaptPrivateRequest(sym, obj)
		if err != nil {
			return PreparedCall{}, err
		}
		sym, obj = cs, co
	}
	if !Known(layer) {
		return PreparedCall{}, ErrLayer
	}
	var canonical bin.Buffer
	if err := Put(&canonical, Canon, obj); err != nil {
		return PreparedCall{}, fmt.Errorf("layerx: prepare canonical request: %w", err)
	}
	var exact bin.Buffer
	if err := Put(&exact, layer, obj); err != nil {
		return PreparedCall{}, fmt.Errorf("layerx: prepare exact request: %w", err)
	}
	wireID, ok := Ctor(layer, sym)
	if !ok {
		return PreparedCall{}, ErrAbsent
	}
	method, _ := SemanticOf(sym)
	cd := sha256.Sum256(canonical.Buf)
	wd := sha256.Sum256(exact.Buf)
	sem := SemanticIdentity{method: method, canonicalSize: len(canonical.Buf), canonicalDigest: cd}
	id := PreparedIdentity{
		layer:           layer,
		method:          method,
		wireID:          wireID,
		wireSize:        len(exact.Buf),
		wireDigest:      wd,
		canonicalSize:   len(canonical.Buf),
		canonicalDigest: cd,
	}
	call := Call{layer: layer, sym: sym, ctor: wireID, client: m.client, fixed: m.fixed}
	return PreparedCall{call: call, wireSize: len(exact.Buf), wireDigest: wd, identity: id, semantic: sem}, nil
}

// Prepared computes request identities for the admitted call.
func (t *Taken) Prepared() (PreparedCall, error) {
	if t == nil || t.m == nil {
		return PreparedCall{}, ErrNil
	}
	return t.m.Prepare()
}

// Call returns the frozen call identity.
func (m *Mark) Call() Call {
	if m == nil {
		return Call{}
	}
	return Call{layer: m.layer, sym: m.sym, ctor: m.ctor, client: m.client, fixed: m.fixed}
}

// ResultPlan returns the result plan for this call.
func (m *Mark) ResultPlan() ResultPlan {
	if m == nil {
		return ResultPlan{}
	}
	return m.Call().ResultPlan()
}

// EffectiveProfile returns the effective exact layer when known.
func (m *Mark) EffectiveProfile() (Layer, bool) {
	if m == nil || !Known(m.layer) {
		return 0, false
	}
	return m.layer, true
}

// ProfileEvidence reports whether the layer was proven by an explicit wrapper.
func (m *Mark) ProfileEvidence() (Layer, bool) {
	if m == nil {
		return 0, false
	}
	return m.layer, m.fixed
}

// Admission is the one-shot admitted call view.
type Admission = Taken

// isNilObject reports whether a bin.Object is nil, including typed pointers
// stored in an interface value.
func isNilObject(v bin.Object) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}

// Vector is a typed result vector of boxed TL objects.
type Vector[T bin.Object] []T

func (v Vector[T]) checkBuiltinResult(c Call) error {
	if !Known(c.layer) {
		return ErrLayer
	}
	if err := c.validResultCall(); err != nil {
		return err
	}
	plan := c.ResultPlan()
	if !plan.Valid() || plan.kind != resultVector {
		return ErrMismatch
	}
	for i := range v {
		var item bin.Object = v[i]
		if isNilObject(item) {
			return fmt.Errorf("layerx: result vector[%d]: %w", i, ErrNil)
		}
		if err := c.CheckResultObject(item); err != nil {
			return fmt.Errorf("layerx: result vector[%d]: %w", i, err)
		}
	}
	return nil
}

func (v Vector[T]) EncodeResult(c Call, out *bin.Buffer) (err error) {
	if out == nil {
		return ErrNil
	}
	if !Known(c.layer) {
		return ErrLayer
	}
	if err := c.validResultCall(); err != nil {
		return err
	}
	plan := c.ResultPlan()
	if !plan.Valid() || plan.kind != resultVector {
		return ErrMismatch
	}
	start := len(out.Buf)
	var prefix []byte
	if start > 0 {
		prefix = append([]byte(nil), out.Buf[:start]...)
	}
	defer func() {
		if r := recover(); r != nil {
			err = ErrMismatch
		}
		if err == nil {
			return
		}
		if start == 0 {
			out.Buf = out.Buf[:0]
			return
		}
		out.Buf = append(out.Buf[:0], prefix...)
	}()
	out.PutVectorHeader(len(v))
	for i := range v {
		var item bin.Object = v[i]
		if isNilObject(item) {
			return fmt.Errorf("layerx: result vector[%d]: %w", i, ErrNil)
		}
		if err := c.CheckResultObject(item); err != nil {
			return fmt.Errorf("layerx: result vector[%d]: %w", i, err)
		}
		if err := Put(out, c.layer, item); err != nil {
			return fmt.Errorf("layerx: result vector[%d]: %w", i, err)
		}
	}
	return nil
}

// Primitive constrains base TL primitive values for PrimVector.
type Primitive interface {
	~int | ~int32 | ~int64 | ~string | ~bool | ~float64 | ~[]byte | bin.Int128 | bin.Int256
}

// PrimVector is a result vector of TL primitive values.
type PrimVector[T Primitive] []T

func (v PrimVector[T]) checkBuiltinResult(c Call) error {
	if !Known(c.layer) {
		return ErrLayer
	}
	if err := c.validResultCall(); err != nil {
		return err
	}
	plan := c.ResultPlan()
	if !plan.Valid() || plan.kind != resultVectorPrimitive {
		return ErrMismatch
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice || !primTypeMatches(plan.prim, rv.Type().Elem()) {
		return ErrMismatch
	}
	for i := 0; i < rv.Len(); i++ {
		if _, err := normalizePrimValue(plan.prim, rv.Index(i).Interface()); err != nil {
			return fmt.Errorf("layerx: result vector[%d]: %w", i, err)
		}
	}
	return nil
}

func (v PrimVector[T]) EncodeResult(c Call, out *bin.Buffer) (err error) {
	if out == nil {
		return ErrNil
	}
	if !Known(c.layer) {
		return ErrLayer
	}
	if err := c.validResultCall(); err != nil {
		return err
	}
	plan := c.ResultPlan()
	if !plan.Valid() || plan.kind != resultVectorPrimitive {
		return ErrMismatch
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice {
		return ErrMismatch
	}
	if !primTypeMatches(plan.prim, rv.Type().Elem()) {
		return ErrMismatch
	}
	start := len(out.Buf)
	var prefix []byte
	if start > 0 {
		prefix = append([]byte(nil), out.Buf[:start]...)
	}
	defer func() {
		if r := recover(); r != nil {
			err = ErrMismatch
		}
		if err == nil {
			return
		}
		if start == 0 {
			out.Buf = out.Buf[:0]
			return
		}
		out.Buf = append(out.Buf[:0], prefix...)
	}()
	out.PutVectorHeader(rv.Len())
	for i := 0; i < rv.Len(); i++ {
		norm, nerr := normalizePrimValue(plan.prim, rv.Index(i).Interface())
		if nerr != nil {
			return fmt.Errorf("layerx: result vector[%d]: %w", i, nerr)
		}
		encodePrimNormalized(out, plan.prim, norm)
	}
	return nil
}

func primTypeMatches(prim uint8, t reflect.Type) bool {
	switch prim {
	case PrimitiveInt:
		k := t.Kind()
		return k == reflect.Int || k == reflect.Int32
	case PrimitiveLong, PrimitiveInt53:
		return t.Kind() == reflect.Int64
	case PrimitiveDouble:
		return t.Kind() == reflect.Float64
	case PrimitiveString:
		return t.Kind() == reflect.String
	case PrimitiveBytes:
		return t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8
	case PrimitiveBool:
		return t.Kind() == reflect.Bool
	case PrimitiveInt128:
		return t.Kind() == reflect.Array && t.Len() == 16 && t.Elem().Kind() == reflect.Uint8
	case PrimitiveInt256:
		return t.Kind() == reflect.Array && t.Len() == 32 && t.Elem().Kind() == reflect.Uint8
	default:
		return false
	}
}
