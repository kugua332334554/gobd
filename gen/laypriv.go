package gen

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/go-faster/errors"
	"github.com/gotd/tl"
)

// PrivField maps one private request field onto a canonical method field.
type PrivField struct {
	From    string `json:"from"`
	To      string `json:"to,omitempty"`
	Convert string `json:"convert,omitempty"`
}

// PrivClient describes one client dialect that sends private constructors.
type PrivClient struct {
	Kind    string `json:"kind"`
	Source  string `json:"source,omitempty"`
	Version string `json:"version,omitempty"`
	Commit  string `json:"commit,omitempty"`
}

// PrivItem is one private definition.
type PrivItem struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Go        string            `json:"go,omitempty"`
	Sym       string            `json:"sym,omitempty"`
	Gen       bool              `json:"gen,omitempty"`
	Skip      string            `json:"skip,omitempty"`
	Client    string            `json:"client,omitempty"`
	Canonical string            `json:"canonical,omitempty"`
	Fields    []PrivField       `json:"fields,omitempty"`
	Drops     []string          `json:"drops,omitempty"`
	Defaults  map[string]string `json:"defaults,omitempty"`
}

// PrivSource records one source file that contributes to the private overlay
// manifest. SHA256 is over raw bytes; Blob is the Git object ID of those bytes.
type PrivSource struct {
	Path     string `json:"path"`
	Role     string `json:"role,omitempty"`
	SHA256   string `json:"sha256,omitempty"`
	Bytes    int    `json:"bytes,omitempty"`
	Blob     string `json:"blob,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Repo     string `json:"repo,omitempty"`
	External bool   `json:"external,omitempty"`
	Note     string `json:"note,omitempty"`
}

func gitBlobID(raw []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(raw))
	_, _ = h.Write(raw)
	return hex.EncodeToString(h.Sum(nil))
}

// PrivTab is priv.json.
type PrivTab struct {
	Ver        int                   `json:"ver"`
	Src        string                `json:"src"`
	Note       string                `json:"note"`
	Provenance string                `json:"provenance,omitempty"`
	TLSHA256   string                `json:"tl_sha256,omitempty"`
	Sources    []PrivSource          `json:"sources,omitempty"`
	Clients    map[string]PrivClient `json:"clients,omitempty"`
	Items      []PrivItem            `json:"items"`

	byID  map[uint32]PrivItem
	sym   map[uint32]uint32
	named []PrivItem
	defs  map[uint32]tl.Definition
}

func validPrivConverter(name string) bool {
	switch name {
	case "", "vector_int_to_input_message_id", "long_to_input_user",
		"input_channel_to_input_peer", "input_theme_settings_to_vector":
		return true
	}
	return false
}

// LoadPriv reads priv.json.
func LoadPriv(path string) (*PrivTab, error) {
	p := &PrivTab{}
	if path == "" {
		return p, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.Wrap(err, "priv.json")
	}
	if err := json.Unmarshal(data, p); err != nil {
		return nil, errors.Wrap(err, "priv.json")
	}
	p.byID = make(map[uint32]PrivItem, len(p.Items))
	seenIDs := make(map[uint32]string, len(p.Items))
	seenNames := make(map[string]string, len(p.Items))
	for _, it := range p.Items {
		id, err := strconv.ParseUint(it.ID, 16, 32)
		if err != nil {
			return nil, fmt.Errorf("priv %s: bad id %q: %w", it.Name, it.ID, err)
		}
		if prev, ok := seenIDs[uint32(id)]; ok {
			return nil, fmt.Errorf("priv %s: duplicate id %s (also %s)", it.Name, it.ID, prev)
		}
		seenIDs[uint32(id)] = it.Name
		if it.Name != "" {
			if prev, ok := seenNames[it.Name]; ok {
				return nil, fmt.Errorf("priv %s: duplicate name (also id %s)", it.Name, prev)
			}
			seenNames[it.Name] = it.ID
		}
		p.byID[uint32(id)] = it
		for _, f := range it.Fields {
			if !validPrivConverter(f.Convert) {
				return nil, fmt.Errorf("priv %s: unknown converter %q on field %s", it.Name, f.Convert, f.From)
			}
		}
		if it.Client != "" {
			if _, ok := p.Clients[it.Client]; !ok {
				return nil, fmt.Errorf("priv %s: unknown client %q", it.Name, it.Client)
			}
		}
		if it.Go != "" || it.Sym != "" {
			p.named = append(p.named, it)
		}
	}
	sort.Slice(p.named, func(i, j int) bool { return p.named[i].Go < p.named[j].Go })
	if path != "" {
		if p.TLSHA256 == "" {
			return nil, fmt.Errorf("priv.json: missing tl_sha256")
		}
		tlPath := filepath.Join(filepath.Dir(path), "priv.tl")
		raw, err := os.ReadFile(tlPath)
		if err != nil {
			return nil, fmt.Errorf("priv.tl: %w", err)
		}
		sum := sha256.Sum256(raw)
		if got := hex.EncodeToString(sum[:]); !strings.EqualFold(got, p.TLSHA256) {
			return nil, fmt.Errorf("priv.tl sha mismatch %s != %s", got, p.TLSHA256)
		}
		if err := validatePrivSources(filepath.Dir(path), p.Sources); err != nil {
			return nil, err
		}
		sch, err := tl.Parse(bytes.NewReader(raw))
		if err != nil {
			return nil, errors.Wrap(err, "priv.tl")
		}
		p.defs = make(map[uint32]tl.Definition, len(sch.Definitions))
		for _, sd := range sch.Definitions {
			p.defs[sd.Definition.ID] = sd.Definition
		}
	}
	return p, nil
}

func validatePrivSources(base string, sources []PrivSource) error {
	if len(sources) == 0 {
		return fmt.Errorf("priv.json: missing sources manifest")
	}
	hasPrivTL := false
	seen := map[string]bool{}
	for _, src := range sources {
		if src.Path == "" || filepath.IsAbs(src.Path) {
			return fmt.Errorf("priv.json: source path %q must be relative", src.Path)
		}
		clean := filepath.Clean(src.Path)
		if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return fmt.Errorf("priv.json: source path %q escapes schema directory", src.Path)
		}
		if seen[clean] {
			return fmt.Errorf("priv.json: duplicate source path %q", src.Path)
		}
		seen[clean] = true
		if clean == "priv.tl" && !src.External {
			hasPrivTL = true
		}
		if src.External {
			continue
		}
		full := filepath.Join(base, clean)
		raw, err := os.ReadFile(full)
		if err != nil {
			return fmt.Errorf("priv.json: source %s: %w", src.Path, err)
		}
		if src.Bytes <= 0 {
			return fmt.Errorf("priv.json: source %s missing bytes", src.Path)
		}
		if src.Bytes != len(raw) {
			return fmt.Errorf("priv.json: source %s bytes %d != %d", src.Path, len(raw), src.Bytes)
		}
		if src.SHA256 == "" {
			return fmt.Errorf("priv.json: source %s missing sha256", src.Path)
		}
		sum := sha256.Sum256(raw)
		if got := hex.EncodeToString(sum[:]); !strings.EqualFold(got, src.SHA256) {
			return fmt.Errorf("priv.json: source %s sha256 %s != %s", src.Path, got, src.SHA256)
		}
		if src.Blob == "" {
			return fmt.Errorf("priv.json: source %s missing blob", src.Path)
		}
		if got := gitBlobID(raw); !strings.EqualFold(got, src.Blob) {
			return fmt.Errorf("priv.json: source %s blob %s != %s", src.Path, got, src.Blob)
		}
	}
	if !hasPrivTL {
		return fmt.Errorf("priv.json: sources manifest does not record priv.tl")
	}
	return nil
}

// Def returns the priv.tl definition by wire id.
func (p *PrivTab) Def(id uint32) (tl.Definition, bool) {
	d, ok := p.defs[id]
	return d, ok
}

// Name returns item name.
func (p *PrivTab) Name(id uint32) (string, bool) {
	it, ok := p.byID[id]
	return it.Name, ok
}

// GoType returns Go type name.
func (p *PrivTab) GoType(id uint32) (string, bool) {
	it, ok := p.byID[id]
	if !ok || it.Go == "" {
		return "", false
	}
	return it.Go, true
}

// SymKey returns canonical key.
func (p *PrivTab) SymKey(id uint32) (string, bool) {
	it, ok := p.byID[id]
	if !ok || it.Sym == "" {
		return "", false
	}
	return it.Sym, true
}

// Named returns decodable items.
func (p *PrivTab) Named() []PrivItem { return p.named }

// Custom returns items with hand-written types.
func (p *PrivTab) Custom() []PrivItem {
	var out []PrivItem
	for _, it := range p.named {
		if it.Go != "" {
			out = append(out, it)
		}
	}
	return out
}

// Mapped returns items mapped to canonical keys.
func (p *PrivTab) Mapped() []PrivItem {
	var out []PrivItem
	for _, it := range p.named {
		if it.Sym != "" {
			out = append(out, it)
		}
	}
	return out
}

// GenItems returns generated types.
func (p *PrivTab) GenItems() []PrivItem {
	var out []PrivItem
	for _, it := range p.named {
		if it.Gen {
			out = append(out, it)
		}
	}
	return out
}

// Assign picks free syms for custom items.
func (p *PrivTab) Assign(used map[Sym]bool) map[string]Sym {
	if p.sym != nil {
		return p.syms()
	}
	p.sym = map[uint32]uint32{}
	next := uint32(0xffffffff)
	for _, it := range p.named {
		if it.Go == "" {
			continue
		}
		for used[Sym(next)] {
			next--
		}
		id, _ := strconv.ParseUint(it.ID, 16, 32)
		p.sym[uint32(id)] = next
		used[Sym(next)] = true
		next--
	}
	return p.syms()
}

func (p *PrivTab) syms() map[string]Sym {
	out := map[string]Sym{}
	for _, it := range p.named {
		if it.Go == "" {
			continue
		}
		id, _ := strconv.ParseUint(it.ID, 16, 32)
		out[it.Go] = Sym(p.sym[uint32(id)])
	}
	return out
}

// SymOf maps private id to sym.
func (p *PrivTab) SymOf(id uint32) (Sym, bool) {
	if p.sym == nil {
		return 0, false
	}
	s, ok := p.sym[id]
	return Sym(s), ok
}

// SymConst returns sym constant name.
func SymConstPriv(goName string) string {
	return "Sym" + strings.ReplaceAll(goName, "_", "")
}

// privFile emits private tables.
func (l *LayGen) privFile(pkg string) []byte {
	f := newFile(pkg, imports(
		fmt.Sprintf("%q", "github.com/gotd/td/bin"),
		"",
		fmt.Sprintf("%q", "github.com/gotd/td/tg"),
	))
	p := l.U.Priv
	used := map[Sym]bool{}
	for _, k := range l.U.CanIdx.keys {
		used[Sym(l.U.CanIdx.byKey[k].Def.ID)] = true
	}
	syms := p.Assign(used)
	custom := p.Custom()
	f.p("// private syms\n")
	f.p("const (\n")
	for _, it := range custom {
		f.p("\t%s Sym = 0x%08x\n", SymConstPriv(it.Go), uint32(syms[it.Go]))
	}
	f.p(")\n\n")
	f.p("// privByID maps client ids.\n")
	f.p("var privByID = map[uint32]Sym{\n")
	for _, it := range custom {
		f.p("\t0x%s: %s,\n", it.ID, SymConstPriv(it.Go))
	}
	for _, it := range p.Mapped() {
		f.p("\t0x%s: %s,\n", it.ID, l.SymConst(it.Sym))
	}
	f.p("}\n\n")
	f.p("// privName maps sym to TL name.\n")
	f.p("var privName = map[Sym]string{\n")
	for _, it := range custom {
		f.p("\t%s: %q,\n", SymConstPriv(it.Go), it.Name)
	}
	f.p("}\n\n")
	f.p("// privSkip lists known unsupported ids.\n")
	f.p("var privSkip = map[uint32]string{\n")
	for _, it := range p.Items {
		if it.Skip == "" {
			continue
		}
		f.p("\t0x%s: %q,\n", it.ID, it.Name)
	}
	f.p("}\n\n")
	f.p("// privID maps sym to client id.\n")
	f.p("var privID = map[Sym]uint32{\n")
	for _, it := range custom {
		f.p("\t%s: 0x%s,\n", SymConstPriv(it.Go), it.ID)
	}
	f.p("}\n\n")
	f.p("// PrivSym resolves client id.\n")
	f.p("func PrivSym(id uint32) (Sym, bool) {\n\ts, ok := privByID[id]\n\treturn s, ok\n}\n\n")
	f.p("// PrivName returns TL name.\n")
	f.p("func PrivName(s Sym) string { return privName[s] }\n\n")
	f.p("// IsPriv reports private sym.\n")
	f.p("func IsPriv(s Sym) bool {\n\t_, ok := privName[s]\n\treturn ok\n}\n\n")
	f.p("// PrivSkip reports known unsupported id.\n")
	f.p("func PrivSkip(id uint32) (string, bool) {\n\tn, ok := privSkip[id]\n\treturn n, ok\n}\n\n")
	f.p("// putPriv encodes private request.\n")
	f.p("func putPriv(b *bin.Buffer, l Layer, s Sym, v bin.Object) error {\n")
	f.p("\tswitch s {\n")
	for _, it := range custom {
		f.p("\tcase %s:\n", SymConstPriv(it.Go))
		f.p("\t\tx, ok := v.(*%s)\n", it.Go)
		f.p("\t\tif !ok {\n\t\t\treturn ErrMismatch\n\t\t}\n")
		f.p("\t\tb.PutID(privID[s])\n")
		f.p("\t\treturn x.encodePriv(b, l)\n")
	}
	f.p("\t}\n\treturn ErrNoPlan\n}\n\n")
	f.p("// getPriv decodes private request.\n")
	f.p("func getPriv(b *bin.Buffer, l Layer, s Sym) (bin.Object, error) {\n")
	f.p("\tswitch s {\n")
	for _, it := range custom {
		f.p("\tcase %s:\n", SymConstPriv(it.Go))
		f.p("\t\tv := new(%s)\n", it.Go)
		f.p("\t\tif err := v.decodePriv(b, l); err != nil {\n\t\t\treturn nil, err\n\t\t}\n")
		f.p("\t\treturn v, nil\n")
	}
	f.p("\t}\n\treturn nil, ErrNoPlan\n}\n")
	// Client dialects and private overlay mappings.
	f.p("\n// privProvenance records the private overlay source and locked TL hash.\n")
	f.p("var privProvenance = Provenance{Source: %q, TLSHA256: %q, Reference: %q}\n\n",
		p.Src, p.TLSHA256, p.Provenance)
	f.p("// privClients lists registered client dialects.\n")
	f.p("var privClients = map[ClientID]ClientDef{\n")
	clientNames := make([]string, 0, len(p.Clients))
	for name := range p.Clients {
		clientNames = append(clientNames, name)
	}
	sort.Strings(clientNames)
	for _, name := range clientNames {
		c := p.Clients[name]
		f.p("\tClientID(%q): {ID: ClientID(%q), Kind: ClientKind(%q), Source: %q, Version: %q, Commit: %q},\n",
			name, name, c.Kind, c.Source, c.Version, c.Commit)
	}
	f.p("}\n\n")
	f.p("// privClientOfSym maps a private symbol to its client dialect.\n")
	f.p("var privClientOfSym = map[Sym]ClientID{\n")
	for _, it := range custom {
		if it.Client == "" {
			continue
		}
		f.p("\t%s: ClientID(%q),\n", SymConstPriv(it.Go), it.Client)
	}
	f.p("}\n\n")
	f.p("// privOverlayOfSym maps a private symbol to its overlay metadata.\n")
	f.p("var privOverlayOfSym = map[Sym]ClientOverlay{\n")
	for _, it := range custom {
		if it.Client == "" && it.Canonical == "" && len(it.Fields) == 0 && len(it.Drops) == 0 {
			continue
		}
		var parts []string
		if it.Client != "" {
			parts = append(parts, fmt.Sprintf("Client: ClientID(%q)", it.Client))
		}
		parts = append(parts, fmt.Sprintf("Name: %q", it.Name))
		if it.Canonical != "" {
			if _, ok := l.U.CanIdx.Get(it.Canonical); ok {
				parts = append(parts, fmt.Sprintf("Canonical: %s", l.SymConst(it.Canonical)))
				parts = append(parts, fmt.Sprintf("CanonicalName: %q", it.Canonical))
			}
		}
		if len(it.Fields) > 0 {
			var fs []string
			for _, fm := range it.Fields {
				fs = append(fs, fmt.Sprintf("{From: %q, To: %q, Convert: %q}", fm.From, fm.To, fm.Convert))
			}
			parts = append(parts, "Fields: []OverlayField{"+strings.Join(fs, ", ")+"}")
		}
		if len(it.Drops) > 0 {
			var ds []string
			for _, d := range it.Drops {
				ds = append(ds, fmt.Sprintf("%q", d))
			}
			parts = append(parts, "Drops: []string{"+strings.Join(ds, ", ")+"}")
		}
		f.p("\t%s: {%s},\n", SymConstPriv(it.Go), strings.Join(parts, ", "))
	}
	f.p("}\n")
	l.emitPrivAdapters(f)
	return f.bytes()
}
