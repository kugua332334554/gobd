package layerx

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/mt"
)

// Out is a method result.
type Out = bin.Object

// Handler serves one sym.
type Handler func(ctx context.Context, m *Mark) (Out, error)

// Wrap is envelope info.
type Wrap struct {
	Sym   Sym
	Layer Layer
	Meta  bin.Object

	fields map[string]wrapFieldValue
}

// OddView describes an unknown method.
type OddView struct {
	Layer Layer
	Ctor  uint32
	Sym   Sym
	Known bool
	Priv  bool
	Name  string
	Wraps []Wrap
}

func cloneWraps(in []Wrap) []Wrap {
	if len(in) == 0 {
		return nil
	}
	out := make([]Wrap, len(in))
	copy(out, in)
	return out
}

// WrapperCount returns the number of parsed wrapper frames before the terminal.
func (v OddView) WrapperCount() int { return len(v.Wraps) }

// Wrapper returns wrapper metadata by index.
func (v OddView) Wrapper(i int) (Wrap, bool) {
	if i < 0 || i >= len(v.Wraps) {
		return Wrap{}, false
	}
	return v.Wraps[i], true
}

// Wrap returns wrapper metadata by index. It is an alias for Wrapper kept for
// consistency with Invocation and Taken.
func (v OddView) Wrap(i int) (Wrap, bool) { return v.Wrapper(i) }

// Table routes calls by sym.
type Table struct {
	mu             sync.RWMutex
	h              map[Sym]Handler
	ih             map[Sym]InvocationHandler
	onWrap         func(Wrap)
	onOdd          func(OddView)
	ov             *Overlay
	onWrappers     WrapperConsumer
	onAdmission    AdmissionPreflight
	fieldPreflight map[FieldID]FieldPreflight
	onUnknown      UnknownMethodAdapter
}

// NewTable creates empty table.
func NewTable() *Table {
	return &Table{h: map[Sym]Handler{}, ih: map[Sym]InvocationHandler{}}
}

// Add registers handler.
func (t *Table) Add(s Sym, h Handler) error {
	if h == nil {
		return ErrNil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.h[s] != nil || t.ih[s] != nil {
		return ErrDuplicate
	}
	if t.h == nil {
		t.h = map[Sym]Handler{}
	}
	t.h[s] = h
	return nil
}

// Has reports registered handler.
func (t *Table) Has(s Sym) bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.h[s] != nil || t.ih[s] != nil
}

// OnWrap sets envelope hook.
func (t *Table) OnWrap(f func(Wrap)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.onWrap = f
}

// OnOdd sets unknown hook.
func (t *Table) OnOdd(f func(OddView)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.onOdd = f
}

// Take decodes a request for layer.
func (t *Table) Take(l Layer, body *bin.Buffer) (*Taken, error) {
	return t.admit(l, body, Opts{}, true)
}

// TakeDef takes with default layer.
func (t *Table) TakeDef(l Layer, body *bin.Buffer) (*Taken, error) {
	return t.Take(l, body)
}

// TakeAny takes using canonical layer.
func (t *Table) TakeAny(body *bin.Buffer) (*Taken, error) {
	return t.Take(Canon, body)
}

// TakeOpt takes with preflight.
func (t *Table) TakeOpt(l Layer, body *bin.Buffer, o Opts) (*Taken, error) {
	return t.admit(l, body, o, true)
}

// TakeDefOpt takes with default layer and preflight.
func (t *Table) TakeDefOpt(l Layer, body *bin.Buffer, o Opts) (*Taken, error) {
	return t.admit(l, body, o, true)
}

// TakeAnyOpt takes with canonical layer and preflight.
func (t *Table) TakeAnyOpt(body *bin.Buffer, o Opts) (*Taken, error) {
	return t.admit(Canon, body, o, true)
}

func runFieldPreflight(fieldCB map[FieldID]FieldPreflight, raw []byte, l Layer, s Sym, lim Lim) error {
	obs, oerr := observeRequestFields(raw, l, s, lim)
	if oerr != nil {
		return oerr
	}
	for _, name := range scanNamesFor(l, s) {
		if name == "" {
			continue
		}
		cb := fieldCB[fieldIDForSym(s, name)]
		if cb == nil {
			continue
		}
		fv, ok := obs[name]
		if !ok {
			continue
		}
		if cerr := cb(fv); cerr != nil {
			return cerr
		}
	}
	return nil
}

// admit unwraps and decodes a call.
func (t *Table) admit(l Layer, body *bin.Buffer, o Opts, check bool) (*Taken, error) {
	return t.admitMode(l, body, o, check, false)
}

// admitMode unwraps and decodes a call. When exact is true a nested
// invokeWithLayer selecting a different profile fails with ErrProfileConflict
// before any callback or adapter side effect runs.
func (t *Table) admitMode(l Layer, body *bin.Buffer, o Opts, check, exact bool) (out *Taken, err error) {
	defer func() {
		if r := recover(); r != nil {
			out = nil
			err = ErrMismatch
		}
	}()
	if body == nil {
		return nil, ErrNil
	}
	if !Known(l) {
		return nil, ErrLayer
	}
	lim := o.Lim.Default()
	if len(body.Buf) > lim.Bytes {
		return nil, ErrLimit
	}
	st := newExpandState(o)
	defer st.releaseAll()
	body, eff, wraps, fixed, err := t.unwrap(body, l, st)
	if err != nil {
		return nil, err
	}
	if !Known(eff) {
		return nil, ErrLayer
	}
	if exact && fixed && eff != l {
		return nil, ErrProfileConflict
	}
	return t.admitUnwrapped(body, eff, wraps, fixed, o, lim, check)
}

// admitUnwrapped validates and decodes one already-unwrapped terminal request.
func (t *Table) admitUnwrapped(body *bin.Buffer, eff Layer, wraps []Wrap, fixed bool, o Opts, lim Lim, check bool) (out *Taken, err error) {
	defer func() {
		if r := recover(); r != nil {
			out = nil
			err = ErrMismatch
		}
	}()
	if body == nil {
		return nil, ErrNil
	}
	if !Known(eff) {
		return nil, ErrLayer
	}
	if len(body.Buf) > lim.Bytes {
		return nil, ErrLimit
	}
	id, err := body.PeekID()
	if err != nil {
		return nil, err
	}
	t.mu.RLock()
	admPre := t.onAdmission
	unknown := t.onUnknown
	var fieldCB map[FieldID]FieldPreflight
	if len(t.fieldPreflight) > 0 {
		fieldCB = make(map[FieldID]FieldPreflight, len(t.fieldPreflight))
		for k, v := range t.fieldPreflight {
			fieldCB[k] = v
		}
	}
	t.mu.RUnlock()
	if admPre != nil {
		view := AdmissionView{layer: eff, wireID: id, raw: append([]byte(nil), body.Buf...)}
		if err := admPre(view); err != nil {
			return nil, err
		}
	}
	s, ok := t.symOf(eff, id)
	if !ok {
		if taken, handled, uerr := t.tryUnknownAdapter(unknown, eff, id, body, lim, wraps, fixed); uerr != nil {
			return nil, uerr
		} else if handled {
			return taken, nil
		}
		odd := OddView{Layer: eff, Ctor: id, Wraps: cloneWraps(wraps)}
		if n, ok := PrivSkip(id); ok {
			odd.Priv = true
			odd.Name = n
		}
		return nil, t.odd(odd)
	}
	// Validate the exact request wire before adapters, field callbacks or
	// materialization. checkKnownSym resolves the already-known symbol so
	// private and overlay-bound requests are covered too.
	prep := false
	if check {
		if err := checkKnownSym(body.Buf, eff, s, lim); err != nil {
			return nil, err
		}
		prep = true
	}
	if !t.Has(s) {
		// Client-private requests may be served by the handler registered for
		// their canonical method (see Taken.Canonical).
		canon, _, hasCanon := CanonicalOf(s)
		if !hasCanon || !t.Has(canon) {
			if taken, handled, uerr := t.tryUnknownAdapter(unknown, eff, id, body, lim, wraps, fixed); uerr != nil {
				return nil, uerr
			} else if handled {
				return taken, nil
			}
			odd := OddView{Layer: eff, Ctor: id, Sym: s, Known: true, Wraps: cloneWraps(wraps)}
			if IsPriv(s) {
				odd.Priv = true
				odd.Name = PrivName(s)
			}
			return nil, t.odd(odd)
		}
	}
	if len(fieldCB) > 0 && !IsPriv(s) {
		if err := runFieldPreflight(fieldCB, body.Buf, eff, s, lim); err != nil {
			return nil, err
		}
	}
	if _, err := body.Uint32(); err != nil {
		return nil, err
	}
	var v bin.Object
	if handled, dv, derr := applyGetDecision(body, eff, id, s); handled {
		if derr != nil {
			return nil, derr
		}
		v = dv
	} else {
		v, err = getAt(body, eff, s)
		if err != nil {
			return nil, err
		}
	}
	if check && len(body.Buf) != 0 {
		return nil, ErrLimit
	}
	// Per-layer decoders keep the raw flag word local (bit meanings differ
	// between layers), so the canonical Flags bitmap would stay zero and every
	// Flags.Has/Get* accessor in a handler would lie. Rebuild it from the
	// decoded field values, exactly like getObj does for nested objects.
	if f, ok := v.(interface{ SetFlags() }); ok {
		f.SetFlags()
	}
	// Private overlay requests route to canonical handlers; run field
	// preflight against the canonical projection after decoding (before the
	// handler executes). Client-only private constructors have no canonical
	// field IDs and are left to admission/private preflight checks.
	if len(fieldCB) > 0 && IsPriv(s) {
		cs, co, aerr := AdaptPrivateRequest(s, v)
		switch {
		case aerr == nil:
			var cbBuf bin.Buffer
			if err := Put(&cbBuf, eff, co); err != nil {
				return nil, err
			}
			if err := runFieldPreflight(fieldCB, cbBuf.Buf, eff, cs, lim); err != nil {
				return nil, err
			}
		case errors.Is(aerr, ErrNoPlan):
			// Client-only private constructors have no canonical field IDs;
			// admission and private preflight checks still apply.
		default:
			return nil, aerr
		}
	}
	client := ClientOfficial
	if c, ok := ClientOfSym(s); ok {
		client = c
	}
	a := &Taken{
		m:     &Mark{layer: eff, sym: s, ctor: id, fixed: fixed, client: client, obj: v},
		wraps: wraps,
		prep:  prep,
		claim: &atomic.Bool{},
	}
	if f := t.wrapHook(); f != nil {
		for _, w := range wraps {
			f(w)
		}
	}
	return a, nil
}

func (t *Table) tryUnknownAdapter(adapter UnknownMethodAdapter, eff Layer, id uint32, body *bin.Buffer, lim Lim, wraps []Wrap, fixed bool) (*Taken, bool, error) {
	if adapter == nil {
		return nil, false, nil
	}
	call, handled, err := adapter(newUnknownMethodView(eff, id, body.Buf, lim))
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", ErrOdd, err)
	}
	if !handled {
		return nil, false, nil
	}
	if call.layer != eff {
		return nil, false, ErrMismatch
	}
	adapted, err := makeOutboundCall(call.layer, call.Client(), call.obj)
	if err != nil {
		return nil, false, err
	}
	if call.sym != 0 && call.sym != adapted.sym {
		return nil, false, ErrMismatch
	}
	wireID, ok := adapted.WireID()
	if !ok {
		return nil, false, ErrAbsent
	}
	a := &Taken{
		m:     &Mark{layer: adapted.layer, sym: adapted.sym, ctor: wireID, fixed: fixed, client: adapted.client, obj: adapted.obj},
		wraps: wraps,
		prep:  false,
		claim: &atomic.Bool{},
	}
	if f := t.wrapHook(); f != nil {
		for _, w := range wraps {
			f(w)
		}
	}
	return a, true, nil
}

func (t *Table) wrapHook() func(Wrap) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.onWrap
}

// expand unwraps gzip.
func expand(body *bin.Buffer, o Opts) (*bin.Buffer, error) {
	id, err := body.PeekID()
	if err != nil {
		return nil, err
	}
	if id != mt.GzipPackedTypeID {
		return body, nil
	}
	if o.Unzip == nil {
		return nil, ErrNoZip
	}
	body.Uint32()
	data, err := body.Bytes()
	if err != nil {
		return nil, err
	}
	raw, err := o.Unzip(data)
	if err != nil {
		return nil, err
	}
	if len(raw) > o.Lim.Default().Bytes {
		return nil, ErrLimit
	}
	return &bin.Buffer{Buf: raw}, nil
}

// unwrap strips envelopes and expands gzip_packed anywhere in the wrapper
// chain. The returned body points at the terminal request.
func (t *Table) unwrap(body *bin.Buffer, l Layer, st *expandState) (*bin.Buffer, Layer, []Wrap, bool, error) {
	eff := l
	fixed := false
	var wraps []Wrap
	for i := 0; i < wrapMax; i++ {
		if st != nil {
			expanded, err := st.expand(body)
			if err != nil {
				return body, eff, wraps, fixed, err
			}
			body = expanded
		}
		id, err := body.PeekID()
		if err != nil {
			return body, eff, wraps, fixed, err
		}
		s, ok := t.symOf(l, id)
		if !ok {
			// Unknown terminal, handled by admit.
			return body, eff, wraps, fixed, nil
		}
		w := wrapOf(s)
		if w < 0 {
			return body, eff, wraps, fixed, nil
		}
		body.Skip(bin.Word)
		lay, has, fields, err := wrapRead(w, body, l)
		if err != nil {
			return body, eff, wraps, fixed, err
		}
		if has {
			if lay < 0 || lay > 0xFFFF {
				return body, eff, wraps, fixed, ErrLayer
			}
			next := Layer(lay)
			if !Known(next) {
				return body, eff, wraps, fixed, ErrLayer
			}
			if fixed && next != eff {
				return body, eff, wraps, fixed, ErrProfileConflict
			}
			eff = next
			fixed = true
		}
		wraps = append(wraps, Wrap{Sym: s, Layer: eff, fields: fields})
	}
	return body, eff, wraps, fixed, ErrLimit
}

func (t *Table) odd(v OddView) error {
	t.mu.RLock()
	f := t.onOdd
	t.mu.RUnlock()
	if f != nil {
		f(v)
	}
	return ErrOdd
}

// Dispatch invokes the registered handler for a Taken and returns a Result
// bound to its exact call identity. A Taken can be dispatched at most once.
// When the admission carries a wrapper other than invokeWithLayer a registered
// wrapper consumer is required and next must be called synchronously exactly
// once.
func (t *Table) Dispatch(ctx context.Context, a *Taken) (*Result, error) {
	if a == nil || a.m == nil {
		return nil, ErrNil
	}
	t.mu.RLock()
	ih := t.ih[a.m.sym]
	h := t.h[a.m.sym]
	useCanon := false
	if ih == nil && h == nil && IsPriv(a.m.sym) {
		if canon, _, ok := CanonicalOf(a.m.sym); ok {
			ih = t.ih[canon]
			h = t.h[canon]
			useCanon = ih != nil || h != nil
		}
	}
	consumer := t.onWrappers
	t.mu.RUnlock()
	if ih == nil && h == nil {
		return nil, ErrOdd
	}
	if !a.claimDispatch() {
		return nil, ErrStale
	}
	prepared, err := a.Prepared()
	if err != nil {
		canon := false
		if IsPriv(a.m.sym) {
			_, _, canon = CanonicalOf(a.m.sym)
		}
		// Legacy handlers registered directly for a client-only private
		// constructor have no canonical call to prepare. Preserve their old
		// Serve path without weakening new-style Dispatch identity for
		// canonicalizable or public calls.
		if ih != nil || !IsPriv(a.m.sym) || canon || err != ErrNoPlan {
			return nil, err
		}
		prepared = PreparedCall{call: a.m.Call()}
	}
	req := a.m.obj
	legacyMark := a.m
	if useCanon {
		as, ao, aerr := AdaptPrivateRequest(a.m.sym, a.m.obj)
		if aerr != nil {
			return nil, aerr
		}
		req = ao
		ctor, ok := Ctor(a.m.layer, as)
		if !ok {
			return nil, ErrAbsent
		}
		cp := *a.m
		cp.sym = as
		cp.ctor = ctor
		cp.obj = ao
		// Preserve the originating private client dialect; do not replace it
		// with the canonical method's default official client.
		if cp.client == "" {
			if c, ok := ClientOfSym(as); ok {
				cp.client = c
			} else {
				cp.client = ClientOfficial
			}
		}
		legacyMark = &cp
	} else if ih != nil && IsPriv(a.m.sym) {
		// Direct InvocationHandler registration on a canonicalizable private
		// alias still receives the canonical request object.
		if _, _, ok := CanonicalOf(a.m.sym); ok {
			_, ao, aerr := AdaptPrivateRequest(a.m.sym, a.m.obj)
			if aerr != nil {
				return nil, aerr
			}
			req = ao
		}
	}
	var mu sync.Mutex
	nextCalls := 0
	attempts := 0
	completed := 0
	returned := false
	var invokeErr error
	var out any
	legacyNil := false
	invoke := func(nctx context.Context) error {
		mu.Lock()
		nextCalls++
		if returned || attempts != 0 {
			mu.Unlock()
			return fmt.Errorf("%w: wrapper next called more than once or asynchronously", ErrWrapperConsumer)
		}
		attempts++
		mu.Unlock()
		var (
			v   any
			err error
		)
		if ih != nil {
			inv := &Invocation{
				taken:    a,
				prepared: prepared,
				call:     prepared.Call(),
				request:  req,
				wraps:    cloneWraps(a.wraps),
			}
			v, err = ih(nctx, inv)
		} else {
			v, err = h(nctx, legacyMark)
		}
		mu.Lock()
		if returned {
			mu.Unlock()
			return fmt.Errorf("%w: wrapper next completed after dispatch returned", ErrWrapperConsumer)
		}
		completed++
		if err != nil {
			if invokeErr == nil {
				invokeErr = err
			}
			mu.Unlock()
			return err
		}
		if ih == nil && v == nil {
			legacyNil = true
		}
		out = v
		mu.Unlock()
		return nil
	}
	needsConsumer := false
	for _, w := range a.wraps {
		if w.Sym != SymInvokeWithLayer {
			needsConsumer = true
			break
		}
	}
	if !needsConsumer {
		if err := invoke(ctx); err != nil {
			mu.Lock()
			returned = true
			mu.Unlock()
			return nil, err
		}
	} else {
		if consumer == nil {
			return nil, ErrWrapperConsumer
		}
		if err := consumer(ctx, a, Next(invoke)); err != nil {
			mu.Lock()
			returned = true
			mu.Unlock()
			return nil, err
		}
	}
	mu.Lock()
	returned = true
	calls := attempts
	totalNext := nextCalls
	finished := completed
	herr := invokeErr
	value := out
	ln := legacyNil
	mu.Unlock()
	if calls != 1 || totalNext != 1 || finished != 1 {
		return nil, fmt.Errorf("%w: wrapper consumer did not complete next synchronously exactly once", ErrWrapperConsumer)
	}
	if herr != nil {
		return nil, herr
	}
	if ln {
		return nil, nil
	}
	if value == nil {
		if ih != nil {
			return nil, ErrNil
		}
		return nil, nil
	}
	if ih != nil {
		rv := reflect.ValueOf(value)
		switch rv.Kind() {
		case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer:
			if rv.IsNil() {
				return nil, ErrNil
			}
		}
	}
	return NewResult(prepared, value), nil
}

// Serve is the compatibility entry point for legacy handlers returning one
// boxed object.
func (t *Table) Serve(ctx context.Context, a *Taken) (Out, error) {
	r, err := t.Dispatch(ctx, a)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, nil
	}
	v, ok := r.CanonicalValue().(bin.Object)
	if !ok {
		return nil, fmt.Errorf("%w: result %T is not a single boxed object", ErrMismatch, r.CanonicalValue())
	}
	if isNilObject(v) {
		return nil, ErrNil
	}
	return v, nil
}

// Mark is immutable call identity.
type Mark struct {
	layer  Layer
	sym    Sym
	ctor   uint32
	fixed  bool
	client ClientID
	obj    bin.Object
}

// Layer returns call layer.
func (m *Mark) Layer() Layer {
	if m == nil {
		return 0
	}
	return m.layer
}

// Client returns the client dialect that originated the call.
func (m *Mark) Client() ClientID {
	if m == nil || m.client == "" {
		return ClientOfficial
	}
	return m.client
}

// Sym returns call sym.
func (m *Mark) Sym() Sym {
	if m == nil {
		return 0
	}
	return m.sym
}

// Ctor returns wire id.
func (m *Mark) Ctor() uint32 {
	if m == nil {
		return 0
	}
	return m.ctor
}

// Fixed reports explicit layer.
func (m *Mark) Fixed() bool {
	if m == nil {
		return false
	}
	return m.fixed
}

// Obj returns decoded request.
func (m *Mark) Obj() bin.Object {
	if m == nil {
		return nil
	}
	return m.obj
}

func checkResultClass(layer Layer, sym Sym, v bin.Object) error {
	if v == nil {
		return ErrNil
	}
	t, ok := v.(typeIDer)
	if !ok {
		return ErrNoPlan
	}
	checkSym := sym
	if IsPriv(checkSym) {
		if canon, _, ok := CanonicalOf(checkSym); ok {
			checkSym = canon
		}
	}
	if !resAny(checkSym) && !resOKAt(layer, checkSym, t.TypeID()) {
		return ErrMismatch
	}
	return nil
}

// CheckRes validates one result value against the method result class without
// encoding it. It lets vector result encoders reuse the same check as PutRes.
func (m *Mark) CheckRes(v bin.Object) error {
	if m == nil {
		return ErrNil
	}
	return m.Call().CheckResultObject(v)
}

// PutRes encodes result for call layer.
func (m *Mark) PutRes(b *bin.Buffer, v bin.Object) error {
	if m == nil {
		return ErrNil
	}
	return m.Call().EncodeResult(v, b)
}

// PutResVec encodes vector result. On error the output buffer is rolled back
// to its length before the call.
func (m *Mark) PutResVec(b *bin.Buffer, items []bin.Object) error {
	if m == nil {
		return ErrNil
	}
	return m.Call().EncodeObjectVector(items, b)
}

// Taken is an admitted call.
type Taken struct {
	m     *Mark
	wraps []Wrap
	prep  bool
	claim *atomic.Bool
}

func (t *Taken) claimDispatch() bool {
	if t == nil || t.claim == nil {
		return false
	}
	return t.claim.CompareAndSwap(false, true)
}

// Claim marks the admission as dispatched and returns false if it was already
// claimed.
func (t *Taken) Claim() bool { return t.claimDispatch() }

// Mark returns call identity.
func (t *Taken) Mark() *Mark {
	if t == nil {
		return nil
	}
	return t.m
}

// AdaptPrivate converts an admitted client-private request into its canonical
// request object. Canonical requests pass through unchanged.
func (t *Taken) AdaptPrivate() (Sym, bin.Object, error) {
	if t == nil || t.m == nil {
		return 0, nil, ErrNil
	}
	if !IsPriv(t.m.sym) {
		return t.m.sym, t.m.obj, nil
	}
	return AdaptPrivateRequest(t.m.sym, t.m.obj)
}

// Canonical returns a view of the admitted call routed to its canonical
// method. Client-private requests with a canonical binding are adapted;
// canonical calls are returned unchanged; client-only constructors return
// ok=false.
func (t *Taken) Canonical() (*Taken, bool, error) {
	if t == nil || t.m == nil {
		return nil, false, ErrNil
	}
	if !IsPriv(t.m.sym) {
		return t, true, nil
	}
	cs, _, ok := CanonicalOf(t.m.sym)
	if !ok {
		return nil, false, nil
	}
	sym, obj, err := AdaptPrivateRequest(t.m.sym, t.m.obj)
	if err != nil {
		return nil, false, err
	}
	if sym != cs {
		return nil, false, ErrMismatch
	}
	ctor, ok := Ctor(t.m.layer, sym)
	if !ok {
		return nil, false, ErrAbsent
	}
	if call := (Call{layer: t.m.layer, sym: sym, client: t.m.client, fixed: t.m.fixed}); !call.ResultPlan().Valid() {
		return nil, false, ErrNoPlan
	}
	// Re-encode and decode the adapted canonical request at the call layer to
	// prove it is a valid ordinary call for that exact profile.
	var exact bin.Buffer
	if err := Put(&exact, t.m.layer, obj); err != nil {
		return nil, false, err
	}
	if len(exact.Buf) < 4 {
		return nil, false, ErrMismatch
	}
	check := bin.Buffer{Buf: append([]byte(nil), exact.Buf...)}
	dec, err := Get(&check, t.m.layer)
	if err != nil {
		return nil, false, err
	}
	if len(check.Buf) != 0 {
		return nil, false, ErrMismatch
	}
	dt, ok := dec.(typeIDer)
	ot, ook := obj.(typeIDer)
	if !ok || !ook || dt.TypeID() != ot.TypeID() {
		return nil, false, ErrMismatch
	}
	m := *t.m
	m.sym = sym
	m.ctor = ctor
	m.obj = obj
	nt := *t
	nt.m = &m
	nt.prep = t.prep
	// Preserve one-shot ownership across the canonical view: dispatching
	// either the original or canonical view consumes the same lease.
	if t.claim != nil {
		nt.claim = t.claim
	} else {
		nt.claim = &atomic.Bool{}
	}
	return &nt, true, nil
}

// Layer returns call layer.
func (t *Taken) Layer() Layer {
	if t == nil || t.m == nil {
		return 0
	}
	return t.m.layer
}

// Proof reports explicit evidence.
func (t *Taken) Proof() bool {
	if t == nil || t.m == nil {
		return false
	}
	return t.m.fixed
}

// Prep reports preflight ran.
func (t *Taken) Prep() bool {
	if t == nil {
		return false
	}
	return t.prep
}

// Wraps returns a copy of the envelope chain.
func (t *Taken) Wraps() []Wrap {
	if t == nil {
		return nil
	}
	return cloneWraps(t.wraps)
}

// Wrap returns envelope by index.
func (t *Taken) Wrap(i int) (Wrap, bool) {
	if t == nil || i < 0 || i >= len(t.wraps) {
		return Wrap{}, false
	}
	return t.wraps[i], true
}
