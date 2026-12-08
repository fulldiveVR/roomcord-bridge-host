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
	"encoding/json"
	"testing"

	"maunium.net/go/mautrix/bridgev2/networkid"

	fcconnector "github.com/fulldiveVR/roomcord-bridge-host/internal/fakechat/connector"
	fcserver "github.com/fulldiveVR/roomcord-bridge-host/internal/fakechat/server"
	"github.com/fulldiveVR/roomcord-bridge-host/internal/login"
	"github.com/fulldiveVR/roomcord-bridge-host/internal/wire"
)

func participantFrame(f frame, id, name string, after int64) bool {
	var p wire.ParticipantUpsertPayload
	return f.Seq > after && f.Type == wire.EventParticipantUpsert && json.Unmarshal(f.Payload, &p) == nil &&
		p.Participant.ExternalParticipantID == id && p.Participant.DisplayName == name
}

// A contact name stored with the suffix of an old displayname template loses it on start, and a
// DM portal row that bridgev2 left without the contact's name and picture gets them back.
func TestRefreshProfilesCleansNamesAndDMs(t *testing.T) {
	h := newFCHarness(t, 0)
	key := h.passwordLogin("demo", fcserver.DemoPassword, nil)
	h.waitConversations(key, 4)
	_, loginID, _ := login.ParseLoginKey(key)
	net := h.reg.Get(fcconnector.NetworkID)
	ctx := context.Background()
	fr := h.stream(key)

	// A rename reaches the stream as a participant_upsert.
	alice, err := net.Bridge.GetExistingGhostByID(ctx, "alice")
	if err != nil || alice == nil {
		t.Fatalf("ghost alice: %v", err)
	}
	alice.UpdateName(ctx, "Alice Andersen (FC)")
	if err = net.Bridge.DB.Ghost.Update(ctx, alice.Ghost); err != nil {
		t.Fatal(err)
	}
	suffixed := fr.wait("alice with the suffix", func(f frame) bool { return participantFrame(f, "alice", "Alice Andersen (FC)", 0) })

	// The DM row as bridgev2 leaves it: picture and name only in memory, not in the database.
	portal, err := net.Bridge.GetExistingPortalByKey(ctx, networkid.PortalKey{ID: "dm-alice", Receiver: networkid.UserLoginID(loginID)})
	if err != nil || portal == nil || portal.OtherUserID != "alice" {
		t.Fatalf("portal dm-alice: %+v %v", portal, err)
	}
	portal.NameIsCustom = false
	portal.Name, portal.AvatarID, portal.AvatarMXC = "", "", ""
	if err = portal.Save(ctx); err != nil {
		t.Fatal(err)
	}

	net.Matrix.RefreshProfiles(ctx, " (FC)")

	fr.wait("alice without the suffix", func(f frame) bool {
		return participantFrame(f, "alice", "Alice Andersen", suffixed.Seq)
	})
	fr.wait("dm-alice with the contact's name and picture", func(f frame) bool {
		var p wire.ConversationUpsertPayload
		return f.Seq > suffixed.Seq && f.Type == wire.EventConversationUpsert && json.Unmarshal(f.Payload, &p) == nil &&
			p.Conversation.ExternalConversationID == "dm-alice" && p.Conversation.Title == "Alice Andersen" && p.Conversation.AvatarID != nil
	})
	if row, err := net.Bridge.DB.Portal.GetByKey(ctx, portal.PortalKey); err != nil || row.Name != "Alice Andersen" || row.AvatarMXC == "" {
		t.Fatalf("saved portal %+v %v", row, err)
	}
	if row, err := net.Bridge.DB.Ghost.GetByID(ctx, "alice"); err != nil || row.Name != "Alice Andersen" {
		t.Fatalf("saved ghost %+v %v", row, err)
	}
	for _, conv := range h.avatarPage(key).Items {
		if conv.ExternalConversationID == "dm-alice" && (conv.Title != "Alice Andersen" || conv.AvatarID == nil) {
			t.Fatalf("listed dm-alice %+v", conv)
		}
	}

	// A stored view with a name from before the rename is sent again on the next start.
	stale := wire.Conversation{Network: fcconnector.NetworkID, ExternalConversationID: "dm-alice", Kind: "dm", Title: "Alice Andersen (FC)", ParticipantExternalIDs: []string{}}
	staleSeq, err := h.reg.Store.Emit(ctx, key, wire.EventConversationUpsert, &wire.ConversationUpsertPayload{Conversation: stale})
	if err != nil {
		t.Fatal(err)
	}
	net.Matrix.RefreshProfiles(ctx, "")
	fr.wait("dm-alice view sent again", func(f frame) bool {
		var p wire.ConversationUpsertPayload
		return f.Seq > staleSeq && f.Type == wire.EventConversationUpsert && json.Unmarshal(f.Payload, &p) == nil &&
			p.Conversation.ExternalConversationID == "dm-alice" && p.Conversation.Title == "Alice Andersen" && p.Conversation.AvatarID != nil
	})
}

// The conversations list fills an empty DM title and picture from the contact.
func TestConversationListFallsBackToDMContact(t *testing.T) {
	h := newFCHarness(t, 0)
	key := h.passwordLogin("demo", fcserver.DemoPassword, nil)
	h.waitConversations(key, 4)
	_, loginID, _ := login.ParseLoginKey(key)
	net := h.reg.Get(fcconnector.NetworkID)
	ctx := context.Background()
	portal, err := net.Bridge.GetExistingPortalByKey(ctx, networkid.PortalKey{ID: "dm-alice", Receiver: networkid.UserLoginID(loginID)})
	if err != nil || portal == nil {
		t.Fatalf("portal dm-alice: %v", err)
	}
	row := *portal.Portal
	row.NameIsCustom = false
	row.Name, row.AvatarID, row.AvatarMXC = "", "", ""
	if err = net.Bridge.DB.Portal.Update(ctx, &row); err != nil {
		t.Fatal(err)
	}
	var conv *wire.Conversation
	for _, c := range h.avatarPage(key).Items {
		if c.ExternalConversationID == "dm-alice" {
			conv = &c
		}
	}
	if conv == nil || conv.AvatarID == nil {
		t.Fatalf("listed dm-alice %+v", conv)
	}
}
