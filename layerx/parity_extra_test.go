package layerx

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

func privateContactsSearchWire(t *testing.T) []byte {
	t.Helper()
	var raw bin.Buffer
	raw.PutID(0x11f812d8) // DrKLO private contacts.search
	raw.PutString("hello")
	raw.PutInt32(7)
	return append([]byte(nil), raw.Buf...)
}

func TestPrivateOverlayNestedInvokeWithLayer(t *testing.T) {
	raw := privateContactsSearchWire(t)
	inner := wrapInvokeWithLayer(t, 228, raw)
	outer := wrapInvokeWithLayer(t, 228, inner.Buf)

	tbl := NewTable()
	if err := tbl.AddInvocation(SymContactsSearch, func(ctx context.Context, inv *Invocation) (any, error) {
		req, ok := inv.Request().(*tg.ContactsSearchRequest)
		if !ok || req.Q != "hello" || req.Limit != 7 {
			return nil, ErrMismatch
		}
		if inv.Layer() != L228 || inv.Client() != ClientDrKLOAndroid || inv.Sym() != SymContactsSearch {
			return nil, ErrMismatch
		}
		if len(inv.Wraps()) != 2 {
			return nil, ErrMismatch
		}
		if w, ok := inv.Wrap(0); !ok || w.Sym != SymInvokeWithLayer {
			return nil, ErrMismatch
		}
		if w, ok := inv.Wrap(1); !ok || w.Sym != SymInvokeWithLayer {
			return nil, ErrMismatch
		}
		return &tg.ContactsFound{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	a, err := tbl.TakeOpt(L228, outer, Opts{})
	if err != nil {
		t.Fatalf("take nested private wrapper: %v", err)
	}
	if a.Layer() != L228 || !a.Proof() || len(a.Wraps()) != 2 {
		t.Fatalf("admission layer=%d proof=%v wraps=%d", a.Layer(), a.Proof(), len(a.Wraps()))
	}
	r, err := tbl.Dispatch(context.Background(), a)
	if err != nil {
		t.Fatalf("dispatch nested private wrapper: %v", err)
	}
	if _, ok := r.CanonicalValue().(*tg.ContactsFound); !ok {
		t.Fatalf("nested private result = %T", r.CanonicalValue())
	}

	// Conflicting nested layer wrappers fail closed before decoding terminal.
	conflictInner := wrapInvokeWithLayer(t, 229, raw)
	conflictOuter := wrapInvokeWithLayer(t, 228, conflictInner.Buf)
	if _, err := tbl.TakeOpt(L228, conflictOuter, Opts{}); !errors.Is(err, ErrProfileConflict) {
		t.Fatalf("conflicting nested wrapper err = %v, want ErrProfileConflict", err)
	}
}

func TestPrivateOverlayLimitsTransactional(t *testing.T) {
	raw := privateContactsSearchWire(t)
	b := bin.Buffer{Buf: append([]byte(nil), raw...)}
	out, handled, err := AdaptPrivateOverlayWithLimits(L228, ClientDrKLOAndroid, &b, Lim{Bytes: 4})
	if !handled || !errors.Is(err, ErrLimit) || out != nil {
		t.Fatalf("overlay limit handled=%v out=%v err=%v", handled, out, err)
	}
	if !bytes.Equal(b.Buf, raw) {
		t.Fatalf("failed overlay limit consumed cursor: %x", b.Buf)
	}
	// Truncated wire also fails without consuming input.
	truncated := append([]byte(nil), raw[:len(raw)-4]...)
	b = bin.Buffer{Buf: append([]byte(nil), truncated...)}
	if _, handled, err := AdaptPrivateOverlayWithLimits(L228, ClientDrKLOAndroid, &b, Lim{}); !handled || err == nil {
		t.Fatalf("truncated overlay handled=%v err=%v", handled, err)
	}
	if !bytes.Equal(b.Buf, truncated) {
		t.Fatalf("failed truncated overlay consumed cursor: %x", b.Buf)
	}
}

func TestUnknownPrivateOverlayAdapterDirect(t *testing.T) {
	raw := privateContactsSearchWire(t)
	view := newUnknownMethodView(L228, 0x11f812d8, raw, Lim{})
	call, handled, err := view.AdaptPrivateOverlay(ClientDrKLOAndroid)
	if err != nil || !handled {
		t.Fatalf("adapt private overlay handled=%v err=%v", handled, err)
	}
	if call.Sym() != SymContactsSearch || call.Client() != ClientDrKLOAndroid || call.Layer() != L228 {
		t.Fatalf("adapted call sym=%s client=%q layer=%d", SymName(call.Sym()), call.Client(), call.Layer())
	}
	var got bin.Buffer
	if err := call.Encode(&got); err != nil {
		t.Fatal(err)
	}
	var want bin.Buffer
	if err := Put(&want, L228, &tg.ContactsSearchRequest{Q: "hello", Limit: 7}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Buf, want.Buf) {
		t.Fatalf("outbound call bytes\n got %x\nwant %x", got.Buf, want.Buf)
	}
	if _, handled, err := view.AdaptPrivateOverlay(ClientDrKLOAndroid); !handled || err == nil {
		t.Fatalf("second overlay adaptation handled=%v err=%v, want one-shot error", handled, err)
	}
}

func TestUnknownTerminalCarriesWrapperChain(t *testing.T) {
	var inner bin.Buffer
	inner.PutID(0x99887766)
	inner.PutInt(1)
	outer := wrapInvokeWithLayer(t, 228, inner.Buf)
	tbl := NewTable()
	var got OddView
	tbl.OnOdd(func(v OddView) { got = v })
	if _, err := tbl.TakeOpt(L228, outer, Opts{}); !errors.Is(err, ErrOdd) {
		t.Fatalf("wrapped unknown err = %v, want ErrOdd", err)
	}
	if got.WrapperCount() != 1 || len(got.Wraps) != 1 {
		t.Fatalf("unknown wrapper chain count=%d", got.WrapperCount())
	}
	if w, ok := got.Wrap(0); !ok || w.Sym != SymInvokeWithLayer || got.Wraps[0].Sym != SymInvokeWithLayer {
		t.Fatalf("unknown wrapper chain = %+v", got.Wraps)
	}
	if got.Layer != L228 || got.Ctor != 0x99887766 {
		t.Fatalf("unknown odd view layer=%d ctor=%#x", got.Layer, got.Ctor)
	}
}

func TestPageBlockVectorLimitsAndDepth(t *testing.T) {
	blocks := []tg.PageBlockClass{
		&tg.PageBlockUnsupported{},
		&tg.PageBlockTitle{Text: &tg.TextEmpty{}},
	}
	var out bin.Buffer
	out.Buf = []byte{7, 7}
	before := append([]byte(nil), out.Buf...)
	if err := EncodePageBlockVector(L228, blocks, &out, Lim{Vec: 1}); !errors.Is(err, ErrLimit) {
		t.Fatalf("encode vec limit err = %v, want ErrLimit", err)
	}
	if !bytes.Equal(out.Buf, before) {
		t.Fatalf("encode vec limit changed output: %x", out.Buf)
	}

	var wire bin.Buffer
	if err := EncodePageBlockVector(L228, blocks, &wire, Lim{}); err != nil {
		t.Fatal(err)
	}
	in := bin.Buffer{Buf: append([]byte(nil), wire.Buf...)}
	if _, err := DecodePageBlockVector(L228, &in, Lim{Vec: 1}); !errors.Is(err, ErrLimit) {
		t.Fatalf("decode vec limit err = %v, want ErrLimit", err)
	}
	if !bytes.Equal(in.Buf, wire.Buf) {
		t.Fatalf("decode vec limit consumed input: %x", in.Buf)
	}
	byteIn := bin.Buffer{Buf: append([]byte(nil), wire.Buf...)}
	if _, err := DecodePageBlockVector(L228, &byteIn, Lim{Bytes: 2}); !errors.Is(err, ErrLimit) {
		t.Fatalf("decode byte limit err = %v, want ErrLimit", err)
	}
	if !bytes.Equal(byteIn.Buf, wire.Buf) {
		t.Fatalf("decode byte limit consumed input: %x", byteIn.Buf)
	}

	// Deep PageBlockCollage nesting is rejected by the depth budget and does
	// not leave partial output.
	var deep tg.PageBlockClass = &tg.PageBlockDivider{}
	for i := 0; i < 8; i++ {
		deep = &tg.PageBlockCollage{
			Items:   []tg.PageBlockClass{deep},
			Caption: tg.PageCaption{Text: &tg.TextEmpty{}, Credit: &tg.TextEmpty{}},
		}
	}
	out = bin.Buffer{Buf: []byte{8, 8}}
	before = append([]byte(nil), out.Buf...)
	if err := EncodePageBlockVector(L228, []tg.PageBlockClass{deep}, &out, Lim{Depth: 4}); !errors.Is(err, ErrLimit) {
		t.Fatalf("encode depth err = %v, want ErrLimit", err)
	}
	if !bytes.Equal(out.Buf, before) {
		t.Fatalf("encode depth changed output: %x", out.Buf)
	}
}

func TestDispatchConcurrentOneShot(t *testing.T) {
	tbl := NewTable()
	entered := make(chan struct{})
	release := make(chan struct{})
	if err := tbl.AddInvocation(SymHelpGetConfig, func(ctx context.Context, inv *Invocation) (any, error) {
		close(entered)
		<-release
		return &tg.Config{Date: 1, Expires: 2}, nil
	}); err != nil {
		t.Fatal(err)
	}
	var body bin.Buffer
	if err := Put(&body, L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	a, err := tbl.TakeOpt(L228, &body, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseAll()
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := tbl.Dispatch(context.Background(), a)
			errs <- err
		}()
	}
	close(start)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		releaseAll()
		wg.Wait()
		t.Fatal("handler was not entered")
	}
	releaseAll()
	wg.Wait()
	close(errs)
	var ok, stale int
	for err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrStale):
			stale++
		default:
			t.Fatalf("unexpected concurrent dispatch err = %v", err)
		}
	}
	if ok != 1 || stale != 1 {
		t.Fatalf("concurrent dispatch ok=%d stale=%d, want 1/1", ok, stale)
	}
}

func TestLegacyServeClientOnlyPrivate(t *testing.T) {
	tbl := NewTable()
	if err := tbl.Add(SymPrivGetStatsURL, func(ctx context.Context, m *Mark) (Out, error) {
		if m.Sym() != SymPrivGetStatsURL || m.Client() != ClientDrKLOAndroid {
			return nil, ErrMismatch
		}
		return &tg.BoolTrue{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	var body bin.Buffer
	if err := Put(&body, L228, &PrivGetStatsURL{Dark: true, Peer: &tg.InputPeerSelf{}, Params: "p"}); err != nil {
		t.Fatal(err)
	}
	a, err := tbl.TakeOpt(L228, &body, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := tbl.Serve(context.Background(), a)
	if err != nil {
		t.Fatalf("legacy private Serve: %v", err)
	}
	if _, ok := out.(*tg.BoolTrue); !ok {
		t.Fatalf("legacy private Serve out = %T", out)
	}
}

func TestLegacyBoolPutResCompatibility(t *testing.T) {
	tbl := NewTable()
	if err := tbl.Add(SymAuthResetAuthorizations, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.BoolTrue{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	var body bin.Buffer
	if err := Put(&body, L228, &tg.AuthResetAuthorizationsRequest{}); err != nil {
		t.Fatal(err)
	}
	a, err := tbl.TakeOpt(L228, &body, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := tbl.Serve(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	var wire bin.Buffer
	if err := a.Mark().PutRes(&wire, out); err != nil {
		t.Fatalf("legacy Bool PutRes: %v", err)
	}
	var want bin.Buffer
	want.PutBool(true)
	if !bytes.Equal(wire.Buf, want.Buf) {
		t.Fatalf("legacy Bool wire = %x, want %x", wire.Buf, want.Buf)
	}
	if err := a.Mark().CheckRes(&tg.User{ID: 1}); !errors.Is(err, ErrMismatch) {
		t.Fatalf("legacy wrong Bool object err = %v", err)
	}
}
