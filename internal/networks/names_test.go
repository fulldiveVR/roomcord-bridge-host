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
	"testing"

	"go.mau.fi/whatsmeow/types"

	liconnector "go.mau.fi/mautrix-linkedin/pkg/connector"
	twconnector "go.mau.fi/mautrix-twitter/pkg/connector"
	waconnector "go.mau.fi/mautrix-whatsapp/pkg/connector"
)

// Contact names carry no network suffix ("Ann (WA)"), and each network names the suffix
// that names stored before lose on start.
func TestContactNamesHaveNoNetworkSuffix(t *testing.T) {
	newConn := func(id, wantSuffix string) any {
		t.Helper()
		f, ok := Lookup(id)
		if !ok {
			t.Fatalf("no %s", id)
		}
		if f.LegacyNameSuffix != wantSuffix {
			t.Errorf("%s legacy suffix %q, want %q", id, f.LegacyNameSuffix, wantSuffix)
		}
		conn, err := f.New()
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}

	wa := newConn("whatsapp", " (WA)").(*waconnector.WhatsAppConnector)
	jid := types.NewJID("17035318766", types.DefaultUserServer)
	for _, tc := range []struct {
		contact types.ContactInfo
		want    string
	}{
		{types.ContactInfo{PushName: "Marina"}, "Marina"},
		{types.ContactInfo{BusinessName: "Facebook", PushName: "FB"}, "Facebook"},
		{types.ContactInfo{}, "+17035318766"},
	} {
		if got := wa.Config.FormatDisplayname(jid, "+17035318766", tc.contact); got != tc.want {
			t.Errorf("whatsapp name %q, want %q", got, tc.want)
		}
	}

	li := newConn("linkedin", " (LinkedIn)").(*liconnector.LinkedInConnector)
	if got := li.Config.FormatDisplayname(liconnector.DisplaynameParams{FirstName: "Ann", LastName: "Lee"}); got != "Ann Lee" {
		t.Errorf("linkedin name %q", got)
	}
	tw := newConn("twitter", " (Twitter)").(*twconnector.TwitterConnector)
	if got := tw.Config.FormatDisplayname("ann", "Ann"); got != "Ann" {
		t.Errorf("twitter name %q", got)
	}
}
