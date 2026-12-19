package layerx

import (
	"fmt"

	"github.com/gotd/td/bin"
)

// Scan kinds.
const (
	scPrim = iota
	scFlags
	scObj
	scVecPrim
	scVecObj
	scVecVecPrim
	scVecVecObj
)

// Prim kinds.
const (
	pNone = iota
	pInt
	pLong
	pInt53
	pInt128
	pInt256
	pDouble
	pString
	pBytes
	pBool
)

// scanField is one wire slot.
type scanField struct {
	kind uint8
	prim uint8
	bit  int8
	word uint8
	sym  uint32
}

// scanState tracks bounds.
type scanState struct {
	lim   Lim
	agg   int
	depth int
}

// checkKnownSym validates one raw request when the resolved symbol is already
// known (including private and overlay symbols). The input slice is not
// consumed.
func checkKnownSym(raw []byte, l Layer, s Sym, lim Lim) (err error) {
	defer func() {
		if recover() != nil {
			err = ErrMismatch
		}
	}()
	lim = lim.Default()
	if len(raw) > lim.Bytes {
		return ErrLimit
	}
	st := &scanState{lim: lim}
	cursor := bin.Buffer{Buf: raw}
	id, err := cursor.Uint32()
	if err != nil {
		return err
	}
	switch {
	case IsPriv(s):
		if fields, ok := privScanFor(s); ok {
			if err := scanFields(&cursor, l, st, fields); err != nil {
				return err
			}
		} else {
			if _, err := getAt(&cursor, l, s); err != nil {
				return err
			}
		}
	default:
		if err := scanSymID(&cursor, l, st, s, id); err != nil {
			return err
		}
	}
	if len(cursor.Buf) != 0 {
		return ErrLimit
	}
	return nil
}

// Check validates wire without allocating. It requires the entire buffer to be
// consumed by one boxed TL value.
func Check(b *bin.Buffer, l Layer, lim Lim) (err error) {
	if b == nil {
		return ErrNil
	}
	if !Known(l) {
		return ErrLayer
	}
	defer func() {
		if recover() != nil {
			err = ErrMismatch
		}
	}()
	lim = lim.Default()
	if len(b.Buf) > lim.Bytes {
		return ErrLimit
	}
	st := &scanState{lim: lim}
	if err := scanObj(b, l, st); err != nil {
		return err
	}
	if len(b.Buf) != 0 {
		return ErrLimit
	}
	return nil
}

// scanObj scans one object.
func scanObj(b *bin.Buffer, l Layer, st *scanState) error {
	if st.depth >= st.lim.Depth {
		return ErrLimit
	}
	id, err := b.Uint32()
	if err != nil {
		return err
	}
	s, ok := SymOf(l, id)
	if !ok {
		if s, ok = legacyWireSym(l, id); !ok {
			ps, pok := PrivSym(id)
			if pok {
				if fields, ok := privScanFor(ps); ok {
					return scanFields(b, l, st, fields)
				}
				// Unknown private symbol without a scan table: fall back to
				// its decoder so preflight still stays accurate.
				_, err := getAt(b, l, ps)
				return err
			}
			// Known layer-only constructors (for example L228/L229
			// inputPasskeyCredentialFirebasePNV) are validated and skipped
			// with the generated shape table. They still cannot materialize
			// into a canonical Go type during Get/admit.
			if err := skipRaw(b, l, id); err != nil {
				return err
			}
			return nil
		}
	}
	return scanSymID(b, l, st, s, id)
}

// scanSym scans one body without an already-consumed wire id.
func scanSym(b *bin.Buffer, l Layer, st *scanState, s Sym) error {
	return scanSymID(b, l, st, s, 0)
}

// scanSymID scans one body whose wire id has already been consumed.
func scanSymID(b *bin.Buffer, l Layer, st *scanState, s Sym, id uint32) error {
	if s == SymReplyInlineMarkup {
		if l == L228 {
			if st.depth >= st.lim.Depth {
				return ErrLimit
			}
			st.depth++
			defer func() { st.depth-- }()
			return scanReplyInlineMarkup228(b, st)
		}
		// L229+ uses the canonical inline layout; scan it with the generated
		// field tables so Lim.Vec/Agg/Depth are enforced.
		if fields := scanFor(l, s); fields != nil {
			return scanFields(b, l, st, fields)
		}
		if st.depth >= st.lim.Depth {
			return ErrLimit
		}
		st.depth++
		defer func() { st.depth-- }()
		_, err := getMarkupBridge(b, l)
		return err
	}
	if s == SymKeyboardButton && l == L228 {
		if st.depth >= st.lim.Depth {
			return ErrLimit
		}
		st.depth++
		defer func() { st.depth-- }()
		return scanKeyboardButton228(b, l, st, id)
	}
	fields := scanFor(l, s)
	if fields == nil {
		return fmt.Errorf("%w: %s", ErrNoPlan, SymName(s))
	}
	return scanFields(b, l, st, fields)
}

// scanReplyInlineMarkup228 scans the L228 inline keyboard layout under the
// shared scan limits. Its button constructors share the legacy KeyboardButton
// field layouts.
func scanReplyInlineMarkup228(b *bin.Buffer, st *scanState) error {
	n, err := scanHead(b, st)
	if err != nil {
		return err
	}
	for i := 0; i < n; i++ {
		id, err := b.Uint32()
		if err != nil {
			return err
		}
		if id != ctor228KeyboardButtonRow {
			return fmt.Errorf("%w: keyboardButtonRow id %08x", ErrMismatch, id)
		}
		k, err := scanHead(b, st)
		if err != nil {
			return err
		}
		for j := 0; j < k; j++ {
			bid, err := b.Uint32()
			if err != nil {
				return err
			}
			if !isLegacyKeyboardButtonID(bid) {
				return fmt.Errorf("%w: inline keyboardButton id %08x", ErrNoPlan, bid)
			}
			if err := scanKeyboardButton228(b, L228, st, bid); err != nil {
				return fmt.Errorf("row %d button %d: %w", i, j, err)
			}
		}
	}
	return nil
}

// scanKeyboardButton228 validates one legacy L228 KeyboardButton body after
// its constructor id was consumed. Unlike the canonical layer-229 codec, L228
// carries the button type in the constructor id and has historical tails.
func scanKeyboardButton228(b *bin.Buffer, l Layer, st *scanState, id uint32) error {
	if !isLegacyKeyboardButtonID(id) {
		return fmt.Errorf("%w: keyboardButton id %08x", ErrNoPlan, id)
	}
	touch := func() error {
		st.agg++
		if st.agg > st.lim.Agg {
			return ErrLimit
		}
		return nil
	}
	if err := touch(); err != nil {
		return err
	}
	flags, err := b.Uint32()
	if err != nil {
		return err
	}
	if flags&(1<<styleBit) != 0 {
		if err := touch(); err != nil {
			return err
		}
		if err := scanObj(b, l, st); err != nil {
			return err
		}
	}
	readString := func() error {
		if err := touch(); err != nil {
			return err
		}
		return scanPrim(b, pString)
	}
	readBytes := func() error {
		if err := touch(); err != nil {
			return err
		}
		return scanPrim(b, pBytes)
	}
	readInt := func() error {
		if err := touch(); err != nil {
			return err
		}
		return scanPrim(b, pInt)
	}
	readObj := func() error {
		if err := touch(); err != nil {
			return err
		}
		return scanObj(b, l, st)
	}
	if id == ctor228KeyboardButtonRequestPoll && flags&(1<<0) != 0 {
		if err := touch(); err != nil {
			return err
		}
		if err := scanPrim(b, pBool); err != nil {
			return err
		}
	}
	if err := readString(); err != nil { // text
		return err
	}
	switch id {
	case ctor228KeyboardButton, ctor228KeyboardButtonRequestPhone,
		ctor228KeyboardButtonRequestGeo, ctor228KeyboardButtonGame,
		ctor228KeyboardButtonBuy, ctor228KeyboardButtonRequestPoll:
		return nil
	case ctor228KeyboardButtonURL, ctor228KeyboardButtonWebView,
		ctor228KeyboardButtonSimpleWebView:
		return readString()
	case ctor228KeyboardButtonCallback:
		return readBytes()
	case ctor228KeyboardButtonSwitchInline:
		if err := readString(); err != nil { // query
			return err
		}
		if flags&(1<<1) != 0 {
			n, err := scanHead(b, st)
			if err != nil {
				return err
			}
			for i := 0; i < n; i++ {
				if err := scanObj(b, l, st); err != nil {
					return err
				}
			}
		}
		return nil
	case ctor228KeyboardButtonURLAuth:
		if flags&(1<<0) != 0 {
			if err := readString(); err != nil { // fwd_text
				return err
			}
		}
		if err := readString(); err != nil { // url
			return err
		}
		return readInt() // button_id
	case ctor228InputKeyboardButtonURLAuth:
		if flags&(1<<1) != 0 {
			if err := readString(); err != nil { // fwd_text
				return err
			}
		}
		if err := readString(); err != nil { // url
			return err
		}
		return readObj() // bot
	case ctor228InputKeyboardButtonUser:
		return readObj()
	case ctor228KeyboardButtonUserProfile:
		if err := touch(); err != nil {
			return err
		}
		return scanPrim(b, pLong)
	case ctor228KeyboardButtonRequestPeer, ctor228InputKeyboardButtonReqPeer:
		if err := readInt(); err != nil { // button_id
			return err
		}
		if err := readObj(); err != nil { // peer_type
			return err
		}
		return readInt() // max_quantity
	case ctor228KeyboardButtonCopy:
		return readString()
	default:
		return fmt.Errorf("%w: keyboardButton id %08x", ErrNoPlan, id)
	}
}

// scanFields scans one already-resolved field slot list with shared limits.
func scanFields(b *bin.Buffer, l Layer, st *scanState, fields []scanField) error {
	st.depth++
	defer func() { st.depth-- }()
	var fl [2]uint32
	for _, f := range fields {
		st.agg++
		if st.agg > st.lim.Agg {
			return ErrLimit
		}
		if f.bit >= 0 {
			if f.word >= 2 {
				return ErrLimit
			}
			if fl[f.word]&(1<<uint(f.bit)) == 0 {
				continue
			}
		}
		switch f.kind {
		case scFlags:
			if f.word >= 2 {
				return ErrLimit
			}
			v, err := b.Uint32()
			if err != nil {
				return err
			}
			fl[f.word] = v
		case scPrim:
			if err := scanPrim(b, f.prim); err != nil {
				return err
			}
		case scObj:
			if err := scanObj(b, l, st); err != nil {
				return err
			}
		case scVecPrim:
			n, err := scanHead(b, st)
			if err != nil {
				return err
			}
			for i := 0; i < n; i++ {
				if err := scanPrim(b, f.prim); err != nil {
					return err
				}
			}
		case scVecObj:
			n, err := scanHead(b, st)
			if err != nil {
				return err
			}
			for i := 0; i < n; i++ {
				if err := scanObj(b, l, st); err != nil {
					return err
				}
			}
		case scVecVecPrim:
			n, err := scanHead(b, st)
			if err != nil {
				return err
			}
			for i := 0; i < n; i++ {
				m, err := scanHead(b, st)
				if err != nil {
					return err
				}
				for j := 0; j < m; j++ {
					if err := scanPrim(b, f.prim); err != nil {
						return err
					}
				}
			}
		case scVecVecObj:
			n, err := scanHead(b, st)
			if err != nil {
				return err
			}
			for i := 0; i < n; i++ {
				m, err := scanHead(b, st)
				if err != nil {
					return err
				}
				for j := 0; j < m; j++ {
					if err := scanObj(b, l, st); err != nil {
						return err
					}
				}
			}
		default:
			return ErrNoPlan
		}
	}
	return nil
}

// scanHead reads a vector header.
func scanHead(b *bin.Buffer, st *scanState) (int, error) {
	n, err := b.VectorHeader()
	if err != nil {
		return 0, err
	}
	if n < 0 || n > st.lim.Vec {
		return 0, ErrLimit
	}
	if n > len(b.Buf) {
		return 0, ErrLimit
	}
	st.agg += n
	if st.agg > st.lim.Agg {
		return 0, ErrLimit
	}
	return n, nil
}

// scanPrim skips a primitive.
func scanPrim(b *bin.Buffer, p uint8) error {
	var err error
	switch p {
	case pInt:
		_, err = b.Int32()
	case pLong:
		_, err = b.Long()
	case pInt53:
		_, err = b.Int53()
	case pInt128:
		_, err = b.Int128()
	case pInt256:
		_, err = b.Int256()
	case pDouble:
		_, err = b.Double()
	case pString:
		_, err = b.String()
	case pBytes:
		_, err = b.Bytes()
	case pBool:
		_, err = b.Bool()
	default:
		return ErrNoPlan
	}
	return err
}
