package layerx

import (
	"fmt"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/mt"
)

type expandState struct {
	o        Opts
	max      int
	used     int
	releases []func()
}

func newExpandState(o Opts) *expandState {
	// Default cumulative gzip budget is 10 MiB. An explicitly smaller
	// Lim.Bytes still tightens it; zero means "default limits" and must not
	// accidentally raise/lower the gzip-specific budget to 1 MiB.
	max := MaxGZIPExpandedBytes
	if o.Lim.Bytes > 0 && o.Lim.Bytes < max {
		max = o.Lim.Bytes
	}
	return &expandState{o: o, max: max}
}

func (s *expandState) releaseAll() {
	for i := len(s.releases) - 1; i >= 0; i-- {
		if s.releases[i] != nil {
			s.releases[i]()
		}
	}
	s.releases = nil
}

// expand if body starts with gzip_packed returns a new buffer with the expanded
// object. Nested calls share the cumulative budget and release lifecycle.
func (s *expandState) expand(body *bin.Buffer) (*bin.Buffer, error) {
	if body == nil {
		return nil, ErrNil
	}
	id, err := body.PeekID()
	if err != nil {
		return nil, err
	}
	if id != mt.GzipPackedTypeID {
		return body, nil
	}
	if s.o.ExpandGZIP == nil && s.o.Unzip == nil {
		return nil, ErrNoZip
	}
	wire := append([]byte(nil), body.Buf...)
	cursor := bin.Buffer{Buf: body.Buf}
	if _, err := cursor.Uint32(); err != nil {
		return nil, err
	}
	data, err := cursor.Bytes()
	if err != nil {
		return nil, err
	}
	if len(cursor.Buf) != 0 {
		return nil, ErrLimit
	}
	remaining := s.max - s.used
	if remaining <= 0 {
		return nil, fmt.Errorf("%w: cumulative gzip expansion exceeds %d bytes", ErrLimit, s.max)
	}
	limit := remaining
	if limit > MaxGZIPExpandedBytes {
		limit = MaxGZIPExpandedBytes
	}
	var raw []byte
	if s.o.ExpandGZIP != nil {
		var release func()
		raw, release, err = s.o.ExpandGZIP(wire, limit)
		if release != nil {
			s.releases = append(s.releases, release)
		}
	} else {
		raw, err = s.o.Unzip(data)
	}
	if err != nil {
		return nil, fmt.Errorf("layerx: expand gzip_packed: %w", err)
	}
	if len(raw) < bin.Word || len(raw)%bin.Word != 0 {
		return nil, fmt.Errorf("%w: gzip_packed expanded to invalid TL size %d", ErrMismatch, len(raw))
	}
	if len(raw) > limit {
		return nil, fmt.Errorf("%w: gzip expansion %d exceeds limit %d", ErrLimit, len(raw), limit)
	}
	s.used += len(raw)
	return &bin.Buffer{Buf: raw}, nil
}
