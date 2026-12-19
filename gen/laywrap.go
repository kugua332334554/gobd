package gen

import (
	"fmt"

	"github.com/gotd/tl"
)

// wrappers lists generic envelopes.
func (l *LayGen) wrappers() []*layDef {
	var out []*layDef
	for _, key := range l.U.CanIdx.keys {
		d := l.U.CanIdx.byKey[key]
		if !d.IsFunc() || len(d.Def.GenericParams) != 1 {
			continue
		}
		if d.Def.Type.Name != d.Def.GenericParams[0] {
			continue
		}
		generic := false
		for _, p := range d.Def.Params {
			if p.Type.GenericRef {
				generic = true
				break
			}
		}
		if generic {
			out = append(out, d)
		}
	}
	return out
}

// wrapFile emits envelope tables.
func (l *LayGen) wrapFile(pkg string) []byte {
	l.wrapErr = nil
	f := newFile(pkg, layImports())
	ws := l.wrappers()
	f.p("// wrapMax bounds envelope depth.\n")
	f.p("const wrapMax = 16\n\n")
	f.p("// wrapOf maps sym to envelope index.\n")
	f.p("func wrapOf(s Sym) int {\n\tswitch s {\n")
	for i, w := range ws {
		f.p("\tcase %s:\n\t\treturn %d\n", l.SymConst(w.Key), i)
	}
	f.p("\t}\n\treturn -1\n}\n\n")
	f.p("// wrapRead reads one envelope prefix and its structured fields.\n")
	f.p("func wrapRead(i int, b *bin.Buffer, l Layer) (int, bool, map[string]wrapFieldValue, error) {\n\tswitch i {\n")
	for i := range ws {
		f.p("\tcase %d:\n\t\treturn wrapReadZ%d(b, l)\n", i, i)
	}
	f.p("\t}\n\treturn 0, false, nil, ErrNoPlan\n}\n\n")
	f.p("// wrapSkip skips envelope prefix.\n")
	f.p("func wrapSkip(i int, b *bin.Buffer, l Layer) (int, bool, error) {\n\tlay, has, _, err := wrapRead(i, b, l)\n\treturn lay, has, err\n}\n\n")
	f.p("// wrapName returns TL name.\n")
	f.p("func wrapName(i int) string {\n\tswitch i {\n")
	for i := range ws {
		f.p("\tcase %d:\n\t\treturn %q\n", i, ws[i].Key)
	}
	f.p("\t}\n\treturn \"\"\n}\n\n")
	for i, w := range ws {
		l.emitWrap(f, i, w)
	}
	return f.bytes()
}

// emitWrap emits one envelope prefix reader with structured field values.
func (l *LayGen) emitWrap(f *file, idx int, d *layDef) {
	f.p("// wrapReadZ%d 解包裹\n", idx)
	f.p("func wrapReadZ%d(b *bin.Buffer, l Layer) (int, bool, map[string]wrapFieldValue, error) {\n", idx)
	f.p("\tvar got int\n\tvar has bool\n")
	f.p("\tfields := map[string]wrapFieldValue{}\n")
	names := flagsVars(d)
	for i := range names {
		f.p("\tvar fl%d uint32\n", i)
	}
	vi := 0
	for _, p := range d.Def.Params {
		if p.Type.GenericRef {
			continue
		}
		if p.Flags {
			f.p("\t{\n\t\tx, err := b.Uint32()\n\t\tif err != nil {\n\t\t\treturn 0, false, nil, err\n\t\t}\n\t\t%s = x\n\t}\n",
				flagVar(names, p.Name))
			continue
		}
		name := p.Name
		open := false
		if p.Flag != nil {
			if p.Type.Name == "true" && p.Type.GenericArg == nil {
				f.p("\tfields[%q] = wrapFieldValue{value: %s&(1<<%d) != 0, present: %s&(1<<%d) != 0}\n",
					name, flagVar(names, p.Flag.Name), p.Flag.Index, flagVar(names, p.Flag.Name), p.Flag.Index)
				continue
			}
			f.p("\tfields[%q] = wrapFieldValue{}\n", name)
			f.p("\tif %s&(1<<%d) != 0 {\n", flagVar(names, p.Flag.Name), p.Flag.Index)
			open = true
		}
		if p.Name == "layer" && p.Type.Name == "int" && p.Flag == nil {
			f.p("\t{\n\t\tx, err := b.Int()\n")
			f.p("\t\tif err != nil {\n\t\t\treturn 0, false, nil, err\n\t\t}\n")
			f.p("\t\tgot = x\n\t\thas = true\n\t\tfields[%q] = wrapFieldValue{value: x, present: true}\n\t}\n", name)
			if open {
				f.p("\t}\n")
			}
			continue
		}
		vi++
		if err := l.emitWrapReadValue(f, p.Type, name, vi, open); err != nil {
			l.wrapErr = fmt.Errorf("wrapper %s field %s: %w", d.Key, name, err)
			return
		}
		if open {
			f.p("\t}\n")
		}
	}
	f.p("\treturn got, has, fields, nil\n}\n\n")
}

func (l *LayGen) emitWrapReadValue(f *file, t tl.Type, name string, vi int, inIf bool) error {
	ind := "\t"
	if inIf {
		ind = "\t\t"
	}
	v := fmt.Sprintf("v%d", vi)
	if t.GenericArg != nil && (t.Name == "vector" || t.Name == "Vector") {
		if t.Name == "vector" {
			f.p("%sn, err := b.Int()\n", ind)
		} else {
			f.p("%sn, err := b.VectorHeader()\n", ind)
		}
		f.p("%sif err != nil {\n%s\treturn 0, false, nil, err\n%s}\n", ind, ind, ind)
		f.p("%sif n < 0 || n > 1<<16 || n > len(b.Buf) {\n%s\treturn 0, false, nil, ErrLimit\n%s}\n", ind, ind, ind)
		elem := *t.GenericArg
		ename := elem.String()
		if isClassRef(elem) {
			f.p("%s%s := make([]bin.Object, 0, n%%bin.PreallocateLimit)\n", ind, v)
			f.p("%sfor i := 0; i < n; i++ {\n", ind)
			f.p("%s\tx, err := getObj(b, l)\n", ind)
			f.p("%s\tif err != nil {\n%s\t\treturn 0, false, nil, err\n%s\t}\n", ind, ind, ind)
			f.p("%s\t%s = append(%s, x)\n%s}\n", ind, v, v, ind)
			f.p("%sfields[%q] = wrapFieldValue{value: %s, present: %s}\n", ind, name, v, "true")
			return nil
		}
		if elem.Percent {
			ename = ename[1:]
		}
		var elemType, readExpr string
		switch ename {
		case "int", "int32":
			elemType, readExpr = "int", "b.Int()"
		case "long", "int64":
			elemType, readExpr = "int64", "b.Long()"
		case "string":
			elemType, readExpr = "string", "b.String()"
		case "bytes":
			elemType, readExpr = "[]byte", "b.Bytes()"
		case "double":
			elemType, readExpr = "float64", "b.Double()"
		case "Bool", "bool":
			elemType, readExpr = "bool", "b.Bool()"
		default:
			return fmt.Errorf("wrap vector elem %s", elem.String())
		}
		f.p("%s%s := make([]%s, 0, n%%bin.PreallocateLimit)\n", ind, v, elemType)
		f.p("%sfor i := 0; i < n; i++ {\n", ind)
		f.p("%s\tx, err := %s\n", ind, readExpr)
		f.p("%s\tif err != nil {\n%s\t\treturn 0, false, nil, err\n%s\t}\n", ind, ind, ind)
		f.p("%s\t%s = append(%s, x)\n%s}\n", ind, v, v, ind)
		f.p("%sfields[%q] = wrapFieldValue{value: %s, present: true}\n", ind, name, v)
		return nil
	}
	if isClassRef(t) {
		f.p("%s%s, err := getObj(b, l)\n", ind, v)
		f.p("%sif err != nil {\n%s\treturn 0, false, nil, err\n%s}\n", ind, ind, ind)
		f.p("%sfields[%q] = wrapFieldValue{value: %s, present: true}\n", ind, name, v)
		return nil
	}
	ename := t.String()
	if t.Percent {
		ename = ename[1:]
	}
	var readExpr string
	switch ename {
	case "int", "int32":
		readExpr = "b.Int()"
	case "int53":
		readExpr = "b.Int53()"
	case "long", "int64":
		readExpr = "b.Long()"
	case "double":
		readExpr = "b.Double()"
	case "string":
		readExpr = "b.String()"
	case "bytes":
		readExpr = "b.Bytes()"
	case "Bool", "bool", "true", "false":
		readExpr = "b.Bool()"
	case "int128":
		readExpr = "b.Int128()"
	case "int256":
		readExpr = "b.Int256()"
	default:
		return fmt.Errorf("wrap field %s type %s", name, t.String())
	}
	f.p("%s%s, err := %s\n", ind, v, readExpr)
	f.p("%sif err != nil {\n%s\treturn 0, false, nil, err\n%s}\n", ind, ind, ind)
	f.p("%sfields[%q] = wrapFieldValue{value: %s, present: true}\n", ind, name, v)
	return nil
}

// emitWrapSkip skips one value.
func (l *LayGen) emitWrapSkip(f *file, t tl.Type, ind string) {
	if t.GenericArg != nil && (t.Name == "vector" || t.Name == "Vector") {
		if t.Name == "vector" {
			f.p("%sn, err := b.Int()\n", ind)
		} else {
			f.p("%sn, err := b.VectorHeader()\n", ind)
		}
		f.p("%sif err != nil {\n%s\treturn 0, false, err\n%s}\n", ind, ind, ind)
		f.p("%sfor i := 0; i < n; i++ {\n", ind)
		l.emitWrapSkip(f, *t.GenericArg, ind+"\t")
		f.p("%s}\n", ind)
		return
	}
	if isClassRef(t) {
		f.p("%sif err := skipObj(b, l); err != nil {\n%s\treturn 0, false, err\n%s}\n", ind, ind, ind)
		return
	}
	name := t.String()
	if t.Percent {
		name = name[1:]
	}
	f.p("%sif err := skipPrim(b, %q); err != nil {\n%s\treturn 0, false, err\n%s}\n",
		ind, name, ind, ind)
}

// wrapperNames helps audit.
func wrapperNames(ws []*layDef) []string {
	out := make([]string, 0, len(ws))
	for _, w := range ws {
		out = append(out, w.Key)
	}
	return out
}

var _ = fmt.Sprintf
