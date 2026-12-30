package wall

import "net/http"

// Page navigation is independent of the mutation and authentication protocol.
// Legacy read-only page URLs and all existing POST endpoints continue to work.
const (
	settingsHomePath              = "/settings"
	settingsAccountPath           = "/settings/account"
	settingsAgentsPath            = "/settings/agents"
	settingsGuidancePath          = "/settings/guidance"
	settingsTagsPath              = "/settings/tags"
	settingsQueuePath             = "/settings/queue"
	settingsGroupsPath            = "/settings/groups"
	settingsScheduleShortcutsPath = "/settings/schedule-shortcuts"
	settingsTimezonePath          = "/settings/timezone"
	settingsSchedulesPath         = "/settings/schedules"
	settingsIntegrityPath         = "/settings/integrity"
)

type settingsPage struct {
	View, Path, Legacy, Name, Description, Section string
	Shortcut                                       bool
}

var settingsPages = []settingsPage{
	{"settings", settingsHomePath, "", "Settings", "", "", false},
	{"account", settingsAccountPath, "/account", "Account", "Credentials, authentication and recovery.", "Account and access", true},
	{"agents", settingsAgentsPath, "/agents", "Agents", "Registered agents, grants and assignment eligibility.", "Account and access", true},
	{"guidance", settingsGuidancePath, "/guidance", "Agent guidance", "Default and owner-approved guidance.", "Account and access", true},
	{"tags", settingsTagsPath, "/tags", "Tags & labels", "Access tags and workflow label catalogue.", "Account and access", true},
	{"queue-settings", settingsQueuePath, "", "Queue filters", "Configure global quick-fill filter buttons.", "Preferences", false},
	{"queue-settings", settingsGroupsPath, "", "Group filters", "Configure independent group quick-fill filter buttons.", "Preferences", false},
	{"schedule-settings", settingsScheduleShortcutsPath, "", "Schedule shortcuts", "Configure exact wake-time shortcuts.", "Preferences", false},
	{"timezone-settings", settingsTimezonePath, "", "Time zone", "Display and schedule dates in your time zone.", "Preferences", false},
	{"integrity-audit", settingsIntegrityPath, settingsSchedulesPath, "Integrity & diagnostics", "Review schedules, assignments, references and database consistency.", "Preferences", false},
}

func settingForPath(path string) (settingsPage, bool) {
	for _, page := range settingsPages {
		if path == page.Path || page.Legacy != "" && path == page.Legacy {
			return page, true
		}
	}
	return settingsPage{}, false
}
func (p pageData) SettingsPages() []settingsPage { return settingsPages }
func (p pageData) CurrentSettingsPage() *settingsPage {
	view := p.View
	if view == "queue-settings" {
		if page, ok := settingForPath(p.QueueSettingsPath()); ok {
			return &page
		}
	}
	if view == "totp-enroll" || view == "totp-recovery" || view == "invitations" {
		view = "account"
	}
	for _, page := range settingsPages {
		if view == page.View {
			return &page
		}
	}
	return nil
}
func (a *App) settingsPageRoutes(m *http.ServeMux) {
	handlers := map[string]func(http.ResponseWriter, *http.Request, Session){
		"settings": a.settings, "account": a.accountPage, "agents": a.agents, "guidance": a.guidance,
		"tags": a.tagsPage, "queue-settings": a.queueSettings, "timezone-settings": a.timezonePage, "integrity-audit": a.integrityPage, "schedule-settings": a.scheduleSettingsPage,
	}
	for _, page := range settingsPages {
		h := handlers[page.View]
		m.HandleFunc("GET "+page.Path, a.view(h))
		if page.Legacy != "" {
			m.HandleFunc("GET "+page.Legacy, a.view(h))
		}
	}
}
