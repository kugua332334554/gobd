package layerx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

type testResultEncoder struct {
	write []byte
	err   error
}

func (e testResultEncoder) EncodeResult(call Call, out *bin.Buffer) error {
	out.Put(e.write)
	return e.err
}

func TestDispatchInvocationAndLegacyServe(t *testing.T) {
	ctx := context.Background()
	tbl := NewTable()
	var got *Invocation
	if err := tbl.AddInvocation(SymHelpGetConfig, func(ctx context.Context, inv *Invocation) (any, error) {
		got = inv
		if _, ok := inv.Request().(*tg.HelpGetConfigRequest); !ok {
			return nil, fmt.Errorf("unexpected request %T", inv.Request())
		}
		return &tg.Config{Date: 11, Expires: 22}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := tbl.Add(SymHelpGetConfig, func(ctx context.Context, m *Mark) (Out, error) {
		return nil, errors.New("duplicate handler must not be installed")
	}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("mixed Add conflict err = %v, want ErrDuplicate", err)
	}
	if err := tbl.AddInvocation(SymHelpGetConfig, func(ctx context.Context, inv *Invocation) (any, error) {
		return nil, nil
	}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate AddInvocation err = %v, want ErrDuplicate", err)
	}
	var body bin.Buffer
	if err := Put(&body, L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	a, err := tbl.TakeOpt(L228, &body, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := tbl.Dispatch(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("invocation handler not called")
	}
	if got.Layer() != L228 || got.Client() != ClientOfficial || got.Sym() != SymHelpGetConfig || got.Ctor() == 0 {
		t.Fatalf("invocation metadata = layer=%d client=%q sym=%d ctor=%#x", got.Layer(), got.Client(), got.Sym(), got.Ctor())
	}
	if len(got.Wraps()) != 0 {
		t.Fatalf("plain request wraps = %d", len(got.Wraps()))
	}
	if _, ok := got.Wrap(0); ok {
		t.Fatal("out-of-range Wrap reported ok")
	}
	prepared := r.Prepared()
	if prepared.Call().Sym() != SymHelpGetConfig {
		t.Fatalf("result call sym = %d", prepared.Call().Sym())
	}
	if _, err := got.Prepare(); err != nil {
		t.Fatalf("Invocation.Prepare: %v", err)
	}
	var out bin.Buffer
	if err := r.Encode(&out); err != nil {
		t.Fatal(err)
	}
	var want bin.Buffer
	if err := Put(&want, L228, &tg.Config{Date: 11, Expires: 22}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Buf, want.Buf) {
		t.Fatalf("result bytes = %x, want %x", out.Buf, want.Buf)
	}
	if _, err := tbl.Dispatch(ctx, a); !errors.Is(err, ErrStale) {
		t.Fatalf("second Dispatch err = %v, want ErrStale", err)
	}

	// Legacy Serve still adapts a single boxed result through Dispatch.
	a2, err := tbl.TakeOpt(L228, body2(t, &tg.HelpGetConfigRequest{}), Opts{})
	if err != nil {
		t.Fatal(err)
	}
	legacyOut, err := tbl.Serve(ctx, a2)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := legacyOut.(*tg.Config); !ok {
		t.Fatalf("legacy Serve out = %T", legacyOut)
	}

	// Legacy handler returning nil stays nil; new-style nil is ErrNil.
	legacyTbl := NewTable()
	if err := legacyTbl.Add(SymHelpGetConfig, func(ctx context.Context, m *Mark) (Out, error) {
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	la, err := legacyTbl.TakeOpt(L228, body2(t, &tg.HelpGetConfigRequest{}), Opts{})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := legacyTbl.Dispatch(ctx, la); err != nil || res != nil {
		t.Fatalf("legacy nil Dispatch res=%v err=%v", res, err)
	}

	nilTbl := NewTable()
	if err := nilTbl.AddInvocation(SymHelpGetConfig, func(ctx context.Context, inv *Invocation) (any, error) {
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	na, err := nilTbl.TakeOpt(L228, body2(t, &tg.HelpGetConfigRequest{}), Opts{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nilTbl.Dispatch(ctx, na); !errors.Is(err, ErrNil) {
		t.Fatalf("new nil Dispatch err = %v, want ErrNil", err)
	}
}

func body2(t *testing.T, req bin.Object) *bin.Buffer {
	t.Helper()
	var b bin.Buffer
	if err := Put(&b, L228, req); err != nil {
		t.Fatal(err)
	}
	return &b
}

func TestDispatchVectorsPrimitivesAndEncoders(t *testing.T) {
	ctx := context.Background()

	// Boxed vector of a class.
	vecTbl := NewTable()
	var seenReq *tg.UsersGetUsersRequest
	if err := vecTbl.AddInvocation(SymUsersGetUsers, func(ctx context.Context, inv *Invocation) (any, error) {
		req, ok := inv.Request().(*tg.UsersGetUsersRequest)
		if !ok {
			return nil, fmt.Errorf("unexpected request %T", inv.Request())
		}
		seenReq = req
		return Vector[tg.UserClass]{&tg.User{ID: 7}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	usersBody := body2(t, &tg.UsersGetUsersRequest{ID: []tg.InputUserClass{&tg.InputUserSelf{}}})
	va, err := vecTbl.TakeOpt(L228, usersBody, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	vr, err := vecTbl.Dispatch(ctx, va)
	if err != nil {
		t.Fatal(err)
	}
	if seenReq == nil || len(seenReq.ID) != 1 {
		t.Fatalf("users request = %#v", seenReq)
	}
	if plan := vr.Call().ResultPlan(); !plan.Valid() || plan.Kind() != ResultVector {
		t.Fatalf("users result plan = %+v", plan)
	}
	var badShape bin.Buffer
	if err := vr.Call().EncodeResult(&tg.User{ID: 7}, &badShape); !errors.Is(err, ErrMismatch) {
		t.Fatalf("bare object for vector result err = %v, want ErrMismatch", err)
	}
	if len(badShape.Buf) != 0 {
		t.Fatalf("bare object for vector result left bytes: %x", badShape.Buf)
	}
	var badCheck bin.Buffer
	if err := va.Mark().PutRes(&badCheck, &tg.User{ID: 7}); !errors.Is(err, ErrMismatch) {
		t.Fatalf("legacy PutRes vector element err = %v, want ErrMismatch", err)
	}
	var vout, vwant bin.Buffer
	if err := vr.Encode(&vout); err != nil {
		t.Fatal(err)
	}
	vwant.PutVectorHeader(1)
	if err := Put(&vwant, L228, &tg.User{ID: 7}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(vout.Buf, vwant.Buf) {
		t.Fatalf("vector result = %x, want %x", vout.Buf, vwant.Buf)
	}

	// Empty vector is valid.
	emptyTbl := NewTable()
	if err := emptyTbl.AddInvocation(SymUsersGetUsers, func(ctx context.Context, inv *Invocation) (any, error) {
		return Vector[tg.UserClass]{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	ea, err := emptyTbl.TakeOpt(L228, body2(t, &tg.UsersGetUsersRequest{}), Opts{})
	if err != nil {
		t.Fatal(err)
	}
	er, err := emptyTbl.Dispatch(ctx, ea)
	if err != nil {
		t.Fatal(err)
	}
	var eout, ewant bin.Buffer
	if err := er.Encode(&eout); err != nil {
		t.Fatal(err)
	}
	ewant.PutVectorHeader(0)
	if !bytes.Equal(eout.Buf, ewant.Buf) {
		t.Fatalf("empty vector result = %x, want %x", eout.Buf, ewant.Buf)
	}

	// Typed-nil element must fail with ErrNil and roll back output.
	tnTbl := NewTable()
	if err := tnTbl.AddInvocation(SymUsersGetUsers, func(ctx context.Context, inv *Invocation) (any, error) {
		return Vector[tg.UserClass]{(*tg.User)(nil)}, nil
	}); err != nil {
		t.Fatal(err)
	}
	ta, err := tnTbl.TakeOpt(L228, body2(t, &tg.UsersGetUsersRequest{}), Opts{})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := tnTbl.Dispatch(ctx, ta)
	if err != nil {
		t.Fatal(err)
	}
	tout := bin.Buffer{Buf: []byte{0xaa}}
	if err := tr.Encode(&tout); !errors.Is(err, ErrNil) {
		t.Fatalf("typed-nil vector err = %v, want ErrNil", err)
	}
	if !bytes.Equal(tout.Buf, []byte{0xaa}) {
		t.Fatalf("typed-nil vector did not roll back: %x", tout.Buf)
	}

	// Wrong element class must fail with ErrMismatch and roll back.
	wcTbl := NewTable()
	if err := wcTbl.AddInvocation(SymUsersGetUsers, func(ctx context.Context, inv *Invocation) (any, error) {
		return Vector[tg.ChatClass]{&tg.ChatEmpty{ID: 1}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	wa, err := wcTbl.TakeOpt(L228, body2(t, &tg.UsersGetUsersRequest{}), Opts{})
	if err != nil {
		t.Fatal(err)
	}
	wr, err := wcTbl.Dispatch(ctx, wa)
	if err != nil {
		t.Fatal(err)
	}
	wout := bin.Buffer{Buf: []byte{0xbb}}
	if err := wr.Encode(&wout); !errors.Is(err, ErrMismatch) {
		t.Fatalf("wrong vector element err = %v, want ErrMismatch", err)
	}
	if !bytes.Equal(wout.Buf, []byte{0xbb}) {
		t.Fatalf("wrong vector element did not roll back: %x", wout.Buf)
	}

	// Primitive vector.
	pvTbl := NewTable()
	if err := pvTbl.AddInvocation(SymContactsGetContactIDs, func(ctx context.Context, inv *Invocation) (any, error) {
		req, ok := inv.Request().(*tg.ContactsGetContactIDsRequest)
		if !ok || req.Hash != 9 {
			return nil, fmt.Errorf("unexpected contacts request %#v", inv.Request())
		}
		return PrimVector[int]{3, 5}, nil
	}); err != nil {
		t.Fatal(err)
	}
	pa, err := pvTbl.TakeOpt(L228, body2(t, &tg.ContactsGetContactIDsRequest{Hash: 9}), Opts{})
	if err != nil {
		t.Fatal(err)
	}
	pr, err := pvTbl.Dispatch(ctx, pa)
	if err != nil {
		t.Fatal(err)
	}
	if plan := pr.Call().ResultPlan(); !plan.Valid() || plan.Kind() != resultVectorPrimitive {
		t.Fatalf("contacts result plan = %+v", plan)
	}
	if prim, ok := pr.Call().ResultPlan().Prim(); !ok || prim != 1 {
		t.Fatalf("contacts result prim = %d ok=%v", prim, ok)
	}
	var pout, pwant bin.Buffer
	if err := pr.Encode(&pout); err != nil {
		t.Fatal(err)
	}
	pwant.PutVectorHeader(2)
	pwant.PutInt(3)
	pwant.PutInt(5)
	if !bytes.Equal(pout.Buf, pwant.Buf) {
		t.Fatalf("primitive vector result = %x, want %x", pout.Buf, pwant.Buf)
	}

	// Primitive vector type mismatch rolls back.
	pmTbl := NewTable()
	if err := pmTbl.AddInvocation(SymContactsGetContactIDs, func(ctx context.Context, inv *Invocation) (any, error) {
		return PrimVector[string]{"x"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	ma, err := pmTbl.TakeOpt(L228, body2(t, &tg.ContactsGetContactIDsRequest{}), Opts{})
	if err != nil {
		t.Fatal(err)
	}
	mr2, err := pmTbl.Dispatch(ctx, ma)
	if err != nil {
		t.Fatal(err)
	}
	mout := bin.Buffer{Buf: []byte{0xcc}}
	if err := mr2.Encode(&mout); !errors.Is(err, ErrMismatch) {
		t.Fatalf("primitive vector mismatch err = %v, want ErrMismatch", err)
	}
	if !bytes.Equal(mout.Buf, []byte{0xcc}) {
		t.Fatalf("primitive vector mismatch did not roll back: %x", mout.Buf)
	}

	// Scalar primitive Bool result.
	pbTbl := NewTable()
	if err := pbTbl.AddInvocation(SymAuthResetAuthorizations, func(ctx context.Context, inv *Invocation) (any, error) {
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	ba, err := pbTbl.TakeOpt(L228, body2(t, &tg.AuthResetAuthorizationsRequest{}), Opts{})
	if err != nil {
		t.Fatal(err)
	}
	br, err := pbTbl.Dispatch(ctx, ba)
	if err != nil {
		t.Fatal(err)
	}
	if plan := br.Call().ResultPlan(); !plan.Valid() || plan.Kind() != resultPrimitive {
		t.Fatalf("bool result plan = %+v", plan)
	}
	var bout, bwant bin.Buffer
	if err := br.Encode(&bout); err != nil {
		t.Fatal(err)
	}
	bwant.PutBool(true)
	if !bytes.Equal(bout.Buf, bwant.Buf) {
		t.Fatalf("bool result = %x, want %x", bout.Buf, bwant.Buf)
	}
	wrong := bin.Buffer{Buf: []byte{0xdd}}
	if err := br.Call().EncodeResult(1, &wrong); !errors.Is(err, ErrMismatch) {
		t.Fatalf("wrong primitive err = %v, want ErrMismatch", err)
	}
	if !bytes.Equal(wrong.Buf, []byte{0xdd}) {
		t.Fatalf("wrong primitive did not roll back: %x", wrong.Buf)
	}
	// Legacy Out handlers return *tg.BoolTrue/*tg.BoolFalse for Bool methods;
	// both Call.EncodeResult and Mark.PutRes must keep emitting the same wire.
	var legacyBool bin.Buffer
	if err := br.Call().EncodeResult(&tg.BoolTrue{}, &legacyBool); err != nil {
		t.Fatalf("legacy BoolTrue result: %v", err)
	}
	if !bytes.Equal(legacyBool.Buf, bwant.Buf) {
		t.Fatalf("legacy BoolTrue bytes = %x, want %x", legacyBool.Buf, bwant.Buf)
	}
	var wrongObj bin.Buffer
	if err := br.Call().EncodeResult(&tg.User{ID: 1}, &wrongObj); !errors.Is(err, ErrMismatch) {
		t.Fatalf("wrong Bool object err = %v, want ErrMismatch", err)
	}
	var legacyWire bin.Buffer
	if err := br.Call().EncodeResult(&tg.BoolFalse{}, &legacyWire); err != nil {
		t.Fatalf("legacy BoolFalse result: %v", err)
	}
	var falseWant bin.Buffer
	falseWant.PutBool(false)
	if !bytes.Equal(legacyWire.Buf, falseWant.Buf) {
		t.Fatalf("legacy BoolFalse bytes = %x, want %x", legacyWire.Buf, falseWant.Buf)
	}

	// ResultEncoder success and failure propagation/rollback.
	call := br.Call()
	var eout2 bin.Buffer
	if err := call.EncodeResult(testResultEncoder{write: []byte{1, 2}}, &eout2); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(eout2.Buf, []byte{1, 2}) {
		t.Fatalf("encoder result = %x", eout2.Buf)
	}
	boom := errors.New("boom")
	eout2.Buf = []byte{0xee}
	if err := call.EncodeResult(testResultEncoder{write: []byte{3, 4}, err: boom}, &eout2); !errors.Is(err, boom) {
		t.Fatalf("encoder error = %v, want boom", err)
	}
	if !bytes.Equal(eout2.Buf, []byte{0xee}) {
		t.Fatalf("encoder failure did not roll back: %x", eout2.Buf)
	}
}

func TestDispatchPreflightAndWrapperConsumer(t *testing.T) {
	ctx := context.Background()

	// Admission preflight rejection blocks the invocation handler.
	ptbl := NewTable()
	called := false
	if err := ptbl.AddInvocation(SymHelpGetConfig, func(ctx context.Context, inv *Invocation) (any, error) {
		called = true
		return &tg.Config{Date: 1, Expires: 2}, nil
	}); err != nil {
		t.Fatal(err)
	}
	ptbl.OnAdmissionPreflight(func(AdmissionView) error { return ErrAbsent })
	var pb bin.Buffer
	if err := Put(&pb, L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := ptbl.TakeOpt(L228, &pb, Opts{}); !errors.Is(err, ErrAbsent) {
		t.Fatalf("admission preflight err = %v", err)
	}
	if called {
		t.Fatal("handler ran after admission preflight rejection")
	}

	// Field preflight rejection blocks the invocation handler.
	ftbl := NewTable()
	fCalled := false
	if err := ftbl.AddInvocation(SymUsersGetUsers, func(ctx context.Context, inv *Invocation) (any, error) {
		fCalled = true
		return Vector[tg.UserClass]{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	idField, ok := FieldIDOf(SymUsersGetUsers, "id")
	if !ok {
		t.Fatal("FieldIDOf id failed")
	}
	if err := ftbl.OnFieldPreflight(idField, func(v FieldView) error {
		n, ok := v.VectorLength()
		if ok && n > 0 {
			return ErrLimit
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var fb bin.Buffer
	if err := Put(&fb, L228, &tg.UsersGetUsersRequest{ID: []tg.InputUserClass{&tg.InputUserSelf{}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ftbl.TakeOpt(L228, &fb, Opts{}); !errors.Is(err, ErrLimit) {
		t.Fatalf("field preflight err = %v", err)
	}
	if fCalled {
		t.Fatal("handler ran after field preflight rejection")
	}

	// Wrapper consumer is required for non-invokeWithLayer wrappers and must
	// call next synchronously exactly once; Dispatch exposes wrapper metadata
	// through Invocation.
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
	b := wrapInvokeWithLayer(t, 228, init.Buf)

	wtbl := NewTable()
	var wrapSeen int
	if err := wtbl.AddInvocation(SymHelpGetConfig, func(ctx context.Context, inv *Invocation) (any, error) {
		wrapSeen = len(inv.Wraps())
		if _, ok := inv.Wrap(0); !ok {
			return nil, errors.New("missing wrapper 0")
		}
		return &tg.Config{Date: 1, Expires: 2}, nil
	}); err != nil {
		t.Fatal(err)
	}
	consumerCalls := 0
	wtbl.OnWrappers(func(ctx context.Context, a *Taken, next Next) error {
		consumerCalls++
		return next(ctx)
	})
	wa, err := wtbl.TakeOpt(L228, b, Opts{})
	if err != nil {
		t.Fatal(err)
	}
	wr, err := wtbl.Dispatch(ctx, wa)
	if err != nil {
		t.Fatalf("wrapper dispatch: %v", err)
	}
	if consumerCalls != 1 || wrapSeen != 2 {
		t.Fatalf("consumer calls=%d invocation wraps=%d", consumerCalls, wrapSeen)
	}
	if _, ok := wr.CanonicalValue().(*tg.Config); !ok {
		t.Fatalf("wrapper result = %T", wr.CanonicalValue())
	}
	if _, err := wtbl.Dispatch(ctx, wa); !errors.Is(err, ErrStale) {
		t.Fatalf("second wrapper dispatch err = %v, want ErrStale", err)
	}

	// A consumer calling next twice is rejected even if it ignores the second
	// error, and handler errors are not swallowed.
	makeWrapped := func() *bin.Buffer {
		var in bin.Buffer
		if err := Put(&in, L228, &tg.HelpGetConfigRequest{}); err != nil {
			t.Fatal(err)
		}
		var ib bin.Buffer
		ib.PutID(tg.InitConnectionRequestTypeID)
		ib.PutUint32(0)
		ib.PutInt(1)
		for i := 0; i < 6; i++ {
			ib.PutString("")
		}
		ib.Buf = append(ib.Buf, in.Buf...)
		return wrapInvokeWithLayer(t, 228, ib.Buf)
	}
	twiceTbl := NewTable()
	if err := twiceTbl.AddInvocation(SymHelpGetConfig, func(ctx context.Context, inv *Invocation) (any, error) {
		return &tg.Config{Date: 1, Expires: 2}, nil
	}); err != nil {
		t.Fatal(err)
	}
	twiceTbl.OnWrappers(func(ctx context.Context, a *Taken, next Next) error {
		_ = next(ctx)
		_ = next(ctx)
		return nil
	})
	ta, err := twiceTbl.TakeOpt(L228, makeWrapped(), Opts{})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := twiceTbl.Dispatch(ctx, ta); err == nil || res != nil {
		t.Fatalf("double-next Dispatch res=%v err=%v, want error", res, err)
	}

	errTbl := NewTable()
	boom := errors.New("handler boom")
	if err := errTbl.AddInvocation(SymHelpGetConfig, func(ctx context.Context, inv *Invocation) (any, error) {
		return nil, boom
	}); err != nil {
		t.Fatal(err)
	}
	errTbl.OnWrappers(func(ctx context.Context, a *Taken, next Next) error {
		_ = next(ctx)
		return nil
	})
	ea, err := errTbl.TakeOpt(L228, makeWrapped(), Opts{})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := errTbl.Dispatch(ctx, ea); !errors.Is(err, boom) || res != nil {
		t.Fatalf("swallowed handler error res=%v err=%v", res, err)
	}
}
