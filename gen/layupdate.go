package gen

import "sort"

func updateActionConstant(action string) string {
	switch action {
	case "drop":
		return "DecisionDrop"
	case "reject":
		return "DecisionReject"
	default:
		return ""
	}
}

// updateFile emits UpdateDecision from decide.json update rules.
func (l *LayGen) updateFile(pkg string) []byte {
	byLayer := map[Layer][]UpdateRule{}
	for _, rule := range l.U.Dec.Updates {
		for _, lay := range rule.Layers {
			byLayer[lay] = append(byLayer[lay], rule)
		}
	}
	layers := make([]int, 0, len(byLayer))
	for lay := range byLayer {
		layers = append(layers, int(lay))
	}
	sort.Ints(layers)

	f := newFile(pkg, "")
	f.p("// UpdateDecision reports the decision for an update constructor at layer l.\n")
	f.p("func UpdateDecision(l Layer, id uint32) Decision {\n")
	f.p("\tswitch l {\n")
	for _, n := range layers {
		lay := Layer(n)
		rules := byLayer[lay]
		sort.SliceStable(rules, func(i, j int) bool { return rules[i].Name < rules[j].Name })
		f.p("\tcase L%d:\n", lay)
		f.p("\t\tswitch id {\n")
		for _, rule := range rules {
			constName := l.SymConst(rule.Name)
			action := updateActionConstant(rule.Do)
			if constName == "" || action == "" {
				continue
			}
			f.p("\t\tcase uint32(%s):\n", constName)
			if rule.Note != "" {
				f.p("\t\t\treturn Decision{Action: %s, Rule: %q, Note: %q}\n", action, rule.Rule, rule.Note)
			} else {
				f.p("\t\t\treturn Decision{Action: %s, Rule: %q}\n", action, rule.Rule)
			}
		}
		f.p("\t\t}\n")
	}
	f.p("\t}\n")
	f.p("\treturn Decision{Action: DecisionAllow, Rule: \"default\"}\n")
	f.p("}\n")
	return f.bytes()
}
