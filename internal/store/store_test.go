package store

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/fulldiveVR/roomcord-bridge-host/internal/wire"
)

const testLogin = "fakechat:demo"

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "host.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func emit(t *testing.T, s *Store, typ string, payload any) {
	t.Helper()
	if _, err := s.Emit(context.Background(), testLogin, typ, payload); err != nil {
		t.Fatal(err)
	}
}

func listed(t *testing.T, s *Store, convID string) wire.Conversation {
	t.Helper()
	items, _, err := s.ListConversations(context.Background(), testLogin, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range items {
		var c wire.Conversation
		if err = json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		if c.ExternalConversationID == convID {
			return c
		}
	}
	t.Fatalf("conversation %s not listed", convID)
	return wire.Conversation{}
}

// seedChat stores a conversation with five inbound messages m1..m5, one minute apart.
func seedChat(t *testing.T, s *Store) {
	t.Helper()
	emit(t, s, wire.EventConversationUpsert, &wire.ConversationUpsertPayload{Conversation: wire.Conversation{
		Network: "fakechat", ExternalConversationID: "c1", Kind: "group", Title: "Group", ParticipantExternalIDs: []string{},
	}})
	base := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	for i := 1; i <= 5; i++ {
		inbound(t, s, fmt.Sprintf("m%d", i), base.Add(time.Duration(i)*time.Minute))
	}
}

func inbound(t *testing.T, s *Store, id string, at time.Time) {
	t.Helper()
	emit(t, s, wire.EventMessageUpsert, &wire.MessageUpsertPayload{Message: wire.Message{
		Network: "fakechat", ExternalConversationID: "c1", ExternalMessageID: id, Direction: "inbound", SenderExternalID: "alice", SentAt: at,
	}})
}

func selfRead(t *testing.T, s *Store, msgID string) *wire.ReadReceiptPayload {
	t.Helper()
	p := &wire.ReadReceiptPayload{ExternalConversationID: "c1", LastReadExternalMessageID: msgID, ReaderExternalID: "demo", IsSelf: true}
	emit(t, s, wire.EventReadReceipt, p)
	return p
}

func assertRead(t *testing.T, c wire.Conversation, lastRead string, unread int) {
	t.Helper()
	if c.LastReadExternalMessageID == nil || *c.LastReadExternalMessageID != lastRead || c.UnreadCount == nil || *c.UnreadCount != unread {
		t.Fatalf("read state %v/%v, want %s/%d", c.LastReadExternalMessageID, c.UnreadCount, lastRead, unread)
	}
}

// Backfill pages and replays on connect bring receipts of the account for older messages after newer ones.
func TestSelfReadNeverMovesBack(t *testing.T) {
	s := openTest(t)
	seedChat(t, s)
	if p := selfRead(t, s, "m4"); *p.UnreadCount != 1 {
		t.Fatalf("unread after m4 %d", *p.UnreadCount)
	}
	p := selfRead(t, s, "m2")
	if p.LastReadExternalMessageID != "m4" || *p.UnreadCount != 1 {
		t.Fatalf("stale receipt sent as %s/%d", p.LastReadExternalMessageID, *p.UnreadCount)
	}
	assertRead(t, listed(t, s, "c1"), "m4", 1)
	// A receipt for an unknown message does not move it back either.
	selfRead(t, s, "gone")
	assertRead(t, listed(t, s, "c1"), "m4", 1)
	// A newer one moves it on.
	selfRead(t, s, "m5")
	assertRead(t, listed(t, s, "c1"), "m5", 0)
}

func TestConversationUpsertKeepsReadState(t *testing.T) {
	s := openTest(t)
	seedChat(t, s)
	selfRead(t, s, "m5")
	emit(t, s, wire.EventConversationUpsert, &wire.ConversationUpsertPayload{Conversation: wire.Conversation{
		Network: "fakechat", ExternalConversationID: "c1", Title: "Renamed", ParticipantExternalIDs: []string{},
	}})
	c := listed(t, s, "c1")
	if c.Title != "Renamed" {
		t.Fatalf("title %q", c.Title)
	}
	assertRead(t, c, "m5", 0)
	// A stale receipt after the upsert is still older than the kept read.
	selfRead(t, s, "m1")
	assertRead(t, listed(t, s, "c1"), "m5", 0)
}

func TestListedUnreadCountsNewMessages(t *testing.T) {
	s := openTest(t)
	seedChat(t, s)
	selfRead(t, s, "m5")
	inbound(t, s, "m6", time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC))
	inbound(t, s, "m7", time.Date(2026, 11, 2, 9, 1, 0, 0, time.UTC))
	assertRead(t, listed(t, s, "c1"), "m5", 2)
}

func TestUnreadBefore(t *testing.T) {
	s := openTest(t)
	seedChat(t, s)
	emit(t, s, wire.EventConversationUpsert, &wire.ConversationUpsertPayload{Conversation: wire.Conversation{
		Network: "fakechat", ExternalConversationID: "c2", Kind: "dm", ParticipantExternalIDs: []string{},
	}})
	emit(t, s, wire.EventMessageUpsert, &wire.MessageUpsertPayload{Message: wire.Message{
		Network: "fakechat", ExternalConversationID: "c2", ExternalMessageID: "n1", Direction: "inbound", SentAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
	}})
	got, err := s.UnreadBefore(context.Background(), testLogin, time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC).UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["c1"] != "m5" {
		t.Fatalf("unread before: %v, want only c1 at m5", got)
	}
	selfRead(t, s, "m3")
	if got, _ = s.UnreadBefore(context.Background(), testLogin, time.Now().UnixMilli()); len(got) != 1 || got["c2"] != "n1" {
		t.Fatalf("after a read: %v, want only c2", got)
	}
}

func TestReadBehind(t *testing.T) {
	s := openTest(t)
	seedChat(t, s)
	ctx := context.Background()
	check := func(msgID string, want bool) {
		t.Helper()
		got, err := s.ReadBehind(ctx, testLogin, "c1", msgID)
		if err != nil || got != want {
			t.Fatalf("ReadBehind(%s) = %v %v, want %v", msgID, got, err, want)
		}
	}
	check("m2", true) // no read yet
	selfRead(t, s, "m3")
	check("m2", false)
	check("m3", false)
	check("m4", true)
	check("unknown", false)
}
