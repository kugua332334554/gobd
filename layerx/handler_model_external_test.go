package layerx_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/layerx"
	"github.com/gotd/td/tg"
)

func TestExternalResultKindAndDispatch(t *testing.T) {
	tbl := layerx.NewTable()
	if err := tbl.AddInvocation(layerx.SymHelpGetConfig, func(ctx context.Context, inv *layerx.Invocation) (any, error) {
		if _, ok := layerx.RequestAs[*tg.HelpGetConfigRequest](inv); !ok {
			return nil, layerx.ErrMismatch
		}
		if inv.Call().ResultPlan().Kind() != layerx.ResultBoxed {
			return nil, layerx.ErrMismatch
		}
		return &tg.Config{Date: 1, Expires: 2}, nil
	}); err != nil {
		t.Fatal(err)
	}
	var body bin.Buffer
	if err := layerx.Put(&body, layerx.L228, &tg.HelpGetConfigRequest{}); err != nil {
		t.Fatal(err)
	}
	a, err := tbl.TakeOpt(layerx.L228, &body, layerx.Opts{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := tbl.Dispatch(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	if r.Call().ResultPlan().Kind() != layerx.ResultBoxed {
		t.Fatalf("external ResultKind = %v", r.Call().ResultPlan().Kind())
	}
	var got, want bin.Buffer
	if err := r.Encode(&got); err != nil {
		t.Fatal(err)
	}
	if err := layerx.Put(&want, layerx.L228, &tg.Config{Date: 1, Expires: 2}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Buf, want.Buf) {
		t.Fatalf("external result bytes\n got %x\nwant %x", got.Buf, want.Buf)
	}
}

func TestExternalPrimVectorDispatch(t *testing.T) {
	tbl := layerx.NewTable()
	if err := tbl.AddInvocation(layerx.SymContactsGetContactIDs, func(ctx context.Context, inv *layerx.Invocation) (any, error) {
		return layerx.PrimVector[int]{3, 5}, nil
	}); err != nil {
		t.Fatal(err)
	}
	var body bin.Buffer
	if err := layerx.Put(&body, layerx.L228, &tg.ContactsGetContactIDsRequest{Hash: 9}); err != nil {
		t.Fatal(err)
	}
	a, err := tbl.TakeOpt(layerx.L228, &body, layerx.Opts{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := tbl.Dispatch(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	plan := r.Call().ResultPlan()
	if plan.Kind() != layerx.ResultVectorPrimitive {
		t.Fatalf("primitive vector kind = %v", plan.Kind())
	}
	if prim, ok := plan.Prim(); !ok || prim != layerx.PrimitiveInt {
		t.Fatalf("primitive kind = %d ok=%v", prim, ok)
	}
	var got, want bin.Buffer
	if err := r.Encode(&got); err != nil {
		t.Fatal(err)
	}
	want.PutVectorHeader(2)
	want.PutInt(3)
	want.PutInt(5)
	if !bytes.Equal(got.Buf, want.Buf) {
		t.Fatalf("primitive vector bytes\n got %x\nwant %x", got.Buf, want.Buf)
	}
}
