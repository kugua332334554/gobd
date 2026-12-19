package layerx

// Lim bounds decoding work.
type Lim struct {
	Bytes int
	Vec   int
	Agg   int
	Depth int
}

// Default returns conservative limits.
func (l Lim) Default() Lim {
	if l.Bytes <= 0 {
		l.Bytes = 1 << 20
	}
	if l.Vec <= 0 {
		l.Vec = 1 << 16
	}
	if l.Agg <= 0 {
		l.Agg = 1 << 18
	}
	if l.Depth <= 0 {
		l.Depth = 32
	}
	return l
}

// MaxGZIPExpandedBytes bounds one expansion and the default cumulative gzip
// expansion budget of one admission.
const MaxGZIPExpandedBytes = 10 << 20

// Opts controls admission.
type Opts struct {
	Lim   Lim
	Unzip Unzip
	// ExpandGZIP is the resource-aware gzip expander. When set it takes
	// precedence over Unzip and receives the complete gzip_packed wire value
	// plus the remaining expansion budget.
	ExpandGZIP GZIPExpander
}

// Unzip expands compressed payloads.
type Unzip func([]byte) ([]byte, error)

// GZIPExpander expands one gzip_packed wire value under a bounded budget. The
// release callback, when non-nil, is called exactly once after decoded data is
// no longer needed.
type GZIPExpander func(wire []byte, maxExpandedBytes int) (expanded []byte, release func(), err error)
