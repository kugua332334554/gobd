package gen

import (
	"fmt"
	"sort"
)

// resPairs builds method result membership.
func (l *LayGen) resPairs() ([]uint64, []uint32) {
	var out []uint64
	seen := map[uint32]bool{}
	for _, key := range l.U.CanIdx.keys {
		d := l.U.CanIdx.byKey[key]
		if !d.IsFunc() {
			continue
		}
		class := d.Def.Type
		for class.GenericArg != nil && (class.Name == "vector" || class.Name == "Vector") {
			class = *class.GenericArg
		}
		if class.GenericRef || !isClassRef(class) {
			continue
		}
		members := l.U.CanIdx.Members(class.String())
		if len(members) == 0 {
			continue
		}
		m := uint64(d.Def.ID)
		seen[d.Def.ID] = true
		for _, mem := range members {
			out = append(out, m<<32|uint64(mem.Def.ID))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	methods := make([]uint32, 0, len(seen))
	for id := range seen {
		methods = append(methods, id)
	}
	sort.Slice(methods, func(i, j int) bool { return methods[i] < methods[j] })
	return out, methods
}

// resPairsAt builds method result membership available in one exact layer.
func (l *LayGen) resPairsAt(spec *LayerSpec) ([]uint64, []uint32) {
	var out []uint64
	seen := map[uint32]bool{}
	for _, key := range l.U.CanIdx.keys {
		can := l.U.CanIdx.byKey[key]
		if !can.IsFunc() {
			continue
		}
		class := can.Def.Type
		for class.GenericArg != nil && (class.Name == "vector" || class.Name == "Vector") {
			class = *class.GenericArg
		}
		if class.GenericRef || !isClassRef(class) {
			continue
		}
		canMembers := l.U.CanIdx.Members(class.String())
		if len(canMembers) == 0 {
			continue
		}
		methodID := uint64(can.Def.ID)
		seen[can.Def.ID] = true
		lay, ok := spec.Idx.Get(key)
		if !ok {
			continue
		}
		lclass := lay.Def.Type
		for lclass.GenericArg != nil && (lclass.Name == "vector" || lclass.Name == "Vector") {
			lclass = *lclass.GenericArg
		}
		if lclass.GenericRef || !isClassRef(lclass) {
			continue
		}
		for _, mem := range spec.Idx.Members(lclass.String()) {
			cm, ok := l.U.CanIdx.Get(mem.Key)
			if !ok {
				continue
			}
			out = append(out, methodID<<32|uint64(cm.Def.ID))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	out = compactUint64(out)
	methods := make([]uint32, 0, len(seen))
	for id := range seen {
		methods = append(methods, id)
	}
	sort.Slice(methods, func(i, j int) bool { return methods[i] < methods[j] })
	return out, methods
}

func compactUint64(in []uint64) []uint64 {
	if len(in) < 2 {
		return in
	}
	out := in[:1]
	for _, v := range in[1:] {
		if v != out[len(out)-1] {
			out = append(out, v)
		}
	}
	return out
}

func emitResTable(f *file, name string, pairs []uint64, methods []uint32) {
	f.p("var %sPairs = []uint64{\n", name)
	for _, p := range pairs {
		f.p("\t0x%016x,\n", p)
	}
	f.p("}\n\n")
	f.p("var %sMethods = []uint32{\n", name)
	for _, m := range methods {
		f.p("\t0x%08x,\n", m)
	}
	f.p("}\n\n")
}

// resFile emits result checks.
func (l *LayGen) resFile(pkg string) []byte {
	f := newFile(pkg, imports("\"sort\""))
	pairs, methods := l.resPairs()
	f.p("// resPairs lists method results.\n")
	f.p("var resPairs = []uint64{\n")
	for _, p := range pairs {
		f.p("\t0x%016x,\n", p)
	}
	f.p("}\n\n")
	f.p("// resMethods lists checked methods.\n")
	f.p("var resMethods = []uint32{\n")
	for _, m := range methods {
		f.p("\t0x%08x,\n", m)
	}
	f.p("}\n\n")
	f.p("// resAny reports unchecked method.\n")
	f.p("func resAny(m Sym) bool {\n")
	f.p("\tn := sort.Search(len(resMethods), func(i int) bool { return resMethods[i] >= uint32(m) })\n")
	f.p("\treturn !(n < len(resMethods) && resMethods[n] == uint32(m))\n}\n\n")
	f.p("// resOK checks result class.\n")
	f.p("func resOK(m Sym, id uint32) bool {\n")
	f.p("\tv := uint64(m)<<32 | uint64(id)\n")
	f.p("\tn := sort.Search(len(resPairs), func(i int) bool { return resPairs[i] >= v })\n")
	f.p("\treturn n < len(resPairs) && resPairs[n] == v\n}\n\n")

	f.p("// Per-layer result membership tables.\n")
	for _, spec := range l.U.Layers {
		lp, lm := l.resPairsAt(spec)
		emitResTable(f, fmt.Sprintf("resL%d", spec.Meta.N), lp, lm)
	}
	f.p("// resOKAt checks result class membership for an exact layer.\n")
	f.p("func resOKAt(l Layer, m Sym, id uint32) bool {\n")
	f.p("\tvar pairs []uint64\n\tvar methods []uint32\n")
	f.p("\tswitch l {\n")
	for _, spec := range l.U.Layers {
		f.p("\tcase L%d:\n\t\tpairs, methods = resL%dPairs, resL%dMethods\n", spec.Meta.N, spec.Meta.N, spec.Meta.N)
	}
	f.p("\tdefault:\n\t\treturn false\n\t}\n")
	f.p("\tn := sort.Search(len(methods), func(i int) bool { return methods[i] >= uint32(m) })\n")
	f.p("\tif !(n < len(methods) && methods[n] == uint32(m)) {\n\t\treturn true\n\t}\n")
	f.p("\tv := uint64(m)<<32 | uint64(id)\n")
	f.p("\tn = sort.Search(len(pairs), func(i int) bool { return pairs[i] >= v })\n")
	f.p("\treturn n < len(pairs) && pairs[n] == v\n}\n")
	return f.bytes()
}
