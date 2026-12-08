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

package localmatrix

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/id"

	"github.com/fulldiveVR/roomcord-bridge-host/internal/wire"
)

// avatarID is the id of the avatar file at mxc (the sha256 of its bytes), or nil when there is none.
// It also lets loginKey download the file: a login only gets the avatars of its own chats and contacts.
func (c *Connector) avatarID(ctx context.Context, loginKey string, mxc id.ContentURIString) *string {
	if mxc == "" || loginKey == "" {
		return nil
	}
	parsed, err := mxc.Parse()
	if err != nil || parsed.Homeserver != ServerName || parsed.FileID == "" || strings.ContainsAny(parsed.FileID, "/\\.") {
		return nil
	}
	media, err := c.Store.GetMedia(ctx, parsed.FileID)
	if err != nil || media == nil {
		return nil
	}
	hash := media.SHA256
	if hash == "" {
		data, err := os.ReadFile(filepath.Join(c.MediaDir, media.ID))
		if err != nil {
			return nil
		}
		sum := sha256.Sum256(data)
		hash = hex.EncodeToString(sum[:])
		if err = c.Store.SetMediaHash(ctx, media.ID, hash); err != nil {
			c.Log.Warn().Err(err).Msg("Failed to store the avatar hash")
		}
	}
	grant := loginKey + "|" + hash + "|" + media.ID
	if _, done := c.avatarGrants.Load(grant); !done {
		if err = c.Store.GrantAvatar(ctx, loginKey, hash, media.ID); err != nil {
			c.Log.Warn().Err(err).Msg("Failed to grant an avatar")
			return nil
		}
		c.avatarGrants.Store(grant, struct{}{})
	}
	return &hash
}

// EnrichConversation sets the current avatar of a stored conversation view and
// returns its participants with their names and avatars.
func (c *Connector) EnrichConversation(ctx context.Context, receiver networkid.UserLoginID, conv *wire.Conversation) []wire.Participant {
	key := networkid.PortalKey{ID: networkid.PortalID(conv.ExternalConversationID), Receiver: receiver}
	if portal, err := c.br.DB.Portal.GetByKey(ctx, key); err == nil && portal != nil {
		avatarMXC := portal.AvatarMXC
		if other := c.dmGhost(ctx, portal); other != nil {
			if avatarMXC == "" {
				avatarMXC = other.AvatarMXC
			}
			if conv.Title == "" {
				conv.Title = other.Name
			}
		}
		conv.AvatarID = c.avatarID(ctx, c.LoginKey(receiver), avatarMXC)
	}
	out := make([]wire.Participant, 0, len(conv.ParticipantExternalIDs))
	for _, participantID := range conv.ParticipantExternalIDs {
		if p, ok := c.participant(ctx, receiver, ghostMXID(networkid.UserID(participantID))); ok {
			out = append(out, p)
		}
	}
	return out
}

// ghostNameChanged sends a participant_upsert with the new name to every login
// that has the ghost in one of its conversations.
func (c *Connector) ghostNameChanged(ctx context.Context, ghostID networkid.UserID, name string) error {
	c.ghostNames.Store(ghostID, name)
	return c.ghostChanged(ctx, ghostID, func(string, *wire.Participant) {})
}

// ghostAvatarChanged sends a participant_upsert with the new avatar to every login
// that has the ghost in one of its conversations.
func (c *Connector) ghostAvatarChanged(ctx context.Context, ghostID networkid.UserID, mxc id.ContentURIString) error {
	return c.ghostChanged(ctx, ghostID, func(loginKey string, p *wire.Participant) {
		p.AvatarID = c.avatarID(ctx, loginKey, mxc)
	})
}

// ghostChanged sends a participant_upsert of the ghost, changed by apply, to every login
// that has the ghost in one of its conversations.
func (c *Connector) ghostChanged(ctx context.Context, ghostID networkid.UserID, apply func(loginKey string, p *wire.Participant)) error {
	byLogin, err := c.Store.LoginsWithParticipant(ctx, string(ghostID))
	if err != nil {
		return err
	}
	prefix := c.Network + ":"
	for loginKey, convs := range byLogin {
		if !strings.HasPrefix(loginKey, prefix) || len(convs) == 0 {
			continue
		}
		receiver := networkid.UserLoginID(strings.TrimPrefix(loginKey, prefix))
		p, ok := c.participant(ctx, receiver, ghostMXID(ghostID))
		if !ok {
			continue
		}
		apply(loginKey, &p)
		// The participant belongs to the account, not to one chat: one frame per login is enough.
		if _, err = c.Store.Emit(ctx, loginKey, wire.EventParticipantUpsert, &wire.ParticipantUpsertPayload{
			ExternalConversationID: convs[0],
			Participant:            p,
		}); err != nil {
			return err
		}
	}
	return nil
}
