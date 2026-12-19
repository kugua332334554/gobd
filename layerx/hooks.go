package layerx

import (
	"fmt"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

// putTextStr writes plain text. Historical layers cannot carry formatting
// entities, so a value with entities must fail instead of silently losing it.
func putTextStr(b *bin.Buffer, v tg.TextWithEntities) error {
	if len(v.Entities) != 0 {
		return fmt.Errorf("%w: text entities are not representable as plain string", ErrAbsent)
	}
	b.PutString(v.Text)
	return nil
}

// getTextStr reads plain text.
func getTextStr(b *bin.Buffer) (tg.TextWithEntities, error) {
	s, err := b.String()
	if err != nil {
		return tg.TextWithEntities{}, err
	}
	return tg.TextWithEntities{Text: s}, nil
}
