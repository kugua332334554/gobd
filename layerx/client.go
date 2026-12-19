package layerx

import (
	"fmt"
	"sort"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

// ClientID identifies the wire dialect of a client request.
//
// The official client follows the per-layer TL schema directly. Overlay
// clients (for example DrKLO Android) keep private constructors whose fields
// are mapped onto canonical methods.
type ClientID string

// Known client identifiers.
const (
	ClientOfficial          ClientID = "official"
	ClientDrKLOAndroid      ClientID = "drklo_android"
	ClientDrKLOAndroidTheme ClientID = "drklo_android_theme"
)

// ClientKind describes how a client differs from the official layer schema.
type ClientKind string

const (
	// ClientKindOfficialLayers uses the versioned layer schemas directly.
	ClientKindOfficialLayers ClientKind = "official_layers"
	// ClientKindPrivateOverlay adds private RPC constructors on top of layers.
	ClientKindPrivateOverlay ClientKind = "private_rpc_overlay"
)

// ClientDef is one registered client dialect.
type ClientDef struct {
	ID      ClientID
	Kind    ClientKind
	Source  string
	Version string
	Commit  string
}

// OverlayField maps one private request field to a canonical method field.
type OverlayField struct {
	From    string
	To      string
	Convert string
}

// Overlay describes one client-private constructor and how it relates to the
// canonical model. Canonical is zero when the constructor has no canonical
// equivalent.
type ClientOverlay struct {
	Client        ClientID
	Name          string
	Canonical     Sym
	CanonicalName string
	Fields        []OverlayField
	Drops         []string
}

// Converter identifiers used by OverlayField.
const (
	ConvertVectorIntToInputMessage    = "vector_int_to_input_message_id"
	ConvertLongToInputUser            = "long_to_input_user"
	ConvertInputChannelToInputPeer    = "input_channel_to_input_peer"
	ConvertInputThemeSettingsToVector = "input_theme_settings_to_vector"
)

// Clients returns all registered client dialects sorted by ID.
func Clients() []ClientDef {
	out := make([]ClientDef, 0, len(privClients))
	for _, c := range privClients {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Provenance records the locked source of the private request overlay.
type Provenance struct {
	Source    string
	TLSHA256  string
	Reference string
}

// OverlayProvenance returns the private overlay source and locked TL hash.
func OverlayProvenance() Provenance { return privProvenance }

// ClientDefOf returns the definition of a registered client.
func ClientDefOf(id ClientID) (ClientDef, bool) {
	c, ok := privClients[id]
	return c, ok
}

// ClientOfSym resolves which client owns a symbol. Canonical symbols belong
// to the official layer client; private symbols carry their overlay client.
func ClientOfSym(s Sym) (ClientID, bool) {
	if id, ok := privClientOfSym[s]; ok {
		return id, true
	}
	if IsPriv(s) {
		return "", false
	}
	if SymValid(s) {
		return ClientOfficial, true
	}
	return "", false
}

// OverlayOf returns the client-private overlay metadata for a symbol.
func OverlayOf(s Sym) (ClientOverlay, bool) {
	o, ok := privOverlayOfSym[s]
	return o, ok
}

// CanonicalOf returns the canonical method bound to a private constructor.
func CanonicalOf(s Sym) (Sym, string, bool) {
	o, ok := privOverlayOfSym[s]
	if !ok || o.Canonical == 0 {
		return 0, "", false
	}
	return o.Canonical, o.CanonicalName, true
}

// AdaptPrivateRequest converts a decoded client-private request into its
// canonical request object. Client-only constructors without a canonical
// binding return ErrNoPlan.
func AdaptPrivateRequest(s Sym, obj bin.Object) (Sym, bin.Object, error) {
	return adaptPrivateRequest(s, obj)
}

// ConvertOverlayField applies a registered field converter. The concrete
// result type depends on the converter and is described by OverlayField.
func ConvertOverlayField(name string, value any) (any, error) {
	switch name {
	case "":
		return value, nil
	case ConvertVectorIntToInputMessage:
		ids, ok := value.([]int)
		if !ok {
			return nil, fmt.Errorf("%w: converter %s got %T", ErrMismatch, name, value)
		}
		return ConvertIntIDsToInputMessages(ids), nil
	case ConvertLongToInputUser:
		id, ok := value.(int64)
		if !ok {
			return nil, fmt.Errorf("%w: converter %s got %T", ErrMismatch, name, value)
		}
		return ConvertUserIDToInputUser(id), nil
	case ConvertInputChannelToInputPeer:
		channel, ok := value.(tg.InputChannelClass)
		if !ok {
			return nil, fmt.Errorf("%w: converter %s got %T", ErrMismatch, name, value)
		}
		return ConvertChannelToPeer(channel)
	case ConvertInputThemeSettingsToVector:
		settings, ok := value.(tg.InputThemeSettings)
		if !ok {
			return nil, fmt.Errorf("%w: converter %s got %T", ErrMismatch, name, value)
		}
		return ConvertThemeSettingsToVector(settings), nil
	default:
		return nil, fmt.Errorf("layerx: unknown overlay converter %q", name)
	}
}

// ConvertIntIDsToInputMessages adapts a private `Vector<int>` id list.
func ConvertIntIDsToInputMessages(ids []int) []tg.InputMessageClass {
	if ids == nil {
		return nil
	}
	out := make([]tg.InputMessageClass, len(ids))
	for i, id := range ids {
		out[i] = &tg.InputMessageID{ID: id}
	}
	return out
}

// ConvertUserIDToInputUser adapts a private `long` bot/user id.
func ConvertUserIDToInputUser(id int64) tg.InputUserClass {
	return &tg.InputUser{UserID: id}
}

// ConvertChannelToPeer adapts a private `InputChannel`.
func ConvertChannelToPeer(channel tg.InputChannelClass) (tg.InputPeerClass, error) {
	if channel == nil {
		return nil, ErrNil
	}
	switch v := channel.(type) {
	case *tg.InputChannelEmpty:
		if v == nil {
			return nil, ErrNil
		}
		return &tg.InputPeerEmpty{}, nil
	case *tg.InputChannel:
		if v == nil {
			return nil, ErrNil
		}
		return &tg.InputPeerChannel{ChannelID: v.ChannelID, AccessHash: v.AccessHash}, nil
	case *tg.InputChannelFromMessage:
		if v == nil {
			return nil, ErrNil
		}
		return &tg.InputPeerChannelFromMessage{
			Peer:      v.Peer,
			MsgID:     v.MsgID,
			ChannelID: v.ChannelID,
		}, nil
	default:
		return nil, fmt.Errorf("layerx: unsupported input channel %T", channel)
	}
}

// ConvertThemeSettingsToVector adapts a private single theme settings value.
func ConvertThemeSettingsToVector(settings tg.InputThemeSettings) []tg.InputThemeSettings {
	return []tg.InputThemeSettings{settings}
}
