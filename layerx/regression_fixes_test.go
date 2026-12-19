package layerx

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/mt"
	"github.com/gotd/td/tg"
)

func TestDigestockAndSemanticDeterminism(t *testing.T) {
	mk := func() *Table {
		tbl := NewTable()
		for _, s := range []Sym{SymMessagesAcceptURLAuth, SymHelpGetConfig} {
			if err := tbl.Add(s, func(ctx context.Context, m *Mark) (Out, error) {
				return &tg.BoolTrue{}, nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		return tbl
	}
	req := &tg.MessagesAcceptURLAuthRequest{}
	req.SetURL("tg://oauth?token=test")
	var b230, b231 bin.Buffer
	if err := Put(&b230, L230, req); err != nil {
		t.Fatal(err)
	}
	if err := Put(&b231, L231, req); err != nil {
		t.Fatal(err)
	}
	tbl := mk()
	a230, err := tbl.TakeOpt(L230, &b230, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	a231, err := tbl.TakeOpt(L231, &b231, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	p230, err := a230.Prepared()
	if err != nil {
		t.Fatal(err)
	}
	p230b, err := a230.Prepared()
	if err != nil {
		t.Fatal(err)
	}
	p231, err := a231.Prepared()
	if err != nil {
		t.Fatal(err)
	}
	if p230.Identity() != p230b.Identity() || p230.SemanticIdentity() != p230b.SemanticIdentity() {
		t.Fatal("digests are not stable across repeated Prepare")
	}
	if p230.SemanticIdentity().CanonicalDigest() != p231.SemanticIdentity().CanonicalDigest() {
		t.Fatal("same canonical request has different canonical digest across layers")
	}
	if p230.Identity().WireDigest() == p231.Identity().WireDigest() {
		t.Fatal("layer-specific request wire digest did not differ")
	}
	if p230.Call().Method() != p231.Call().Method() || p230.SemanticIdentity().Method() != p231.SemanticIdentity().Method() {
		t.Fatal("semantic identity changed across layers")
	}
	if p230.Call().Ctor() == p231.Call().Ctor() {
		t.Fatal("retagged method ctor should differ across layers")
	}
	var cfg bin.Buffer
	if err := Put(&cfg, L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	ac, err := tbl.TakeOpt(L228, &cfg, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	pc, err := ac.Prepared()
	if err != nil {
		t.Fatal(err)
	}
	if pc.SemanticIdentity().CanonicalDigest() == p230.SemanticIdentity().CanonicalDigest() {
		t.Fatal("different requests shared a canonical digest")
	}

	sem, ok := SemanticOf(SymContactsSearch)
	if !ok {
		t.Fatal("canonical semantic id missing")
	}
	for i := 0; i < 64; i++ {
		sym, ok := sem.Sym()
		if !ok || sym != SymContactsSearch {
			t.Fatalf("semantic Sym = %v ok=%v, want canonical contacts.search", sym, ok)
		}
	}
	if _, ok := SemanticOf(SymPrivAliasContactsSearch); ok {
		t.Fatal("private alias unexpectedly resolved a canonical semantic id")
	}
}

func TestUnknownAdapterFailureIncludesErrOdd(t *testing.T) {
	boom := errors.New("adapter boom")
	tbl := NewTable()
	tbl.OnUnknownMethod(func(v UnknownMethodView) (OutboundCall, bool, error) {
		return OutboundCall{}, true, boom
	})
	var body bin.Buffer
	body.PutID(0x99887766)
	if _, err := tbl.TakeOpt(L228, &body, Opts{}); !errors.Is(err, ErrOdd) || !errors.Is(err, boom) {
		t.Fatalf("adapter error = %v, want ErrOdd + boom", err)
	}
	tbl2 := NewTable()
	tbl2.OnUnknownMethod(func(v UnknownMethodView) (OutboundCall, bool, error) {
		return OutboundCall{}, false, nil
	})
	body = bin.Buffer{}
	body.PutID(0x99887766)
	if _, err := tbl2.TakeOpt(L228, &body, Opts{}); !errors.Is(err, ErrOdd) {
		t.Fatalf("unhandled adapter err = %v, want ErrOdd", err)
	}
}

func TestFieldPreflightBytesLengthAndAbsent(t *testing.T) {
	tbl := NewTable()
	if err := tbl.Add(SymAuthSendCode, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.BoolTrue{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	phoneID, ok := FieldIDOf(SymAuthSendCode, "phone_number")
	if !ok {
		t.Fatal("phone_number field id missing")
	}
	var got FieldView
	if err := tbl.OnFieldPreflight(phoneID, func(v FieldView) error {
		got = v
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var body bin.Buffer
	if err := Put(&body, L228, &tg.AuthSendCodeRequest{PhoneNumber: "12345", APIID: 1, APIHash: "h"}); err != nil {
		t.Fatal(err)
	}
	if _, err := tbl.TakeOpt(L228, &body, Opts{}); err != nil {
		t.Fatal(err)
	}
	n, ok := got.BytesLength()
	if !got.Present() || !ok || n != 5 {
		t.Fatalf("phone field view = %+v len=%d ok=%v", got, n, ok)
	}

	tbl2 := NewTable()
	if err := tbl2.Add(SymMessagesAcceptURLAuth, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.BoolTrue{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	urlID, ok := FieldIDOf(SymMessagesAcceptURLAuth, "url")
	if !ok {
		t.Fatal("url field id missing")
	}
	absentCalled := false
	if err := tbl2.OnFieldPreflight(urlID, func(v FieldView) error {
		absentCalled = true
		if v.Present() {
			t.Fatalf("optional url reported present: %+v", v)
		}
		if _, ok := v.BytesLength(); ok {
			t.Fatal("absent optional bytes length reported ok")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var req bin.Buffer
	if err := Put(&req, L228, &tg.MessagesAcceptURLAuthRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := tbl2.TakeOpt(L228, &req, Opts{}); err != nil {
		t.Fatal(err)
	}
	if !absentCalled {
		t.Fatal("field preflight callback did not observe absent optional field")
	}
}

func initConnectionWireForTest(t *testing.T, proxy *tg.InputClientProxy, inner []byte) []byte {
	t.Helper()
	var b bin.Buffer
	b.PutID(tg.InitConnectionRequestTypeID)
	if proxy != nil {
		b.PutUint32(1) // proxy:flags.0
	} else {
		b.PutUint32(0)
	}
	b.PutInt(17349)
	for _, s := range []string{"dev", "sys", "app", "en", "android", "en"} {
		b.PutString(s)
	}
	if proxy != nil {
		if err := Put(&b, L228, proxy); err != nil {
			t.Fatal(err)
		}
	}
	b.Buf = append(b.Buf, inner...)
	return b.Buf
}

func TestWrapperVectorAndNestedObjectClone(t *testing.T) {
	var inner bin.Buffer
	if err := Put(&inner, L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	// invokeAfterMsgs vector field msg_ids.
	var vecWrap bin.Buffer
	vecWrap.PutID(tg.InvokeAfterMsgsRequestTypeID)
	vecWrap.PutVectorHeader(2)
	vecWrap.PutLong(11)
	vecWrap.PutLong(22)
	vecWrap.Buf = append(vecWrap.Buf, inner.Buf...)
	tbl := newTable(t, SymHelpGetConfig)
	a, err := tbl.TakeOpt(L228, &vecWrap, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	w := a.Wraps()[0]
	v, present, ok, err := w.Value("msg_ids")
	if err != nil || !present || !ok {
		t.Fatalf("msg_ids present=%v ok=%v err=%v", present, ok, err)
	}
	ids, ok := v.([]int64)
	if !ok || len(ids) != 2 || ids[0] != 11 || ids[1] != 22 {
		t.Fatalf("msg_ids = %#v", v)
	}
	ids[0] = 999
	v2, _, _, _ := w.Value("msg_ids")
	if ids2, ok := v2.([]int64); !ok || ids2[0] != 11 {
		t.Fatalf("wrapper vector was not cloned: %#v", v2)
	}

	// initConnection nested object proxy clone.
	var inner2 bin.Buffer
	if err := Put(&inner2, L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	initWire := initConnectionWireForTest(t, &tg.InputClientProxy{Address: "127.0.0.1", Port: 8080}, inner2.Buf)
	b := bin.Buffer{Buf: initWire}
	a2, err := tbl.TakeOpt(L228, &b, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	w2 := a2.Wraps()[0]
	pv, present, ok, err := w2.Value("proxy")
	if err != nil || !present || !ok {
		t.Fatalf("proxy present=%v ok=%v err=%v", present, ok, err)
	}
	proxy, ok := pv.(*tg.InputClientProxy)
	if !ok || proxy.Address != "127.0.0.1" || proxy.Port != 8080 {
		t.Fatalf("proxy = %#v", pv)
	}
	proxy.Address = "mutated"
	pv2, _, _, _ := w2.Value("proxy")
	if proxy2, ok := pv2.(*tg.InputClientProxy); !ok || proxy2.Address != "127.0.0.1" {
		t.Fatalf("wrapper object was not cloned: %#v", pv2)
	}
}

func TestRollbackPutVecPutResVecFrozen(t *testing.T) {
	var out bin.Buffer
	out.Buf = []byte{9, 9}
	before := append([]byte(nil), out.Buf...)
	if err := PutVec(&out, L228, []bin.Object{&tg.HelpGetConfigRequest{}, &tg.ChannelsToggleForumRequest{}}); err == nil {
		t.Fatal("expected PutVec failure for nil channel")
	}
	if !bytes.Equal(out.Buf, before) {
		t.Fatalf("PutVec rollback failed: %x", out.Buf)
	}

	tbl := NewTable()
	if err := tbl.Add(SymUsersGetUsers, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.BoolTrue{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	var body bin.Buffer
	if err := Put(&body, L228, &tg.UsersGetUsersRequest{}); err != nil {
		t.Fatal(err)
	}
	a, err := tbl.TakeOpt(L228, &body, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	out = bin.Buffer{Buf: []byte{8, 8}}
	before = append([]byte(nil), out.Buf...)
	if err := a.Mark().PutResVec(&out, []bin.Object{&tg.ChatEmpty{ID: 1}}); !errors.Is(err, ErrMismatch) {
		t.Fatalf("PutResVec wrong element err = %v, want ErrMismatch", err)
	}
	if !bytes.Equal(out.Buf, before) {
		t.Fatalf("PutResVec rollback failed: %x", out.Buf)
	}
	if err := (*Mark)(nil).PutResVec(&out, nil); !errors.Is(err, ErrNil) {
		t.Fatalf("nil Mark PutResVec err = %v, want ErrNil", err)
	}

	f, err := Freeze(&tg.BotVerification{
		BotID: 1,
		Icon:  2,
		Description: tg.TextWithEntities{
			Text:     "rich",
			Entities: []tg.MessageEntityClass{&tg.MessageEntityBold{Length: 4}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	out = bin.Buffer{Buf: []byte{7}}
	before = append([]byte(nil), out.Buf...)
	if err := f.Write(&out, L228); err == nil {
		t.Fatal("expected Frozen.Write failure for rich verification at L228")
	}
	if !bytes.Equal(out.Buf, before) {
		t.Fatalf("Frozen.Write rollback failed: %x", out.Buf)
	}
}

func TestPageBlockVectorMultipleLayers(t *testing.T) {
	blocks := []tg.PageBlockClass{
		&tg.PageBlockUnsupported{},
		&tg.PageBlockDivider{},
		&tg.PageBlockTitle{Text: &tg.TextEmpty{}},
	}
	for _, l := range Layers() {
		var wire bin.Buffer
		if err := EncodePageBlockVector(l, blocks, &wire, Lim{}); err != nil {
			t.Fatalf("layer %d encode: %v", l, err)
		}
		in := bin.Buffer{Buf: append([]byte(nil), wire.Buf...)}
		got, err := DecodePageBlockVector(l, &in, Lim{})
		if err != nil {
			t.Fatalf("layer %d decode: %v", l, err)
		}
		if len(got) != len(blocks) || len(in.Buf) != 0 {
			t.Fatalf("layer %d got %d blocks, left %d bytes", l, len(got), len(in.Buf))
		}
	}
}

func gzipPackedWire(t *testing.T, raw []byte) []byte {
	t.Helper()
	var z bytes.Buffer
	zw := gzip.NewWriter(&z)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	var w bin.Buffer
	if err := (&mt.GzipPacked{PackedData: z.Bytes()}).Encode(&w); err != nil {
		t.Fatal(err)
	}
	return append([]byte(nil), w.Buf...)
}

func decodeGzipWire(t *testing.T, wire []byte) []byte {
	t.Helper()
	var in bin.Buffer
	in.Buf = append([]byte(nil), wire...)
	var gp mt.GzipPacked
	if err := gp.Decode(&in); err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(gp.PackedData))
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	var out bytes.Buffer
	if _, err := out.ReadFrom(zr); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestGZIPNestedAndErrorCleanup(t *testing.T) {
	var inner bin.Buffer
	if err := Put(&inner, L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	w1 := gzipPackedWire(t, inner.Buf)
	w2 := gzipPackedWire(t, w1)
	tbl := NewTable()
	if err := tbl.Add(SymHelpGetConfig, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.Config{Date: 1, Expires: 2}, nil
	}); err != nil {
		t.Fatal(err)
	}
	expanded := 0
	released := 0
	var order []int
	body := bin.Buffer{Buf: append([]byte(nil), w2...)}
	a, err := tbl.TakeOpt(L228, &body, Opts{ExpandGZIP: func(wire []byte, max int) ([]byte, func(), error) {
		expanded++
		id := expanded
		raw := decodeGzipWire(t, wire)
		return raw, func() {
			released++
			order = append(order, id)
		}, nil
	}})
	if err != nil {
		t.Fatalf("nested gzip expand: %v", err)
	}
	if a.Layer() != L228 || expanded != 2 || released != 2 {
		t.Fatalf("layer=%d expanded=%d released=%d", a.Layer(), expanded, released)
	}
	if len(order) != 2 || order[0] != 2 || order[1] != 1 {
		t.Fatalf("release order = %v, want reverse [2 1]", order)
	}

	boom := errors.New("unzip failed")
	released = 0
	bad := bin.Buffer{Buf: append([]byte(nil), w1...)}
	if _, err := tbl.TakeOpt(L228, &bad, Opts{ExpandGZIP: func(wire []byte, max int) ([]byte, func(), error) {
		return nil, func() { released++ }, boom
	}}); !errors.Is(err, boom) {
		t.Fatalf("gzip error = %v, want boom", err)
	}
	if released != 1 {
		t.Fatalf("gzip error release count = %d, want 1", released)
	}
}

func TestPrivateTrailingOversizedAndDeepLimits(t *testing.T) {
	rawObj := &PrivGetStatsURL{Dark: true, Peer: &tg.InputPeerSelf{}, Params: "p"}
	var wire bin.Buffer
	if err := Put(&wire, L228, rawObj); err != nil {
		t.Fatal(err)
	}
	good := append([]byte(nil), wire.Buf...)
	tbl := NewTable()
	if err := tbl.Add(SymPrivGetStatsURL, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.BoolTrue{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	trailing := append(append([]byte(nil), good...), 0, 0, 0, 0)
	tb := bin.Buffer{Buf: trailing}
	if _, err := tbl.TakeOpt(L228, &tb, Opts{}); !errors.Is(err, ErrLimit) {
		t.Fatalf("private trailing err = %v, want ErrLimit", err)
	}
	big := bin.Buffer{Buf: append([]byte(nil), good...)}
	if _, err := tbl.TakeOpt(L228, &big, Opts{Lim: Lim{Bytes: 4}}); !errors.Is(err, ErrLimit) {
		t.Fatalf("private oversized err = %v, want ErrLimit", err)
	}

	// Deep private result object rejected by the depth budget.
	webView := &PrivWebViewResult{
		Result: &tg.BotInlineResult{
			ID:          "1",
			Type:        "t",
			SendMessage: &tg.BotInlineMessageText{Message: "x"},
		},
		Users: []tg.UserClass{&tg.UserEmpty{ID: 2}},
	}
	var deepWire bin.Buffer
	if err := Put(&deepWire, L228, webView); err != nil {
		t.Fatal(err)
	}
	deepTbl := NewTable()
	if err := deepTbl.Add(SymPrivWebViewResult, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.BoolTrue{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	db := bin.Buffer{Buf: append([]byte(nil), deepWire.Buf...)}
	if _, err := deepTbl.TakeOpt(L228, &db, Opts{Lim: Lim{Depth: 1}}); !errors.Is(err, ErrLimit) {
		t.Fatalf("private deep err = %v, want ErrLimit", err)
	}
}

func TestCanonicalMappingFailureAndClaimShare(t *testing.T) {
	// Mapping failure for a mismatched private object.
	bad := &Taken{m: &Mark{
		layer:  L228,
		sym:    SymPrivAliasContactsSearch,
		client: ClientDrKLOAndroid,
		obj:    &PrivGetStatsURL{Dark: true, Peer: &tg.InputPeerSelf{}, Params: "p"},
	}}
	if ca, ok, err := bad.Canonical(); err == nil || ok || ca != nil {
		t.Fatalf("mismatched canonical view ok=%v err=%v", ok, err)
	}

	// Original and canonical views share one claim lease.
	tbl := NewTable()
	if err := tbl.Add(SymContactsSearch, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.ContactsFound{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	raw := privateContactsSearchWire(t)
	body := bin.Buffer{Buf: raw}
	a, err := tbl.TakeOpt(L228, &body, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	ca, ok, err := a.Canonical()
	if err != nil || !ok {
		t.Fatalf("canonical view ok=%v err=%v", ok, err)
	}
	if _, err := tbl.Dispatch(context.Background(), a); err != nil {
		t.Fatalf("first dispatch: %v", err)
	}
	if _, err := tbl.Dispatch(context.Background(), ca); !errors.Is(err, ErrStale) {
		t.Fatalf("second dispatch via canonical view err = %v, want ErrStale", err)
	}
}

func TestDirectPrivateInvocationAndFieldPreflight(t *testing.T) {
	// Client-only private constructors cannot register InvocationHandler.
	tbl := NewTable()
	if err := tbl.AddInvocation(SymPrivGetStatsURL, func(ctx context.Context, inv *Invocation) (any, error) {
		return &tg.BoolTrue{}, nil
	}); !errors.Is(err, ErrNoPlan) {
		t.Fatalf("client-only AddInvocation err = %v, want ErrNoPlan", err)
	}

	// Canonicalizable private alias receives a canonical request object.
	var seen *tg.ContactsSearchRequest
	if err := tbl.AddInvocation(SymPrivAliasContactsSearch, func(ctx context.Context, inv *Invocation) (any, error) {
		req, ok := inv.Request().(*tg.ContactsSearchRequest)
		if !ok {
			return nil, ErrMismatch
		}
		seen = req
		if inv.Client() != ClientDrKLOAndroid || inv.Sym() != SymContactsSearch {
			return nil, ErrMismatch
		}
		return &tg.ContactsFound{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	raw := privateContactsSearchWire(t)
	body := bin.Buffer{Buf: raw}
	a, err := tbl.TakeOpt(L228, &body, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tbl.Dispatch(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if seen == nil || seen.Q != "hello" || seen.Limit != 7 {
		t.Fatalf("canonical private request = %#v", seen)
	}

	// Field preflight runs against adapted private requests too.
	ftbl := NewTable()
	if err := ftbl.Add(SymContactsSearch, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.ContactsFound{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	qID, ok := FieldIDOf(SymContactsSearch, "q")
	if !ok {
		t.Fatal("q field id missing")
	}
	observed := false
	if err := ftbl.OnFieldPreflight(qID, func(v FieldView) error {
		if n, ok := v.BytesLength(); ok && n == 5 && v.Present() {
			observed = true
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	pbody := bin.Buffer{Buf: append([]byte(nil), raw...)}
	if _, err := ftbl.TakeOpt(L228, &pbody, Opts{}); err != nil {
		t.Fatal(err)
	}
	if !observed {
		t.Fatal("private canonical field preflight did not observe q")
	}
}

func TestWrapperAsyncNextRejected(t *testing.T) {
	var inner bin.Buffer
	if err := Put(&inner, L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	wire := initConnectionWireForTest(t, nil, inner.Buf)
	tbl := NewTable()
	release := make(chan struct{})
	done := make(chan struct{})
	if err := tbl.AddInvocation(SymHelpGetConfig, func(ctx context.Context, inv *Invocation) (any, error) {
		<-release
		return &tg.Config{Date: 1, Expires: 2}, nil
	}); err != nil {
		t.Fatal(err)
	}
	tbl.OnWrappers(func(ctx context.Context, a *Taken, next Next) error {
		go func() {
			defer close(done)
			_ = next(ctx)
		}()
		return nil
	})
	b := bin.Buffer{Buf: append([]byte(nil), wire...)}
	a, err := tbl.TakeOpt(L228, &b, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	res, err := tbl.Dispatch(context.Background(), a)
	if err == nil || res != nil {
		close(release)
		<-done
		t.Fatalf("async next Dispatch res=%v err=%v, want error", res, err)
	}
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("async next goroutine did not finish")
	}
}

func TestPrivateFrozenHandWrittenRoundTrip(t *testing.T) {
	v := &PrivGetStatsURL{Dark: true, Peer: &tg.InputPeerSelf{}, Params: "p"}
	f, err := Freeze(v)
	if err != nil {
		t.Fatal(err)
	}
	var got, want bin.Buffer
	if err := f.Write(&got, L228); err != nil {
		t.Fatalf("frozen private write: %v", err)
	}
	if err := Put(&want, L228, v); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Buf, want.Buf) {
		t.Fatalf("frozen private bytes\n got %x\nwant %x", got.Buf, want.Buf)
	}
	corrupt := *f
	corrupt.body = append(append([]byte(nil), f.body...), 0, 0, 0, 0)
	var out bin.Buffer
	out.Buf = []byte{1, 2}
	before := append([]byte(nil), out.Buf...)
	if err := corrupt.Write(&out, L228); !errors.Is(err, ErrStale) {
		t.Fatalf("corrupt frozen write err = %v, want ErrStale", err)
	}
	if !bytes.Equal(out.Buf, before) {
		t.Fatalf("corrupt frozen write changed output: %x", out.Buf)
	}
}

func TestWrapsSliceIsCopied(t *testing.T) {
	var inner bin.Buffer
	if err := Put(&inner, L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	wire := wrapInvokeWithLayer(t, 228, inner.Buf)
	tbl := NewTable()
	var inv *Invocation
	done := make(chan struct{})
	if err := tbl.AddInvocation(SymHelpGetConfig, func(ctx context.Context, i *Invocation) (any, error) {
		inv = i
		w := i.Wraps()
		if len(w) != 1 {
			return nil, ErrMismatch
		}
		w[0].Sym = SymInvokeAfterMsg
		close(done)
		return &tg.Config{Date: 1, Expires: 2}, nil
	}); err != nil {
		t.Fatal(err)
	}
	body := bin.Buffer{Buf: append([]byte(nil), wire.Buf...)}
	a, err := tbl.TakeOpt(L228, &body, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tbl.Dispatch(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	<-done
	if inv.Wraps()[0].Sym != SymInvokeWithLayer || a.Wraps()[0].Sym != SymInvokeWithLayer {
		t.Fatal("mutating Invocation.Wraps slice affected admission metadata")
	}
}

func TestWrapperOnWrapHookAndEmptyOddChain(t *testing.T) {
	var inner bin.Buffer
	if err := Put(&inner, L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	wire := wrapInvokeWithLayer(t, 228, inner.Buf)
	tbl := newTable(t, SymHelpGetConfig)
	calls := 0
	tbl.OnWrap(func(Wrap) { calls++ })
	body := bin.Buffer{Buf: append([]byte(nil), wire.Buf...)}
	if _, err := tbl.TakeOpt(L228, &body, Opts{}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("OnWrap calls = %d, want 1", calls)
	}

	var oddTbl = NewTable()
	var got OddView
	oddTbl.OnOdd(func(v OddView) { got = v })
	var unknown bin.Buffer
	unknown.PutID(0x99887766)
	if _, err := oddTbl.TakeOpt(L228, &unknown, Opts{}); !errors.Is(err, ErrOdd) {
		t.Fatalf("unknown err = %v, want ErrOdd", err)
	}
	if got.WrapperCount() != 0 || len(got.Wraps) != 0 {
		t.Fatalf("plain unknown wrapper chain count=%d", got.WrapperCount())
	}
	if _, ok := got.Wrap(0); ok {
		t.Fatal("Wrap(0) on empty chain reported ok")
	}
}

func TestWrappedLayerTruncationRejected(t *testing.T) {
	var inner bin.Buffer
	if err := Put(&inner, L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	var bad bin.Buffer
	bad.PutID(tg.InvokeWithLayerRequestTypeID)
	bad.PutUint32(65764) // truncates to 228 as uint16 if unchecked
	bad.Buf = append(bad.Buf, inner.Buf...)
	tbl := newTable(t, SymHelpGetConfig)
	if _, err := tbl.TakeOpt(L228, &bad, Opts{}); !errors.Is(err, ErrLayer) {
		t.Fatalf("truncated wrapper layer err = %v, want ErrLayer", err)
	}
}

func TestDispatchAsyncConsumerNoResultLeak(t *testing.T) {
	// Ensure a consumer that never calls next still fails cleanly.
	var inner bin.Buffer
	if err := Put(&inner, L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	wire := initConnectionWireForTest(t, nil, inner.Buf)
	tbl := NewTable()
	if err := tbl.AddInvocation(SymHelpGetConfig, func(ctx context.Context, inv *Invocation) (any, error) {
		return &tg.Config{Date: 1, Expires: 2}, nil
	}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	tbl.OnWrappers(func(ctx context.Context, a *Taken, next Next) error {
		wg.Done()
		return nil
	})
	body := bin.Buffer{Buf: append([]byte(nil), wire...)}
	a, err := tbl.TakeOpt(L228, &body, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := tbl.Dispatch(context.Background(), a); err == nil || res != nil {
		t.Fatalf("no-next consumer res=%v err=%v", res, err)
	}
	wg.Wait()
}

func TestCloneWrapValueBytes(t *testing.T) {
	raw := []byte{1, 2, 3}
	cloned, err := cloneWrapValue(raw)
	if err != nil {
		t.Fatal(err)
	}
	b, ok := cloned.([]byte)
	if !ok {
		t.Fatalf("clone type = %T", cloned)
	}
	b[0] = 9
	if raw[0] != 1 {
		t.Fatal("cloneWrapValue did not isolate []byte")
	}
}

func TestLayer228LegacyKeyboardButtonStandaloneAndScan(t *testing.T) {
	btn := &tg.KeyboardButton{Text: "phone", Type: &tg.ButtonTypeRequestPhone{}}
	var wire bin.Buffer
	if err := Put(&wire, L228, btn); err != nil {
		t.Fatalf("put standalone L228 keyboard button: %v", err)
	}
	if id := uint32(wire.Buf[0]) | uint32(wire.Buf[1])<<8 | uint32(wire.Buf[2])<<16 | uint32(wire.Buf[3])<<24; id != ctor228KeyboardButtonRequestPhone {
		t.Fatalf("L228 request-phone ctor = %08x, want %08x", id, ctor228KeyboardButtonRequestPhone)
	}
	dec, err := Get(&bin.Buffer{Buf: append([]byte(nil), wire.Buf...)}, L228)
	if err != nil {
		t.Fatalf("get standalone L228 keyboard button: %v", err)
	}
	got, ok := dec.(*tg.KeyboardButton)
	if !ok {
		t.Fatalf("decoded %T, want *tg.KeyboardButton", dec)
	}
	if got.Text != "phone" {
		t.Fatalf("decoded text = %q", got.Text)
	}
	if _, ok := got.Type.(*tg.ButtonTypeRequestPhone); !ok {
		t.Fatalf("decoded type = %T", got.Type)
	}
	if err := Check(&bin.Buffer{Buf: append([]byte(nil), wire.Buf...)}, L228, Lim{}); err != nil {
		t.Fatalf("check standalone L228 keyboard button: %v", err)
	}
	// Poll carries its quiz bool before text and must round-trip standalone.
	poll := &tg.KeyboardButton{Text: "poll", Type: &tg.ButtonTypeRequestPoll{Quiz: true}}
	poll.Type.(*tg.ButtonTypeRequestPoll).SetQuiz(true)
	var pollWire bin.Buffer
	if err := Put(&pollWire, L228, poll); err != nil {
		t.Fatalf("put poll button: %v", err)
	}
	pdec, err := Get(&bin.Buffer{Buf: append([]byte(nil), pollWire.Buf...)}, L228)
	if err != nil {
		t.Fatalf("get poll button: %v", err)
	}
	pgot, ok := pdec.(*tg.KeyboardButton)
	if !ok {
		t.Fatalf("poll decoded %T", pdec)
	}
	pbt, ok := pgot.Type.(*tg.ButtonTypeRequestPoll)
	if !ok || !pbt.Quiz || !pbt.Flags.Has(0) {
		t.Fatalf("poll decoded type = %#v", pgot.Type)
	}
	// The structured preflight path (checkKnownSym) must accept the legacy
	// constructor instead of returning ErrNoPlan before the handler lookup.
	tbl := NewTable()
	raw := append([]byte(nil), wire.Buf...)
	if _, err := tbl.TakeOpt(L228, &bin.Buffer{Buf: raw}, Opts{}); !errors.Is(err, ErrOdd) {
		t.Fatalf("TakeOpt on legacy keyboard button err = %v, want ErrOdd after successful scan", err)
	}
}

func TestLayer228ReplyKeyboardScanAndTake(t *testing.T) {
	markup := &tg.ReplyKeyboardMarkup{
		Resize: true,
		Rows: []tg.KeyboardButtonRow{{Buttons: []tg.KeyboardButton{{
			Text: "phone",
			Type: &tg.ButtonTypeRequestPhone{},
		}}}},
	}
	var wire bin.Buffer
	if err := Put(&wire, L228, markup); err != nil {
		t.Fatalf("put markup: %v", err)
	}
	if err := Check(&bin.Buffer{Buf: append([]byte(nil), wire.Buf...)}, L228, Lim{}); err != nil {
		t.Fatalf("check markup: %v", err)
	}
	tbl := NewTable()
	if _, err := tbl.TakeOpt(L228, &bin.Buffer{Buf: append([]byte(nil), wire.Buf...)}, Opts{}); !errors.Is(err, ErrOdd) {
		t.Fatalf("TakeOpt markup err = %v, want ErrOdd (scan must pass)", err)
	}
}

func TestPasskeyFirebaseCheckAndReject(t *testing.T) {
	id, ok := Ctor(L228, SymAuthFinishPasskeyLogin)
	if !ok {
		t.Fatal("no auth.finishPasskeyLogin")
	}
	var raw bin.Buffer
	raw.PutID(id)
	raw.PutUint32(0) // flags: no optional fields
	raw.PutID(0x5b1ccb28)
	raw.PutString("pnv-token")
	if err := Check(&bin.Buffer{Buf: append([]byte(nil), raw.Buf...)}, L228, Lim{}); err != nil {
		t.Fatalf("check firebase passkey wire: %v", err)
	}
	tbl := NewTable()
	if err := tbl.Add(SymAuthFinishPasskeyLogin, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.AuthAuthorization{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tbl.TakeOpt(L228, &bin.Buffer{Buf: append([]byte(nil), raw.Buf...)}, Opts{}); err == nil {
		t.Fatal("firebase passkey credential must be rejected (cannot materialize canonical type)")
	}
}

func TestAdmitExactAndRawLimitsAndUnprofiledGZIP(t *testing.T) {
	var inner bin.Buffer
	if err := Put(&inner, L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	tbl := NewTable()
	preflightCalls := 0
	wrapCalls := 0
	tbl.OnAdmissionPreflight(func(AdmissionView) error { preflightCalls++; return nil })
	tbl.OnWrap(func(Wrap) { wrapCalls++ })
	// A conflicting nested invokeWithLayer must fail before callbacks/decoding.
	conflict := wrapInvokeWithLayer(t, 229, inner.Buf)
	if _, err := tbl.AdmitExact(L228, conflict, Opts{}); !errors.Is(err, ErrProfileConflict) {
		t.Fatalf("AdmitExact conflict err = %v, want ErrProfileConflict", err)
	}
	if preflightCalls != 0 || wrapCalls != 0 {
		t.Fatalf("AdmitExact conflict ran side effects: preflight=%d wrap=%d", preflightCalls, wrapCalls)
	}
	if err := tbl.Add(SymHelpGetConfig, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.Config{Date: 1, Expires: 2}, nil
	}); err != nil {
		t.Fatal(err)
	}
	// Raw wire length is bounded before wrapper parsing: the wrapped request
	// is larger than the terminal body, so an 8-byte budget must reject.
	wrapped := wrapInvokeWithLayer(t, 228, inner.Buf)
	if len(wrapped.Buf) <= 8 {
		t.Fatalf("unexpected short wrapped fixture: %d", len(wrapped.Buf))
	}
	if _, err := tbl.TakeOpt(L228, &bin.Buffer{Buf: append([]byte(nil), wrapped.Buf...)}, Opts{Lim: Lim{Bytes: 8}}); !errors.Is(err, ErrLimit) {
		t.Fatalf("raw wire limit err = %v, want ErrLimit", err)
	}

	// AdmitUnprofiled expands gzip once and releases once.
	gz := gzipPackedWire(t, wrapped.Buf)
	expanded, released := 0, 0
	a, err := tbl.AdmitUnprofiled(&bin.Buffer{Buf: append([]byte(nil), gz...)}, Opts{ExpandGZIP: func(wire []byte, max int) ([]byte, func(), error) {
		expanded++
		return decodeGzipWire(t, wire), func() { released++ }, nil
	}})
	if err != nil {
		t.Fatalf("AdmitUnprofiled gzip: %v", err)
	}
	if a.Layer() != L228 || expanded != 1 || released != 1 {
		t.Fatalf("AdmitUnprofiled gzip layer=%d expanded=%d released=%d", a.Layer(), expanded, released)
	}
}

func TestFrozenCanonicalTrailingAndNil(t *testing.T) {
	typedNil := (*tg.User)(nil)
	if _, err := Freeze(typedNil); !errors.Is(err, ErrNil) {
		t.Fatalf("Freeze typed-nil err = %v, want ErrNil", err)
	}
	f, err := Freeze(&tg.User{ID: 9, FirstName: "cat"})
	if err != nil {
		t.Fatal(err)
	}
	corrupt := *f
	corrupt.body = append(append([]byte(nil), f.body...), 0, 0, 0, 0)
	out := bin.Buffer{Buf: []byte{1, 2}}
	before := append([]byte(nil), out.Buf...)
	if err := corrupt.Write(&out, L228); !errors.Is(err, ErrStale) {
		t.Fatalf("canonical frozen trailing write err = %v, want ErrStale", err)
	}
	if !bytes.Equal(out.Buf, before) {
		t.Fatalf("canonical frozen trailing write changed output: %x", out.Buf)
	}
	var nilF *Frozen
	if nilF.Sym() != 0 {
		t.Fatalf("nil Frozen.Sym = %d", nilF.Sym())
	}
	if err := nilF.Write(&out, L228); !errors.Is(err, ErrNil) {
		t.Fatalf("nil Frozen.Write err = %v, want ErrNil", err)
	}
}

func TestCheckResultBuiltinsAndInvalidCall(t *testing.T) {
	tbl := NewTable()
	if err := tbl.Add(SymUsersGetUsers, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.ContactsFound{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	var body bin.Buffer
	if err := Put(&body, L228, &tg.UsersGetUsersRequest{}); err != nil {
		t.Fatal(err)
	}
	a, err := tbl.TakeOpt(L228, &body, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	call := a.Mark().Call()
	if err := call.CheckResult(Vector[tg.UserClass]{&tg.User{ID: 1}}); err != nil {
		t.Fatalf("valid Vector CheckResult: %v", err)
	}
	if err := call.CheckResult(Vector[tg.UserClass]{&tg.Config{}}); !errors.Is(err, ErrMismatch) {
		t.Fatalf("wrong element CheckResult err = %v, want ErrMismatch", err)
	}
	if err := call.CheckResult(Vector[tg.UserClass]{typedNilUser()}); !errors.Is(err, ErrNil) {
		t.Fatalf("typed-nil element CheckResult err = %v, want ErrNil", err)
	}
	if err := call.CheckResult(&tg.User{ID: 1}); !errors.Is(err, ErrMismatch) {
		t.Fatalf("bare object for vector CheckResult err = %v, want ErrMismatch", err)
	}
	if err := call.CheckResult(PrimVector[int]{1}); !errors.Is(err, ErrMismatch) {
		t.Fatalf("PrimVector for boxed vector CheckResult err = %v, want ErrMismatch", err)
	}
	// A vector primitive call validates element type and values.
	var primCall Call
	if err := tbl.Add(SymContactsGetContactIDs, func(ctx context.Context, m *Mark) (Out, error) {
		return &tg.ContactsFound{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	var pbody bin.Buffer
	if err := Put(&pbody, L228, &tg.ContactsGetContactIDsRequest{}); err != nil {
		t.Fatal(err)
	}
	pa, err := tbl.TakeOpt(L228, &pbody, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	primCall = pa.Mark().Call()
	if err := primCall.CheckResult(PrimVector[int]{1, 2}); err != nil {
		t.Fatalf("valid PrimVector CheckResult: %v", err)
	}
	if err := primCall.CheckResult(PrimVector[string]{"x"}); !errors.Is(err, ErrMismatch) {
		t.Fatalf("wrong PrimVector type err = %v, want ErrMismatch", err)
	}
	if err := (Call{layer: L228}).CheckResult(&tg.User{ID: 1}); !errors.Is(err, ErrNoPlan) {
		t.Fatalf("zero-sym Call CheckResult err = %v, want ErrNoPlan", err)
	}
	_ = primCall
}

func typedNilUser() tg.UserClass {
	var u *tg.User
	return u
}

func TestPrimitiveNormalizationNamedAndWide(t *testing.T) {
	type namedInt int
	type namedString string
	if err := checkPrimValue(PrimitiveInt, namedInt(7)); err != nil {
		t.Fatalf("named int: %v", err)
	}
	if err := checkPrimValue(PrimitiveString, namedString("x")); err != nil {
		t.Fatalf("named string: %v", err)
	}
	if err := checkPrimValue(PrimitiveInt, int64(1)); !errors.Is(err, ErrMismatch) {
		t.Fatalf("int64 as int err = %v, want ErrMismatch", err)
	}
	if err := checkPrimValue(PrimitiveLong, int32(1)); !errors.Is(err, ErrMismatch) {
		t.Fatalf("int32 as long err = %v, want ErrMismatch", err)
	}
	var b bin.Buffer
	i128 := bin.Int128{1: 2}
	if err := encodePrimValue(&b, PrimitiveInt128, i128); err != nil {
		t.Fatalf("encode int128: %v", err)
	}
	if len(b.Buf) != 16 {
		t.Fatalf("int128 encoded length = %d", len(b.Buf))
	}
	b.Reset()
	i256 := bin.Int256{31: 3}
	if err := encodePrimValue(&b, PrimitiveInt256, i256); err != nil {
		t.Fatalf("encode int256: %v", err)
	}
	if len(b.Buf) != 32 {
		t.Fatalf("int256 encoded length = %d", len(b.Buf))
	}
}

func TestInlineMarkupScanVectorLimit(t *testing.T) {
	for _, l := range []Layer{L228, L229} {
		markup := &tg.ReplyInlineMarkup{
			Rows: []tg.KeyboardInlineButtonRow{{
				Buttons: []tg.KeyboardInlineButton{
					{Text: "a", Type: &tg.InlineButtonTypeURL{URL: "https://a"}},
					{Text: "b", Type: &tg.InlineButtonTypeURL{URL: "https://b"}},
				},
			}},
		}
		var wire bin.Buffer
		if err := Put(&wire, l, markup); err != nil {
			t.Fatalf("layer %d put inline markup: %v", l, err)
		}
		if err := Check(&bin.Buffer{Buf: append([]byte(nil), wire.Buf...)}, l, Lim{}); err != nil {
			t.Fatalf("layer %d check inline markup: %v", l, err)
		}
		if err := Check(&bin.Buffer{Buf: append([]byte(nil), wire.Buf...)}, l, Lim{Vec: 1, Agg: 1 << 10, Depth: 8, Bytes: 1 << 20}); !errors.Is(err, ErrLimit) {
			t.Fatalf("layer %d inline markup vec limit err = %v, want ErrLimit", l, err)
		}
	}
}
