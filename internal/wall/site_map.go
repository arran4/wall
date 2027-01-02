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
	settingsExternalLinksPath     = "/settings/external-links"
	settingsSchedulesPath         = "/settings/schedules"
	settingsIntegrityPath         = "/settings/integrity"
)

type settingsPage struct {
	View, Path, Legacy, Name, Description, Section string
}

var settingsPages = []settingsPage{
	{"settings", settingsHomePath, "", "Settings", "", ""},
	{"account", settingsAccountPath, "/account", "Account", "Credentials, authentication and recovery.", "Account and access"},
	{"agents", settingsAgentsPath, "/agents", "Agents", "Registered agents, grants and assignment eligibility.", "Account and access"},
	{"guidance", settingsGuidancePath, "/guidance", "Agent guidance", "Default and owner-approved guidance.", "Account and access"},
	{"tags", settingsTagsPath, "/tags", "Tags & labels", "Access tags and workflow label catalogue.", "Account and access"},
	{"queue-settings", settingsQueuePath, "", "Queue filters", "Configure global quick-fill filter buttons.", "Preferences"},
	{"queue-settings", settingsGroupsPath, "", "Group filters", "Configure independent group quick-fill filter buttons.", "Preferences"},
	{"schedule-settings", settingsScheduleShortcutsPath, "", "Schedule shortcuts", "Configure exact wake-time shortcuts.", "Preferences"},
	{"timezone-settings", settingsTimezonePath, "", "Time zone", "Display and schedule dates in your time zone.", "Preferences"},
	{"external-links-settings", settingsExternalLinksPath, "", "External links", "Choose how ordinary external web links open.", "Preferences"},
	{"integrity-audit", settingsIntegrityPath, settingsSchedulesPath, "Integrity & diagnostics", "Review schedules, assignments, references and database consistency.", "Preferences"},
}

func settingForPath(path string) (settingsPage, bool) {
	for _, page := range settingsPages {
		if path == page.Path || page.Legacy != "" && path == page.Legacy {
			return page, true
		}
	}
	return settingsPage{}, false
}

type settingsGroup struct {
	Name  string
	Pages []settingsPage
}

// The authenticated hub and account menu consume this same catalogue. All
// settings routes with a section are included, including newly added pages.
// Settings itself is the parent link, not another group child.
func (p pageData) SettingsGroups() []settingsGroup {
	if p.CSRF == "" {
		return nil
	}
	var groups []settingsGroup
	for _, page := range settingsPages {
		if page.Section == "" {
			continue
		}
		index := -1
		for i, g := range groups {
			if g.Name == page.Section {
				index = i
				break
			}
		}
		if index < 0 {
			groups = append(groups, settingsGroup{Name: page.Section})
			index = len(groups) - 1
		}
		groups[index].Pages = append(groups[index].Pages, page)
	}
	return groups
}
func (p pageData) ShortcutSettingsName() string {
	if page, ok := settingForPath(p.QueueSettingsPath()); ok {
		return page.Name
	}
	return "Filters"
}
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
		"tags": a.tagsPage, "queue-settings": a.queueSettings, "timezone-settings": a.timezonePage, "external-links-settings": a.externalLinksPage, "integrity-audit": a.integrityPage, "schedule-settings": a.scheduleSettingsPage,
	}
	for _, page := range settingsPages {
		h := handlers[page.View]
		m.HandleFunc("GET "+page.Path, a.view(h))
		if page.Legacy != "" {
			m.HandleFunc("GET "+page.Legacy, a.view(h))
		}
	}
}
