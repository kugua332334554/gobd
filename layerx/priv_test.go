package layerx

import (
	"context"
	"reflect"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

func TestPrivTable(t *testing.T) {
	s, ok := PrivSym(0x812c2ae6)
	if !ok {
		t.Fatal("id not mapped")
	}
	if !IsPriv(s) {
		t.Fatal("sym not private")
	}
	if got := PrivName(s); got != "messages.getStatsURL" {
		t.Fatalf("name %q", got)
	}
	if _, ok := PrivSkip(0x555555f6); !ok {
		t.Fatal("skip id not listed")
	}
	if _, ok := PrivSym(0x555555f6); ok {
		t.Fatal("skip id should not map")
	}
}

// privReq is one private request case.
type privReq struct {
	sym Sym
	obj bin.Object
}

func TestPrivRequests(t *testing.T) {
	cases := []privReq{
		{sym: SymPrivGetStatsURL, obj: &PrivGetStatsURL{
			Dark: true, Peer: &tg.InputPeerSelf{}, Params: "p",
		}},
		{sym: SymPrivGetAllChats, obj: &PrivGetAllChats{ExceptIDs: []int64{1, 2}}},
		{sym: SymPrivForwardMessage, obj: &PrivForwardMessage{
			Peer: &tg.InputPeerSelf{}, ID: 7, RandomID: 8,
		}},
		{sym: SymPrivReportReaction, obj: &PrivReportReaction{
			Peer: &tg.InputPeerSelf{}, ID: 3, UserID: &tg.InputUserSelf{},
		}},
		{sym: SymPrivGetWebViewResult, obj: &PrivGetWebViewResult{
			Peer: &tg.InputPeerSelf{}, Bot: &tg.InputUserSelf{}, QueryID: 9,
		}},
		{sym: SymPrivSetWebViewResult, obj: &PrivSetWebViewResult{QueryID: 10}},
		{sym: SymPrivSendWebViewResultMessage, obj: &PrivSendWebViewResultMessage{QueryID: 11}},
		{sym: SymPrivRequestRecurringPayment, obj: &PrivRequestRecurringPayment{
			UserID:              &tg.InputUserSelf{},
			RecurringInitCharge: "100",
			InvoiceMedia:        &tg.InputMediaEmpty{},
		}},
		{sym: SymPrivImportCard, obj: &PrivImportCard{ExportCard: []int{1, 2, 3}}},
		{sym: SymPrivDeleteFolder, obj: &PrivDeleteFolder{FolderID: 4}},
		{sym: SymPrivWebViewResult, obj: &PrivWebViewResult{
			Result: &tg.BotInlineResult{
				ID:          "1",
				Type:        "t",
				SendMessage: &tg.BotInlineMessageText{Message: "x"},
			},
			Users: []tg.UserClass{&tg.UserEmpty{ID: 2}},
		}},
	}
	for _, c := range cases {
		tbl := NewTable()
		if err := tbl.Add(c.sym, func(ctx context.Context, m *Mark) (Out, error) {
			return &tg.BoolTrue{}, nil
		}); err != nil {
			t.Fatal(err)
		}
		for _, l := range Layers() {
			var b bin.Buffer
			if err := Put(&b, l, c.obj); err != nil {
				t.Fatalf("%s layer %d: put: %v", SymName(c.sym), l, err)
			}
			a, err := tbl.Take(l, &b)
			if err != nil {
				t.Fatalf("%s layer %d: take: %v", SymName(c.sym), l, err)
			}
			if a.Mark().Sym() != c.sym {
				t.Fatalf("%s: sym %s", SymName(c.sym), SymName(a.Mark().Sym()))
			}
			if got := a.Mark().Obj(); !reflect.DeepEqual(got, c.obj) {
				t.Fatalf("%s layer %d: decoded\n got %#v\nwant %#v", SymName(c.sym), l, got, c.obj)
			}
		}
	}
}

func TestPrivGenerated(t *testing.T) {
	var ok, skipped, missing int
	defer func() {
		if missing != 0 {
			t.Fatalf("newPriv missing %d private constructors", missing)
		}
		if ok+skipped != len(privByID) {
			t.Fatalf("accounted %d of %d private constructors", ok+skipped, len(privByID))
		}
	}()
	for id := range privByID {
		s, _ := PrivSym(id)
		if !IsPriv(s) {
			missing++
			continue
		}
		v := newPriv(s)
		if v == nil {
			missing++
			continue
		}
		var b bin.Buffer
		if !tryPut(&b, L228, v) {
			skipped++
			continue
		}
		got, err := Get(&b, L228)
		if err != nil {
			t.Fatalf("%s: get: %v", SymName(s), err)
		}
		if len(b.Buf) != 0 {
			t.Fatalf("%s: %d bytes left", SymName(s), len(b.Buf))
		}
		if got == nil {
			t.Fatalf("%s: nil", SymName(s))
		}
		if typ, ok := got.(interface{ TypeID() uint32 }); ok {
			if typ.TypeID() != id {
				t.Fatalf("%s: decoded type id %08x != %08x", SymName(s), typ.TypeID(), id)
			}
		} else {
			t.Fatalf("%s: decoded %T has no TypeID", SymName(s), got)
		}
		if gotID, ok := PrivSym(got.(interface{ TypeID() uint32 }).TypeID()); !ok || gotID != s {
			t.Fatalf("%s: decoded id did not resolve back to sym", SymName(s))
		}
		ok++
	}
	if ok == 0 {
		t.Fatal("no generated private constructor round-tripped")
	}
	if skipped == len(privByID) {
		t.Fatal("all private constructors were skipped")
	}
	t.Logf("ok=%d skipped=%d", ok, skipped)
}

func TestPrivSkipView(t *testing.T) {
	tbl := NewTable()
	var got OddView
	tbl.OnOdd(func(v OddView) { got = v })
	var b bin.Buffer
	b.PutID(0x555555f6)
	if _, err := tbl.Take(L228, &b); err == nil {
		t.Fatal("expected error")
	}
	if !got.Priv || got.Name != "audioEncrypted" {
		t.Fatalf("odd view %+v", got)
	}
}

func TestPrivCanonicalRoute(t *testing.T) {
	tbl := NewTable()
	var seen *Mark
	if err := tbl.Add(SymContactsSearch, func(ctx context.Context, m *Mark) (Out, error) {
		seen = m
		req, ok := m.Obj().(*tg.ContactsSearchRequest)
		if !ok || req.Q != "hello" || req.Limit != 7 {
			return nil, ErrMismatch
		}
		return &tg.ContactsFound{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	var b bin.Buffer
	b.PutID(0x11f812d8)
	b.PutString("hello")
	b.PutInt32(7)
	a, err := tbl.TakeOpt(L228, &b, Opts{})
	if err != nil {
		t.Fatalf("take private contacts.search: %v", err)
	}
	ca, ok, err := a.Canonical()
	if err != nil || !ok {
		t.Fatalf("canonical: ok=%v err=%v", ok, err)
	}
	if ca.Mark().Sym() != SymContactsSearch || ca.Mark().Client() != ClientDrKLOAndroid {
		t.Fatalf("canonical mark = sym %s client %q", SymName(ca.Mark().Sym()), ca.Mark().Client())
	}
	if _, err := tbl.Serve(context.Background(), ca); err != nil {
		t.Fatalf("serve canonical: %v", err)
	}
	if seen == nil || seen.Sym() != SymContactsSearch || seen.Client() != ClientDrKLOAndroid {
		t.Fatalf("handler mark = %#v", seen)
	}
}
