package gen

import (
	"strings"

	"github.com/gotd/tl"
)

func resultPrimKind(t tl.Type) (uint8, bool) {
	name := strings.ToLower(t.Name)
	switch name {
	case "int", "int32":
		return 1, true
	case "long", "int64":
		return 2, true
	case "int53":
		return 3, true
	case "int128":
		return 4, true
	case "int256":
		return 5, true
	case "double":
		return 6, true
	case "string":
		return 7, true
	case "bytes":
		return 8, true
	case "bool":
		return 9, true
	}
	return 0, false
}

// classifyResult classifies one method result type for an exact layer.
func classifyResult(t tl.Type) (kind string, prim uint8) {
	vec := false
	for t.GenericArg != nil && (t.Name == "vector" || t.Name == "Vector") {
		vec = true
		t = *t.GenericArg
	}
	if t.GenericRef {
		return "resultUnchecked", 0
	}
	if p, ok := resultPrimKind(t); ok {
		if vec {
			return "resultVectorPrimitive", p
		}
		return "resultPrimitive", p
	}
	if isClassRef(t) {
		if vec {
			return "resultVector", 0
		}
		return "resultBoxed", 0
	}
	return "resultUnchecked", 0
}

// resultPlanFile emits per-layer method result plan kinds.
func (l *LayGen) resultPlanFile(pkg string) []byte {
	f := newFile(pkg, "")
	f.p("// ResultKind describes how a method result is encoded for a layer.\n")
	f.p("type ResultKind uint8\n\n")
	f.p("const (\n")
	f.p("\tResultUnchecked ResultKind = iota\n")
	f.p("\tResultBoxed\n")
	f.p("\tResultVector\n")
	f.p("\tResultPrimitive\n")
	f.p("\tResultVectorPrimitive\n")
	f.p(")\n\n")
	f.p("// Internal compatibility aliases retained for existing package code/tests.\n")
	f.p("type resultKind = ResultKind\n\n")
	f.p("const (\n")
	f.p("\tresultUnchecked = ResultUnchecked\n")
	f.p("\tresultBoxed = ResultBoxed\n")
	f.p("\tresultVector = ResultVector\n")
	f.p("\tresultPrimitive = ResultPrimitive\n")
	f.p("\tresultVectorPrimitive = ResultVectorPrimitive\n")
	f.p(")\n\n")
	f.p("// resultPlanAt returns the result plan for one exact layer method.\n")
	f.p("func resultPlanAt(l Layer, m Sym) (ResultKind, uint8, bool) {\n")
	f.p("\tswitch l {\n")
	for _, spec := range l.U.Layers {
		f.p("\tcase L%d:\n\t\tswitch m {\n", spec.Meta.N)
		for _, key := range l.U.CanIdx.keys {
			can := l.U.CanIdx.byKey[key]
			if !can.IsFunc() {
				continue
			}
			lay, ok := spec.Idx.Get(key)
			if !ok {
				continue
			}
			kind, prim := classifyResult(lay.Def.Type)
			checked := kind != "resultUnchecked"
			f.p("\t\tcase %s:\n\t\t\treturn %s, %d, %v\n", l.SymConst(key), kind, prim, checked)
		}
		f.p("\t\t}\n")
	}
	f.p("\t}\n\treturn resultUnchecked, 0, false\n}\n")
	return f.bytes()
}
