// roomcord-bridge-host - A host process for the mautrix bridgev2 network connectors.
// Copyright (C) 2026 The roomcord-bridge-host authors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, version 3 of the License.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.
//
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	fcconnector "github.com/fulldiveVR/roomcord-bridge-host/internal/fakechat/connector"
	"github.com/fulldiveVR/roomcord-bridge-host/internal/fakechat/media"
	fcserver "github.com/fulldiveVR/roomcord-bridge-host/internal/fakechat/server"
	"github.com/fulldiveVR/roomcord-bridge-host/internal/localmatrix"
	"github.com/fulldiveVR/roomcord-bridge-host/internal/login"
	"github.com/fulldiveVR/roomcord-bridge-host/internal/store"
	"github.com/fulldiveVR/roomcord-bridge-host/internal/wire"
)

func sha(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// avatarBytes downloads an avatar and checks that its id is the sha256 of the bytes.
func (h *fcHarness) avatarBytes(key, avatarID string) []byte {
	h.t.Helper()
	code, raw := h.do("GET", "/accounts/"+key+"/avatars/"+avatarID, nil)
	if code != 200 {
		h.t.Fatalf("avatar %s: %d %s", avatarID, code, raw)
	}
	if sha(raw) != avatarID {
		h.t.Fatalf("avatar bytes hash %s, want %s", sha(raw), avatarID)
	}
	return raw
}

func (h *fcHarness) avatarPage(key string) wire.ConversationPage {
	h.t.Helper()
	var page wire.ConversationPage
	h.doJSON("GET", "/accounts/"+key+"/conversations", nil, &page, 200)
	return page
}

func TestAvatarsInConversationsAndParticipants(t *testing.T) {
	h := newFCHarness(t, 0)
	key := h.passwordLogin("demo", fcserver.DemoPassword, nil)
	h.waitConversations(key, 4)

	page := h.avatarPage(key)
	var alice *wire.Conversation
	for i := range page.Items {
		if page.Items[i].ExternalConversationID == "dm-alice" {
			alice = &page.Items[i]
		}
	}
	if alice == nil || alice.AvatarID == nil {
		t.Fatalf("dm-alice has no avatar: %+v", alice)
	}
	if alice.AvatarURL != nil {
		t.Fatalf("avatarUrl stays null: %v", *alice.AvatarURL)
	}
	png := h.avatarBytes(key, *alice.AvatarID)
	if want := media.Avatar(color.RGBA{}); len(png) == 0 || string(png[1:4]) != string(want[1:4]) {
		t.Fatalf("avatar is not a PNG")
	}

	// Participants come with the page, once each, with their own avatars.
	byID := map[string]wire.Participant{}
	for _, p := range page.Participants {
		if _, dup := byID[p.ExternalParticipantID]; dup {
			t.Fatalf("participant %s listed twice", p.ExternalParticipantID)
		}
		byID[p.ExternalParticipantID] = p
	}
	p, ok := byID["alice"]
	if !ok || p.AvatarID == nil || p.DisplayName != "Alice Andersen" || p.IsSelf {
		t.Fatalf("alice participant %+v", p)
	}
	h.avatarBytes(key, *p.AvatarID)

	// The event stream carries the same ids.
	fr := h.stream(key)
	fr.wait("dm-alice upsert with avatar", func(f frame) bool {
		var payload wire.ConversationUpsertPayload
		return f.Type == wire.EventConversationUpsert && json.Unmarshal(f.Payload, &payload) == nil &&
			payload.Conversation.ExternalConversationID == "dm-alice" && payload.Conversation.AvatarID != nil &&
			*payload.Conversation.AvatarID == *alice.AvatarID
	})

	// Unknown and malformed ids are 404.
	for _, bad := range []string{sha([]byte("nothing")), "abc", "../../etc"} {
		if code, _ := h.do("GET", "/accounts/"+key+"/avatars/"+bad, nil); code != 404 {
			t.Fatalf("avatar %q: %d, want 404", bad, code)
		}
	}
}

func TestAvatarChangesAndIsolation(t *testing.T) {
	h := newFCHarness(t, 0)
	key := h.passwordLogin("demo", fcserver.DemoPassword, nil)
	r := h.submit(h.start("password", map[string]any{"userId": "u2"}), map[string]string{"username": "secure", "password": fcserver.SecurePassword})
	if r = h.submit(r, map[string]string{"code": fcserver.Secure2FA}); r.Step.Kind != wire.KindDone {
		t.Fatalf("second login %+v", r.Step)
	}
	other := r.Step.LoginID
	h.waitConversations(key, 4)
	fr := h.stream(key)
	_, loginID, _ := login.ParseLoginKey(key)
	net := h.reg.Get(fcconnector.NetworkID)
	ctx := context.Background()

	// A new group picture reaches the stream and only this login can fetch it.
	groupPNG := media.Avatar(color.RGBA{R: 10, G: 200, B: 30, A: 255})
	mxc, err := localmatrix.StoreMedia(ctx, h.reg.Store, h.reg.MediaDir, "", groupPNG, "avatar.png", "image/png")
	if err != nil {
		t.Fatal(err)
	}
	roomID := localmatrix.RoomID(networkid.PortalKey{ID: "grp-project", Receiver: networkid.UserLoginID(loginID)})
	setRoomAvatar := func(url id.ContentURIString) {
		t.Helper()
		content := &event.Content{Parsed: &event.RoomAvatarEventContent{URL: url}}
		if _, err := net.Matrix.BotIntent().SendState(ctx, roomID, event.StateRoomAvatar, "", content, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	setRoomAvatar(mxc)
	groupID := sha(groupPNG)
	fr.wait("grp-project new avatar", func(f frame) bool {
		var p wire.ConversationUpsertPayload
		return f.Type == wire.EventConversationUpsert && json.Unmarshal(f.Payload, &p) == nil &&
			p.Conversation.ExternalConversationID == "grp-project" && p.Conversation.AvatarID != nil && *p.Conversation.AvatarID == groupID &&
			p.Conversation.Title == "Project X"
	})
	h.avatarBytes(key, groupID)
	if code, _ := h.do("GET", "/accounts/"+other+"/avatars/"+groupID, nil); code != 404 {
		t.Fatalf("another login fetched the avatar: %d", code)
	}

	// A removed picture is a null id.
	setRoomAvatar("")
	fr.wait("grp-project avatar removed", func(f frame) bool {
		var p wire.ConversationUpsertPayload
		var raw map[string]map[string]any
		_ = json.Unmarshal(f.Payload, &raw)
		_, hasKey := raw["conversation"]["avatarId"]
		return f.Type == wire.EventConversationUpsert && json.Unmarshal(f.Payload, &p) == nil &&
			p.Conversation.ExternalConversationID == "grp-project" && hasKey && p.Conversation.AvatarID == nil
	})

	// A contact's new picture is a participant_upsert with the new id. The file is stored
	// the way hosts before avatar support stored it (no sha256), so the id is computed late.
	bobPNG := media.Avatar(color.RGBA{R: 200, G: 20, B: 90, A: 255})
	if err = os.WriteFile(filepath.Join(h.reg.MediaDir, "legacybob"), bobPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	if err = h.reg.Store.PutMedia(ctx, &store.Media{ID: "legacybob", MimeType: "image/png", FileName: "avatar.png", Size: int64(len(bobPNG))}); err != nil {
		t.Fatal(err)
	}
	bobMXC := id.ContentURIString("mxc://" + localmatrix.ServerName + "/legacybob")
	if err = net.Matrix.GhostIntent("bob").SetAvatarURL(ctx, bobMXC); err != nil {
		t.Fatal(err)
	}
	bobID := sha(bobPNG)
	fr.wait("bob new avatar", func(f frame) bool {
		var p wire.ParticipantUpsertPayload
		return f.Type == wire.EventParticipantUpsert && json.Unmarshal(f.Payload, &p) == nil &&
			p.Participant.ExternalParticipantID == "bob" && p.Participant.AvatarID != nil && *p.Participant.AvatarID == bobID
	})
	h.avatarBytes(key, bobID)

	// Data deletion drops the grants.
	h.doJSON("DELETE", "/accounts/"+key+"/data", nil, nil, 204)
	if code, _ := h.do("GET", "/accounts/"+key+"/avatars/"+bobID, nil); code != 404 {
		t.Fatalf("avatar after data deletion: %d", code)
	}
}
