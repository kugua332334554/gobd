package layerx

import (
	"fmt"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

// checkPageBlockVectorWire validates one boxed Vector<PageBlock> against the
// exact layer grammar and admission limits without materializing values.
func checkPageBlockVectorWire(data []byte, l Layer, lim Lim) (int, error) {
	lim = lim.Default()
	if len(data) > lim.Bytes {
		return 0, ErrLimit
	}
	st := &scanState{lim: lim}
	cursor := bin.Buffer{Buf: data}
	n, err := scanHead(&cursor, st)
	if err != nil {
		return 0, err
	}
	for i := 0; i < n; i++ {
		if err := scanObj(&cursor, l, st); err != nil {
			return 0, err
		}
	}
	if len(cursor.Buf) != 0 {
		return 0, ErrLimit
	}
	return n, nil
}

// EncodePageBlockVector atomically encodes one boxed Vector<PageBlock> for
// layer l under lim. On error out is unchanged.
func EncodePageBlockVector(l Layer, blocks []tg.PageBlockClass, out *bin.Buffer, lim Lim) (err error) {
	if out == nil {
		return ErrNil
	}
	if !Known(l) {
		return ErrLayer
	}
	lim = lim.Default()
	if len(blocks) > lim.Vec {
		return fmt.Errorf("%w: PageBlock vector length %d exceeds %d", ErrLimit, len(blocks), lim.Vec)
	}
	start := len(out.Buf)
	defer func() {
		if recover() != nil {
			err = ErrMismatch
		}
		if err != nil {
			out.Buf = out.Buf[:start]
		}
	}()
	var tmp bin.Buffer
	tmp.PutVectorHeader(len(blocks))
	for i, block := range blocks {
		if block == nil {
			return fmt.Errorf("%w: PageBlock vector[%d] is nil", ErrNil, i)
		}
		if err := putObj(&tmp, l, block); err != nil {
			return fmt.Errorf("encode PageBlock vector[%d]: %w", i, err)
		}
	}
	if _, err := checkPageBlockVectorWire(tmp.Buf, l, lim); err != nil {
		return err
	}
	out.Buf = append(out.Buf, tmp.Buf...)
	return nil
}

// DecodePageBlockVector decodes one boxed Vector<PageBlock> for layer l under
// lim. The input cursor advances only on success.
func DecodePageBlockVector(l Layer, in *bin.Buffer, lim Lim) (blocks []tg.PageBlockClass, err error) {
	if in == nil {
		return nil, ErrNil
	}
	if !Known(l) {
		return nil, ErrLayer
	}
	lim = lim.Default()
	if len(in.Buf) > lim.Bytes {
		return nil, ErrLimit
	}
	defer func() {
		if recover() != nil {
			blocks, err = nil, ErrMismatch
		}
	}()
	if _, err := checkPageBlockVectorWire(in.Buf, l, lim); err != nil {
		return nil, err
	}
	cursor := bin.Buffer{Buf: in.Buf}
	n, err := cursor.VectorHeader()
	if err != nil {
		return nil, err
	}
	if n < 0 || n > lim.Vec {
		return nil, ErrLimit
	}
	capHint := n
	if capHint > bin.PreallocateLimit {
		capHint = bin.PreallocateLimit
	}
	blocks = make([]tg.PageBlockClass, 0, capHint)
	for i := 0; i < n; i++ {
		obj, err := getObj(&cursor, l)
		if err != nil {
			return nil, fmt.Errorf("decode PageBlock vector[%d]: %w", i, err)
		}
		block, ok := obj.(tg.PageBlockClass)
		if !ok {
			return nil, fmt.Errorf("%w: PageBlock vector[%d] is %T", ErrMismatch, i, obj)
		}
		blocks = append(blocks, block)
	}
	if len(cursor.Buf) != 0 {
		return nil, ErrLimit
	}
	in.Buf = cursor.Buf
	return blocks, nil
}
