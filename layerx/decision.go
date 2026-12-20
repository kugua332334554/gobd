package layerx

import (
	"fmt"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

// DecisionAction is the compatibility action selected for a layer or client
// difference.
type DecisionAction string

const (
	// DecisionAllow keeps the generated/default codec path.
	DecisionAllow DecisionAction = "allow"
	// DecisionDrop omits an unrepresentable field or update.
	DecisionDrop DecisionAction = "drop"
	// DecisionReject refuses encoding when the difference cannot be carried.
	DecisionReject DecisionAction = "reject"
	// DecisionRejectIfPresent refuses encoding only when a meaningful field is set.
	DecisionRejectIfPresent DecisionAction = "reject-if-present"
	// DecisionDefault substitutes a documented default for an older profile.
	DecisionDefault DecisionAction = "default"
	// DecisionProject substitutes an older-layer fallback representation.
	DecisionProject DecisionAction = "project"
	// DecisionAdapt converts between historical and canonical shapes.
	DecisionAdapt DecisionAction = "adapt"
)

// Decision describes one reviewed compatibility rule.
type Decision struct {
	Action DecisionAction
	Rule   string
	Note   string
}

// FieldDecision identifies a field-level compatibility decision.
type FieldDecision struct {
	Client   ClientID
	Layer    Layer
	Sym      Sym
	Field    string
	Decision Decision
}

type putDecisionRule struct {
	sym   Sym
	rule  Decision
	match func(Layer) bool
	apply func(*bin.Buffer, Layer, bin.Object) error
}

type getDecisionRule struct {
	sym   Sym
	rule  Decision
	match func(Layer, uint32) bool
	apply func(*bin.Buffer, Layer, uint32) (bin.Object, error)
}
//先声明变量
var putDecisionRules []putDecisionRule
var getDecisionRules []getDecisionRule
//再集中赋值
func init() {
	putDecisionRules = []putDecisionRule{
		{
			sym:   SymReplyInlineMarkup,
			rule:  Decision{Action: DecisionProject, Rule: "legacy_inline_markup_bridge"},
			match: func(l Layer) bool { return !customAt(l, SymReplyInlineMarkup) },
			apply: func(b *bin.Buffer, l Layer, v bin.Object) error {
				return putMarkupBridge(b, l, v)
			},
		},
		{
			sym:   SymKeyboardButton,
			rule:  Decision{Action: DecisionAdapt, Rule: "legacy_reply_keyboard_228"},
			match: func(l Layer) bool { return l == L228 },
			apply: func(b *bin.Buffer, l Layer, v bin.Object) error {
				btn, ok := v.(*tg.KeyboardButton)
				if !ok {
					return fmt.Errorf("%w: %T as keyboardButton", ErrMismatch, v)
				}
				return putKeyboardButton228(b, btn)
			},
		},
		{
			sym:   SymReplyKeyboardMarkup,
			rule:  Decision{Action: DecisionAdapt, Rule: "legacy_reply_keyboard_228"},
			match: func(l Layer) bool { return l == L228 },
			apply: func(b *bin.Buffer, l Layer, v bin.Object) error {
				return putKeyboardMarkup228(b, v)
			},
		},
		{
			sym:   SymUpdates,
			rule:  Decision{Action: DecisionProject, Rule: "updates_projection"},
			match: func(Layer) bool { return true },
			apply: func(b *bin.Buffer, l Layer, v bin.Object) error {
				return putUpdatesProjected(b, l, SymUpdates, v)
			},
		},
		{
			sym:   SymUpdatesCombined,
			rule:  Decision{Action: DecisionProject, Rule: "updates_projection"},
			match: func(Layer) bool { return true },
			apply: func(b *bin.Buffer, l Layer, v bin.Object) error {
				return putUpdatesProjected(b, l, SymUpdatesCombined, v)
			},
		},
		{
			sym:   SymUpdateShort,
			rule:  Decision{Action: DecisionProject, Rule: "updates_projection"},
			match: func(Layer) bool { return true },
			apply: func(b *bin.Buffer, l Layer, v bin.Object) error {
				return putUpdatesProjected(b, l, SymUpdateShort, v)
			},
		},
		{
			sym:   SymMessageMediaWidget,
			rule:  Decision{Action: DecisionProject, Rule: "legacy_widget_media_fallback"},
			match: func(l Layer) bool { return l < L233 },
			apply: func(b *bin.Buffer, l Layer, v bin.Object) error {
				return putMessageMediaUnsupported(b, l)
			},
		},
		{
			sym:   SymChannelsToggleForum,
			rule:  Decision{Action: DecisionProject, Rule: "legacy_toggle_forum_sidebar"},
			match: func(l Layer) bool { return l < L233 },
			apply: func(b *bin.Buffer, l Layer, v bin.Object) error {
				return putToggleForumProjected(b, l, v)
			},
		},
	}
	getDecisionRules = []getDecisionRule{
		{
			sym:   SymReplyInlineMarkup,
			rule:  Decision{Action: DecisionProject, Rule: "legacy_inline_markup_bridge"},
			match: func(l Layer, _ uint32) bool { return !customAt(l, SymReplyInlineMarkup) },
			apply: func(b *bin.Buffer, l Layer, _ uint32) (bin.Object, error) {
				return getMarkupBridge(b, l)
			},
		},
		{
			sym:  SymKeyboardButton,
			rule: Decision{Action: DecisionAdapt, Rule: "legacy_reply_keyboard_228"},
			match: func(l Layer, id uint32) bool {
				return l == L228 && (id == 0 || isLegacyKeyboardButtonID(id))
			},
			apply: func(b *bin.Buffer, _ Layer, id uint32) (bin.Object, error) {
				btn, err := getKeyboardButton228Body(b, id)
				if err != nil {
					return nil, err
				}
				return btn, nil
			},
		},
		{
			sym:   SymReplyKeyboardMarkup,
			rule:  Decision{Action: DecisionAdapt, Rule: "legacy_reply_keyboard_228"},
			match: func(l Layer, _ uint32) bool { return l == L228 },
			apply: func(b *bin.Buffer, _ Layer, _ uint32) (bin.Object, error) {
				return getKeyboardMarkup228(b)
			},
		},
	}
}

// PutDecision reports the decision that governs encoding s at layer l.
func PutDecision(l Layer, s Sym) Decision {
	for _, r := range putDecisionRules {
		if r.sym == s && r.match(l) {
			return r.rule
		}
	}
	return Decision{Action: DecisionAllow, Rule: "generated_codec"}
}

// GetDecision reports the decision that governs decoding s at layer l.
func GetDecision(l Layer, s Sym) Decision {
	for _, r := range getDecisionRules {
		if r.sym == s && r.match(l, 0) {
			return r.rule
		}
	}
	return Decision{Action: DecisionAllow, Rule: "generated_codec"}
}

func applyPutDecision(b *bin.Buffer, l Layer, s Sym, v bin.Object) (bool, error) {
	for _, r := range putDecisionRules {
		if r.sym == s && r.match(l) {
			return true, r.apply(b, l, v)
		}
	}
	return false, nil
}

func applyGetDecision(b *bin.Buffer, l Layer, id uint32, s Sym) (bool, bin.Object, error) {
	for _, r := range getDecisionRules {
		if r.sym == s && r.match(l, id) {
			v, err := r.apply(b, l, id)
			return true, v, err
		}
	}
	return false, nil, nil
}
