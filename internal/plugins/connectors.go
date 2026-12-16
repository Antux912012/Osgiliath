// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Antonio De Gaetano

package plugins

// ConnectorDefinition describes a built-in workplace or calendar connector.
type ConnectorDefinition struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Category   string   `json:"category"`
	AuthType   string   `json:"auth_type"`
	Scopes     []string `json:"scopes,omitempty"`
	Enabled    bool     `json:"enabled"`
}

// StarterConnectors returns built-in calendar, meeting, and issue-tracking connectors.
func StarterConnectors() []ConnectorDefinition {
	return []ConnectorDefinition{
		{ID: "outlook", Name: "Microsoft Outlook", Category: "calendar", AuthType: "oauth2", Scopes: []string{"Calendars.ReadWrite"}},
		{ID: "google_workspace", Name: "Google Calendar", Category: "calendar", AuthType: "oauth2", Scopes: []string{"https://www.googleapis.com/auth/calendar"}},
		{ID: "caldav", Name: "CalDAV", Category: "calendar", AuthType: "basic_or_bearer"},
		{ID: "webex", Name: "Cisco Webex", Category: "video", AuthType: "oauth2", Scopes: []string{"spark:meetings_write"}},
		{ID: "zoom", Name: "Zoom", Category: "video", AuthType: "oauth2", Scopes: []string{"meeting:write"}},
		{ID: "jitsi", Name: "Jitsi Meet", Category: "video", AuthType: "jwt"},
		{ID: "jira", Name: "Atlassian Jira", Category: "ticketing", AuthType: "oauth2"},
		{ID: "linear", Name: "Linear", Category: "ticketing", AuthType: "oauth2"},
		{ID: "trello", Name: "Trello", Category: "ticketing", AuthType: "oauth2"},
	}
}
