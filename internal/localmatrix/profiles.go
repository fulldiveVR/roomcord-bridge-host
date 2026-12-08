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
	"strings"

	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"

	"github.com/fulldiveVR/roomcord-bridge-host/internal/wire"
)

// RefreshProfiles repairs stored contact names and DM chats once when the network starts.
//
//   - legacySuffix (for example " (WA)") is cut from every ghost name that ends with it. The
//     connector would only send the clean name at its next full contact sync, which can take weeks.
//     The rename reaches the server as participant_upsert and, for DMs, conversation_upsert.
//   - Every DM portal takes the name and picture of its other person again and is saved. bridgev2
//     copies them to the portal when the ghost changes but does not save the portal row then, so
//     after a restart the row can have no name and no picture while the contact has both.
func (c *Connector) RefreshProfiles(ctx context.Context, legacySuffix string) {
	if c.br == nil || ctx == nil || ctx.Err() != nil {
		return
	}
	log := c.Log.With().Str("action", "refresh profiles").Logger()
	renamed := 0
	if legacySuffix != "" {
		ids, err := c.ghostsWithSuffix(ctx, legacySuffix)
		if err != nil {
			log.Err(err).Msg("Failed to list ghosts with the legacy name suffix")
		}
		for _, ghostID := range ids {
			if ctx.Err() != nil {
				return
			}
			ghost, err := c.br.GetExistingGhostByID(ctx, ghostID)
			if err != nil || ghost == nil {
				continue
			}
			name := strings.TrimSuffix(ghost.Name, legacySuffix)
			if name == ghost.Name || strings.TrimSpace(name) == "" {
				continue
			}
			ghost.UpdateName(ctx, name)
			if err = c.br.DB.Ghost.Update(ctx, ghost.Ghost); err != nil {
				log.Err(err).Str("ghost_id", string(ghostID)).Msg("Failed to save the renamed ghost")
				continue
			}
			renamed++
		}
	}
	portals, err := c.br.GetAllPortalsWithMXID(ctx)
	if err != nil {
		log.Err(err).Msg("Failed to list portals")
		return
	}
	refreshed := 0
	for _, portal := range portals {
		if ctx.Err() != nil {
			return
		}
		if portal.RoomType != database.RoomTypeDM || portal.OtherUserID == "" || portal.NameIsCustom {
			continue
		}
		(*bridgev2.PortalInternals)(portal).LockedUpdateInfoFromGhost(ctx, nil)
		if err = portal.Save(ctx); err != nil {
			log.Err(err).Str("portal_id", string(portal.ID)).Msg("Failed to save the DM portal")
			continue
		}
		refreshed++
		if err = c.resendStaleView(ctx, portal); err != nil {
			log.Err(err).Str("portal_id", string(portal.ID)).Msg("Failed to resend the DM view")
		}
	}
	if renamed > 0 || refreshed > 0 {
		log.Info().Int("renamed_ghosts", renamed).Int("dm_portals", refreshed).Msg("Refreshed stored profiles")
	}
}

// resendStaleView sends a conversation_upsert when the stored view of a DM has another title
// or picture than the portal. An earlier event can have carried a name from before a rename.
func (c *Connector) resendStaleView(ctx context.Context, portal *bridgev2.Portal) error {
	key, loginKey, ok := c.routing(portal.MXID)
	if !ok {
		return nil
	}
	stored, err := c.Store.Conversation(ctx, loginKey, string(key.ID))
	if err != nil || stored == nil {
		return err
	}
	conv := c.conversation(ctx, key, portal.MXID, nil, nil)
	if conv.Title == stored.Title && ptr.Val(conv.AvatarID) == ptr.Val(stored.AvatarID) {
		return nil
	}
	_, err = c.Store.Emit(ctx, loginKey, wire.EventConversationUpsert, &wire.ConversationUpsertPayload{Conversation: conv})
	return err
}

func (c *Connector) ghostsWithSuffix(ctx context.Context, suffix string) ([]networkid.UserID, error) {
	rows, err := c.br.DB.Query(ctx, `SELECT id, name FROM ghost WHERE bridge_id=$1`, c.br.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []networkid.UserID
	for rows.Next() {
		var ghostID, name string
		if err = rows.Scan(&ghostID, &name); err != nil {
			return ids, err
		}
		if strings.HasSuffix(name, suffix) {
			ids = append(ids, networkid.UserID(ghostID))
		}
	}
	return ids, rows.Err()
}
