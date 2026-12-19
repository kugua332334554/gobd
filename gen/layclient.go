package gen

import (
	"fmt"
	"strings"
)

// privPascal mirrors cmd/layandroid field naming for privately generated
// types.
func privPascal(s string) string {
	var b strings.Builder
	up := true
	for _, r := range s {
		if r == '_' {
			up = true
			continue
		}
		if up {
			b.WriteString(strings.ToUpper(string(r)))
			up = false
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func validatePrivConverterType(conv, src, dst string) error {
	wantSrc, wantDst := "", ""
	switch conv {
	case "vector_int_to_input_message_id":
		wantSrc, wantDst = "Vector<int>", "Vector<InputMessage>"
	case "long_to_input_user":
		wantSrc, wantDst = "long", "InputUser"
	case "input_channel_to_input_peer":
		wantSrc, wantDst = "InputChannel", "InputPeer"
	case "input_theme_settings_to_vector":
		wantSrc, wantDst = "InputThemeSettings", "Vector<InputThemeSettings>"
	default:
		return fmt.Errorf("unknown converter %q", conv)
	}
	if src != wantSrc || dst != wantDst {
		return fmt.Errorf("converter %q requires %s -> %s, got %s -> %s", conv, wantSrc, wantDst, src, dst)
	}
	return nil
}

func validPrivDefaultExpr(expr string) bool {
	switch strings.TrimSpace(expr) {
	case "", "true", "false", "nil", `""`:
		return true
	}
	return false
}

// validatePrivOverlays checks field maps, converters, presence-sensitive
// fields and explicit defaults against priv.tl and the canonical schema.
func (l *LayGen) validatePrivOverlays() error {
	for _, it := range l.U.Priv.Named() {
		if it.Canonical == "" {
			continue
		}
		can, ok := l.U.CanIdx.Get(it.Canonical)
		if !ok {
			return fmt.Errorf("priv %s: unknown canonical method %q", it.Name, it.Canonical)
		}
		id, err := parsePrivID(it.ID)
		if err != nil {
			return fmt.Errorf("priv %s: %w", it.Name, err)
		}
		srcDef, ok := l.U.Priv.Def(id)
		if !ok {
			return fmt.Errorf("priv %s: missing definition in priv.tl", it.Name)
		}
		srcParams := defParams(srcDef)
		dstParams := defParams(can.Def)
		fromUsed := map[string]bool{}
		toUsed := map[string]bool{}
		for _, fm := range it.Fields {
			sp, ok := srcParams[fm.From]
			if !ok {
				return fmt.Errorf("priv %s: mapped source field %q not in priv.tl", it.Name, fm.From)
			}
			dp, ok := dstParams[fm.To]
			if !ok {
				return fmt.Errorf("priv %s: mapped target field %q not in canonical %s", it.Name, fm.To, it.Canonical)
			}
			if fm.Convert != "" {
				if err := validatePrivConverterType(fm.Convert, sp.Type.String(), dp.Type.String()); err != nil {
					return fmt.Errorf("priv %s field %s->%s: %w", it.Name, fm.From, fm.To, err)
				}
			} else if sp.Type.String() != dp.Type.String() {
				return fmt.Errorf("priv %s field %s->%s: type %s != %s without converter", it.Name, fm.From, fm.To, sp.Type.String(), dp.Type.String())
			}
			fromUsed[fm.From] = true
			toUsed[fm.To] = true
		}
		for _, drop := range it.Drops {
			if _, ok := srcParams[drop]; !ok {
				return fmt.Errorf("priv %s: dropped field %q not in priv.tl", it.Name, drop)
			}
			fromUsed[drop] = true
		}
		for _, name := range orderedParamNames(srcParams) {
			if fromUsed[name] {
				continue
			}
			sp := srcParams[name]
			dp, ok := dstParams[name]
			if !ok {
				return fmt.Errorf("priv %s: source field %q is unmapped", it.Name, name)
			}
			if sp.Type.String() != dp.Type.String() {
				return fmt.Errorf("priv %s: field %q type %s != canonical %s", it.Name, name, sp.Type.String(), dp.Type.String())
			}
			fromUsed[name] = true
			toUsed[name] = true
		}
		for name, val := range it.Defaults {
			if _, ok := dstParams[name]; !ok {
				return fmt.Errorf("priv %s: default for unknown canonical field %q", it.Name, name)
			}
			if !validPrivDefaultExpr(val) {
				return fmt.Errorf("priv %s: unsafe default expression %q for %q", it.Name, val, name)
			}
		}
		for _, name := range orderedParamNames(dstParams) {
			if toUsed[name] {
				continue
			}
			dp := dstParams[name]
			if dp.Flag != nil {
				continue
			}
			if _, ok := it.Defaults[name]; !ok {
				return fmt.Errorf("priv %s: required canonical field %q has no source value or explicit default", it.Name, name)
			}
		}
	}
	return nil
}

func emitAdapterAssign(f *file, ind, dstGo, expr, conv string) {
	switch conv {
	case "vector_int_to_input_message_id":
		f.p("%sdst.%s = ConvertIntIDsToInputMessages(%s)\n", ind, dstGo, expr)
	case "long_to_input_user":
		f.p("%sdst.%s = ConvertUserIDToInputUser(%s)\n", ind, dstGo, expr)
	case "input_channel_to_input_peer":
		f.p("%sconverted, err := ConvertChannelToPeer(%s)\n", ind, expr)
		f.p("%sif err != nil {\n%s\treturn 0, nil, err\n%s}\n", ind, ind, ind)
		f.p("%sdst.%s = converted\n", ind, dstGo)
	case "input_theme_settings_to_vector":
		f.p("%sdst.%s = ConvertThemeSettingsToVector(%s)\n", ind, dstGo, expr)
	default:
		f.p("%sdst.%s = %s\n", ind, dstGo, expr)
	}
}

// emitPrivAdapters writes adaptPrivateRequest into lx_priv_gen.go.
func (l *LayGen) emitPrivAdapters(f *file) {
	f.p("\n// adaptPrivateRequest converts a decoded private request into its canonical request.\n")
	f.p("func adaptPrivateRequest(s Sym, obj bin.Object) (Sym, bin.Object, error) {\n")
	f.p("\to, ok := privOverlayOfSym[s]\n")
	f.p("\tif !ok || o.Canonical == 0 {\n\t\treturn 0, nil, ErrNoPlan\n\t}\n")
	f.p("\tswitch x := obj.(type) {\n")
	for _, it := range l.U.Priv.Named() {
		if it.Canonical == "" {
			continue
		}
		can, _ := l.U.CanIdx.Get(it.Canonical)
		sd, ok := l.structs[it.Canonical]
		if !ok {
			continue
		}
		id, err := parsePrivID(it.ID)
		if err != nil {
			continue
		}
		srcDef, _ := l.U.Priv.Def(id)
		srcParams := defParams(srcDef)
		dstParams := defParams(can.Def)
		dstFields := fieldSet(sd)
		fromUsed := map[string]bool{}
		toUsed := map[string]bool{}
		f.p("\tcase *%s:\n", it.Go)
		f.p("\t\t_ = x\n")
		f.p("\t\tdst, ok := newSym(o.Canonical).(*tg.%s)\n", sd.Name)
		f.p("\t\tif !ok {\n\t\t\treturn 0, nil, ErrMismatch\n\t\t}\n")
		for _, fm := range it.Fields {
			fromUsed[fm.From] = true
			toUsed[fm.To] = true
			sp := srcParams[fm.From]
			dp := dstParams[fm.To]
			srcGo := privPascal(fm.From)
			dstField := dstFields[fm.To]
			dstGo := privPascal(fm.To)
			if dstField != nil {
				dstGo = dstField.Name
			}
			expr := "x." + srcGo
			if sp.Flag != nil {
				flagField := privPascal(sp.Flag.Name)
				bit := sp.Flag.Index
				f.p("\t\tif x.%s.Has(%d) {\n", flagField, bit)
				emitAdapterAssign(f, "\t\t\t", dstGo, expr, fm.Convert)
				if dp.Flag != nil {
					f.p("\t\t\tdst.%s.Set(%d)\n", privPascal(dp.Flag.Name), dp.Flag.Index)
				}
				f.p("\t\t}\n")
				continue
			}
			emitAdapterAssign(f, "\t\t", dstGo, expr, fm.Convert)
			if dp.Flag != nil {
				f.p("\t\tdst.%s.Set(%d)\n", privPascal(dp.Flag.Name), dp.Flag.Index)
			}
		}
		for _, drop := range it.Drops {
			fromUsed[drop] = true
		}
		for _, name := range orderedParamNames(srcParams) {
			if fromUsed[name] {
				continue
			}
			toUsed[name] = true
			sp := srcParams[name]
			dp := dstParams[name]
			dstField := dstFields[name]
			dstGo := privPascal(name)
			if dstField != nil {
				dstGo = dstField.Name
			}
			expr := "x." + privPascal(name)
			if sp.Flag != nil {
				flagField := privPascal(sp.Flag.Name)
				bit := sp.Flag.Index
				f.p("\t\tif x.%s.Has(%d) {\n", flagField, bit)
				f.p("\t\t\tdst.%s = %s\n", dstGo, expr)
				if dp.Flag != nil {
					f.p("\t\t\tdst.%s.Set(%d)\n", privPascal(dp.Flag.Name), dp.Flag.Index)
				}
				f.p("\t\t}\n")
				continue
			}
			f.p("\t\tdst.%s = %s\n", dstGo, expr)
			if dp.Flag != nil {
				f.p("\t\tdst.%s.Set(%d)\n", privPascal(dp.Flag.Name), dp.Flag.Index)
			}
		}
		for _, name := range orderedParamNames(dstParams) {
			if toUsed[name] {
				continue
			}
			dp := dstParams[name]
			if dp.Flag != nil {
				continue
			}
			dstField := dstFields[name]
			dstGo := privPascal(name)
			if dstField != nil {
				dstGo = dstField.Name
			}
			if val, ok := it.Defaults[name]; ok && val != "" {
				f.p("\t\tdst.%s = %s\n", dstGo, val)
			}
		}
		f.p("\t\tif f, ok := interface{}(dst).(interface{ SetFlags() }); ok {\n\t\t\tf.SetFlags()\n\t\t}\n")
		f.p("\t\treturn o.Canonical, dst, nil\n")
	}
	f.p("\t}\n\treturn 0, nil, ErrMismatch\n}\n")
}

func parsePrivID(s string) (uint32, error) {
	var id uint64
	if _, err := fmt.Sscanf(strings.ToLower(strings.TrimPrefix(s, "0x")), "%x", &id); err != nil {
		return 0, fmt.Errorf("bad id %q", s)
	}
	return uint32(id), nil
}
