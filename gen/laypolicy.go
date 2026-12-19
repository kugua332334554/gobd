package gen

import (
	"fmt"
	"regexp"
	"sort"

	"github.com/gotd/tl"
)

// PolicyGap is one difference not covered by a decision or a documented
// default.
type PolicyGap struct {
	Layer Layer  `json:"layer"`
	Key   string `json:"key"`
	Field string `json:"field,omitempty"`
	Kind  string `json:"kind"`
}

// PolicyLayerAudit summarizes policy coverage for one layer.
type PolicyLayerAudit struct {
	N         Layer          `json:"n"`
	Defaults  map[string]int `json:"defaults,omitempty"`
	Decisions map[string]int `json:"decisions,omitempty"`
	Gaps      []PolicyGap    `json:"gaps,omitempty"`
}

// PolicyUpdateRecord is one expanded layer x update obligation record.
type PolicyUpdateRecord struct {
	Layer  Layer  `json:"layer"`
	Name   string `json:"name"`
	Action string `json:"action"`
	Rule   string `json:"rule"`
	Note   string `json:"note,omitempty"`
}

// PolicyAudit is the generation-time policy coverage report.
type PolicyAudit struct {
	Actions           map[string]int       `json:"actions"`
	Defaults          map[string]int       `json:"defaults"`
	UpdateRules       int                  `json:"update_rules"`
	UpdateObligations int                  `json:"update_obligations"`
	UpdateActions     map[string]int       `json:"update_actions,omitempty"`
	UpdateRecords     []PolicyUpdateRecord `json:"update_records,omitempty"`
	Layers            []PolicyLayerAudit   `json:"layers"`
	Gaps              []PolicyGap          `json:"gaps,omitempty"`
	Stale             []string             `json:"stale,omitempty"`
	PrivateOverlays   int                  `json:"private_overlays"`
	PrivateAdaptable  int                  `json:"private_adaptable"`

	staleItemIdx   map[int][]string
	staleUpdateIdx map[int][]string
}

func defParams(d tl.Definition) map[string]tl.Parameter {
	out := make(map[string]tl.Parameter, len(d.Params))
	for _, p := range d.Params {
		if p.Flags || p.Name == "" {
			continue
		}
		out[p.Name] = p
	}
	return out
}

func orderedParamNames(m map[string]tl.Parameter) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var safeDefaultExpr = regexp.MustCompile(`^(|true|false|nil|-?[0-9]+|"(?:[^"\\]|\\.)*"|&?tg\.[A-Za-z0-9_]+(\{\})?)$`)

func validDefaultExpr(expr string) bool {
	return safeDefaultExpr.MatchString(expr)
}

func hasDecisionForField(items []Decision, field string, allowed ...string) bool {
	for _, it := range items {
		if field != "" && it.Field != field && it.Field != "" {
			continue
		}
		for _, d := range allowed {
			if it.Do == d {
				return true
			}
		}
	}
	return false
}

// PolicyAudit checks every layer difference against explicit decisions or
// documented defaults and reports stale decision entries.
func (l *LayGen) PolicyAudit() PolicyAudit {
	a := PolicyAudit{
		Actions:        map[string]int{},
		Defaults:       map[string]int{},
		UpdateActions:  map[string]int{},
		staleItemIdx:   map[int][]string{},
		staleUpdateIdx: map[int][]string{},
	}
	addUpdateStale := func(i int, msg string) {
		a.Stale = append(a.Stale, msg)
		a.staleUpdateIdx[i] = append(a.staleUpdateIdx[i], msg)
	}
	addItemStale := func(i int, msg string) {
		a.Stale = append(a.Stale, msg)
		a.staleItemIdx[i] = append(a.staleItemIdx[i], msg)
	}
	for _, it := range l.U.Dec.Items {
		if it.Do == "" {
			continue
		}
		a.Actions[it.Do]++
	}
	updateSeen := map[string]bool{}
	updatePairs := map[string]bool{}
	for ri, rule := range l.U.Dec.Updates {
		if rule.Do == "" {
			addUpdateStale(ri, fmt.Sprintf("update rule %q layer %v: unresolved skeleton entry (empty action)", rule.Name, rule.Layers))
			continue
		}
		a.UpdateRules++
		if rule.Name == "" || rule.Rule == "" {
			addUpdateStale(ri, fmt.Sprintf("update rule %q: missing name or rule", rule.Name))
			continue
		}
		if can, ok := l.U.CanIdx.Get(rule.Name); !ok || can.Cat != tl.CategoryType || can.Def.Type.String() != "Update" {
			addUpdateStale(ri, fmt.Sprintf("update rule %q: not an update constructor", rule.Name))
			continue
		}
		if len(rule.Layers) == 0 {
			addUpdateStale(ri, fmt.Sprintf("update rule %q: no layers", rule.Name))
			continue
		}
		for _, lay := range rule.Layers {
			spec := l.U.LayerOf(lay)
			if spec == nil {
				addUpdateStale(ri, fmt.Sprintf("update rule %q: unknown layer %d", rule.Name, lay))
				continue
			}
			if _, exists := spec.Idx.Get(rule.Name); exists {
				addUpdateStale(ri, fmt.Sprintf("update rule %q: %s exists in target layer %d", rule.Name, rule.Name, lay))
				continue
			}
			key := fmt.Sprintf("%d:%s", lay, rule.Name)
			if updateSeen[key] {
				addUpdateStale(ri, fmt.Sprintf("update rule %q: duplicate layer %d", rule.Name, lay))
				continue
			}
			updateSeen[key] = true
			updatePairs[key] = true
			a.UpdateObligations++
			a.UpdateActions[rule.Do]++
			a.UpdateRecords = append(a.UpdateRecords, PolicyUpdateRecord{
				Layer:  lay,
				Name:   rule.Name,
				Action: rule.Do,
				Rule:   rule.Rule,
				Note:   rule.Note,
			})
		}
	}
	for _, it := range l.U.Priv.Named() {
		if it.Client != "" {
			a.PrivateOverlays++
		}
		if it.Canonical != "" {
			a.PrivateAdaptable++
		}
	}

	for _, spec := range l.U.Layers {
		for _, key := range l.U.CanIdx.keys {
			can := l.U.CanIdx.byKey[key]
			if can.Def.Type.String() != "Update" {
				continue
			}
			if _, exists := spec.Idx.Get(key); exists {
				continue
			}
			pairKey := fmt.Sprintf("%d:%s", spec.Meta.N, key)
			if !updatePairs[pairKey] {
				gap := PolicyGap{Layer: spec.Meta.N, Key: key, Kind: "update-projection"}
				a.Gaps = append(a.Gaps, gap)
			}
		}
		la := PolicyLayerAudit{
			N:         spec.Meta.N,
			Defaults:  map[string]int{},
			Decisions: map[string]int{},
		}
		for _, it := range l.U.Dec.Items {
			if it.Do == "" {
				continue
			}
			if lay, _, ok := splitDecideKey(it.Key); ok && lay == spec.Meta.N {
				la.Decisions[it.Do]++
			}
		}
		for _, key := range l.U.CanIdx.keys {
			can := l.U.CanIdx.byKey[key]
			decisions := l.U.Dec.At(spec.Meta.N, key)
			if l.U.Dec.Skip(spec.Meta.N, key) {
				continue
			}
			lay, ok := spec.Idx.byKey[key]
			if !ok {
				la.Defaults["unavailable"]++
				continue
			}
			kind := l.reports[spec.Meta.N].Kinds[key]
			if kind == Hook {
				covered := false
				for _, p := range defParams(can.Def) {
					if _, ok := l.U.Dec.Conv(spec.Meta.N, key, p.Name); ok {
						covered = true
						break
					}
				}
				if !covered {
					gap := PolicyGap{Layer: spec.Meta.N, Key: key, Kind: "hook"}
					la.Gaps = append(la.Gaps, gap)
					a.Gaps = append(a.Gaps, gap)
				}
			}
			if can.Def.Type.String() != lay.Def.Type.String() {
				if !hasDecisionForField(decisions, "", "reject", "skip", "adapt", "project", "keep") {
					gap := PolicyGap{Layer: spec.Meta.N, Key: key, Kind: "result"}
					la.Gaps = append(la.Gaps, gap)
					a.Gaps = append(a.Gaps, gap)
				}
			}
			canParams := defParams(can.Def)
			layParams := defParams(lay.Def)
			var missingRequired, extraRequired []string
			for _, name := range orderedParamNames(canParams) {
				p := canParams[name]
				lp, exists := layParams[name]
				if exists {
					if p.Type.String() != lp.Type.String() {
						if _, ok := l.U.Dec.Conv(spec.Meta.N, key, name); !ok {
							gap := PolicyGap{Layer: spec.Meta.N, Key: key, Field: name, Kind: "type"}
							la.Gaps = append(la.Gaps, gap)
							a.Gaps = append(a.Gaps, gap)
						}
					}
					continue
				}
				conditional := p.Flag != nil
				masked := l.U.Dec.Mask(spec.Meta.N, key, name)
				if !conditional {
					rejected := hasDecisionForField(decisions, name, "reject", "reject-if-present")
					if !masked && !rejected {
						missingRequired = append(missingRequired, name)
					}
					continue
				}
				if !masked && !l.U.Dec.RejectIfPresent(spec.Meta.N, key, name) {
					la.Defaults["optional-drop"]++
				}
			}
			for _, name := range orderedParamNames(layParams) {
				p := layParams[name]
				if _, ok := canParams[name]; ok {
					continue
				}
				if p.Flag == nil {
					extraRequired = append(extraRequired, name)
				}
			}
			for _, f := range missingRequired {
				gap := PolicyGap{Layer: spec.Meta.N, Key: key, Field: f, Kind: "required"}
				la.Gaps = append(la.Gaps, gap)
				a.Gaps = append(a.Gaps, gap)
			}
			for _, f := range extraRequired {
				if !hasDecisionForField(decisions, f, "adapt", "adapter", "project", "keep", "reject", "skip") {
					gap := PolicyGap{Layer: spec.Meta.N, Key: key, Field: f, Kind: "old-required"}
					la.Gaps = append(la.Gaps, gap)
					a.Gaps = append(a.Gaps, gap)
				}
			}
		}
		for k, v := range la.Defaults {
			a.Defaults[k] += v
		}
		a.Layers = append(a.Layers, la)
	}

	// Stale decision entries: unresolved skeleton entries, unknown layer,
	// unknown definition or field, dead field decision on a field present in
	// the layer, unsafe default expression, or unknown conversion hook.
	for ii, it := range l.U.Dec.Items {
		if it.Do == "" {
			addItemStale(ii, fmt.Sprintf("%s: unresolved skeleton entry (empty action)", it.Key))
			continue
		}
		lay, key, ok := splitDecideKey(it.Key)
		if !ok {
			addItemStale(ii, fmt.Sprintf("%s: malformed key", it.Key))
			continue
		}
		spec := l.U.LayerOf(lay)
		if spec == nil {
			addItemStale(ii, fmt.Sprintf("%s: unknown layer", it.Key))
			continue
		}
		can, ok := l.U.CanIdx.Get(key)
		if !ok {
			addItemStale(ii, fmt.Sprintf("%s: unknown definition", it.Key))
			continue
		}
		layDef, hasLayer := spec.Idx.Get(key)
		if it.Field != "" {
			_, inCanon := defParams(can.Def)[it.Field]
			inLayer := false
			if hasLayer {
				_, inLayer = defParams(layDef.Def)[it.Field]
			}
			if !inCanon && !inLayer {
				addItemStale(ii, fmt.Sprintf("%s: unknown field %q", it.Key, it.Field))
				continue
			}
			switch it.Do {
			case "mask", "drop", "default", "reject-if-present":
				if inLayer {
					addItemStale(ii, fmt.Sprintf("%s: %s decision on field %q already present in layer", it.Key, it.Do, it.Field))
					continue
				}
			}
		}
		if it.Do == "default" && !validDefaultExpr(it.Val) {
			addItemStale(ii, fmt.Sprintf("%s: unsafe default expression %q", it.Key, it.Val))
			continue
		}
		if it.Do == "hook" && !KnownConv(it.Conv) {
			addItemStale(ii, fmt.Sprintf("%s: unknown conv %q", it.Key, it.Conv))
		}
	}
	sort.SliceStable(a.Gaps, func(i, j int) bool {
		if a.Gaps[i].Layer != a.Gaps[j].Layer {
			return a.Gaps[i].Layer < a.Gaps[j].Layer
		}
		if a.Gaps[i].Key != a.Gaps[j].Key {
			return a.Gaps[i].Key < a.Gaps[j].Key
		}
		return a.Gaps[i].Field < a.Gaps[j].Field
	})
	sort.Strings(a.Stale)
	return a
}

// ValidatePolicy fails generation when a layer difference is neither covered
// by an explicit decision nor by a documented default.
func (l *LayGen) ValidatePolicy() error {
	if err := l.U.Dec.ValidateReviewed(); err != nil {
		return err
	}
	a := l.PolicyAudit()
	if len(a.Stale) > 0 {
		return fmt.Errorf("policy: %d stale decisions: %v", len(a.Stale), a.Stale)
	}
	if len(a.Gaps) > 0 {
		g := a.Gaps[0]
		return fmt.Errorf("policy: %d uncovered obligations (first: layer %d %s field %q kind %s)",
			len(a.Gaps), g.Layer, g.Key, g.Field, g.Kind)
	}
	return nil
}
