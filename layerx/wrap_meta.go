package layerx

import (
	"fmt"

	"github.com/gotd/td/bin"
)

type wrapFieldValue struct {
	value   any
	present bool
}

func cloneWrapValue(value any) (any, error) {
	switch v := value.(type) {
	case []byte:
		if v == nil {
			return nil, nil
		}
		return append([]byte(nil), v...), nil
	case []int:
		if v == nil {
			return nil, nil
		}
		return append([]int(nil), v...), nil
	case []int64:
		if v == nil {
			return nil, nil
		}
		return append([]int64(nil), v...), nil
	case []string:
		if v == nil {
			return nil, nil
		}
		return append([]string(nil), v...), nil
	case []float64:
		if v == nil {
			return nil, nil
		}
		return append([]float64(nil), v...), nil
	case []bool:
		if v == nil {
			return nil, nil
		}
		return append([]bool(nil), v...), nil
	case [][]byte:
		if v == nil {
			return nil, nil
		}
		out := make([][]byte, len(v))
		for i := range v {
			if v[i] != nil {
				out[i] = append([]byte(nil), v[i]...)
			}
		}
		return out, nil
	case []bin.Object:
		if v == nil {
			return nil, nil
		}
		out := make([]bin.Object, len(v))
		for i := range v {
			if isNilObject(v[i]) {
				return nil, ErrNil
			}
			cloned, err := cloneWrapValue(v[i])
			if err != nil {
				return nil, err
			}
			obj, ok := cloned.(bin.Object)
			if !ok {
				return nil, fmt.Errorf("%w: cloned wrapper object %T", ErrMismatch, cloned)
			}
			out[i] = obj
		}
		return out, nil
	case bin.Object:
		if isNilObject(v) {
			return nil, ErrNil
		}
		var raw bin.Buffer
		if err := v.Encode(&raw); err != nil {
			return nil, fmt.Errorf("layerx: clone wrapper object: %w", err)
		}
		cloned, err := Get(&raw, Canon)
		if err != nil {
			return nil, fmt.Errorf("layerx: clone wrapper object decode: %w", err)
		}
		if len(raw.Buf) != 0 {
			return nil, fmt.Errorf("layerx: clone wrapper object left %d bytes", len(raw.Buf))
		}
		return cloned, nil
	default:
		return value, nil
	}
}

// Value returns one structured wrapper field by its TL name. ok is false when
// the field is not part of this wrapper; present is false when an optional
// field was not set.
func (w Wrap) Value(name string) (value any, present bool, ok bool, err error) {
	if w.fields == nil {
		return nil, false, false, nil
	}
	fv, exists := w.fields[name]
	if !exists {
		return nil, false, false, nil
	}
	if !fv.present {
		return nil, false, true, nil
	}
	cloned, err := cloneWrapValue(fv.value)
	if err != nil {
		return nil, false, true, err
	}
	return cloned, true, true, nil
}
