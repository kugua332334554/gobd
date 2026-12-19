package gen

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gotd/tl"
)

func TestPrivTL(t *testing.T) {
	u, err := LoadUni(
		filepath.Join("..", "_schema", "layers", "meta.json"),
		filepath.Join("..", "_schema", "layers", "decide.json"),
		filepath.Join("..", "_schema", "layers", "priv.json"),
	)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join("..", "_schema", "layers", "priv.tl"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	s, err := tl.Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[uint32]tl.Definition{}
	for _, d := range s.Definitions {
		byID[d.Definition.ID] = d.Definition
	}
	tab := u.Priv
	// Canonical schemas gained fields after Layer 228; these aliases share a
	// direct shape with priv.tl only where noted. Every other transformed
	// alias is covered by validatePrivOverlays below.
	shapeEvolved := map[string]bool{
		"messages.uploadMedia":     true, // canonical added business_connection_id
		"auth.signUp":              true, // canonical added no_joined_notifications
		"contacts.search":          true, // canonical added broadcasts/bots flags
		"messages.forwardMessages": true, // canonical added flag fields
		"channels.joinChannel":     true, // canonical added for_news
		"updates.getDifference":    true, // canonical added pts_limit/qts_limit
		"account.installTheme":     true, // canonical split format/bit and added base_theme
	}
	compared := 0
	for _, it := range tab.Named() {
		var id uint64
		if _, err := fmt.Sscanf(it.ID, "%x", &id); err != nil {
			t.Fatal(err)
		}
		d, ok := byID[uint32(id)]
		if !ok {
			t.Errorf("%s %s missing in priv.tl", it.Name, it.ID)
			continue
		}
		key := it.Sym
		if key == "" {
			key = it.Canonical
		}
		if key == "" {
			continue
		}
		can, ok := u.CanonDef(key)
		if !ok {
			t.Errorf("%s: unknown canonical %s", it.Name, key)
			continue
		}
		if len(it.Fields) != 0 || len(it.Drops) != 0 || len(it.Defaults) != 0 {
			continue
		}
		if shapeEvolved[key] {
			continue
		}
		compared++
		if got, want := shapeOfDef(&d), shapeOfDef(can); got != want {
			t.Errorf("%s: shape\n got %s\nwant %s", it.Name, got, want)
		}
	}
	if compared == 0 {
		t.Fatal("no canonical alias shape comparisons ran")
	}
	if err := (&LayGen{U: u}).validatePrivOverlays(); err != nil {
		t.Fatal(err)
	}
	if len(s.Definitions) != len(tab.Named()) {
		t.Errorf("defs %d, want %d", len(s.Definitions), len(tab.Named()))
	}
}

// shapeOfDef renders a definition shape.
func shapeOfDef(d *tl.Definition) string {
	var b strings.Builder
	b.WriteString("(")
	for i, p := range d.Params {
		if i > 0 {
			b.WriteString(" ")
		}
		b.WriteString(p.Name)
		b.WriteString(":")
		if p.Flags {
			b.WriteString("#")
			continue
		}
		if p.Flag != nil {
			b.WriteString(p.Flag.Name)
			b.WriteString(".")
			b.WriteString(strconv.Itoa(p.Flag.Index))
			b.WriteString("?")
		}
		b.WriteString(p.Type.String())
	}
	b.WriteString(")=")
	b.WriteString(d.Type.String())
	return b.String()
}
