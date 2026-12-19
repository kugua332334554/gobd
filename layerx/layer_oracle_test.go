package layerx

import (
	"bytes"
	"errors"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

func oraclePut(t *testing.T, l Layer, v bin.Object) []byte {
	t.Helper()
	var b bin.Buffer
	if err := Put(&b, l, v); err != nil {
		t.Fatalf("layer %d put %T: %v", l, v, err)
	}
	return append([]byte(nil), b.Buf...)
}

func oracleGet(t *testing.T, l Layer, raw []byte) bin.Object {
	t.Helper()
	b := bin.Buffer{Buf: append([]byte(nil), raw...)}
	obj, err := Get(&b, l)
	if err != nil {
		t.Fatalf("layer %d get: %v", l, err)
	}
	if len(b.Buf) != 0 {
		t.Fatalf("layer %d get left %d bytes", l, len(b.Buf))
	}
	return obj
}

func TestLayer229KeyboardOracle(t *testing.T) {
	m := &tg.ReplyKeyboardMarkup{
		Rows: []tg.KeyboardButtonRow{{
			Buttons: []tg.KeyboardButton{{
				Text: "phone",
				Type: &tg.ButtonTypeRequestPhone{},
			}},
		}},
	}
	want228 := mustHex(t, `
		d199dd85 00000000
		15c4b51c 01000000
		838b6077
		15c4b51c 01000000
		8ffd7e41 00000000
		0570686f6e650000
	`)
	if got := oraclePut(t, L228, m); !bytes.Equal(got, want228) {
		t.Fatalf("L228 keyboard oracle\n got %x\nwant %x", got, want228)
	}
	got228 := oracleGet(t, L228, want228).(*tg.ReplyKeyboardMarkup)
	if got228.Rows[0].Buttons[0].Text != "phone" {
		t.Fatalf("L228 decoded text = %q", got228.Rows[0].Buttons[0].Text)
	}
	if _, ok := got228.Rows[0].Buttons[0].Type.(*tg.ButtonTypeRequestPhone); !ok {
		t.Fatalf("L228 decoded type = %T", got228.Rows[0].Buttons[0].Type)
	}

	want229 := mustHex(t, `
		d199dd85 00000000
		15c4b51c 01000000
		838b6077
		15c4b51c 01000000
		2fa7672f 00000000
		0570686f6e650000
		f9363ddf
	`)
	if got := oraclePut(t, L229, m); !bytes.Equal(got, want229) {
		t.Fatalf("L229 keyboard oracle\n got %x\nwant %x", got, want229)
	}
	got229 := oracleGet(t, L229, want229).(*tg.ReplyKeyboardMarkup)
	if got229.Rows[0].Buttons[0].Text != "phone" {
		t.Fatalf("L229 decoded text = %q", got229.Rows[0].Buttons[0].Text)
	}
	if _, ok := got229.Rows[0].Buttons[0].Type.(*tg.ButtonTypeRequestPhone); !ok {
		t.Fatalf("L229 decoded type = %T", got229.Rows[0].Buttons[0].Type)
	}

	// Force-reply is canonical-only in L229; the L228 bridge and schema must
	// fail closed instead of silently dropping it.
	forceReply := &tg.ReplyKeyboardMarkup{ForceReply: true}
	var b bin.Buffer
	if err := Put(&b, L228, forceReply); !errors.Is(err, ErrAbsent) {
		t.Fatalf("L228 force_reply err = %v, want ErrAbsent", err)
	}
	inline := &tg.ReplyInlineMarkup{ForceReply: true}
	b.Reset()
	if err := Put(&b, L228, inline); !errors.Is(err, ErrAbsent) {
		t.Fatalf("L228 inline force_reply err = %v, want ErrAbsent", err)
	}
	if got := oraclePut(t, L229, inline); len(got) < 4 {
		t.Fatal("L229 inline force_reply missing bytes")
	} else if id := uint32(got[0]) | uint32(got[1])<<8 | uint32(got[2])<<16 | uint32(got[3])<<24; id != 0xb2b15770 {
		t.Fatalf("L229 replyInlineMarkup id = %#08x, want 0xb2b15770", id)
	}
}

func TestLayer230VerificationOracle(t *testing.T) {
	// Literal historical wire: botVerification#f93cd45c bot_id:long icon:long description:string.
	var legacy bin.Buffer
	legacy.PutID(0xf93cd45c)
	legacy.PutLong(42)
	legacy.PutLong(99)
	legacy.PutString("verified")
	raw := append([]byte(nil), legacy.Buf...)
	for _, l := range []Layer{L228, L229} {
		v, ok := oracleGet(t, l, raw).(*tg.BotVerification)
		if !ok {
			t.Fatalf("layer %d decoded verification type", l)
		}
		if v.BotID != 42 || v.Icon != 99 || v.Description.Text != "verified" || len(v.Description.Entities) != 0 {
			t.Fatalf("layer %d decoded verification = %+v", l, v)
		}
		if got := oraclePut(t, l, v); !bytes.Equal(got, raw) {
			t.Fatalf("layer %d legacy verification bytes\n got %x\nwant %x", l, got, raw)
		}
	}

	rich := &tg.BotVerification{
		BotID: 42,
		Icon:  99,
		Description: tg.TextWithEntities{
			Text:     "verified",
			Entities: []tg.MessageEntityClass{&tg.MessageEntityBold{Length: 8}},
		},
	}
	for _, l := range []Layer{L228, L229} {
		var b bin.Buffer
		if err := Put(&b, l, rich); !errors.Is(err, ErrAbsent) {
			t.Fatalf("layer %d rich verification err = %v, want ErrAbsent", l, err)
		}
	}
	for _, l := range []Layer{L230, L231, L232, L233, L234, L235, L236, L237} {
		raw := oraclePut(t, l, rich)
		if id := uint32(raw[0]) | uint32(raw[1])<<8 | uint32(raw[2])<<16 | uint32(raw[3])<<24; id != 0xf72e0ed9 {
			t.Fatalf("layer %d rich verification ctor = %#08x, want 0xf72e0ed9", l, id)
		}
		got := oracleGet(t, l, raw).(*tg.BotVerification)
		if got.Description.Text != "verified" || len(got.Description.Entities) != 1 {
			t.Fatalf("layer %d rich verification round trip = %+v", l, got)
		}
	}
}

func TestLayer230FlagRejectionAndLayer231URLAuth(t *testing.T) {
	// Layer 230 new optional flags must not be silently dropped on older layers.
	deletable := &tg.Username{Username: "alice", Deletable: true}
	expired := &tg.Username{Username: "alice", Expired: true}
	for _, l := range []Layer{L228, L229} {
		var b bin.Buffer
		if err := Put(&b, l, deletable); !errors.Is(err, ErrAbsent) {
			t.Fatalf("layer %d username deletable err = %v, want ErrAbsent", l, err)
		}
		b.Reset()
		if err := Put(&b, l, expired); !errors.Is(err, ErrAbsent) {
			t.Fatalf("layer %d username expired err = %v, want ErrAbsent", l, err)
		}
		b.Reset()
		if err := Put(&b, l, &tg.BotsCheckUsernameRequest{Username: "alice", Additional: true}); !errors.Is(err, ErrAbsent) {
			t.Fatalf("layer %d bots.checkUsername additional err = %v, want ErrAbsent", l, err)
		}
	}
	gotUser := oracleGet(t, L230, oraclePut(t, L230, deletable)).(*tg.Username)
	if !gotUser.Deletable || gotUser.Username != "alice" {
		t.Fatalf("layer 230 username = %+v", gotUser)
	}

	// Layer 231 retags messages.acceptUrlAuth and urlAuthResultRequest while
	// keeping the historical L230 wire IDs.
	accept := &tg.MessagesAcceptURLAuthRequest{}
	accept.SetURL("tg://oauth?token=test")
	var l230Oracle bin.Buffer
	l230Oracle.PutID(0x67a3f0de)
	l230Oracle.PutInt(1 << 2)
	l230Oracle.PutString("tg://oauth?token=test")
	if got := oraclePut(t, L230, accept); !bytes.Equal(got, l230Oracle.Buf) {
		t.Fatalf("L230 acceptUrlAuth\n got %x\nwant %x", got, l230Oracle.Buf)
	}
	var l231Oracle bin.Buffer
	l231Oracle.PutID(0x18dd4e92)
	l231Oracle.PutInt(1 << 2)
	l231Oracle.PutString("tg://oauth?token=test")
	if got := oraclePut(t, L231, accept); !bytes.Equal(got, l231Oracle.Buf) {
		t.Fatalf("L231 acceptUrlAuth\n got %x\nwant %x", got, l231Oracle.Buf)
	}

	session := tg.InputTonConnectOauthSession{
		SessionID:       42,
		ChallengeAnswer: []byte{1},
		Body:            []byte{2},
		Proof:           tg.WalletOwnershipProof{Timestamp: 123, Signature: []byte{3}},
	}
	walletAccept := &tg.MessagesAcceptURLAuthRequest{}
	walletAccept.SetURL("tg://oauth?token=test")
	walletAccept.SetTonconnectSession(session)
	for _, l := range []Layer{L228, L229, L230} {
		var b bin.Buffer
		if err := Put(&b, l, walletAccept); !errors.Is(err, ErrAbsent) {
			t.Fatalf("layer %d wallet accept err = %v, want ErrAbsent", l, err)
		}
	}
	gotAccept := oracleGet(t, L231, oraclePut(t, L231, walletAccept)).(*tg.MessagesAcceptURLAuthRequest)
	if got, ok := gotAccept.GetTonconnectSession(); !ok || got.SessionID != 42 {
		t.Fatalf("L231 wallet session = %+v present=%v", got, ok)
	}

	prompt := &tg.URLAuthResultRequest{Bot: &tg.UserEmpty{ID: 7}, Domain: "example.test"}
	prompt.SetRequestWriteAccess(true)
	prompt.SetRequestWallet(true)
	prompt.SetTcSessionID(42)
	prompt.SetTcClientID("wallet-client")
	p230 := oracleGet(t, L230, oraclePut(t, L230, prompt)).(*tg.URLAuthResultRequest)
	if p230.RequestWallet || p230.Flags.Has(8) || p230.Flags.Has(9) || p230.Flags.Has(10) {
		t.Fatalf("L230 wallet prompt leaked: flags=%v requestWallet=%v", p230.Flags, p230.RequestWallet)
	}
	if !p230.RequestWriteAccess || p230.Domain != "example.test" {
		t.Fatalf("L230 ordinary consent lost: %+v", p230)
	}
	rawL231 := oraclePut(t, L231, prompt)
	if id := uint32(rawL231[0]) | uint32(rawL231[1])<<8 | uint32(rawL231[2])<<16 | uint32(rawL231[3])<<24; id != 0xbdca6167 {
		t.Fatalf("L231 urlAuthResultRequest ctor = %#08x, want 0xbdca6167", id)
	}
	p231 := oracleGet(t, L231, rawL231).(*tg.URLAuthResultRequest)
	if !p231.RequestWallet || !p231.Flags.Has(8) || !p231.Flags.Has(9) || !p231.Flags.Has(10) ||
		p231.TcSessionID != 42 || p231.TcClientID != "wallet-client" {
		t.Fatalf("L231 wallet prompt lost: %+v", p231)
	}

	// Present-empty wallet metadata must survive decode, not collapse into
	// absent flags.
	emptyPrompt := &tg.URLAuthResultRequest{Bot: &tg.UserEmpty{ID: 7}, Domain: "example.test"}
	emptyPrompt.SetRequestWallet(true)
	emptyPrompt.SetTcSessionID(0)
	emptyPrompt.SetTcClientID("")
	pEmpty := oracleGet(t, L231, oraclePut(t, L231, emptyPrompt)).(*tg.URLAuthResultRequest)
	if !pEmpty.RequestWallet || !pEmpty.Flags.Has(8) || !pEmpty.Flags.Has(9) || !pEmpty.Flags.Has(10) {
		t.Fatalf("L231 present-empty wallet metadata lost: %+v flags=%v", pEmpty, pEmpty.Flags)
	}
}

func TestLayer232RetagsAndQuoteFallback(t *testing.T) {
	channel := func(inNews bool) *tg.Channel {
		v := &tg.Channel{ID: 9, Title: "channel", Photo: &tg.ChatPhotoEmpty{}, Date: 1}
		if inNews {
			v.SetInNews(true)
			v.SetPinnedMsgID(77)
		}
		return v
	}
	full := func(shareTheme bool) *tg.ChannelFull {
		v := &tg.ChannelFull{ID: 9, ChatPhoto: &tg.PhotoEmpty{ID: 1}}
		if shareTheme {
			v.SetShareTheme(&tg.ShareThemeDefault{})
		}
		return v
	}
	userFull := func(shareTheme bool) *tg.UserFull {
		v := &tg.UserFull{ID: 1, CommonChatsCount: 2}
		if shareTheme {
			v.SetWalletCard(tg.WalletCard{Address: "EQ", Balance: 5})
			v.SetShareTheme(&tg.ShareThemeDefault{})
		}
		return v
	}
	ctor := func(raw []byte) uint32 {
		return uint32(raw[0]) | uint32(raw[1])<<8 | uint32(raw[2])<<16 | uint32(raw[3])<<24
	}
	// Layer 232 retags channel/channelFull/userFull; new optional members do
	// not leak into older exact layers.
	if id := ctor(oraclePut(t, L231, channel(false))); id != 0xd49f34c6 {
		t.Fatalf("L231 channel ctor = %#08x", id)
	}
	if id := ctor(oraclePut(t, L232, channel(false))); id != 0x7ad15240 {
		t.Fatalf("L232 channel ctor = %#08x", id)
	}
	if a, b := oraclePut(t, L231, channel(false)), oraclePut(t, L231, channel(true)); !bytes.Equal(a, b) {
		t.Fatal("L232 channel fields leaked into L231")
	}
	if id := ctor(oraclePut(t, L231, full(false))); id != 0xa04e8d3a {
		t.Fatalf("L231 channelFull ctor = %#08x", id)
	}
	if id := ctor(oraclePut(t, L232, full(false))); id != 0xc4c4dd40 {
		t.Fatalf("L232 channelFull ctor = %#08x", id)
	}
	if a, b := oraclePut(t, L231, full(false)), oraclePut(t, L231, full(true)); !bytes.Equal(a, b) {
		t.Fatal("L232 channelFull fields leaked into L231")
	}
	if id := ctor(oraclePut(t, L231, userFull(false))); id != 0x06cbe645 {
		t.Fatalf("L231 userFull ctor = %#08x", id)
	}
	if id := ctor(oraclePut(t, L232, userFull(false))); id != 0xb90c2afd {
		t.Fatalf("L232 userFull ctor = %#08x", id)
	}
	if a, b := oraclePut(t, L231, userFull(false)), oraclePut(t, L231, userFull(true)); !bytes.Equal(a, b) {
		t.Fatal("L232 userFull fields leaked into L231")
	}

	// Rich quote is dropped in older layers while the flat quote_text
	// fallback is retained; L232 keeps quote_rich.
	header := &tg.MessageReplyHeader{}
	header.SetReplyToMsgID(3)
	header.SetQuote(true)
	header.SetQuoteText("quoted")
	header.SetQuoteRich([]tg.RichTextClass{&tg.TextBold{Text: &tg.TextPlain{Text: "quoted"}}})
	for _, l := range []Layer{L228, L229, L230, L231} {
		got := oracleGet(t, l, oraclePut(t, l, header)).(*tg.MessageReplyHeader)
		text, ok := got.GetQuoteText()
		if !ok || text != "quoted" || !got.Quote {
			t.Fatalf("layer %d lost flat quote: %+v", l, got)
		}
		if _, ok := got.GetQuoteRich(); ok {
			t.Fatalf("layer %d kept quote_rich", l)
		}
	}
	got232 := oracleGet(t, L232, oraclePut(t, L232, header)).(*tg.MessageReplyHeader)
	if rich, ok := got232.GetQuoteRich(); !ok || len(rich) != 1 {
		t.Fatalf("layer 232 quote_rich lost: %+v", got232)
	}
}

func TestLayer233ToggleForumAndProjection(t *testing.T) {
	withSidebar := &tg.ChannelsToggleForumRequest{
		Channel: &tg.InputChannelEmpty{}, Enabled: true, Tabs: true, Sidebar: true,
	}
	withoutSidebar := &tg.ChannelsToggleForumRequest{
		Channel: &tg.InputChannelEmpty{}, Enabled: true, Tabs: true,
	}
	for _, l := range []Layer{L228, L229, L230, L231, L232} {
		a := oraclePut(t, l, withSidebar)
		b := oraclePut(t, l, withoutSidebar)
		if !bytes.Equal(a, b) {
			t.Fatalf("layer %d sidebar changed historical wire", l)
		}
		if id := uint32(a[0]) | uint32(a[1])<<8 | uint32(a[2])<<16 | uint32(a[3])<<24; id != 0x3ff75734 {
			t.Fatalf("layer %d toggleForum ctor = %#08x", l, id)
		}
		got := oracleGet(t, l, a).(*tg.ChannelsToggleForumRequest)
		if got.Sidebar {
			t.Fatalf("layer %d decoded sidebar=true", l)
		}
	}
	raw233 := oraclePut(t, L233, withSidebar)
	if id := uint32(raw233[0]) | uint32(raw233[1])<<8 | uint32(raw233[2])<<16 | uint32(raw233[3])<<24; id != 0xa2952b54 {
		t.Fatalf("L233 toggleForum ctor = %#08x", id)
	}
	if got := oracleGet(t, L233, raw233).(*tg.ChannelsToggleForumRequest); !got.Sidebar {
		t.Fatal("L233 toggleForum lost sidebar")
	}

	// Widget media projects to unsupported before L233 and is preserved from
	// L233 onward.
	msg := &tg.Message{
		ID: 1, PeerID: &tg.PeerUser{UserID: 2}, Date: 3, Message: "widget",
		Media: &tg.MessageMediaWidget{Width: 320, Height: 200, Payload: []byte("<b>x</b>"), CanQuery: true},
	}
	for _, l := range []Layer{L228, L229, L230, L231, L232} {
		got := oracleGet(t, l, oraclePut(t, l, msg)).(*tg.Message)
		if _, ok := got.Media.(*tg.MessageMediaUnsupported); !ok {
			t.Fatalf("layer %d widget media = %T, want unsupported", l, got.Media)
		}
	}
	gotWidget := oracleGet(t, L233, oraclePut(t, L233, msg)).(*tg.Message)
	if _, ok := gotWidget.Media.(*tg.MessageMediaWidget); !ok {
		t.Fatalf("layer 233 widget media = %T", gotWidget.Media)
	}

	// Ephemeral fields added in L229 must fail closed in L228.
	ephemeral := &tg.EphemeralMessage{
		ID: 1, FromID: &tg.PeerUser{UserID: 1}, ReceiverID: 2, Date: 3, Message: "x",
		AnchorMsgID: 5,
	}
	var b bin.Buffer
	if err := Put(&b, L228, ephemeral); !errors.Is(err, ErrAbsent) {
		t.Fatalf("L228 ephemeral anchor_msg_id err = %v, want ErrAbsent", err)
	}
	gotEphemeral := oracleGet(t, L229, oraclePut(t, L229, ephemeral)).(*tg.EphemeralMessage)
	if gotEphemeral.AnchorMsgID != 5 {
		t.Fatalf("L229 ephemeral anchor = %d", gotEphemeral.AnchorMsgID)
	}
}

func TestLayer235To237RetagsAndFeedSettings(t *testing.T) {
	ctor := func(raw []byte) uint32 {
		return uint32(raw[0]) | uint32(raw[1])<<8 | uint32(raw[2])<<16 | uint32(raw[3])<<24
	}

	// Layer 235 retags userFull and inputMessageReadMetric.
	uf := &tg.UserFull{ID: 1, CommonChatsCount: 2}
	if id := ctor(oraclePut(t, L234, uf)); id != 0xb90c2afd {
		t.Fatalf("L234 userFull ctor = %#08x", id)
	}
	if id := ctor(oraclePut(t, L235, uf)); id != 0x12c774ad {
		t.Fatalf("L235 userFull ctor = %#08x", id)
	}
	metric := &tg.InputMessageReadMetric{
		MsgID: 1, ViewID: 2, TimeInViewMs: 3, ActiveTimeInViewMs: 4,
		HeightToViewportRatioPermille: 5, SeenRangeRatioPermille: 6,
	}
	metric.SetRecommendationID(7)
	metric.SetRecommendationRank(8)
	metric.SetRecommendationRole("role")
	metric.SetSurface("surface")
	metric.SetEventTime(9)
	plainMetric := *metric
	plainMetric.SetRecommendationID(0)
	plainMetric.SetRecommendationRank(0)
	plainMetric.SetRecommendationRole("")
	plainMetric.SetSurface("")
	plainMetric.SetEventTime(0)
	if a, b := oraclePut(t, L234, metric), oraclePut(t, L234, &plainMetric); !bytes.Equal(a, b) {
		t.Fatal("L235 inputMessageReadMetric fields leaked into L234")
	}
	if id := ctor(oraclePut(t, L234, &plainMetric)); id != 0x402b4495 {
		t.Fatalf("L234 inputMessageReadMetric ctor = %#08x", id)
	}
	if id := ctor(oraclePut(t, L235, metric)); id != 0xea8fc40d {
		t.Fatalf("L235 inputMessageReadMetric ctor = %#08x", id)
	}
	if got := oracleGet(t, L235, oraclePut(t, L235, metric)).(*tg.InputMessageReadMetric); got.RecommendationID != 7 {
		t.Fatalf("L235 inputMessageReadMetric = %+v", got)
	}

	// channels.joinChannel for_news is canonical-only from L235.
	join := &tg.ChannelsJoinChannelRequest{Channel: &tg.InputChannelEmpty{}}
	join.SetForNews(true)
	plainJoin := &tg.ChannelsJoinChannelRequest{Channel: &tg.InputChannelEmpty{}}
	if a, b := oraclePut(t, L234, join), oraclePut(t, L234, plainJoin); !bytes.Equal(a, b) {
		t.Fatal("joinChannel for_news leaked into L234")
	}
	if id := ctor(oraclePut(t, L234, plainJoin)); id != 0x7f6a1e22 {
		t.Fatalf("L234 joinChannel ctor = %#08x", id)
	}
	if id := ctor(oraclePut(t, L235, join)); id != 0x416cb50c {
		t.Fatalf("L235 joinChannel ctor = %#08x", id)
	}
	if got := oracleGet(t, L235, oraclePut(t, L235, join)).(*tg.ChannelsJoinChannelRequest); !got.ForNews {
		t.Fatal("L235 joinChannel lost for_news")
	}

	// Layer 236 retags messages.sponsoredMessages and adds first_after_posts.
	sponsored := &tg.MessagesSponsoredMessages{}
	sponsored.SetFirstAfterPosts(3)
	plainSponsored := &tg.MessagesSponsoredMessages{}
	if a, b := oraclePut(t, L235, sponsored), oraclePut(t, L235, plainSponsored); !bytes.Equal(a, b) {
		t.Fatal("first_after_posts leaked into L235")
	}
	if id := ctor(oraclePut(t, L235, plainSponsored)); id != 0xffda656d {
		t.Fatalf("L235 sponsoredMessages ctor = %#08x", id)
	}
	if id := ctor(oraclePut(t, L236, sponsored)); id != 0x9aa4ce9f {
		t.Fatalf("L236 sponsoredMessages ctor = %#08x", id)
	}
	if got := oracleGet(t, L236, oraclePut(t, L236, sponsored)).(*tg.MessagesSponsoredMessages); true {
		v, ok := got.GetFirstAfterPosts()
		if !ok || v != 3 {
			t.Fatalf("L236 first_after_posts lost: %+v", got)
		}
	}

	// Layer 237 adds authorization.sim_bind_primary and feed settings.
	auth := func(sim bool) *tg.Authorization {
		v := &tg.Authorization{
			Hash: 1, DeviceModel: "device", Platform: "platform", SystemVersion: "system",
			APIID: 1, AppName: "app", AppVersion: "1.0", DateCreated: 1, DateActive: 2,
			IP: "127.0.0.1", Country: "US", Region: "CA",
		}
		if sim {
			v.SetSimBindPrimary(true)
		}
		return v
	}
	if a, b := oraclePut(t, L236, auth(true)), oraclePut(t, L236, auth(false)); !bytes.Equal(a, b) {
		t.Fatal("sim_bind_primary leaked into L236")
	}
	if id := ctor(oraclePut(t, L236, auth(false))); id != 0xad01d61d {
		t.Fatalf("L236 authorization ctor = %#08x", id)
	}
	if got := oracleGet(t, L237, oraclePut(t, L237, auth(true))).(*tg.Authorization); !got.SimBindPrimary {
		t.Fatal("L237 authorization lost sim_bind_primary")
	}

	feedReq := &tg.FeedGetFeedRequest{FilterID: 1, AddOffset: 0, Limit: 10, Hash: 2}
	richFeedReq := &tg.FeedGetFeedRequest{FilterID: 1, AddOffset: 0, Limit: 10, Hash: 2}
	var sources tg.FeedSourcesSettings
	sources.SetFilterIDs([]int{1, 2})
	richFeedReq.SetSettings(sources)
	if a, b := oraclePut(t, L236, feedReq), oraclePut(t, L236, richFeedReq); !bytes.Equal(a, b) {
		t.Fatal("feed.getFeed settings leaked into L236")
	}
	if id := ctor(oraclePut(t, L236, feedReq)); id != 0x7e76d7d3 {
		t.Fatalf("L236 feed.getFeed ctor = %#08x", id)
	}
	if id := ctor(oraclePut(t, L237, richFeedReq)); id != 0x9be28f71 {
		t.Fatalf("L237 feed.getFeed ctor = %#08x", id)
	}
	if got := oracleGet(t, L237, oraclePut(t, L237, richFeedReq)).(*tg.FeedGetFeedRequest); len(got.Settings.FilterIDs) != 2 {
		t.Fatalf("L237 feed.getFeed settings lost: %+v", got.Settings)
	}

	oldMessages := &tg.FeedFeedMessages{}
	richMessages := &tg.FeedFeedMessages{}
	var settings tg.FeedSettings
	settings.SetExpandedView(true)
	richMessages.Settings = settings
	if a, b := oraclePut(t, L235, oldMessages), oraclePut(t, L235, richMessages); !bytes.Equal(a, b) {
		t.Fatal("feed.feedMessages settings leaked into L235")
	}
	if id := ctor(oraclePut(t, L235, oldMessages)); id != 0xdcf754b9 {
		t.Fatalf("L235 feed.feedMessages ctor = %#08x", id)
	}
	if id := ctor(oraclePut(t, L237, richMessages)); id != 0xb5704d14 {
		t.Fatalf("L237 feed.feedMessages ctor = %#08x", id)
	}
	if got := oracleGet(t, L235, oraclePut(t, L235, richMessages)).(*tg.FeedFeedMessages); !got.Settings.Zero() {
		t.Fatalf("L235 feed.feedMessages settings = %+v, want empty", got.Settings)
	}
	if got := oracleGet(t, L237, oraclePut(t, L237, richMessages)).(*tg.FeedFeedMessages); !got.Settings.ExpandedView {
		t.Fatalf("L237 feed.feedMessages settings lost: %+v", got.Settings)
	}

	notModified := &tg.FeedFeedMessagesNotModified{}
	richNotModified := &tg.FeedFeedMessagesNotModified{Settings: settings}
	if a, b := oraclePut(t, L235, notModified), oraclePut(t, L235, richNotModified); !bytes.Equal(a, b) {
		t.Fatal("feed.feedMessagesNotModified settings leaked into L235")
	}
	if id := ctor(oraclePut(t, L235, notModified)); id != 0xdb1a3503 {
		t.Fatalf("L235 feed.feedMessagesNotModified ctor = %#08x", id)
	}
	if id := ctor(oraclePut(t, L237, richNotModified)); id != 0xc7a196e2 {
		t.Fatalf("L237 feed.feedMessagesNotModified ctor = %#08x", id)
	}
	if got := oracleGet(t, L235, oraclePut(t, L235, richNotModified)).(*tg.FeedFeedMessagesNotModified); !got.Settings.Zero() {
		t.Fatalf("L235 feed.feedMessagesNotModified settings = %+v, want empty", got.Settings)
	}
	if got := oracleGet(t, L237, oraclePut(t, L237, richNotModified)).(*tg.FeedFeedMessagesNotModified); !got.Settings.ExpandedView {
		t.Fatalf("L237 feed.feedMessagesNotModified settings lost: %+v", got.Settings)
	}
}

func TestLayer234RetagsAndTopicsProjection(t *testing.T) {
	ctor := func(raw []byte) uint32 {
		return uint32(raw[0]) | uint32(raw[1])<<8 | uint32(raw[2])<<16 | uint32(raw[3])<<24
	}
	ps := &tg.PeerSettings{}
	if id := ctor(oraclePut(t, L233, ps)); id != 0xf47741f7 {
		t.Fatalf("L233 peerSettings ctor = %#08x", id)
	}
	if id := ctor(oraclePut(t, L234, ps)); id != 0x2441c84b {
		t.Fatalf("L234 peerSettings ctor = %#08x", id)
	}

	plain := &tg.MessagesDialogs{}
	rich := &tg.MessagesDialogs{}
	rich.SetTopics([]tg.ForumTopicClass{})
	if id := ctor(oraclePut(t, L233, plain)); id != 0x15ba6c40 {
		t.Fatalf("L233 messages.dialogs ctor = %#08x", id)
	}
	if id := ctor(oraclePut(t, L234, plain)); id != 0x2dfdd993 {
		t.Fatalf("L234 messages.dialogs ctor = %#08x", id)
	}
	if a, b := oraclePut(t, L233, plain), oraclePut(t, L233, rich); !bytes.Equal(a, b) {
		t.Fatal("L234 messages.dialogs topics leaked into L233")
	}
	if got := oracleGet(t, L234, oraclePut(t, L234, rich)).(*tg.MessagesDialogs); !got.Flags.Has(0) {
		t.Fatalf("L234 messages.dialogs topics flag lost: %v", got.Flags)
	}
	if got := oracleGet(t, L234, oraclePut(t, L234, plain)).(*tg.MessagesDialogs); got.Topics != nil {
		t.Fatalf("L234 plain topics = %v", got.Topics)
	}
}
