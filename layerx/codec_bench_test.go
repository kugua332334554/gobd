package layerx

import (
	"bytes"
	"context"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

func BenchmarkPutHelpGetConfig(b *testing.B) {
	b.ReportAllocs()
	req := &tg.HelpGetConfigRequest{}
	var out bin.Buffer
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out.Reset()
		if err := Put(&out, L228, req); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGetHelpGetConfig(b *testing.B) {
	b.ReportAllocs()
	var wire bin.Buffer
	if err := Put(&wire, L228, &tg.HelpGetConfigRequest{}); err != nil {
		b.Fatal(err)
	}
	raw := append([]byte(nil), wire.Buf...)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		in := bin.Buffer{Buf: append(raw[:0:0], raw...)}
		if _, err := Get(&in, L228); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPutUserL237(b *testing.B) {
	b.ReportAllocs()
	user := &tg.User{ID: 123, AccessHash: 456, FirstName: "cat", Username: "mi", Verified: true, Bot: true}
	var out bin.Buffer
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out.Reset()
		if err := Put(&out, L237, user); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAdmissionDispatch(b *testing.B) {
	b.ReportAllocs()
	ctx := context.Background()
	tbl := NewTable()
	if err := tbl.AddInvocation(SymHelpGetConfig, func(_ context.Context, inv *Invocation) (any, error) {
		return &tg.Config{Date: 1, Expires: 2}, nil
	}); err != nil {
		b.Fatal(err)
	}
	var wire bin.Buffer
	if err := Put(&wire, L228, &tg.HelpGetConfigRequest{}); err != nil {
		b.Fatal(err)
	}
	raw := append([]byte(nil), wire.Buf...)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		in := bin.Buffer{Buf: append(raw[:0:0], raw...)}
		a, err := tbl.TakeOpt(L228, &in, Opts{})
		if err != nil {
			b.Fatal(err)
		}
		if _, err := tbl.Dispatch(ctx, a); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEncodeResultConfig(b *testing.B) {
	b.ReportAllocs()
	var body bin.Buffer
	if err := Put(&body, L228, &tg.HelpGetConfigRequest{}); err != nil {
		b.Fatal(err)
	}
	tbl := NewTable()
	if err := tbl.AddInvocation(SymHelpGetConfig, func(_ context.Context, inv *Invocation) (any, error) {
		return &tg.Config{Date: 1, Expires: 2}, nil
	}); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		in := bin.Buffer{Buf: append(body.Buf[:0:0], body.Buf...)}
		a, err := tbl.TakeOpt(L228, &in, Opts{})
		if err != nil {
			b.Fatal(err)
		}
		r, err := tbl.Dispatch(context.Background(), a)
		if err != nil {
			b.Fatal(err)
		}
		var out bin.Buffer
		if err := r.Encode(&out); err != nil {
			b.Fatal(err)
		}
	}
}

// TestWireCorpusCursorAtomicity checks a small cross-layer corpus for
// success/failure and cursor consumption. It mirrors the td differential
// corpus without requiring the td module at test time.
func TestWireCorpusCursorAtomicity(t *testing.T) {
	type corpusCase struct {
		name   string
		layer  Layer
		raw    []byte
		wantOK bool
	}
	var legacyVerification bin.Buffer
	legacyVerification.PutID(0xf93cd45c)
	legacyVerification.PutLong(42)
	legacyVerification.PutLong(99)
	legacyVerification.PutString("verified")

	var accept231 bin.Buffer
	accept231.PutID(0x18dd4e92)
	accept231.PutInt(1 << 2)
	accept231.PutString("tg://oauth?token=test")

	cases := []corpusCase{
		{name: "legacy-verification-228", layer: L228, raw: legacyVerification.Buf, wantOK: true},
		{name: "legacy-verification-229", layer: L229, raw: legacyVerification.Buf, wantOK: true},
		{name: "acceptUrlAuth-230", layer: L230, raw: accept231.Buf, wantOK: false},
		{name: "acceptUrlAuth-231", layer: L231, raw: accept231.Buf, wantOK: true},
		{name: "truncated-verification-228", layer: L228, raw: legacyVerification.Buf[:len(legacyVerification.Buf)-1], wantOK: false},
		{name: "unknown-ctor-228", layer: L228, raw: []byte{1, 2, 3, 4, 0, 0, 0, 0}, wantOK: false},
		{name: "empty-237", layer: L237, raw: nil, wantOK: false},
	}
	for _, c := range cases {
		in := bin.Buffer{Buf: append([]byte(nil), c.raw...)}
		before := append([]byte(nil), c.raw...)
		_, err := Get(&in, c.layer)
		if (err == nil) != c.wantOK {
			t.Fatalf("%s: Get err = %v, wantOK=%v", c.name, err, c.wantOK)
		}
		if c.wantOK {
			if len(in.Buf) != 0 {
				t.Fatalf("%s: success left %d bytes", c.name, len(in.Buf))
			}
		} else if !bytes.Equal(in.Buf, before) {
			t.Fatalf("%s: failed decode consumed/changed cursor", c.name)
		}
	}
}

// TestCodecAllocationObservations records allocation counts for the core
// codec paths so benchmarks and regression runs have a visible baseline.
func TestCodecAllocationObservations(t *testing.T) {
	req := &tg.HelpGetConfigRequest{}
	var wire bin.Buffer
	if err := Put(&wire, L228, req); err != nil {
		t.Fatal(err)
	}
	raw := append([]byte(nil), wire.Buf...)
	putAllocs := testing.AllocsPerRun(100, func() {
		var out bin.Buffer
		_ = Put(&out, L228, req)
	})
	getAllocs := testing.AllocsPerRun(100, func() {
		in := bin.Buffer{Buf: append(raw[:0:0], raw...)}
		_, _ = Get(&in, L228)
	})
	t.Logf("codec allocations: put(help.getConfig)=%.1f get(help.getConfig)=%.1f", putAllocs, getAllocs)
	// Generous hard budget to catch accidental per-call table copies or
	// reflection-heavy regressions while staying stable across Go releases.
	if putAllocs > 64 || getAllocs > 64 {
		t.Fatalf("codec allocation budget exceeded: put=%.1f get=%.1f (budget 64)", putAllocs, getAllocs)
	}
}
