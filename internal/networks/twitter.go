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

package networks

import (
	"maunium.net/go/mautrix/bridgev2"

	twconnector "go.mau.fi/mautrix-twitter/pkg/connector"

	"github.com/fulldiveVR/roomcord-bridge-host/internal/hosts"
)

func init() { register("twitter", Twitter) }

// Twitter is X (mautrix-twitter). The network id stays "twitter", as upstream names it.
// twNameTemplate is the upstream displayname template without its " (Twitter)" suffix.
const twNameTemplate = `{{ .DisplayName }}`

func Twitter() hosts.Factory {
	return exampleFactory("twitter", func() bridgev2.NetworkConnector { return &twconnector.TwitterConnector{} }).WithLegacyNameSuffix(" (Twitter)").WithConfig(func(conn bridgev2.NetworkConnector) error {
		c := conn.(*twconnector.TwitterConnector)
		c.Config.DisplaynameTemplate = twNameTemplate
		return c.Config.PostProcess()
	})
}
