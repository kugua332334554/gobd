package gen

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/go-faster/errors"
	"github.com/gotd/tl"
)

// LegacyMethod promotes a historical official constructor whose replacement
// changed field semantics into its own canonical method.
type LegacyMethod struct {
	Name       string `json:"name"`
	WireID     string `json:"wire_id"`
	Definition string `json:"definition"`
	Note       string `json:"note,omitempty"`

	Def tl.Definition `json:"-"`
	Key string        `json:"-"`
}

// LegacyFile is legacy_methods.json.
type LegacyFile struct {
	Ver   int            `json:"ver"`
	Note  string         `json:"note,omitempty"`
	Items []LegacyMethod `json:"items"`
}

func loadLegacyMethods(path string) ([]LegacyMethod, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, errors.Wrap(err, "legacy_methods.json")
	}
	var file LegacyFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, errors.Wrap(err, "legacy_methods.json")
	}
	out := make([]LegacyMethod, 0, len(file.Items))
	for i := range file.Items {
		m := &file.Items[i]
		if strings.TrimSpace(m.Name) == "" || strings.TrimSpace(m.Definition) == "" {
			return nil, fmt.Errorf("legacy_methods: item %d missing name or definition", i)
		}
		if err := m.Def.Parse(m.Definition); err != nil {
			return nil, errors.Wrapf(err, "legacy_methods %s", m.Name)
		}
		if got := definitionType(m.Def); got != m.Name {
			return nil, fmt.Errorf("legacy_methods: definition name %q != declared %q", got, m.Name)
		}
		if m.WireID != "" {
			id, err := strconv.ParseUint(strings.TrimPrefix(m.WireID, "0x"), 16, 32)
			if err != nil {
				return nil, fmt.Errorf("legacy_methods %s: bad wire_id %q", m.Name, m.WireID)
			}
			if uint32(id) != m.Def.ID {
				return nil, fmt.Errorf("legacy_methods %s: wire_id %08x != definition id %08x", m.Name, uint32(id), m.Def.ID)
			}
		} else {
			m.WireID = fmt.Sprintf("%08x", m.Def.ID)
		}
		m.Key = definitionType(m.Def)
		out = append(out, *m)
	}
	return out, nil
}

// sameDefShape compares params and result ignoring the definition name.
func sameDefShape(a, b tl.Definition) bool {
	if a.Base != b.Base || a.Type.String() != b.Type.String() {
		return false
	}
	if len(a.GenericParams) != len(b.GenericParams) {
		return false
	}
	for i := range a.GenericParams {
		if a.GenericParams[i] != b.GenericParams[i] {
			return false
		}
	}
	if len(a.Params) != len(b.Params) {
		return false
	}
	for i := range a.Params {
		ap, bp := a.Params[i], b.Params[i]
		if ap.Name != bp.Name || ap.Flags != bp.Flags || ap.Type.String() != bp.Type.String() {
			return false
		}
		if (ap.Flag == nil) != (bp.Flag == nil) {
			return false
		}
		if ap.Flag != nil && (ap.Flag.Name != bp.Flag.Name || ap.Flag.Index != bp.Flag.Index) {
			return false
		}
	}
	return true
}

// applyLegacyMethods renames historical definitions matching a legacy wire
// id to their promoted method name. Profiles that do not define the wire id
// are left unchanged.
func applyLegacyMethods(s *tl.Schema, layer Layer, methods []LegacyMethod) error {
	for _, m := range methods {
		for i := range s.Definitions {
			d := &s.Definitions[i].Definition
			if d.ID != m.Def.ID {
				continue
			}
			if !sameDefShape(*d, m.Def) {
				return fmt.Errorf("layer %d: legacy method %s wire %08x has different shape (%s vs %s)",
					layer, m.Name, m.Def.ID, d.String(), m.Def.String())
			}
			d.Name = m.Def.Name
			d.Namespace = append([]string(nil), m.Def.Namespace...)
		}
	}
	return nil
}

// ensureCanonicalLegacy adds promoted legacy methods missing from the
// canonical schema snapshot.
func ensureCanonicalLegacy(s *tl.Schema, methods []LegacyMethod) {
	for _, m := range methods {
		found := false
		for _, d := range s.Definitions {
			if d.Definition.ID == m.Def.ID {
				found = true
				break
			}
		}
		if !found {
			s.Definitions = append(s.Definitions, tl.SchemaDefinition{
				Definition: m.Def,
				Category:   tl.CategoryFunction,
			})
		}
	}
}

// isLegacyKey reports whether key names a promoted legacy method.
func (u *Uni) isLegacyKey(key string) bool {
	for _, m := range u.Legacy {
		if m.Key == key {
			return true
		}
	}
	return false
}


func schemaSupportsLegacy(s *tl.Schema, m LegacyMethod) bool {
	defined := map[string]bool{}//defined集合
	for _, sd := range s.Definitions {
		defined[sd.Definition.Type.String()] = true
	}
	//递归类型检查
	var checkType func(tl.Type) bool
	checkType = func(t tl.Type) bool {
		//如果存在GenericArg
		if t.GenericArg != nil {
			if !checkType(*t.GenericArg) {
				return false//则整体false
			}
		}
		if t.GenericRef {//if泛型引用本身
			return true//支持
		}
		//去除包装
		base := deref(t)

		//不是类型引用
		if !isClassRef(base) {
			return true
		}
		return defined[base.String()]
	}
	for _, p := range m.Def.Params {
		if p.Flags {
			continue
		}
		if !checkType(p.Type) {
			return false
		}
	}
	return checkType(m.Def.Type)
}

// InjectLegacyMethods adds promoted legacy methods from
// <schema-dir>/layers/legacy_methods.json into a parsed canonical schema
// before code generation.
func InjectLegacyMethods(schemaPath string, s *tl.Schema) error {
	if schemaPath == "" || s == nil {
		return nil
	}
	dir := filepath.Dir(schemaPath)
	methods, err := loadLegacyMethods(filepath.Join(dir, "layers", "legacy_methods.json"))
	if err != nil {
		return err
	}
	//encrypted schema没InputSavedStarGift这个class
	for _, m := range methods {
		if !schemaSupportsLegacy(s, m) {//use schemaSupportsLegacy
			continue
		}
		ensureCanonicalLegacy(s, []LegacyMethod{m})
	}
	return nil
}
