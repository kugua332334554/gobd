package gen

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// PolicyStaleEntry is one reviewed decision or update rule that no longer
// covers a live schema obligation.
type PolicyStaleEntry struct {
	Decision *Decision   `json:"decision,omitempty"`
	Update   *UpdateRule `json:"update,omitempty"`
	Reasons  []string    `json:"reasons"`
}

// PolicyMigrationAudit is the stale/new review report for one policy.
type PolicyMigrationAudit struct {
	Retained        []Decision         `json:"retained"`
	Stale           []PolicyStaleEntry `json:"stale"`
	NewItems        []Decision         `json:"new_items"`
	RetainedUpdates []UpdateRule       `json:"retained_updates,omitempty"`
	StaleUpdates    []PolicyStaleEntry `json:"stale_updates,omitempty"`
	NewUpdates      []UpdateRule       `json:"new_updates,omitempty"`
	Summary         PolicyAuditSummary `json:"summary"`
}

// PolicyAuditSummary reports deterministic counts for review documents.
type PolicyAuditSummary struct {
	Retained        int `json:"retained"`
	Stale           int `json:"stale"`
	NewItems        int `json:"new_items"`
	RetainedUpdates int `json:"retained_updates"`
	StaleUpdates    int `json:"stale_updates"`
	NewUpdates      int `json:"new_updates"`
}

func policySkeletonItems(gaps []PolicyGap) (items []Decision, updates []UpdateRule) {
	seenItem := map[string]bool{}
	seenUpdate := map[string]bool{}
	for _, g := range gaps {
		if g.Kind == "update-projection" {
			key := fmt.Sprintf("%d:%s", g.Layer, g.Key)
			if seenUpdate[key] {
				continue
			}
			seenUpdate[key] = true
			updates = append(updates, UpdateRule{
				Layers: []Layer{g.Layer},
				Name:   g.Key,
				Do:     "",
				Rule:   "unresolved update-projection: choose drop or reject",
				Note:   "generated skeleton; review required before merge",
			})
			continue
		}
		key := fmt.Sprintf("l%d:%s", g.Layer, g.Key)
		if g.Field != "" {
			key += "#" + g.Field
		}
		if seenItem[key] {
			continue
		}
		seenItem[key] = true
		items = append(items, Decision{
			Key:   fmt.Sprintf("l%d:%s", g.Layer, g.Key),
			Do:    "",
			Field: g.Field,
			Note:  fmt.Sprintf("unresolved %s obligation; review required", g.Kind),
		})
	}
	return items, updates
}

func staleReasons(a PolicyAudit, key string) []string {
	var out []string
	for _, s := range a.Stale {
		if strings.HasPrefix(s, key+":") {
			out = append(out, s)
		}
	}
	return out
}

func staleUpdateReasons(a PolicyAudit, rule UpdateRule) []string {
	var out []string
	prefix := fmt.Sprintf("update rule %q:", rule.Name)
	for _, s := range a.Stale {
		if strings.HasPrefix(s, prefix) {
			out = append(out, s)
		}
	}
	return out
}

// NewPolicyLayGen builds a lightweight LayGen for policy template/audit/merge
// workflows without constructing the full canonical Go generator.
func NewPolicyLayGen(u *Uni) *LayGen {
	lg := &LayGen{U: u, reports: map[Layer]*ClassReport{}}
	if u != nil {
		for _, spec := range u.Layers {
			lg.reports[spec.Meta.N] = u.Classify(spec)
		}
	}
	return lg
}

// ReviewPolicy classifies the current policy decisions against the live
// schema audit. Stale entries are never copied forward into a merged policy.
func (l *LayGen) ReviewPolicy() PolicyMigrationAudit {
	a := l.PolicyAudit()
	var out PolicyMigrationAudit
	for i, it := range l.U.Dec.Items {
		if reasons := a.staleItemIdx[i]; len(reasons) > 0 {
			cp := it
			out.Stale = append(out.Stale, PolicyStaleEntry{Decision: &cp, Reasons: append([]string(nil), reasons...)})
			continue
		}
		out.Retained = append(out.Retained, it)
	}
	for i, rule := range l.U.Dec.Updates {
		if reasons := a.staleUpdateIdx[i]; len(reasons) > 0 {
			cp := rule
			out.StaleUpdates = append(out.StaleUpdates, PolicyStaleEntry{Update: &cp, Reasons: append([]string(nil), reasons...)})
			continue
		}
		out.RetainedUpdates = append(out.RetainedUpdates, rule)
	}
	out.NewItems, out.NewUpdates = policySkeletonItems(a.Gaps)
	out.Summary = PolicyAuditSummary{
		Retained:        len(out.Retained),
		Stale:           len(out.Stale),
		NewItems:        len(out.NewItems),
		RetainedUpdates: len(out.RetainedUpdates),
		StaleUpdates:    len(out.StaleUpdates),
		NewUpdates:      len(out.NewUpdates),
	}
	return out
}

// TemplatePolicy computes the unresolved skeleton without consulting existing
// decisions. This is the starting point for a brand new layer policy.
func (l *LayGen) TemplatePolicy() (Decide, error) {
	if l == nil || l.U == nil {
		return Decide{}, fmt.Errorf("policy template: missing universe")
	}
	u := *l.U
	u.Dec = &Decide{Ver: 1}
	u.Dec.build()
	lg := &LayGen{U: &u, reports: map[Layer]*ClassReport{}}
	for _, spec := range u.Layers {
		lg.reports[spec.Meta.N] = u.Classify(spec)
	}
	a := lg.PolicyAudit()
	items, updates := policySkeletonItems(a.Gaps)
	return Decide{Ver: 1, Items: items, Updates: updates}, nil
}

// MergePolicy returns retained reviewed entries plus the unresolved skeleton.
// Unreviewed entries have an empty action and are rejected by normal
// generation until a reviewer completes them.
func (l *LayGen) MergePolicy() Decide {
	r := l.ReviewPolicy()
	d := Decide{Ver: 1}
	d.Items = append(d.Items, r.Retained...)
	d.Items = append(d.Items, r.NewItems...)
	d.Updates = append(d.Updates, r.RetainedUpdates...)
	d.Updates = append(d.Updates, r.NewUpdates...)
	return d
}

func writePolicyJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if path == "-" {
		_, err = os.Stdout.Write(data)
		return err
	}
	return writeFileAtomic(path, data, 0600)
}

// WritePolicyTemplate writes the unresolved policy skeleton.
func (l *LayGen) WritePolicyTemplate(path string) error {
	if path == "" {
		return fmt.Errorf("policy template: empty output path")
	}
	d, err := l.TemplatePolicy()
	if err != nil {
		return err
	}
	return writePolicyJSON(path, d)
}

// WritePolicyReview writes the audit and/or merged policy migration files.
func (l *LayGen) WritePolicyReview(auditPath, mergePath string) (PolicyMigrationAudit, error) {
	if auditPath != "" && mergePath != "" && auditPath != "-" && mergePath != "-" {
		ap, aerr := filepath.Abs(auditPath)
		mp, merr := filepath.Abs(mergePath)
		if aerr == nil && merr == nil && ap == mp {
			return PolicyMigrationAudit{}, fmt.Errorf("policy audit and merge require different output paths")
		}
	}
	if auditPath == "-" && mergePath == "-" {
		return PolicyMigrationAudit{}, fmt.Errorf("policy audit and merge cannot both use stdout")
	}
	report := l.ReviewPolicy()
	if auditPath != "" {
		if err := writePolicyJSON(auditPath, report); err != nil {
			return PolicyMigrationAudit{}, err
		}
	}
	if mergePath != "" {
		if err := writePolicyJSON(mergePath, l.MergePolicy()); err != nil {
			return PolicyMigrationAudit{}, err
		}
	}
	return report, nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(name)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
