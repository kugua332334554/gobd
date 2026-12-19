package layerx

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/mt"
	"github.com/gotd/td/tg"
)

func TestPrivateOverlayStrictness(t *testing.T) {
	tbl := NewTable()
	if err := tbl.Add(SymMessagesCreateChat, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.MessagesInvitedUsers{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	// createChat#0034a818 flags:# users:Vector<InputUser> title:string ttl_period:flags.0?int
	// Unknown flag bit 1 must be rejected instead of ignored.
	var bad bin.Buffer
	bad.PutID(0x0034a818)
	bad.PutUint32(1 << 1)
	bad.PutVectorHeader(0)
	bad.PutString("chat")
	if _, err := tbl.TakeOpt(L228, &bad, Opts{}); !errors.Is(err, ErrMismatch) {
		t.Fatalf("unknown private flag err = %v, want ErrMismatch", err)
	}

	// Vector preflight must enforce Lim.Vec before materialization.
	var vec bin.Buffer
	vec.PutID(0x0034a818)
	vec.PutUint32(0)
	vec.PutVectorHeader(2)
	vec.PutID(tg.InputUserSelfTypeID)
	vec.PutID(tg.InputUserSelfTypeID)
	vec.PutString("chat")
	if _, err := tbl.TakeOpt(L228, &vec, Opts{Lim: Lim{Vec: 1}}); !errors.Is(err, ErrLimit) {
		t.Fatalf("private vector limit err = %v, want ErrLimit", err)
	}

	// Same body with normal limits must pass.
	var okBuf bin.Buffer
	okBuf.PutID(0x0034a818)
	okBuf.PutUint32(0)
	okBuf.PutVectorHeader(1)
	okBuf.PutID(tg.InputUserSelfTypeID)
	okBuf.PutString("chat")
	a, err := tbl.TakeOpt(L228, &okBuf, Opts{})
	if err != nil {
		t.Fatalf("private createChat take: %v", err)
	}
	if !a.Prep() {
		t.Fatal("private preflight did not run")
	}
}

func TestPrivateOverlayAdaptTransactional(t *testing.T) {
	var in bin.Buffer
	in.PutID(0x11f812d8) // contacts.search#11f812d8
	in.PutString("hello")
	in.PutInt32(7)
	orig := append([]byte(nil), in.Buf...)
	out, handled, err := AdaptPrivateOverlayWithLimits(L228, ClientDrKLOAndroid, &in, Lim{})
	if err != nil || !handled {
		t.Fatalf("adapt overlay: handled=%v err=%v", handled, err)
	}
	if len(in.Buf) != 0 {
		t.Fatalf("successful adapt left %d input bytes", len(in.Buf))
	}
	dec := bin.Buffer{Buf: append([]byte(nil), out.Buf...)}
	obj, err := Get(&dec, L228)
	if err != nil {
		t.Fatalf("decode adapted wire: %v", err)
	}
	req, ok := obj.(*tg.ContactsSearchRequest)
	if !ok || req.Q != "hello" || req.Limit != 7 {
		t.Fatalf("adapted request = %#v", obj)
	}

	// Malformed wire must fail transactionally and leave input untouched.
	bad := bin.Buffer{Buf: append([]byte(nil), orig[:len(orig)-2]...)}
	snapshot := append([]byte(nil), bad.Buf...)
	if _, handled, err := AdaptPrivateOverlayWithLimits(L228, ClientDrKLOAndroid, &bad, Lim{}); err == nil || !handled {
		t.Fatalf("malformed overlay handled=%v err=%v", handled, err)
	}
	if !bytes.Equal(bad.Buf, snapshot) {
		t.Fatal("failed adapt consumed input cursor")
	}
	// Wrong client overlay does not handle the id and does not consume input.
	wrong := bin.Buffer{Buf: append([]byte(nil), orig...)}
	if _, handled, err := AdaptPrivateOverlayWithLimits(L228, ClientDrKLOAndroidTheme, &wrong, Lim{}); err != nil || handled {
		t.Fatalf("wrong overlay handled=%v err=%v", handled, err)
	}
	if !bytes.Equal(wrong.Buf, orig) {
		t.Fatal("unhandled overlay consumed input cursor")
	}
}

func TestPutGetRollback(t *testing.T) {
	var out bin.Buffer
	out.Buf = []byte{1, 2, 3}
	before := append([]byte(nil), out.Buf...)
	err := Put(&out, L228, &tg.ChannelsToggleForumRequest{})
	if err == nil {
		t.Fatal("expected encode error for nil channel")
	}
	if !bytes.Equal(out.Buf, before) {
		t.Fatalf("Put did not roll back: %x", out.Buf)
	}

	var valid bin.Buffer
	if err := Put(&valid, L228, &tg.ContactsSearchRequest{Q: "x", Limit: 1}); err != nil {
		t.Fatal(err)
	}
	truncated := append([]byte(nil), valid.Buf[:len(valid.Buf)-4]...)
	cursor := bin.Buffer{Buf: append([]byte(nil), truncated...)}
	if _, err := Get(&cursor, L228); err == nil {
		t.Fatal("expected truncated decode error")
	}
	if !bytes.Equal(cursor.Buf, truncated) {
		t.Fatal("Get consumed cursor on failure")
	}

	var vecCursor bin.Buffer
	vecCursor.PutVectorHeader(1)
	vecCursor.Buf = append(vecCursor.Buf, truncated...)
	vecBefore := append([]byte(nil), vecCursor.Buf...)
	if _, err := GetVec(&vecCursor, L228); err == nil {
		t.Fatal("expected truncated GetVec error")
	}
	if !bytes.Equal(vecCursor.Buf, vecBefore) {
		t.Fatal("GetVec consumed cursor on failure")
	}
}

func TestPageBlockVectorAtomic(t *testing.T) {
	blocks := []tg.PageBlockClass{
		&tg.PageBlockUnsupported{},
		&tg.PageBlockTitle{Text: &tg.TextEmpty{}},
	}
	var wire bin.Buffer
	if err := EncodePageBlockVector(L228, blocks, &wire, Lim{}); err != nil {
		t.Fatalf("encode page blocks: %v", err)
	}
	cursor := bin.Buffer{Buf: append([]byte(nil), wire.Buf...)}
	got, err := DecodePageBlockVector(L228, &cursor, Lim{})
	if err != nil {
		t.Fatalf("decode page blocks: %v", err)
	}
	if len(cursor.Buf) != 0 || len(got) != 2 {
		t.Fatalf("decoded %d blocks, %d bytes left", len(got), len(cursor.Buf))
	}

	var badOut bin.Buffer
	badOut.Buf = []byte{9, 9, 9, 9}
	badBefore := append([]byte(nil), badOut.Buf...)
	if err := EncodePageBlockVector(L228, []tg.PageBlockClass{&tg.PageBlockUnsupported{}, nil}, &badOut, Lim{}); err == nil {
		t.Fatal("expected nil block error")
	}
	if !bytes.Equal(badOut.Buf, badBefore) {
		t.Fatal("EncodePageBlockVector mutated output on failure")
	}

	malformed := bin.Buffer{Buf: append([]byte(nil), wire.Buf[:len(wire.Buf)-2]...)}
	malBefore := append([]byte(nil), malformed.Buf...)
	if _, err := DecodePageBlockVector(L228, &malformed, Lim{}); err == nil {
		t.Fatal("expected malformed vector error")
	}
	if !bytes.Equal(malformed.Buf, malBefore) {
		t.Fatal("DecodePageBlockVector consumed input on failure")
	}
}

func TestWrapperValuesAndConsumer(t *testing.T) {
	var inner bin.Buffer
	if err := Put(&inner, L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	var init bin.Buffer
	init.PutID(tg.InitConnectionRequestTypeID)
	init.PutUint32(0)
	init.PutInt(17349)
	init.PutString("dev")
	init.PutString("sys")
	init.PutString("app")
	init.PutString("en")
	init.PutString("android")
	init.PutString("en")
	init.Buf = append(init.Buf, inner.Buf...)

	tbl := NewTable()
	if err := tbl.Add(SymHelpGetConfig, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.Config{Date: 1, Expires: 2}, nil
	}); err != nil {
		t.Fatal(err)
	}
	b := wrapInvokeWithLayer(t, 228, init.Buf)
	a, err := tbl.TakeOpt(L228, b, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Wraps()) != 2 {
		t.Fatalf("expected 2 wrappers, got %d", len(a.Wraps()))
	}
	w := a.Wraps()[1]
	if v, present, ok, err := w.Value("device_model"); err != nil || !present || !ok || v != "dev" {
		t.Fatalf("device_model = %#v present=%v ok=%v err=%v", v, present, ok, err)
	}
	if _, present, ok, err := w.Value("proxy"); err != nil || present || !ok {
		t.Fatalf("proxy absent: present=%v ok=%v err=%v", present, ok, err)
	}
	if _, _, ok, _ := w.Value("nope"); ok {
		t.Fatal("unknown wrapper field reported ok")
	}
	if lw := a.Wraps()[0]; lw.Sym != SymInvokeWithLayer {
		t.Fatalf("outer wrap = %s", SymName(lw.Sym))
	}
	if v, present, ok, err := a.Wraps()[0].Value("layer"); err != nil || !present || !ok || v != 228 {
		t.Fatalf("layer = %#v present=%v ok=%v err=%v", v, present, ok, err)
	}

	// Wrapper consumer is required for non-invokeWithLayer wrappers and must
	// call next synchronously exactly once.
	called := 0
	tbl.OnWrappers(func(ctx context.Context, a *Taken, next Next) error {
		called++
		return next(ctx)
	})
	out, err := tbl.Serve(context.Background(), a)
	if err != nil {
		t.Fatalf("serve with consumer: %v", err)
	}
	if _, ok := out.(*tg.Config); !ok || called != 1 {
		t.Fatalf("serve out=%T called=%d", out, called)
	}
	if _, err := tbl.Serve(context.Background(), a); !errors.Is(err, ErrStale) {
		t.Fatalf("second serve err = %v, want ErrStale", err)
	}

	// A consumer that never calls next must fail.
	makeWrappedInit := func(req bin.Object) bin.Buffer {
		var inner bin.Buffer
		if err := Put(&inner, L228, req); err != nil {
			t.Fatal(err)
		}
		var b bin.Buffer
		b.PutID(tg.InitConnectionRequestTypeID)
		b.PutUint32(0)
		b.PutInt(1)
		for i := 0; i < 6; i++ {
			b.PutString("")
		}
		b.Buf = append(b.Buf, inner.Buf...)
		return b
	}
	tbl2 := NewTable()
	if err := tbl2.Add(SymHelpGetConfig, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.Config{Date: 1, Expires: 2}, nil
	}); err != nil {
		t.Fatal(err)
	}
	tbl2.OnWrappers(func(ctx context.Context, a *Taken, next Next) error { return nil })
	b2 := makeWrappedInit(&tg.HelpGetConfigRequest{})
	a2, err := tbl2.TakeOpt(L228, &b2, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tbl2.Serve(context.Background(), a2); err == nil {
		t.Fatal("consumer without next should fail")
	}
}

func TestAdmissionAndFieldPreflight(t *testing.T) {
	tbl := NewTable()
	if err := tbl.Add(SymMessagesGetHistory, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.MessagesMessages{Messages: []tg.MessageClass{}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	var body bin.Buffer
	if err := Put(&body, L228, &tg.MessagesGetHistoryRequest{
		Peer:  &tg.InputPeerSelf{},
		Limit: 5,
	}); err != nil {
		t.Fatal(err)
	}
	bodyBefore := append([]byte(nil), body.Buf...)

	admCalled := false
	tbl.OnAdmissionPreflight(func(v AdmissionView) error {
		admCalled = true
		if v.Layer() != L228 || v.WireSize() != len(bodyBefore) {
			t.Fatalf("admission view layer=%d size=%d", v.Layer(), v.WireSize())
		}
		id, err := v.Uint32At(0)
		if err != nil || id != 0xc4f9186b {
			// HelpGetConfig is not this request; just ensure Uint32At works on prefix.
			if err != nil {
				t.Fatalf("AdmissionView.Uint32At: %v", err)
			}
		}
		return nil
	})

	limitID, ok := FieldIDOf(SymMessagesGetHistory, "limit")
	if !ok {
		t.Fatal("FieldIDOf limit failed")
	}
	fieldCalled := false
	if err := tbl.OnFieldPreflight(limitID, func(v FieldView) error {
		fieldCalled = true
		if v.Name() != "limit" || !v.Present() {
			t.Fatalf("field view %+v", v)
		}
		x, ok := v.Int32()
		if !ok || x != 5 {
			t.Fatalf("limit value = %d ok=%v", x, ok)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a, err := tbl.TakeOpt(L228, &body, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	if !admCalled || !fieldCalled {
		t.Fatalf("preflight calls adm=%v field=%v", admCalled, fieldCalled)
	}
	if _, err := tbl.Serve(context.Background(), a); err != nil {
		t.Fatal(err)
	}

	// Vector length observation.
	tbl2 := NewTable()
	if err := tbl2.Add(SymUsersGetUsers, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.UsersGetUsersRequest{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	idField, ok := FieldIDOf(SymUsersGetUsers, "id")
	if !ok {
		t.Fatal("FieldIDOf id failed")
	}
	vecOK := false
	if err := tbl2.OnFieldPreflight(idField, func(v FieldView) error {
		n, ok := v.VectorLength()
		if ok && n == 1 {
			vecOK = true
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var usersReq bin.Buffer
	if err := Put(&usersReq, L228, &tg.UsersGetUsersRequest{ID: []tg.InputUserClass{&tg.InputUserSelf{}}}); err != nil {
		t.Fatal(err)
	}
	a2, err := tbl2.TakeOpt(L228, &usersReq, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	if !vecOK {
		t.Fatal("vector length field preflight not observed")
	}
	_, _ = tbl2.Serve(context.Background(), a2)

	// Rejection from preflight blocks handler execution.
	tbl3 := NewTable()
	if err := tbl3.Add(SymHelpGetConfig, func(ctx context.Context, m *Mark) (Out, error) {
		t.Fatal("handler ran after admission preflight rejection")
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	tbl3.OnAdmissionPreflight(func(AdmissionView) error { return ErrAbsent })
	var cfg bin.Buffer
	if err := Put(&cfg, L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := tbl3.TakeOpt(L228, &cfg, Opts{}); !errors.Is(err, ErrAbsent) {
		t.Fatalf("preflight rejection err = %v", err)
	}
}

func TestUnknownMethodAdapter(t *testing.T) {
	tbl := NewTable()
	if err := tbl.Add(SymHelpGetConfig, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.Config{Date: 1, Expires: 2}, nil
	}); err != nil {
		t.Fatal(err)
	}
	var claimErr error
	tbl.OnUnknownMethod(func(v UnknownMethodView) (OutboundCall, bool, error) {
		if v.WireID() != 0x11223344 || v.WireSize() == 0 {
			return OutboundCall{}, false, nil
		}
		var canon bin.Buffer
		if err := Put(&canon, Canon, &tg.HelpGetConfigRequest{}); err != nil {
			return OutboundCall{}, true, err
		}
		call, err := v.AdaptCanonical(&canon)
		if err != nil {
			return OutboundCall{}, true, err
		}
		_, claimErr = v.AdaptCanonical(&canon)
		return call, true, nil
	})
	var unknown bin.Buffer
	unknown.PutID(0x11223344)
	unknown.PutInt(1)
	a, err := tbl.TakeOpt(L228, &unknown, Opts{})
	if err != nil {
		t.Fatalf("adapt unknown: %v", err)
	}
	if claimErr == nil {
		t.Fatal("second AdaptCanonical must fail one-shot claim")
	}
	if a.Mark().Sym() != SymHelpGetConfig {
		t.Fatalf("adapted sym = %s", SymName(a.Mark().Sym()))
	}
	out, err := tbl.Serve(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out.(*tg.Config); !ok {
		t.Fatalf("out = %T", out)
	}
	if _, err := tbl.Serve(context.Background(), a); !errors.Is(err, ErrStale) {
		t.Fatalf("second serve err = %v", err)
	}
}

func TestGZIPExpandBudgetAndRelease(t *testing.T) {
	var inner bin.Buffer
	if err := Put(&inner, L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	if _, err := zw.Write(inner.Buf); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	var wire bin.Buffer
	if err := (&mt.GzipPacked{PackedData: compressed.Bytes()}).Encode(&wire); err != nil {
		t.Fatal(err)
	}
	tbl := NewTable()
	if err := tbl.Add(SymHelpGetConfig, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.Config{Date: 1, Expires: 2}, nil
	}); err != nil {
		t.Fatal(err)
	}
	expanded := 0
	released := 0
	_, err := tbl.TakeOpt(L228, &wire, Opts{ExpandGZIP: func(w []byte, max int) ([]byte, func(), error) {
		expanded++
		if max <= 0 || max > MaxGZIPExpandedBytes {
			t.Fatalf("bad max expansion budget %d", max)
		}
		zr, err := gzip.NewReader(bytes.NewReader(compressed.Bytes()))
		if err != nil {
			return nil, nil, err
		}
		defer zr.Close()
		var out bytes.Buffer
		if _, err := out.ReadFrom(zr); err != nil {
			return nil, nil, err
		}
		return out.Bytes(), func() { released++ }, nil
	}})
	if err != nil {
		t.Fatalf("expand gzip: %v", err)
	}
	if expanded != 1 || released != 1 {
		t.Fatalf("expanded=%d released=%d", expanded, released)
	}
	// Oversized expansion is rejected and release still called once.
	var over bin.Buffer
	if err := (&mt.GzipPacked{PackedData: compressed.Bytes()}).Encode(&over); err != nil {
		t.Fatal(err)
	}
	bigReleased := 0
	if _, err := tbl.TakeOpt(L228, &over, Opts{ExpandGZIP: func(w []byte, max int) ([]byte, func(), error) {
		out := make([]byte, max+4) // aligned over-limit expansion
		return out, func() { bigReleased++ }, nil
	}}); !errors.Is(err, ErrLimit) {
		t.Fatalf("over-limit expansion err = %v, want ErrLimit", err)
	}
	if bigReleased != 1 {
		t.Fatalf("over-limit release = %d", bigReleased)
	}
}

func TestCallPreparedSemanticAndResult(t *testing.T) {
	tbl := NewTable()
	if err := tbl.Add(SymHelpGetConfig, func(ctx context.Context, m *Mark) (Out, error) {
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
	prepared, err := a.Prepared()
	if err != nil {
		t.Fatal(err)
	}
	var wire bin.Buffer
	if err := Put(&wire, L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	wantDigest := sha256.Sum256(wire.Buf)
	if prepared.WireDigest() != wantDigest || prepared.Identity().WireSize() != len(wire.Buf) {
		t.Fatalf("prepared wire identity mismatch")
	}
	call := a.Mark().Call()
	plan := call.ResultPlan()
	if !plan.Valid() || plan.Layer() != L228 || plan.Sym() != SymHelpGetConfig {
		t.Fatalf("result plan = %+v", plan)
	}
	sem, ok := SemanticOf(SymHelpGetConfig)
	if !ok || prepared.SemanticIdentity().Method() != sem || call.Method() != sem {
		t.Fatalf("semantic id = %v ok=%v", sem, ok)
	}
	if name, ok := sem.Name(); !ok || name != "help.getConfig" {
		t.Fatalf("semantic name = %q ok=%v", name, ok)
	}
	var res bin.Buffer
	if err := call.EncodeResult(&tg.Config{Date: 1, Expires: 2}, &res); err != nil {
		t.Fatal(err)
	}
	res.Reset()
	if err := call.EncodeResult(&tg.User{ID: 1}, &res); !errors.Is(err, ErrMismatch) {
		t.Fatalf("wrong result class err = %v", err)
	}
	if len(res.Buf) != 0 {
		t.Fatal("failed result encode left bytes")
	}
	r := NewResult(prepared, &tg.Config{Date: 1, Expires: 2})
	var rb bin.Buffer
	if err := r.Encode(&rb); err != nil {
		t.Fatal(err)
	}
	if r.CanonicalValue() == nil {
		t.Fatal("result metadata missing")
	}
	layer, ok := a.Mark().EffectiveProfile()
	if !ok || layer != L228 {
		t.Fatalf("effective profile = %d %v", layer, ok)
	}
	if ev, ok := a.Mark().ProfileEvidence(); ok || ev != L228 {
		t.Fatalf("unexpected profile evidence %d %v", ev, ok)
	}
}

func TestProfileAdmissionSemantics(t *testing.T) {
	makeTable := func() *Table {
		tbl := NewTable()
		if err := tbl.Add(SymHelpGetConfig, func(ctx context.Context, m *Mark) (Out, error) {
			return &tg.Config{Date: 1, Expires: 2}, nil
		}); err != nil {
			t.Fatal(err)
		}
		return tbl
	}
	var inner bin.Buffer
	if err := Put(&inner, L229, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	mk := func() *bin.Buffer {
		return wrapInvokeWithLayer(t, 229, inner.Buf)
	}
	if _, err := makeTable().AdmitExact(L228, mk(), Opts{}); !errors.Is(err, ErrProfileConflict) {
		t.Fatalf("exact conflict err = %v", err)
	}
	a, err := makeTable().AdmitDefault(L228, mk(), Opts{})
	if err != nil || a.Layer() != L229 || !a.Proof() {
		t.Fatalf("default admit layer=%v proof=%v err=%v", a.Layer(), a.Proof(), err)
	}
	a2, err := makeTable().AdmitUnprofiled(mk(), Opts{})
	if err != nil || a2.Layer() != L229 {
		t.Fatalf("unprofiled wrapped admit err=%v", err)
	}
	var plain bin.Buffer
	if err := Put(&plain, L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := makeTable().AdmitUnprofiled(&plain, Opts{}); !errors.Is(err, ErrProfileRequired) {
		t.Fatalf("plain unprofiled err = %v", err)
	}
	var unknown bin.Buffer
	unknown.PutID(0x99887766)
	if _, err := makeTable().AdmitUnprofiled(&unknown, Opts{}); !errors.Is(err, ErrUnknownRPCMethod) {
		t.Fatalf("unknown unprofiled err = %v", err)
	}
}
