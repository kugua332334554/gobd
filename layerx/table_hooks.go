package layerx

import "fmt"

// OnWrappers registers the wrapper consumer. Duplicate registration panics,
// matching a single owned middleware slot.
func (t *Table) OnWrappers(f WrapperConsumer) {
	if t == nil || f == nil {
		panic("layerx: register nil wrapper consumer or table")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.onWrappers != nil {
		panic("layerx: duplicate wrapper consumer")
	}
	t.onWrappers = f
}

// OnAdmissionPreflight registers one admission preflight callback.
func (t *Table) OnAdmissionPreflight(f AdmissionPreflight) {
	if t == nil || f == nil {
		panic("layerx: register nil admission preflight or table")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.onAdmission != nil {
		panic("layerx: duplicate admission preflight")
	}
	t.onAdmission = f
}

// OnFieldPreflight registers a callback for one canonical request field.
func (t *Table) OnFieldPreflight(field FieldID, f FieldPreflight) error {
	if t == nil {
		return ErrNil
	}
	if f == nil {
		return ErrNil
	}
	if field == 0 {
		return fmt.Errorf("%w: zero field id", ErrNoPlan)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.fieldPreflight == nil {
		t.fieldPreflight = map[FieldID]FieldPreflight{}
	}
	if t.fieldPreflight[field] != nil {
		return fmt.Errorf("layerx: duplicate field preflight for %#x", uint64(field))
	}
	t.fieldPreflight[field] = f
	return nil
}

// OnUnknownMethod registers one unknown-terminal adapter.
func (t *Table) OnUnknownMethod(f UnknownMethodAdapter) {
	if t == nil || f == nil {
		panic("layerx: register nil unknown-method adapter or table")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.onUnknown != nil {
		panic("layerx: duplicate unknown-method adapter")
	}
	t.onUnknown = f
}
