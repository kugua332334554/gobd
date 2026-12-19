package layerx

import (
	"encoding/binary"
	"errors"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

func TestCheckValid(t *testing.T) {
	v := &tg.User{ID: 1, FirstName: "cat", Verified: true}
	for _, l := range Layers() {
		var b bin.Buffer
		if err := Put(&b, l, v); err != nil {
			t.Fatalf("layer %d: put: %v", l, err)
		}
		if err := Check(&b, l, Lim{}); err != nil {
			t.Fatalf("layer %d: check: %v", l, err)
		}
	}
}

func TestCheckTruncated(t *testing.T) {
	v := &tg.User{ID: 1, FirstName: "cat", Verified: true}
	for _, l := range Layers() {
		var b bin.Buffer
		if err := Put(&b, l, v); err != nil {
			t.Fatalf("layer %d: put: %v", l, err)
		}
		full := append([]byte(nil), b.Buf...)
		for cut := 1; cut < len(full); cut++ {
			part := &bin.Buffer{Buf: append([]byte(nil), full[:cut]...)}
			if err := Check(part, l, Lim{}); err == nil {
				t.Fatalf("layer %d: cut %d accepted", l, cut)
			}
		}
	}
}

func TestCheckVectorLimit(t *testing.T) {
	// A valid L228 User body is flags + flags2 + id:long.
	var valid bin.Buffer
	if err := Put(&valid, L228, &tg.User{ID: 1}); err != nil {
		t.Fatal(err)
	}
	if err := Check(&bin.Buffer{Buf: append([]byte(nil), valid.Buf...)}, L228, Lim{Vec: 4, Agg: 1 << 10, Depth: 8, Bytes: 1 << 20}); err != nil {
		t.Fatalf("valid check: %v", err)
	}
	trailing := append(append([]byte(nil), valid.Buf...), 0, 0, 0, 0)
	if err := Check(&bin.Buffer{Buf: trailing}, L228, Lim{}); !errors.Is(err, ErrLimit) {
		t.Fatalf("trailing check err = %v, want ErrLimit", err)
	}
	if err := Check(nil, L228, Lim{}); !errors.Is(err, ErrNil) {
		t.Fatalf("nil check err = %v, want ErrNil", err)
	}
	if err := Check(&bin.Buffer{Buf: valid.Buf}, Layer(1), Lim{}); !errors.Is(err, ErrLayer) {
		t.Fatalf("unknown layer check err = %v, want ErrLayer", err)
	}

	// Enforce Lim.Vec on a real vector field (contacts.contacts contacts).
	id, ok := Ctor(L228, SymContactsContacts)
	if !ok {
		t.Fatal("no contacts.contacts")
	}
	var raw []byte
	raw = binary.LittleEndian.AppendUint32(raw, id)
	raw = binary.LittleEndian.AppendUint32(raw, 5) // vector length 5 > Lim.Vec 4
	if err := Check(&bin.Buffer{Buf: raw}, L228, Lim{Vec: 4, Agg: 1 << 10, Depth: 8, Bytes: 1 << 20}); !errors.Is(err, ErrLimit) {
		t.Fatalf("vector limit check err = %v, want ErrLimit", err)
	}
}

func TestCheckDepth(t *testing.T) {
	v := &tg.User{ID: 1}
	var b bin.Buffer
	if err := Put(&b, Canon, v); err != nil {
		t.Fatal(err)
	}
	if err := Check(&b, Canon, Lim{Depth: 1, Vec: 1 << 10, Agg: 1 << 10, Bytes: 1 << 20}); err != nil {
		t.Fatalf("depth 1 should pass: %v", err)
	}
	var deep tg.PageBlockClass = &tg.PageBlockDivider{}
	for i := 0; i < 8; i++ {
		deep = &tg.PageBlockCollage{
			Items:   []tg.PageBlockClass{deep},
			Caption: tg.PageCaption{Text: &tg.TextEmpty{}, Credit: &tg.TextEmpty{}},
		}
	}
	var deepBuf bin.Buffer
	if err := Put(&deepBuf, Canon, deep); err != nil {
		t.Fatal(err)
	}
	if err := Check(&deepBuf, Canon, Lim{Depth: 4, Vec: 1 << 10, Agg: 1 << 10, Bytes: 1 << 20}); !errors.Is(err, ErrLimit) {
		t.Fatalf("deep check err = %v, want ErrLimit", err)
	}
}
