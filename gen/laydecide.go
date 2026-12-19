package gen

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/go-faster/errors"
)

// Decision is one reviewed difference.
type Decision struct {
	Key   string `json:"key"`
	Do    string `json:"do"`
	Field string `json:"field,omitempty"`
	Conv  string `json:"conv,omitempty"`
	Val   string `json:"val,omitempty"`
	Note  string `json:"note,omitempty"`
}

// UpdateRule is one reviewed update-container projection rule.
type UpdateRule struct {
	Layers []Layer `json:"layers"`
	Name   string  `json:"name"`
	Do     string  `json:"do"`
	Rule   string  `json:"rule"`
	Note   string  `json:"note,omitempty"`
}

// Decide is decide.json.
type Decide struct {
	Ver     int          `json:"ver"`
	Items   []Decision   `json:"items"`
	Updates []UpdateRule `json:"updates"`

	byLayer map[Layer]map[string][]Decision
}

// LoadDecide reads decisions, missing file is empty.
func LoadDecide(path string) (*Decide, error) {
	d := &Decide{Ver: 1}
	if path == "" {
		d.build()
		return d, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.Wrap(err, "decide.json")
	}
	if err := json.Unmarshal(data, d); err != nil {
		return nil, errors.Wrap(err, "decide.json")
	}
	d.build()
	return d, nil
}

func (d *Decide) build() {
	d.byLayer = map[Layer]map[string][]Decision{}
	for _, it := range d.Items {
		l, key, ok := splitDecideKey(it.Key)
		if !ok {
			continue
		}
		m := d.byLayer[l]
		if m == nil {
			m = map[string][]Decision{}
			d.byLayer[l] = m
		}
		m[key] = append(m[key], it)
	}
}

func splitDecideKey(key string) (Layer, string, bool) {
	parts := strings.SplitN(key, ":", 2)
	if len(parts) != 2 || !strings.HasPrefix(parts[0], "l") {
		return 0, "", false
	}
	n, err := strconv.Atoi(parts[0][1:])
	if err != nil {
		return 0, "", false
	}
	return Layer(n), parts[1], true
}

// At returns decisions for one definition.
func (d *Decide) At(l Layer, key string) []Decision {
	if d == nil {
		return nil
	}
	return d.byLayer[l][key]
}

// Skip reports unavailable definition.
func (d *Decide) Skip(l Layer, key string) bool {
	for _, it := range d.At(l, key) {
		if it.Do == "skip" {
			return true
		}
	}
	return false
}

// Conv returns field conversion.
func (d *Decide) Conv(l Layer, key, field string) (string, bool) {
	for _, it := range d.At(l, key) {
		if it.Do == "hook" && it.Field == field && it.Conv != "" {
			return it.Conv, true
		}
	}
	return "", false
}

// Mask reports silent drop for a field the target layer cannot carry.
func (d *Decide) Mask(l Layer, key, field string) bool {
	for _, it := range d.At(l, key) {
		if (it.Do == "mask" || it.Do == "drop" || it.Do == "default") &&
			(it.Field == field || it.Field == "") {
			return true
		}
	}
	return false
}

// Default returns the explicit default for a field absent from the target
// layer. An empty value means the canonical zero value is used.
func (d *Decide) Default(l Layer, key, field string) (string, bool) {
	for _, it := range d.At(l, key) {
		if it.Do == "default" && (it.Field == field || it.Field == "") {
			return it.Val, true
		}
	}
	return "", false
}

// RejectIfPresent reports an explicit decision to fail encoding when a
// canonical-only field is set.
func (d *Decide) RejectIfPresent(l Layer, key, field string) bool {
	for _, it := range d.At(l, key) {
		if it.Do == "reject-if-present" && (it.Field == field || it.Field == "") {
			return true
		}
	}
	return false
}

// HasDecision reports whether any decision exists for a definition/field.
func (d *Decide) HasDecision(l Layer, key, field string) bool {
	for _, it := range d.At(l, key) {
		if field == "" || it.Field == field || it.Field == "" {
			return true
		}
	}
	return false
}

// KnownConv reports whether a conversion hook is registered.
func KnownConv(name string) bool {
	switch name {
	case "TextStr":
		return true
	}
	return false
}

// unknown reports unsupported action. Empty actions are allowed here so
// template/merge skeleton files can be loaded for audit; normal generation
// rejects them in ValidateReviewed.
func (d *Decide) unknown() error {
	for _, it := range d.Items {
		switch it.Do {
		case "", "keep", "fill", "mask", "drop", "default", "hook", "skip", "reject-if-present", "project", "reject", "allow", "adapt", "adapter":
		default:
			return fmt.Errorf("decide %s: unknown action %q", it.Key, it.Do)
		}
	}
	for _, it := range d.Updates {
		switch it.Do {
		case "", "drop", "reject":
		default:
			return fmt.Errorf("decide update %s: unknown action %q", it.Name, it.Do)
		}
	}
	return nil
}

// ValidateReviewed rejects unresolved template/merge skeleton entries.
func (d *Decide) ValidateReviewed() error {
	if d == nil {
		return nil
	}
	for _, it := range d.Items {
		if it.Do == "" {
			return fmt.Errorf("policy: unresolved decision %s (empty action); complete policy template/merge before generation", it.Key)
		}
	}
	for _, rule := range d.Updates {
		if rule.Do == "" {
			return fmt.Errorf("policy: unresolved update rule %s layer %v (empty action); complete policy template/merge before generation", rule.Name, rule.Layers)
		}
	}
	return nil
}
