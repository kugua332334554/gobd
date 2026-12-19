package gen

import (
	"bytes"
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

// Layer is TL layer number.
type Layer uint16

// Sym is canonical type id.
type Sym uint32

// LayerMeta is one meta.json entry.
type LayerMeta struct {
	N     Layer  `json:"n"`
	File  string `json:"file"`
	Repo  string `json:"repo"`
	Ref   string `json:"ref"`
	Date  string `json:"date"`
	SHA   string `json:"sha"`
	Bytes int    `json:"bytes"`
}

// LayerIndex is meta.json.
type LayerIndex struct {
	Canon     Layer       `json:"canon"`
	CanonFile string      `json:"canonFile"`
	Legacy    string      `json:"legacy"`
	SrcPath   string      `json:"srcPath"`
	Layers    []LayerMeta `json:"layers"`
}

// LayerSpec is parsed layer schema.
type LayerSpec struct {
	Meta LayerMeta
	Sch  *tl.Schema
	Idx  *layIdx
}

// Uni is the multi-layer schema universe.
type Uni struct {
	Meta   LayerIndex
	Canon  Layer
	CanSch *tl.Schema
	CanIdx *layIdx
	Layers []*LayerSpec
	Dec    *Decide
	Priv   *PrivTab
	Legacy []LegacyMethod
}

// defKey is qualified definition name.
func defKey(d tl.Definition) string {
	return definitionType(d)
}

func loadSchema(path string) (*tl.Schema, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s, err := tl.Parse(bytes.NewReader(data))
	if err != nil {
		return nil, errors.Wrapf(err, "parse %s", path)
	}
	return s, nil
}

func safeLayerPath(root, base, name string) (string, error) {
	if name == "" || filepath.IsAbs(name) {
		return "", fmt.Errorf("layer path %q must be relative", name)
	}
	joined := filepath.Clean(filepath.Join(base, name))
	rel, err := filepath.Rel(root, joined)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("layer path %q escapes schema directory", name)
	}
	return joined, nil
}

func canonicalHeaderSHA(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	for _, line := range strings.SplitN(string(data), "\n", 40) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "// SHA256:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "// SHA256:")), nil
		}
		if line != "" && !strings.HasPrefix(line, "//") {
			break
		}
	}
	return "", fmt.Errorf("%s: missing SHA256 header", path)
}

func checkUniqueDefs(s *tl.Schema, name string) error {
	ids := map[uint32]string{}
	keys := map[string]string{}
	for _, sd := range s.Definitions {
		d := sd.Definition
		k := definitionType(d)
		if prev, ok := ids[d.ID]; ok {
			return fmt.Errorf("%s: duplicate wire id %08x (%s and %s)", name, d.ID, prev, k)
		}
		ids[d.ID] = k
		if prev, ok := keys[k]; ok {
			return fmt.Errorf("%s: duplicate definition %s (%s and %s)", name, k, prev, d.String())
		}
		keys[k] = d.String()
	}
	return nil
}

// mergeSchema copies definitions missing in target.
func mergeSchema(target, src *tl.Schema) {
Defs:
	for _, d := range src.Definitions {
		for _, td := range target.Definitions {
			if td.Definition.ID == d.Definition.ID {
				continue Defs
			}
		}
		target.Definitions = append(target.Definitions, d)
	}
Classes:
	for _, c := range src.Classes {
		for _, tc := range target.Classes {
			if tc.Name == c.Name {
				continue Classes
			}
		}
		target.Classes = append(target.Classes, c)
	}
}

// LoadUni reads meta.json and all schemas.
func LoadUni(metaPath, decidePath, privPath string) (*Uni, error) {
	if privPath == "" {
		return nil, errors.New("layers: priv.json path required")
	}
	dec, err := LoadDecide(decidePath)
	if err != nil {
		return nil, err
	}
	if err := dec.unknown(); err != nil {
		return nil, err
	}
	priv, err := LoadPriv(privPath)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(metaPath)
	if err != nil {
		return nil, err
	}
	var idx LayerIndex
	if err := json.Unmarshal(data, &idx); err != nil {
		return nil, errors.Wrap(err, "meta.json")
	}
	base := filepath.Dir(metaPath)

	canonPath, err := safeLayerPath(filepath.Dir(base), base, idx.CanonFile)
	if err != nil {
		return nil, err
	}
	canSch, err := loadSchema(canonPath)
	if err != nil {
		return nil, errors.Wrap(err, "canonical")
	}
	canHeaderSHA, err := canonicalHeaderSHA(canonPath)
	if err != nil {
		return nil, err
	}
	var legacy *tl.Schema
	if idx.Legacy != "" {
		legacyPath, err := safeLayerPath(filepath.Dir(base), base, idx.Legacy)
		if err != nil {
			return nil, err
		}
		legacy, err = loadSchema(legacyPath)
		if err != nil {
			return nil, errors.Wrap(err, "legacy")
		}
	}
	legacyMethods, err := loadLegacyMethods(filepath.Join(base, "legacy_methods.json"))
	if err != nil {
		return nil, err
	}
	ensureCanonicalLegacy(canSch, legacyMethods)
	if err := checkUniqueDefs(canSch, idx.CanonFile); err != nil {
		return nil, err
	}

	u := &Uni{
		Meta:   idx,
		Canon:  idx.Canon,
		CanSch: canSch,
		CanIdx: newIdx(canSch),
		Dec:    dec,
		Priv:   priv,
		Legacy: legacyMethods,
	}
	for _, it := range priv.Items {
		id, err := strconv.ParseUint(it.ID, 16, 32)
		if err != nil {
			return nil, fmt.Errorf("priv %s: bad id %q: %w", it.Name, it.ID, err)
		}
		if can, ok := u.CanIdx.byID[uint32(id)]; ok {
			return nil, fmt.Errorf("priv %s: id %s collides with canonical %s", it.Name, it.ID, can.Key)
		}
	}
	sort.Slice(idx.Layers, func(i, j int) bool { return idx.Layers[i].N < idx.Layers[j].N })
	for _, m := range idx.Layers {
		p, err := safeLayerPath(base, base, m.File)
		if err != nil {
			return nil, err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		if m.SHA == "" {
			return nil, fmt.Errorf("%s: missing sha in meta.json", m.File)
		}
		sum := sha256.Sum256(raw)
		if got := hex.EncodeToString(sum[:]); got != m.SHA {
			return nil, errors.Errorf("%s: sha mismatch %s != %s", m.File, got, m.SHA)
		}
		if m.Bytes != 0 && len(raw) != m.Bytes {
			return nil, errors.Errorf("%s: bytes mismatch %d != %d", m.File, len(raw), m.Bytes)
		}
		s, err := tl.Parse(bytes.NewReader(raw))
		if err != nil {
			return nil, errors.Wrapf(err, "parse %s", m.File)
		}
		if legacy != nil {
			mergeSchema(s, legacy)
		}
		if err := applyLegacyMethods(s, Layer(m.N), legacyMethods); err != nil {
			return nil, err
		}
		if err := checkUniqueDefs(s, m.File); err != nil {
			return nil, err
		}
		s.Layer = int(m.N)
		u.Layers = append(u.Layers, &LayerSpec{
			Meta: m,
			Sch:  s,
			Idx:  newIdx(s),
		})
	}
	if len(u.Layers) == 0 {
		return nil, errors.New("no layers")
	}
	lastLayer := u.Layers[len(u.Layers)-1]
	if lastLayer.Meta.SHA != canHeaderSHA {
		return nil, fmt.Errorf("last layer %s sha %s != canonical header sha %s",
			lastLayer.Meta.File, lastLayer.Meta.SHA, canHeaderSHA)
	}
	if err := u.check(); err != nil {
		return nil, err
	}
	return u, nil
}

// check verifies canonical parity and id collisions.
func (u *Uni) check() error {
	last := u.Layers[len(u.Layers)-1]
	if last.Meta.N != u.Canon {
		return errors.Errorf("last layer %d != canon %d", last.Meta.N, u.Canon)
	}
	for _, k := range u.CanIdx.keys {
		a := u.CanIdx.byKey[k]
		b, ok := last.Idx.byKey[k]
		if !ok {
			if u.isLegacyKey(k) {
				continue
			}
			return errors.Errorf("canon has %s, last layer does not", k)
		}
		if a.Def.ID != b.Def.ID {
			return errors.Errorf("%s: canon id %x, layer id %x", k, a.Def.ID, b.Def.ID)
		}
	}
	for i := 1; i < len(u.Layers); i++ {
		if u.Layers[i].Meta.N <= u.Layers[i-1].Meta.N {
			return errors.Errorf("layer order: %d after %d", u.Layers[i].Meta.N, u.Layers[i-1].Meta.N)
		}
	}
	for _, lm := range u.Legacy {
		can, ok := u.CanIdx.Get(lm.Key)
		if !ok {
			return fmt.Errorf("legacy method %s missing from canonical schema", lm.Key)
		}
		if !sameDefShape(can.Def, lm.Def) || can.Def.ID != lm.Def.ID {
			return fmt.Errorf("legacy method %s canonical shape or id mismatch", lm.Key)
		}
		if _, ok := last.Idx.byID[lm.Def.ID]; ok {
			return fmt.Errorf("legacy method %s: canonical profile %d must not define legacy wire id %08x", lm.Key, last.Meta.N, lm.Def.ID)
		}
		defined := 0
		for _, spec := range u.Layers {
			d, ok := spec.Idx.byKey[lm.Key]
			if !ok {
				continue
			}
			defined++
			if !sameDefShape(d.Def, lm.Def) || d.Def.ID != lm.Def.ID {
				return fmt.Errorf("legacy method %s: layer %d shape or id mismatch", lm.Key, spec.Meta.N)
			}
		}
		if defined == 0 {
			return fmt.Errorf("legacy method %s: wire id %08x not defined by any historical layer", lm.Key, lm.Def.ID)
		}
	}
	return nil
}

// LayerOf returns layer spec by number.
func (u *Uni) LayerOf(n Layer) *LayerSpec {
	for _, l := range u.Layers {
		if l.Meta.N == n {
			return l
		}
	}
	return nil
}

// CanonKeys returns sorted canonical definition keys.
func (u *Uni) CanonKeys() []string { return u.CanIdx.keys }

// CanonDef returns canonical definition.
func (u *Uni) CanonDef(key string) (*tl.Definition, bool) {
	d, ok := u.CanIdx.Get(key)
	if !ok {
		return nil, false
	}
	out := d.Def
	return &out, true
}

// LayerDef returns layer definition.
func (u *Uni) LayerDef(n Layer, key string) (*tl.Definition, bool) {
	spec := u.LayerOf(n)
	if spec == nil {
		return nil, false
	}
	d, ok := spec.Idx.Get(key)
	if !ok {
		return nil, false
	}
	out := d.Def
	return &out, true
}

// ClassGoName returns canonical Go type for a TL type.
func (u *Uni) ClassGoName(tlName string) (string, bool) {
	members := u.CanIdx.Members(tlName)
	if len(members) == 0 {
		return "", false
	}
	if len(members) == 1 {
		d := members[0].Def
		return namespacedName(d.Name, d.Namespace), false
	}
	parts := strings.Split(tlName, ".")
	name := parts[len(parts)-1]
	ns := parts[:len(parts)-1]
	return namespacedName(name, ns) + "Class", true
}

// LayerKeys returns sorted layer keys.
func (u *Uni) LayerKeys(n Layer) []string {
	spec := u.LayerOf(n)
	if spec == nil {
		return nil
	}
	return spec.Idx.keys
}

func (u *Uni) String() string {
	return fmt.Sprintf("canon=%d layers=%d defs=%d", u.Canon, len(u.Layers), len(u.CanIdx.keys))
}
