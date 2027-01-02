package wall

import (
	"bytes"
	"crypto/subtle"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed templates/*
var assets embed.FS

type Config struct {
	MaxPostBytes     int
	BaseURL          string
	TenantID         string
	CookieSecure     bool
	BootstrapToken   string
	Version          string
	Attachments      AttachmentLimits
	RememberDuration time.Duration
}
type App struct {
	store        *Store
	installation *Installation
	cfg          Config
	tmpl         *template.Template
	mu           sync.Mutex
	clients      map[chan string]bool
	loginMu      sync.Mutex
	nextLogin    time.Time
}
type pageData struct {
	EventSubscriptions                                                []EventSubscriptionView
	MetadataHistory                                                   MetadataHistory
	MetadataBefore                                                    int64
	EvidencePage                                                      CardEvidencePage
	EvidenceSearch                                                    string
	ReferencePost                                                     Post
	CardReference                                                     CardReference
	CardReferenceHistory                                              CardReferenceHistory
	Timezone                                                          *time.Location
	TimezoneSet                                                       bool
	TimezoneNames                                                     []string
	ScheduleSettings                                                  *scheduleSettings
	ScheduleConfirmation                                              *scheduleConfirmation
	Integrity                                                         *IntegrityReport
	CollectionHistory                                                 []CollectionNote
	CollectionNote                                                    CollectionNote
	CollectionView, CollectionSearch                                  string
	Collection                                                        *LabelCollection
	Collections                                                       []LabelCollection
	Groups                                                            []GroupView
	Group                                                             *GroupView
	GroupOriginID                                                     string
	GroupSettings                                                     bool
	ShortcutContext                                                   string
	ShortcutContextChoices                                            []shortcutContextChoice
	ShortcutSnapshot                                                  string
	GroupPrefix                                                       string
	Title, View, CSRF, Error, Token, BaseURL, Version, Search         string
	ProtocolPrefix                                                    string
	DraftScope                                                        string
	CanInvite                                                         bool
	Invites                                                           []tenantInvite
	InviteLink, InviteCSRF                                            string
	TOTPEnabled                                                       bool
	LoginFactorRequired                                               bool
	LoginUsername                                                     string
	CLIGrants                                                         []cliGrant
	CLIDeviceReview                                                   *cliDeviceReview
	JobUploadGrants                                                   []JobUploadGrant
	AgentCLIGrants                                                    []AgentCLIGrant
	CLIAccessAvailable                                                bool
	PasskeyAvailable                                                  bool
	Passkeys                                                          []passkeyInfo
	TOTPSecret                                                        string
	RecoveryCodes                                                     []string
	Cards                                                             []Card
	Card                                                              Card
	Posts                                                             []Post
	NextAfter                                                         int64
	DiscussionAfter                                                   int64
	Parent                                                            *ForkLink
	ParentContext                                                     *ParentContext
	Children                                                          []ForkLink
	ForkPostID                                                        int64
	ForkPrivate                                                       bool
	ForkCancelURL, ForkTitle                                          string
	Agents                                                            []Agent
	HasOwner                                                          bool
	NextOffset                                                        *int
	QueueOffset                                                       int
	Prerequisites                                                     []PrerequisiteGroup
	Relations                                                         []RelationView
	ActionWebhooks                                                    []ActionWebhook
	RulesCount                                                        int
	Guidance                                                          Guidance
	GuidanceProposals                                                 []GuidanceProposal
	ErrorStatus                                                       int
	Resources                                                         []ResourceView
	CardLinks                                                         []CardLink
	TagQuery, LabelQuery, FilterError                                 string
	OAuth                                                             oauthRequest
	OAuthTags                                                         []string
	OAuthLogin                                                        string
	QueueShortcuts                                                    []queueShortcutRow
	QueueViews                                                        []string
	QueueButtons                                                      []queueButton
	QueueBlockers                                                     map[string][]queueBlocker
	AgentQueues                                                       []queueButton
	AccessTagCatalog, LabelCatalog                                    []tagCatalogEntry
	TagRename                                                         *TagRenamePreview
	AccountName                                                       string
	NamedAccount                                                      bool
	Deferred                                                          bool
	Now                                                               int64
	ReadThrough                                                       int64
	OtherPostCount                                                    int64
	QueueReadThrough                                                  map[string]int64
	BulkReadTokens                                                    map[string]string
	ReturnTo                                                          string
	Remember                                                          bool
	AttachmentLimits                                                  AttachmentLimits
	OriginToken, OriginName, OriginBack, OriginPrev, OriginNext       string
	FooterPreference                                                  string
	ExternalLinkMode                                                  string
	ComposeContext                                                    string
	CardTab                                                           string
	LinksCount                                                        int
	AssignmentChoices                                                 []assignmentChoice
	MaxPostBytes                                                      int
	PostLabelCatalog                                                  []string
	Replacement                                                       *replacementView
	QueryStatuses                                                     []string
	QueryAgents                                                       []assignmentChoice
	AttentionPostIDs                                                  string
	ReplyEventID, ReplyBody, ReplyKind, ReplyDisposition, ReplyLabels string
	ReplySupersedes, ReplySupersedeReason                             string
	SupersedeChoices                                                  []replacementChoice
	ReplyAgent                                                        string
	ReplyNavigation                                                   string
	RuleCreateEventID                                                 string
	ReplySchedule                                                     *scheduleConfirmation
	ReplyScheduleToken                                                string
	ReplyRetryURL, ReplyFileNotice                                    string
	ReplyExpectedRevision                                             int64
}

const wallRepositoryURL = "https://github.com/arran4/wall"

var releaseVersion = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// ReleaseURL only links release builds. Development and snapshot builds
// may have arbitrary version values and must not create a misleading link.
func (d pageData) ReleaseURL() string {
	if !releaseVersion.MatchString(d.Version) {
		return ""
	}
	return wallRepositoryURL + "/releases/tag/" + d.Version
}

// Queue presets are complete quick-fill expressions; current search is
// preserved only by contextual add/exclude actions.
func (p pageData) QueueView() bool {
	return p.View == "queue" || p.View == "collection" || p.View == "group"
}
func (p pageData) GroupQueue() bool {
	return p.Group != nil || p.Collection != nil || p.GroupOriginID != ""
}
func (p pageData) QueueSettingsPath() string {
	if p.GroupSettings || p.GroupQueue() {
		return "/settings/groups"
	}
	return "/settings/queue"
}
func (p pageData) ShortcutSettingsURL() string {
	path := p.QueueSettingsPath()
	if p.Group != nil || p.Collection != nil {
		return path + "?" + url.Values{"group": {p.QueuePath()}}.Encode()
	}
	if p.GroupSettings && p.ShortcutContext != "" {
		return path + "?" + url.Values{"group": {p.ShortcutContext}}.Encode()
	}
	return path
}
func (p pageData) QueuePath() string {
	if p.Group != nil {
		return p.Group.Link
	}
	if p.GroupOriginID != "" {
		return "/groups/" + p.GroupOriginID
	}
	if p.Collection != nil {
		return p.Collection.URL
	}
	return "/"
}
func (p pageData) QueueSearchURL(q string) string {
	return p.QueuePath() + "?" + url.Values{"q": {q}}.Encode()
}
func (p pageData) QueueNextURL() string {
	if p.NextOffset == nil {
		return ""
	}
	return p.QueuePath() + "?" + url.Values{"q": {p.Search}, "offset": {strconv.Itoa(*p.NextOffset)}}.Encode()
}
func (p pageData) QueueViewURL(view string) string {
	q, e := queueViewSearch(view, "")
	if e != nil {
		return p.QueueSearchURL("")
	}
	return p.QueueSearchURL(q)
}
func (p pageData) QueueCurrentURL() string {
	q := url.Values{"q": {p.Search}}
	if p.QueueOffset != 0 {
		q.Set("offset", strconv.Itoa(p.QueueOffset))
	}
	return p.QueuePath() + "?" + q.Encode()
}

func (p pageData) QueueTagURL(tag string, labels, exclude bool) string {
	field := "tag"
	if labels {
		field = "label"
	}
	search, e := combineLegacySearch(p.Search, p.TagQuery, p.LabelQuery)
	if e != nil {
		return p.QueueSearchURL(p.Search)
	}
	if result, e := addCardSearchTerm(search, field, tag, exclude); e == nil {
		return p.QueueSearchURL(result)
	}
	return p.QueueSearchURL(p.Search)
}
func (p pageData) QueueNewURL(exclude, all bool) string {
	search := p.Search
	if all {
		search = ""
	}
	if result, e := addCardSearchTerm(search, "new", "", exclude); e == nil {
		return p.QueueSearchURL(result)
	}
	return p.QueueSearchURL(search)
}

func NewApp(s *Store, cfg Config, templateFS ...fs.FS) (*App, error) {
	u, e := url.Parse(cfg.BaseURL)
	if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, fmt.Errorf("WALL_BASE_URL must be an absolute HTTP(S) origin")
	}
	cfg.BaseURL = u.Scheme + "://" + u.Host
	if cfg.TenantID != "" && !tenantKeyPattern.MatchString(cfg.TenantID) {
		return nil, ErrInvalid
	}
	if u.Scheme == "https" && !cfg.CookieSecure {
		return nil, fmt.Errorf("HTTPS base URL requires secure session cookies")
	}
	if cfg.RememberDuration == 0 {
		cfg.RememberDuration = DefaultRememberDuration
	}
	if cfg.RememberDuration < sessionLifetime || cfg.RememberDuration > 90*24*time.Hour || cfg.RememberDuration%time.Second != 0 {
		return nil, fmt.Errorf("remember duration must be between 12h and 90 days, in whole seconds")
	}
	if cfg.MaxPostBytes == 0 {
		cfg.MaxPostBytes = DefaultPostMaxBytes
	}
	if cfg.MaxPostBytes < 24000 || cfg.MaxPostBytes > maxPostMaxBytes {
		return nil, fmt.Errorf("WALL_MAX_POST_BYTES must be between 24000 and %d", maxPostMaxBytes)
	}
	s.maxPostBytes.Store(int64(cfg.MaxPostBytes))
	cfg.Attachments, e = cfg.Attachments.normalized()
	if e != nil {
		return nil, e
	}
	if cfg.Version == "" {
		cfg.Version = "dev"
	}
	if !s.HasOwner() && len(cfg.BootstrapToken) < 24 {
		return nil, fmt.Errorf("owner not enrolled; set a bootstrap token of at least 24 characters")
	}
	views, e := fs.Sub(assets, "templates")
	if e != nil {
		return nil, e
	}
	if len(templateFS) > 0 {
		views = templateFS[0]
	}
	t, e := template.New("wall").Funcs(template.FuncMap{"postURL": postURL, "cardOriginLink": cardOriginLink, "cardOriginLinkToken": cardOriginLinkToken, "collectionURL": collectionURL, "collectionMarkdown": func(body, mode string) template.HTML {
		return renderPostMarkdown(Post{Body: body}, cfg.BaseURL, mode).HTML
	}, "postMarkdown": func(post Post, mode string) renderedPost { return renderPostMarkdown(post, cfg.BaseURL, mode) }, "externalLinkNewTab": func(mode, destination string, existing bool) bool {
		return externalLinkNewTab(cfg.BaseURL, destination, mode, existing)
	}, "postBlocks": postBlocks, "queueLabelEditor": queueLabelEditor, "pillEditor": pillEditor, "postView": newDiscussionPostView, "summaryRefLabel": summaryRefLabel, "summaryRefURL": func(ref string) bool { return ref != "" && linkValid(ref) }, "labelCategory": labelCategory, "terminalStatus": terminalStatus, "cardStatusLabel": displayCardStatus, "referenceTypeField": referenceTypeField, "referenceTypeLabel": referenceTypeLabel, "referenceDisplayLabel": referenceDisplayLabel, "isDeferTag": func(t string) bool { return strings.HasPrefix(t, "defer:") }, "time": displayTime, "date": displayDate, "localDateTime": localDateTime, "tags": func(ts []string) string {
		var out []string
		for _, t := range ts {
			if !strings.HasPrefix(t, "defer:") {
				out = append(out, t)
			}
		}
		return strings.Join(out, ", ")
	}}).ParseFS(views, "*.gohtml")
	if e != nil {
		return nil, e
	}
	return &App{store: s, cfg: cfg, tmpl: t, clients: map[chan string]bool{}}, nil
}
func (a *App) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if e := a.store.db.PingContext(r.Context()); e != nil {
			http.Error(w, "unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("X-Wall-Version", a.cfg.Version)
		fmt.Fprintln(w, "ok")
	})
	for _, name := range []string{"favicon.svg", "wall.css", "wall.js", "queue-origin.mjs", "session-drafts.mjs", "discussion-fragments.mjs", "image-viewer.css", "image-viewer.mjs", "post-blocks.css", "user-help.css", "post-blocks.mjs", "card-copy.mjs", "attachment-editor.mjs", "timezone.mjs", "invite.js", "chip-editor.mjs", "rule-editor.mjs", "passkey.mjs", "shortcut-editor.mjs", "word-query.mjs", "bulk-read.mjs", "live-search.mjs", "version-reload.mjs", "schedule-fields.mjs", "activity-lease.mjs", "live-connection.mjs", "reply-navigation.mjs", "card-title-counter.mjs", "keyboard-shortcuts.mjs"} {
		name := name
		m.HandleFunc("GET /assets/"+name, func(w http.ResponseWriter, r *http.Request) {
			b, _ := assets.ReadFile("templates/" + name)
			switch {
			case strings.HasSuffix(name, ".svg"):
				w.Header().Set("Content-Type", "image/svg+xml")
			case strings.HasSuffix(name, "css"):
				w.Header().Set("Content-Type", "text/css; charset=utf-8")
			default:
				w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			}
			w.Write(b)
		})
	}
	m.Handle("/mcp", a.mcpHandler())
	a.oauthRoutes(m)
	a.cliRoutes(m)
	a.jobUploadRoutes(m)
	m.HandleFunc("POST "+webhookPath+"{hook}", a.actionWebhookDelivery)
	m.HandleFunc("POST /cards/{id}/action-webhooks", a.action(a.createWebhookBrowser))
	m.HandleFunc("POST /cards/{id}/action-webhooks/{hook}/revoke", a.action(a.revokeWebhookBrowser))
	m.HandleFunc("POST /cards/{id}/action-webhooks/{hook}/metadata", a.action(a.updateWebhookBrowser))
	a.agentCLIRoutes(m)
	if a.installation != nil {
		m.HandleFunc("GET /invitations", a.view(a.installation.invitesPage))
		m.HandleFunc("POST /invitations", a.action(a.installation.createInvite))
		m.HandleFunc("POST /invitations/revoke", a.action(a.installation.revokeInvite))
		m.HandleFunc("GET /invite", a.installation.enrollPage)
		m.HandleFunc("POST /invite", a.installation.enroll)
	}
	m.HandleFunc("GET /help", a.userHelp)
	m.HandleFunc("GET /help/{topic}", a.userHelp)
	m.HandleFunc("GET /help/images/{name}", a.userHelpImage)
	m.HandleFunc("GET /login", a.loginPage)
	m.HandleFunc("POST /login", a.login)
	m.HandleFunc("POST /login/passkey/begin", a.passkeyLoginBegin)
	m.HandleFunc("POST /login/passkey/finish", a.passkeyLoginFinish)
	m.HandleFunc("POST /bootstrap", a.bootstrap)
	m.HandleFunc("POST /logout", a.action(func(w http.ResponseWriter, r *http.Request, s Session) {
		c, _ := r.Cookie("wall_session")
		if c != nil {
			a.store.Logout(c.Value)
		}
		http.SetCookie(w, &http.Cookie{Name: "wall_session", Path: "/", MaxAge: -1, HttpOnly: true, Secure: a.cfg.CookieSecure, SameSite: http.SameSiteLaxMode})
		http.Redirect(w, r, "/login", 303)
	}))
	m.HandleFunc("GET /{$}", a.view(a.list))
	m.HandleFunc("GET /new", a.view(a.composePage))
	m.HandleFunc("GET /cards/{id}", a.view(a.card))
	m.HandleFunc("GET /cards/{id}/posts/{post}/replacement", a.view(a.replacementPage))
	a.settingsPageRoutes(m)
	m.HandleFunc("POST /account", a.action(a.updateAccount))
	m.HandleFunc("POST /account/passkeys/begin", a.passkeyRegistrationBegin)
	m.HandleFunc("POST /account/passkeys/finish", a.passkeyRegistrationFinish)
	m.HandleFunc("POST /account/passkeys/revoke", a.passkeyRevoke)
	m.HandleFunc("POST /account/totp/begin", a.action(a.beginTOTPForm))
	m.HandleFunc("POST /account/totp/activate", a.action(a.activateTOTPForm))
	m.HandleFunc("POST /account/totp/disable", a.action(a.disableTOTPForm))
	m.HandleFunc("POST /tags/rename/preview", a.action(a.previewTagRename))
	m.HandleFunc("POST /tags/rename/confirm", a.action(a.confirmTagRename))
	m.HandleFunc("POST /collections/{label}/notes", a.action(a.editCollectionNote))
	m.HandleFunc("GET /collections/{label}", a.view(a.collection))
	m.HandleFunc("GET /projects", a.view(a.projects))
	m.HandleFunc("GET /groups", a.view(a.groups))
	m.HandleFunc("GET /groups/{id}", a.view(a.group))
	m.HandleFunc("POST /groups", a.action(a.saveGroup))
	m.HandleFunc("POST /groups/{id}", a.action(a.saveGroup))
	m.HandleFunc("POST /groups/{id}/edges", a.action(a.saveGroupEdge))
	m.HandleFunc("POST /groups/{id}/delete", a.action(a.deleteGroup))
	m.HandleFunc("POST /queue/read-batch", a.action(a.bulkReadHandler))
	m.HandleFunc("POST /settings/queue", a.action(a.saveSettings))
	m.HandleFunc("POST /settings/groups", a.action(a.saveSettings))
	for _, path := range []string{"/settings/queue", "/settings/groups"} {
		group := path == "/settings/groups"
		m.HandleFunc("POST "+path+"/preview", a.action(func(w http.ResponseWriter, r *http.Request, s Session) { a.previewShortcut(w, r, s, group) }))
		m.HandleFunc("POST "+path+"/compose", a.action(a.composeShortcut))
		m.HandleFunc("GET "+path+"/export", a.view(func(w http.ResponseWriter, r *http.Request, s Session) { a.exportShortcuts(w, r, s, group) }))
		m.HandleFunc("POST "+path+"/load/preview", a.actionBounded(func(w http.ResponseWriter, r *http.Request, s Session) { a.previewShortcutLoad(w, r, s, group) }, maxShortcutCSV+65536, 65536, false))
		m.HandleFunc("POST "+path+"/load/apply", a.action(func(w http.ResponseWriter, r *http.Request, s Session) { a.applyShortcutLoad(w, r, s, group) }))

	}

	m.HandleFunc("POST /settings", a.action(a.saveSettings))
	m.HandleFunc("POST /settings/schedule-shortcuts", a.action(a.saveScheduleSettings))
	m.HandleFunc("POST "+settingsExternalLinksPath, a.action(a.saveExternalLinks))
	m.HandleFunc("POST /settings/timezone", a.action(a.saveTimezone))
	m.HandleFunc("POST /settings/timezone/auto", a.action(a.detectTimezone))
	m.HandleFunc("POST /guidance", a.action(a.saveGuidance))
	m.HandleFunc("POST /attachment-staging/begin", a.browserStageBegin)
	m.HandleFunc("POST /attachment-staging/{upload}/chunk", a.browserStageChunk)
	m.HandleFunc("POST /attachment-staging/{upload}/status", a.browserStageStatus)
	m.HandleFunc("POST /attachment-staging/{upload}/abort", a.browserStageAbort)
	m.HandleFunc("POST /cards", a.actionBounded(a.newCard, a.cfg.Attachments.browserRequestLimit(), 1<<20, true))
	m.HandleFunc("POST /cards/{id}/update", a.action(a.updateCard))
	m.HandleFunc("POST /cards/{id}/footer-action", a.action(a.footerAction))
	m.HandleFunc("POST /cards/{id}/options", a.action(a.optionDisposition))
	m.HandleFunc("POST /cards/{id}/navigation-context", a.action(a.navigationContext))
	m.HandleFunc("POST /cards/{id}/reference", a.actionBounded(a.saveCardReference, a.cfg.Attachments.browserRequestLimit(), 1<<20, true))
	m.HandleFunc("POST /cards/{id}/evidence", a.actionBounded(a.uploadCardEvidence, a.cfg.Attachments.browserRequestLimit(), 1<<20, true))
	m.HandleFunc("POST /cards/{id}/schedule/preview", a.action(a.previewSchedule))
	m.HandleFunc("POST /cards/{id}/schedule", a.action(a.scheduleFromBrowser))
	m.HandleFunc("POST /cards/{id}/schedule/cancel", a.action(a.cancelScheduleFromBrowser))
	m.HandleFunc("POST /cards/{id}/queue-labels", a.action(a.queueLabels))
	m.HandleFunc("POST /cards/{id}/pill", a.action(a.editPill))
	m.HandleFunc("POST /cards/{id}/assignment", a.action(a.editAssignment))
	m.HandleFunc("POST /cards/{id}/agent-preference", a.action(a.editAgentPreference))
	m.HandleFunc("POST /cards/{id}/send", a.action(a.sendCardTo))
	m.HandleFunc("POST /cards/{id}/claim/cancel", a.action(a.cancelAgentClaim))

	m.HandleFunc("POST /cards/{id}/sharing", a.action(a.editSharing))
	m.HandleFunc("POST /cards/{id}/posts", a.postAction())
	m.HandleFunc("POST /cards/{id}/reply-recovery", a.action(a.recoverReply))
	m.HandleFunc("POST /cards/{id}/posts/{post}/done", a.action(a.postDone))
	m.HandleFunc("POST /cards/{id}/posts/{post}/edit", a.action(a.postEdit))
	m.HandleFunc("POST /cards/{id}/posts/{post}/kind", a.action(a.postKind))
	m.HandleFunc("POST /cards/{id}/posts/{post}/labels", a.action(a.postLabels))
	m.HandleFunc("GET /cards/{id}/fork", a.view(a.forkPage))
	m.HandleFunc("GET /cards/{id}/parent-context", a.view(a.parentContext))
	m.HandleFunc("POST /cards/{id}/fork", a.action(a.fork))
	m.HandleFunc("POST /cards/{id}/read", a.action(a.read))
	m.HandleFunc("POST /cards/{id}/relations", a.action(a.createRelation))
	m.HandleFunc("GET /cards/{id}/relations/candidates", a.view(a.ruleCandidates))
	m.HandleFunc("POST /cards/{id}/relations/preview", a.action(a.previewRule))
	m.HandleFunc("POST /cards/{id}/links", a.action(a.saveCardLink))
	m.HandleFunc("POST /cards/{id}/links/{link}", a.action(a.saveCardLink))
	m.HandleFunc("POST /cards/{id}/links/{link}/remove", a.action(a.removeCardLink))
	m.HandleFunc("POST /cards/{id}/resources", a.action(a.resourceCreate))
	m.HandleFunc("POST /cards/{id}/resources/{resource}/observe", a.action(a.resourceObserve))
	m.HandleFunc("POST /cards/{id}/resources/{resource}/confirm", a.action(a.resourceConfirm))
	m.HandleFunc("POST /cards/{id}/resources/{resource}/mapping", a.action(a.resourceMapping))
	m.HandleFunc("POST /cards/{id}/resources/{resource}/mapping/remove", a.action(a.resourceRemoveMapping))
	m.HandleFunc("POST /cards/{id}/resources/{resource}/pause", a.action(a.resourcePause))
	m.HandleFunc("POST /cards/{id}/resources/{resource}/schedule", a.action(a.resourceSchedule))
	m.HandleFunc("POST /cards/{id}/relations/{rule}/replace", a.action(a.replaceRelation))
	m.HandleFunc("POST /cards/{id}/relations/{rule}/disable", a.action(a.disableRelation))
	m.HandleFunc("POST /cards/{id}/done", a.action(a.done))
	m.HandleFunc("POST /agents", a.action(a.newAgent))
	m.HandleFunc("POST /agents/{id}/revoke", a.action(a.revoke))
	m.HandleFunc("POST /agents/events/{id}/revoke", a.action(a.revokeEventSubscriptionBrowser))
	m.HandleFunc("POST /agents/{id}/edit", a.action(a.editAgent))
	m.HandleFunc("POST /agents/{id}/primary-tag", a.action(a.setAgentPrimaryTag))
	m.HandleFunc("POST /agents/{id}/rename", a.action(a.renameAgent))
	m.HandleFunc("POST /agents/{id}/purge", a.action(a.purgeAgent))
	m.HandleFunc("GET /images/{id}", a.image)
	m.HandleFunc("GET /attachments/{id}", a.attachment)
	m.HandleFunc("GET /ws", a.ws)
	return logWallRequests(m, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		// Native POST navigations serialize Origin as null under no-referrer.
		// Keep same-origin submissions authenticated while withholding referrers from external sites.
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self' "+strings.Replace(a.cfg.BaseURL, "http", "ws", 1)+"; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("Cache-Control", "no-store")
		if _, pattern := m.Handler(r); pattern == "" && !protocolPath(r.URL.Path) {
			m.ServeHTTP(&browserRouteWriter{ResponseWriter: w, app: a, request: r}, r)
			return
		}
		m.ServeHTTP(w, r)
	}))
}
func (a *App) session(r *http.Request) (Session, error) {
	c, e := r.Cookie("wall_session")
	if e != nil {
		return Session{}, e
	}
	return a.store.Session(c.Value)
}
func (a *App) sameOrigin(r *http.Request) bool { return r.Header.Get("Origin") == a.cfg.BaseURL }
func (a *App) draw(w http.ResponseWriter, r *http.Request, d pageData) {
	a.drawStatus(w, r, d, http.StatusOK)
}
func (a *App) drawStatus(w http.ResponseWriter, r *http.Request, d pageData, status int) {
	d.BaseURL = a.cfg.BaseURL
	d.ProtocolPrefix = a.protocolPrefix()
	if d.CSRF != "" {
		d.DraftScope = hash("wall-draft:" + d.ProtocolPrefix + ":" + d.CSRF)
	}
	d.CanInvite = a.installation != nil && a.store.AccountName() != ""
	d.TOTPEnabled = d.CSRF != "" && a.store.hasTOTP()
	_, rpErr := passkeyRP(a.cfg.BaseURL)
	d.PasskeyAvailable = rpErr == nil
	if d.CSRF != "" && d.View == "account" {
		d.Passkeys, _ = a.store.passkeys()
		d.CLIAccessAvailable = a.oauthEnabled()
		if d.CLIAccessAvailable {
			d.CLIGrants, _ = a.store.listCLI()
			d.JobUploadGrants, _ = a.store.listJobUploads(owner, "")
			d.AgentCLIGrants, _ = a.store.listOwnAccountAgentCLI(a.issuerURL(), a.agentCLIAudience())
		}
	}
	d.Version = a.cfg.Version
	d.Now = a.store.stamp()
	d.AttachmentLimits = a.cfg.Attachments
	d.MaxPostBytes = a.cfg.MaxPostBytes
	d.Timezone = time.UTC
	name := "page.gohtml"
	if d.CSRF != "" {
		d.AccountName = a.store.AccountName()
		d.ExternalLinkMode = a.readExternalLinkMode()
		loc, set, err := a.store.userTimezone(owner)
		if err != nil {
			slog.Error("timezone preference", "error", err)
		}
		d.Timezone, d.TimezoneSet = loc, set
		if d.ScheduleSettings == nil && (d.View == "card" || d.View == "queue" || d.View == "group" || d.View == "collection" || d.ReplyRetryURL != "") {
			prefs, err := readScheduleSettings(a.store.db, owner)
			if err == nil {
				d.ScheduleSettings = &prefs
			} else {
				slog.Error("schedule preferences", "error", err)
			}
		}
		if d.View == "queue" || d.View == "group" || d.View == "collection" || d.View == "queue-settings" {
			a.queryCatalog(&d)
			if d.View != "queue-settings" {
				d.BulkReadTokens, _ = a.store.bulkReadTokens(owner, d.QueueReadThrough)
			}
		}

		if d.View == "card" {
			d.FooterPreference, err = a.store.footerPreference(owner)
			if err != nil {
				slog.Error("footer preference", "error", err)
			}
		}
	}
	if r.Header.Get("X-Wall-Fragment") == "1" && status == http.StatusOK && d.View != "login" && d.Token == "" {
		name = "content.gohtml"
	}
	var buf bytes.Buffer
	if e := a.tmpl.ExecuteTemplate(&buf, name, d); e != nil {
		slog.Error("render failed", "error", e)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, "<!doctype html><html lang=\"en\"><title>Wall error</title><h1>500 · Internal Server Error</h1><p>Wall could not display this page.</p><p><a href=\"/\">Return to Wall</a></p><footer><a href=\"https://github.com/arran4/wall\">Wall</a> ")
		if releaseURL := d.ReleaseURL(); releaseURL != "" {
			fmt.Fprintf(w, "<a href=\"%s\">%s</a>", template.HTMLEscapeString(releaseURL), template.HTMLEscapeString(d.Version))
		} else {
			fmt.Fprint(w, template.HTMLEscapeString(d.Version))
		}
		fmt.Fprint(w, "</footer></html>")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write(buf.Bytes())
}
func (a *App) fail(w http.ResponseWriter, e error) {
	code := errorStatus(e)
	if code == 500 {
		slog.Error("request failed", "error", e)
		http.Error(w, "internal error", 500)
	} else {
		http.Error(w, e.Error(), code)
	}
}
func (a *App) view(next func(http.ResponseWriter, *http.Request, Session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, e := a.session(r)
		if e != nil {
			http.Redirect(w, r, "/login?next="+url.QueryEscape(loginDestination(r.URL.RequestURI())), 303)
			return
		}
		next(w, r, s)
	}
}
func (a *App) action(next func(http.ResponseWriter, *http.Request, Session)) http.HandlerFunc {
	return a.actionBounded(next, 13<<20, 13<<20, false)
}
func (a *App) postAction() http.HandlerFunc {
	return a.actionBounded(a.post, a.cfg.Attachments.browserRequestLimit(), 1<<20, true)
}
func (a *App) actionBounded(next func(http.ResponseWriter, *http.Request, Session), limit, memory int64, attachment bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, e := a.session(r)
		if e != nil {
			a.browserError(w, r, http.StatusUnauthorized, "Sign in again to continue.")
			return
		}
		if !a.sameOrigin(r) {
			a.browserError(w, r, http.StatusForbidden, "Request origin is not allowed. Reload Wall from its configured address.")
			return
		}
		multipartForm := strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data")
		max := int64(13 << 20)
		if multipartForm {
			max = limit
			if attachment {
				setAttachmentDeadline(w, a.cfg.Attachments.Timeout)
				expected := r.ContentLength
				if expected < 0 {
					expected = limit
				}
				if expected > limit {
					a.browserError(w, r, http.StatusRequestEntityTooLarge, "Attachment request exceeds transfer capacity.")
					return
				}
				release, e := a.store.reserveAttachmentDisk(expected, expected)
				if e != nil {
					a.browserError(w, r, http.StatusInsufficientStorage, "Insufficient available disk space for attachments. Draft remains unsent.")
					return
				}
				defer release()
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, max)
		if multipartForm {
			e = r.ParseMultipartForm(memory)
			if r.MultipartForm != nil {
				defer r.MultipartForm.RemoveAll()
			}
		} else {
			e = r.ParseForm()
		}
		if e != nil {
			a.browserFormError(w, r, e)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.FormValue("csrf")), []byte(s.CSRF)) != 1 {
			if r.Header.Get("X-Wall-Reply") == "1" {
				slog.Info("reply rejected", "reason", "csrf_invalid")
			}
			a.browserError(w, r, http.StatusForbidden, "Form security token is invalid. Reload before trying again.")
			return
		}
		if token := r.PostForm.Get("origin"); token != "" {
			if _, e := parseQueueOrigin(token); e == nil {
				w = originRedirectWriter{w, token}
			}
		}
		next(w, r, s)
	}
}
func (a *App) loginPage(w http.ResponseWriter, r *http.Request) {
	oauth := a.oauthLoginRequest(r.URL.Query().Get("oauth"))
	next := loginDestination(r.URL.Query().Get("next"))
	if _, e := a.session(r); e == nil {
		if oauth != "" {
			http.Redirect(w, r, a.protocolPrefix()+"/oauth/consent?request="+oauth, 303)
			return
		}
		http.Redirect(w, r, next, 303)
		return
	}
	a.draw(w, r, pageData{Title: "Sign in", View: "login", HasOwner: a.store.HasOwner(), NamedAccount: a.store.AccountName() != "", OAuthLogin: oauth, ReturnTo: next})
}
func (a *App) cookie(w http.ResponseWriter, tok string) { a.cookieFor(w, tok, sessionLifetime) }
func (a *App) cookieFor(w http.ResponseWriter, tok string, lifetime time.Duration) {
	http.SetCookie(w, &http.Cookie{Name: "wall_session", Value: tok, Path: "/", HttpOnly: true, Secure: a.cfg.CookieSecure, SameSite: http.SameSiteLaxMode, MaxAge: int(lifetime / time.Second)})
}
func (a *App) authForm(w http.ResponseWriter, r *http.Request) bool {
	if !a.sameOrigin(r) {
		a.browserError(w, r, http.StatusForbidden, "Request origin is not allowed. Reload Wall from its configured address.")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if e := r.ParseForm(); e != nil {
		a.browserFormError(w, r, e)
		return false
	}
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	now := time.Now()
	if now.Before(a.nextLogin) {
		w.Header().Set("Retry-After", "1")
		a.browserError(w, r, http.StatusTooManyRequests, "")
		return false
	}
	a.nextLogin = now.Add(time.Second)
	return true
}
func (a *App) bootstrap(w http.ResponseWriter, r *http.Request) {
	if !a.authForm(w, r) {
		return
	}
	if a.store.HasOwner() || subtle.ConstantTimeCompare([]byte(r.FormValue("token")), []byte(a.cfg.BootstrapToken)) != 1 {
		a.browserError(w, r, http.StatusForbidden, "Setup token is invalid or setup is complete. Open the sign-in page.")
		return
	}
	if r.FormValue("password") != r.FormValue("confirm") || r.FormValue("password") == a.cfg.BootstrapToken {
		a.browserError(w, r, http.StatusBadRequest, "Choose a password different from the bootstrap token and repeat it exactly.")
		return
	}
	if e := a.store.BootstrapAccount(r.FormValue("username"), r.FormValue("password")); e != nil {
		a.browserFail(w, r, e)
		return
	}
	tok, _, e := a.store.LoginAccount(r.FormValue("username"), r.FormValue("password"))
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.cookie(w, tok)
	http.Redirect(w, r, loginDestination(r.FormValue("next")), 303)
}
func (a *App) login(w http.ResponseWriter, r *http.Request) {
	if !a.authForm(w, r) {
		return
	}
	remember := r.FormValue("remember") == "1"
	lifetime := sessionLifetime
	if remember {
		lifetime = a.cfg.RememberDuration
	}
	tok, _, e := a.store.loginAccountWithFactor(r.FormValue("username"), r.FormValue("password"), r.FormValue("factor"), lifetime)
	if e != nil {
		if !errors.Is(e, ErrInvalid) {
			a.browserFail(w, r, e)
			return
		}
		factorRequired := errors.Is(e, errLoginFactor)
		message := "Incorrect sign-in credentials"
		if factorRequired {
			message = "Enter your password again and an authenticator or unused recovery code to finish signing in."
			if r.FormValue("factor") != "" {
				message = "Code was not accepted. Re-enter your password and try a new code."
			}
		}
		a.drawStatus(w, r, pageData{Title: "Sign in", View: "login", Error: message, HasOwner: true, NamedAccount: a.store.AccountName() != "", LoginUsername: r.FormValue("username"), LoginFactorRequired: factorRequired, OAuthLogin: a.oauthLoginRequest(r.FormValue("oauth")), ReturnTo: loginDestination(r.FormValue("next")), Remember: remember}, http.StatusUnauthorized)
		return
	}
	a.cookieFor(w, tok, lifetime)
	if oauth := a.oauthLoginRequest(r.FormValue("oauth")); oauth != "" {
		http.Redirect(w, r, a.protocolPrefix()+"/oauth/consent?request="+oauth, 303)
		return
	}
	http.Redirect(w, r, loginDestination(r.FormValue("next")), 303)
}
func (a *App) list(w http.ResponseWriter, r *http.Request, s Session) {
	q := r.URL.Query()
	v := q.Get("view")
	if v == "" {
		v = "all"
		if !q.Has("q") {
			v = "inbox"
		}
	}
	shortcuts, e := a.store.queueShortcuts(owner)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	search, tags, labels := q.Get("q"), q.Get("tags"), q.Get("labels")
	badQuery := func(message string) {
		a.drawStatus(w, r, pageData{Title: "Wall", View: "queue", CSRF: s.CSRF, Search: search, QueueButtons: queueButtons(shortcuts, v, search, tags, labels), FilterError: message}, http.StatusBadRequest)
	}
	if _, _, e := compileTagQuery(tags, false); e != nil {
		badQuery("Access tag expression is invalid.")
		return
	}
	if _, _, e := compileTagQuery(labels, true); e != nil {
		badQuery("Workflow label expression is invalid.")
		return
	}
	if _, _, e := compileCardSearch(owner, search, a.store.stamp()); e != nil {
		badQuery("Search expression is invalid. Use text or =AND(Tag(project:a) NOT(Label(archived))).")
		return
	}
	search, e = combineLegacySearch(search, tags, labels)
	if e != nil {
		badQuery("Cannot combine search expressions.")
		return
	}
	search, e = queueViewSearch(v, search)
	if e != nil {
		badQuery("Queue view is invalid.")
		return
	}
	if action := q.Get("add"); action != "" {
		if action != "include" && action != "exclude" {
			badQuery("Unknown filter action.")
			return
		}
		search, e = a.store.addQueryOperand(search, q.Get("field"), q.Get("value"), action == "exclude")
		if e != nil {
			badQuery("Invalid filter value.")
			return
		}
		http.Redirect(w, r, queueSearchURL(search), http.StatusSeeOther)
		return
	}
	off, _ := strconv.Atoi(q.Get("offset"))
	f := Filter{Status: "all", Search: search, Limit: 50, Offset: off}
	buttons := queueButtons(shortcuts, "all", search, "", "")
	x, e := a.store.List(owner, f)
	if e != nil {
		if errors.Is(e, ErrInvalid) {
			badQuery("Search expression is invalid or exceeds its length or nesting limit.")
			return
		}
		a.browserFail(w, r, e)
		return
	}
	choices, e := a.store.assignmentChoices()
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	accessCatalog, e := a.store.tagCatalog(owner, false)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	labelCatalog, e := a.store.tagCatalog(owner, true)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	agentButtons, e := a.agentQueueButtons(search, "/")
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	if e = a.store.countQueueButtons(owner, buttons, ""); e == nil {
		e = a.store.countQueueButtons(owner, agentButtons, "")
	}
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	blockers, e := a.store.queueBlockers(owner, x.Cards)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.draw(w, r, pageData{Title: queueTitle(append(append([]queueButton{}, buttons...), agentButtons...), search), AgentQueues: agentButtons, View: "queue", CSRF: s.CSRF, Cards: x.Cards, QueueReadThrough: x.ReadThrough, QueueButtons: buttons, QueueBlockers: blockers, NextOffset: x.NextOffset, QueueOffset: off, Search: search, AssignmentChoices: choices, AccessTagCatalog: accessCatalog, LabelCatalog: labelCatalog})
}
func (a *App) card(w http.ResponseWriter, r *http.Request, s Session) {
	tab := r.URL.Query().Get("tab")
	if tab == "" {
		tab = "discussion"
	}
	if tab != "discussion" && tab != "links" && tab != "rules" && tab != "external" && tab != "relationships" && tab != "reference" && tab != "evidence" {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	var metadataBefore int64
	if raw := r.URL.Query().Get("metadata_before"); raw != "" {
		var err error
		metadataBefore, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || metadataBefore < 1 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	x, e := a.store.Get(owner, r.PathValue("id"), after, 100, metadataBefore)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	var evidence CardEvidencePage
	var referencePost Post
	evidenceSearch := r.URL.Query().Get("evidence_q")
	if tab == "evidence" {
		offset := 0
		if raw := r.URL.Query().Get("evidence_offset"); raw != "" {
			offset, e = strconv.Atoi(raw)
			if e != nil || offset < 0 {
				a.browserFail(w, r, ErrInvalid)
				return
			}
		}
		evidence, e = a.store.ListCardEvidence(owner, CardEvidenceFilter{ID: x.Card.ID, Search: evidenceSearch, Offset: offset})
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
	}
	if tab != "evidence" {
		evidence.TotalCount, e = a.store.countCardEvidence(owner, x.Card.ID)
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
	}
	if tab == "reference" {
		referencePost, e = a.store.referenceEvidence(owner, x.Card.ID, x.Reference.Body)
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
	}
	var history CardReferenceHistory
	if tab == "reference" {
		before := int64(0)
		if raw := r.URL.Query().Get("reference_before"); raw != "" {
			before, e = strconv.ParseInt(raw, 10, 64)
			if e != nil || before < 1 {
				a.browserFail(w, r, ErrInvalid)
				return
			}
		}
		history, e = a.store.ReferenceHistory(owner, CardReferenceHistoryFilter{ID: x.Card.ID, BeforeRevision: before})
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
	}
	rules, e := a.store.ListRelations(owner, x.Card.ID)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	var webhooks []ActionWebhook
	var webhookCount int
	if e = a.store.db.QueryRow("SELECT count(*) FROM action_webhook_rules WHERE target_id=?", x.Card.ID).Scan(&webhookCount); e != nil {
		a.browserFail(w, r, e)
		return
	}
	if tab == "rules" {
		webhooks, e = a.store.ListActionWebhooks(owner, x.Card.ID)
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
		a.webhookURLs(webhooks)
	}
	resources, e := a.store.ListResources(owner, ResourceFilter{CardID: x.Card.ID, Limit: 100})
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	// Forks and internal relationships are on their own tab. Count only
	// ordinary external references, including the reserved legacy link.
	linksCount := len(x.Links)
	if x.Card.Link != "" {
		linksCount++
	}
	choices, e := a.store.assignmentChoices()
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	accessCatalog, e := a.store.tagCatalog(owner, false)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	labelCatalog, e := a.store.tagCatalog(owner, true)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	o, prev, next, e := a.cardOrigin(r, x.Card)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	prevURL, nextURL := "", ""
	if prev.ID != "" {
		prevURL = originCardURL(prev, o)
	}
	if next.ID != "" {
		nextURL = originCardURL(next, o)
	}
	replyEvent, e := randomID(16)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	ruleEvent := ""
	if tab == "rules" {
		ruleEvent, e = randomID(16)
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
	}
	replyDisposition, e := a.store.defaultReplyDisposition(x.Card)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	var attentionIDs []string
	if tab == "discussion" {
		for _, n := range x.AttentionPosts {
			attentionIDs = append(attentionIDs, strconv.FormatInt(n, 10))
		}
	}
	postLabels, e := a.store.postLabelCatalog()
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	supersedeChoices, e := a.store.supersedeReplyChoices(owner, x.Card.ID)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.draw(w, r, pageData{SupersedeChoices: supersedeChoices, PostLabelCatalog: postLabels, AttentionPostIDs: strings.Join(attentionIDs, ","), ReplyEventID: replyEvent, RuleCreateEventID: ruleEvent, ReplyDisposition: replyDisposition, ReplyExpectedRevision: x.Card.Revision, ReplyKind: CommentInformation, Title: x.Card.Title, View: "card", CardTab: tab, CardReference: x.Reference, CardReferenceHistory: history, EvidencePage: evidence, EvidenceSearch: evidenceSearch, ReferencePost: referencePost, Search: o.Search, Collection: o.collection(), GroupOriginID: o.groupID(), OriginToken: o.token(), OriginName: o.Name, OriginBack: o.BackURL(), OriginPrev: prevURL, OriginNext: nextURL, LinksCount: linksCount, CSRF: s.CSRF, Card: x.Card, QueueBlockers: map[string][]queueBlocker{x.Card.ID: queueBlockersFrom(x.Card, x.Prerequisites, rules.Relations)}, Deferred: x.Card.DeferUntil > a.store.stamp(), ReadThrough: x.ReadThrough, OtherPostCount: x.OtherPostCount, Posts: x.Posts, MetadataHistory: x.MetadataHistory, MetadataBefore: metadataBefore, NextAfter: x.NextAfter, DiscussionAfter: after, Parent: x.Parent, Children: x.Children, Relations: rules.Relations, ActionWebhooks: webhooks, RulesCount: len(rules.Relations) + webhookCount, Prerequisites: x.Prerequisites, Resources: resources.Resources, CardLinks: x.Links, AssignmentChoices: choices, AccessTagCatalog: accessCatalog, LabelCatalog: labelCatalog})
}
func (a *App) agents(w http.ResponseWriter, r *http.Request, s Session) {
	a.drawAgents(w, r, s, "", "")
}
func (a *App) drawAgents(w http.ResponseWriter, r *http.Request, s Session, token, message string) {
	x, e := a.store.Agents()
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	tags, e := a.store.oauthTags()
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	events, e := a.store.eventSubscriptions(owner)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.draw(w, r, pageData{Title: "Agent access", View: "agents", CSRF: s.CSRF, Agents: x, Token: token, OAuthTags: tags, Error: message, EventSubscriptions: events})
}
func splitTags(s string) []string {
	if strings.TrimSpace(s) == "" {
		return []string{}
	}
	return strings.Split(s, ",")
}
func parseDefer(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	v, e := time.Parse("2006-01-02", s)
	if e != nil {
		return 0, ErrInvalid
	}
	return v.UnixMilli(), nil
}
func (a *App) composePage(w http.ResponseWriter, r *http.Request, s Session) {
	o, e := parseQueueContext(r.URL.Query().Get("context"), true)
	if e != nil {
		o = defaultOrigin()
	}
	choices, e := a.store.assignmentChoices()
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	access, e := a.store.tagCatalog(owner, false)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	labels, e := a.store.tagCatalog(owner, true)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.draw(w, r, pageData{Title: "New card", View: "compose", CSRF: s.CSRF, Collection: o.collection(), GroupOriginID: o.groupID(), ComposeContext: o.token(), OriginBack: o.BackURL(), OriginName: o.Name, AssignmentChoices: choices, AccessTagCatalog: access, LabelCatalog: labels})
}
func (a *App) newCard(w http.ResponseWriter, r *http.Request, s Session) {
	zone, _, e := a.store.userTimezone(owner)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	d, e := parseDeferIn(r.FormValue("defer"), zone.String())
	if e != nil {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	assignment, e := parseAssignment(r.FormValue("assignment"))
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	var files []*multipart.FileHeader
	if r.MultipartForm != nil {
		files = r.MultipartForm.File["attachment"]
	}
	v := Put{Title: r.FormValue("title"), Status: r.FormValue("status"), StatusReason: r.FormValue("status_reason"), Link: r.FormValue("link"), Tags: splitTags(r.FormValue("tags")), Labels: splitTags(r.FormValue("labels")), Namespace: r.FormValue("namespace"), ExternalID: r.FormValue("external"), DeferUntil: d}
	if len(r.PostForm["waiting_kind"]) > 1 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if kind := r.PostForm.Get("waiting_kind"); kind != "" {
		v.WaitingKind = &kind
	}
	var c Card
	ids := r.PostForm["upload_id"]
	if len(ids) > 0 {
		if len(files) > 0 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		c, e = a.store.captureStaged(browserUploadPrincipal(s), v, r.FormValue("body"), assignment, formPostMetadata(r), ids, r.FormValue("capture_event"), a.cfg.Attachments)
	} else {
		c, e = a.store.CaptureAttachmentsWithMetadata(v, r.FormValue("body"), assignment, formPostMetadata(r), files, a.cfg.Attachments)
	}
	if e != nil {
		if errors.Is(e, errAttachmentLimit) {
			a.browserError(w, r, http.StatusRequestEntityTooLarge, a.cfg.Attachments.Description())
			return
		}
		a.browserFail(w, r, e)
		return
	}
	a.changed(c.ID)
	dest := c.URL
	if raw := r.PostForm.Get("compose_context"); raw != "" {
		if o, e := parseQueueContext(raw, true); e == nil {
			o.Opened = a.store.stamp()
			dest = originCardURL(c, o)
		}
	}
	if len(ids) > 0 && r.Header.Get("X-Wall-Staged") == "1" {
		w.Header().Set("X-Wall-Staged-Location", cardOriginLink(dest))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, cardOriginLink(dest), 303)
}
func (a *App) updateCard(w http.ResponseWriter, r *http.Request, s Session) {
	revision, e := strconv.ParseInt(r.PostForm.Get("expected_revision"), 10, 64)
	if e != nil || revision < 1 {
		a.browserFail(w, r, fmt.Errorf("%w: missing revision; reload the card", ErrConflict))
		return
	}
	// Contextual Move to routes are explicit owner actions, not lifecycle
	// status aliases. They share the same transaction as reply-and-send.
	if len(r.PostForm["waiting_kind"]) > 1 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if kind := r.PostForm.Get("waiting_kind"); kind != "" && r.PostForm.Get("status") != "blocked" {
		a.browserFail(w, r, fmt.Errorf("%w: waiting kind applies only to blocked status", ErrInvalid))
		return
	}
	switch selected := r.PostForm.Get("status"); selected {
	case "route_owner", "route_none", "route_agent":
		if len(r.PostForm["status"]) != 1 || len(r.PostForm["send_agent"]) > 1 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		dest, agent := NextOwner, ""
		if selected == "route_none" {
			dest = NextNone
		}
		if selected == "route_agent" {
			dest, agent = "agent", r.PostForm.Get("send_agent")
		}
		id := r.PathValue("id")
		if e = a.store.sendCard(id, revision, dest, agent); e != nil {
			a.browserFail(w, r, e)
			return
		}
		a.changed(id)
		http.Redirect(w, r, cardActionDestination(r, id), http.StatusSeeOther)
		return
	}
	if r.PostForm.Get("status") == "blocked" && strings.TrimSpace(r.PostForm.Get("blocker_source")) != "" {
		if len(r.PostForm["blocker_source"]) != 1 || len(r.PostForm["blocker_return_actor"]) != 1 || strings.TrimSpace(r.PostForm.Get("status_reason")) != "" || r.PostForm.Get("waiting_kind") != "" {
			a.browserFail(w, r, fmt.Errorf("%w: choose a linked prerequisite or a manual reason", ErrInvalid))
			return
		}
		id := r.PathValue("id")
		sourceID := relationCardID(r.PostForm.Get("blocker_source"), a.cfg.BaseURL)
		if sourceID == "" || sourceID == id {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		source, err := a.store.Get(owner, sourceID, 0, 1)
		if err != nil {
			a.browserFail(w, r, err)
			return
		}
		decl := &PrerequisiteDeclaration{Operation: "create", All: []PrerequisiteSource{{ID: sourceID, ExpectedRevision: source.Card.Revision}}, OnSuccess: RelationAction{Status: "inbox", NextActor: r.PostForm.Get("blocker_return_actor")}}
		if _, err = a.store.Update(owner, Update{ID: id, ExpectedRevision: &revision, Prerequisites: decl}); err != nil {
			a.browserFail(w, r, err)
			return
		}
		a.changed(id)
		http.Redirect(w, r, cardActionDestination(r, id), http.StatusSeeOther)
		return
	}
	v := Update{ID: r.PathValue("id"), ExpectedRevision: &revision}
	// Each contextual form changes only its own fields. An explicit empty
	// value clears that field; an omitted field leaves it untouched.
	for _, key := range []string{"title", "status", "status_reason", "next_actor", "link", "tags", "labels", "defer", "expected_revision", "description", "reference_revision"} {
		if len(r.PostForm[key]) > 1 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	if r.PostForm.Has("title") {
		value := r.PostForm.Get("title")
		v.Title = &value
	}
	if r.PostForm.Has("status") {
		value := r.PostForm.Get("status")
		v.Status = &value
		v.StatusReason = r.PostForm.Get("status_reason")
		if kind := r.PostForm.Get("waiting_kind"); kind != "" {
			v.WaitingKind = &kind
		}
	}
	if r.PostForm.Has("next_actor") {
		value := r.PostForm.Get("next_actor")
		v.NextActor = &value
	}
	if r.PostForm.Has("link") {
		value := r.PostForm.Get("link")
		v.Link = &value
	}
	if r.PostForm.Has("tags") {
		value := splitTags(r.PostForm.Get("tags"))
		v.Tags = &value
	}
	if r.PostForm.Has("labels") {
		value := splitTags(r.PostForm.Get("labels"))
		v.Labels = &value
	}
	if r.PostForm.Has("defer") {
		value, err := parseDefer(r.PostForm.Get("defer"))
		if err != nil {
			a.browserFail(w, r, err)
			return
		}
		v.DeferUntil = &value
	}
	if v.Title == nil && v.Status == nil && v.Link == nil && v.Tags == nil && v.Labels == nil && v.DeferUntil == nil && v.NextActor == nil {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if r.PostForm.Has("description") || r.PostForm.Has("reference_revision") {
		referenceRevision, err := strconv.ParseInt(r.PostForm.Get("reference_revision"), 10, 64)
		if err != nil || referenceRevision < 0 || !r.PostForm.Has("description") || v.Title == nil || v.Status != nil || v.Link != nil || v.Tags != nil || v.Labels != nil || v.DeferUntil != nil || v.NextActor != nil || r.PostForm.Has("status_reason") || r.PostForm.Has("close_next") {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		c, err := a.store.updateCardDetails(owner, v, referenceRevision, r.PostForm.Get("description"))
		if err != nil {
			a.browserFail(w, r, err)
			return
		}
		a.changed(c.ID)
		http.Redirect(w, r, cardActionDestination(r, c.ID), http.StatusSeeOther)
		return
	}
	var closeOrigin *queueOrigin
	if r.PostForm.Has("close_next") {
		current, err := a.store.Get(owner, v.ID, 0, 1)
		if err != nil {
			a.browserFail(w, r, err)
			return
		}
		o, err := parseQueueOrigin(r.PostForm.Get("origin"))
		if err != nil || o.ID != v.ID || len(r.PostForm["close_next"]) != 1 || r.PostForm.Get("close_next") != "1" || v.Status == nil || canonicalStatus(*v.Status) != "done" || v.Title != nil || v.Link != nil || v.Tags != nil || v.Labels != nil || v.DeferUntil != nil || v.NextActor != nil || !canCloseCardNext(current.Card) {
			a.browserFail(w, r, ErrConflict)
			return
		}
		closeOrigin = &o
	}
	var c Card
	if closeOrigin != nil {
		c, e = a.store.applyFooterAction(owner, v.ID, revision, footerCloseNext)
	} else {
		c, e = a.store.Update(owner, v)
	}
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	if closeOrigin != nil {
		http.Redirect(w, r, a.footerDestination(*closeOrigin, footerCloseNext), http.StatusSeeOther)
		return
	}
	browserCardMutationResponse(w, r, c)
}
func (a *App) post(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	after, e := discussionAfter(r)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	if r.PostForm.Has("reply_disposition") || r.PostForm.Has("reply_event") || r.PostForm.Has("reply_revision") {
		var files []*multipart.FileHeader
		if r.MultipartForm != nil {
			files = append(r.MultipartForm.File["attachment"], r.MultipartForm.File["image"]...)
		}
		meta := formPostMetadata(r)
		meta.ReplyDisposition = r.FormValue("reply_disposition")
		if meta.ReplyDisposition == ReplyQueueAgent {
			meta.ReplyAgent = r.FormValue("reply_agent")
		}
		revision, err := strconv.ParseInt(r.FormValue("reply_revision"), 10, 64)
		if err != nil || revision < 1 || meta.ReplyDisposition == "" || r.FormValue("reply_event") == "" || !validReplyNavigation(r) {
			a.replyFail(w, r, s, after, ErrInvalid, files)
			return
		}
		meta.ExpectedRevision = &revision
		if meta.ReplyDisposition == ReplySchedule {
			c, e := verifySchedule(a.store.db, r.FormValue("reply_schedule_token"))
			if e != nil || c.CardID != id || c.Revision != revision {
				a.replyFail(w, r, s, after, ErrInvalid, files)
				return
			}
			meta.ReplySchedule = &c
		}
		var post Post
		ids := r.PostForm["upload_id"]
		if len(ids) > 0 {
			if len(files) > 0 {
				a.replyFail(w, r, s, after, ErrInvalid, files)
				return
			}
			meta.browserStagePrincipal = browserUploadPrincipal(s)
			post, err = a.store.appendEventMetadataFiles(owner, id, r.FormValue("body"), false, nil, nil, r.FormValue("reply_event"), ids, a.cfg.Attachments, meta)
		} else {
			post, err = a.store.appendBrowserReply(id, r.FormValue("body"), r.FormValue("reply_event"), meta, files, a.cfg.Attachments)
		}
		if err != nil {
			a.replyFail(w, r, s, after, err, files)
			return
		}
		a.changed(id)
		dest, navigation := a.postCommitDestination(id, r.PostForm.Get("origin"), r.PostForm.Get("reply_navigation"), discussionPageURL(id, after, "reply"))
		if r.Header.Get("X-Wall-Reply") == "1" {
			w.Header().Set("X-Wall-Reply-Navigation", navigation)
			w.Header().Set("X-Wall-Reply-Location", dest)
			w.Header().Set("X-Wall-Reply-Post", strconv.FormatInt(post.ID, 10))
			w.Header().Set("X-Wall-Reply-Status", post.CardStatus)
			w.Header().Set("X-Wall-Reply-Timer", post.ScheduleTimerID)
			w.Header().Set("X-Wall-Reply-Next-Actor", post.NextActor)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(w, r, cardOriginLink(dest), http.StatusSeeOther)
		return
	}

	if len(r.PostForm["upload_id"]) > 0 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if r.MultipartForm != nil {
		files := append(r.MultipartForm.File["attachment"], r.MultipartForm.File["image"]...)
		if _, e := a.store.AppendAttachmentsWithMetadata(owner, id, r.FormValue("body"), files, a.cfg.Attachments, formPostMetadata(r)); e != nil {
			if errors.Is(e, errAttachmentLimit) {
				a.browserError(w, r, http.StatusRequestEntityTooLarge, a.cfg.Attachments.Description())
				return
			}
			a.browserFail(w, r, e)
			return
		}
	} else if _, e := a.store.AppendEventWithMetadata(owner, id, r.FormValue("body"), false, nil, "", formPostMetadata(r)); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(id)
	http.Redirect(w, r, discussionPageURL(id, after, "reply"), 303)
}
func (a *App) read(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	var e error
	switch r.PostForm.Get("read_state") {
	case "", "read":
		e = a.store.MarkRead(owner, id, 0)
	case "unread":
		e = a.store.MarkUnread(owner, id)
	case "presented":
		var ids []int64
		for _, raw := range r.PostForm["presented_post"] {
			pid, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || pid < 1 {
				a.browserFail(w, r, ErrInvalid)
				return
			}
			ids = append(ids, pid)
		}
		if e = a.store.MarkPresented(owner, id, ids); e != nil {
			a.browserFail(w, r, e)
			return
		}
		// No card revision or WebSocket event: a receipt must not hide the
		// first presentation or refresh an otherwise unchanged thread.
		w.WriteHeader(http.StatusNoContent)
		return
	case "opened", "dismiss":
		through, err := strconv.ParseInt(r.PostForm.Get("through"), 10, 64)
		if err != nil || through < 0 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		if r.PostForm.Get("read_state") == "opened" {
			var notices []int64
			for _, raw := range r.PostForm["attention_post"] {
				pid, err := strconv.ParseInt(raw, 10, 64)
				if err != nil || pid < 1 {
					a.browserFail(w, r, ErrInvalid)
					return
				}
				notices = append(notices, pid)
			}
			e = a.store.MarkOpened(owner, id, through, notices)
		} else {
			e = a.store.MarkReadThrough(owner, id, through)
		}
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
		a.changed(id)
		if r.PostForm.Get("read_state") == "dismiss" {
			dest := loginDestination(r.PostForm.Get("return_to"))
			if parsed, err := url.ParseRequestURI(dest); err != nil || !queueReturnPath(parsed) {
				dest = "/"
			}
			http.Redirect(w, r, dest, http.StatusSeeOther)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	default:
		e = ErrInvalid
	}
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(id)
	http.Redirect(w, r, cardActionDestination(r, id), 303)
}
func (a *App) done(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	v := "done"
	if r.FormValue("reopen") == "1" {
		v = "inbox"
	}
	revision, e := strconv.ParseInt(r.FormValue("expected_revision"), 10, 64)
	if e != nil || revision < 1 {
		a.browserFail(w, r, fmt.Errorf("%w: missing revision; reload the card", ErrConflict))
		return
	}
	c, e := a.store.Update(owner, Update{ID: id, Status: &v, ExpectedRevision: &revision})
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	http.Redirect(w, r, c.URL, 303)
}
func agentFormTags(r *http.Request) []string {
	return append(splitTags(r.PostForm.Get("tags")), r.PostForm["selected_tag"]...)
}
func (a *App) newAgent(w http.ResponseWriter, r *http.Request, s Session) {
	permission := r.PostForm.Get("permission")
	if permission != "" && permission != "read" && permission != "write" {
		a.drawAgents(w, r, s, "", "Choose read or read/write permissions.")
		return
	}
	_, tok, e := a.store.AddAgent(r.PostForm.Get("name"), agentFormTags(r), permission != "read")
	if e != nil {
		a.drawAgents(w, r, s, "", "Enter a valid name and at least one exact access tag.")
		return
	}
	a.drawAgents(w, r, s, tok, "")
}
func (a *App) renameAgent(w http.ResponseWriter, r *http.Request, s Session) {
	revision, e := strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
	if e != nil {
		a.drawAgents(w, r, s, "", "Refresh the agent revision before renaming.")
		return
	}
	if e = a.store.RenameAgent(r.PathValue("id"), r.PostForm.Get("name"), revision); e != nil {
		if errors.Is(e, ErrInvalid) || errors.Is(e, ErrConflict) {
			a.drawAgents(w, r, s, "", "Choose a valid display name (not the generated OAuth prefix) and refresh the agent revision.")
			return
		}
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	http.Redirect(w, r, settingsAgentsPath, 303)
}
func (a *App) setAgentPrimaryTag(w http.ResponseWriter, r *http.Request, s Session) {
	revision, e := strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
	if e != nil {
		a.drawAgents(w, r, s, "", "Refresh the agent revision before choosing a primary tag.")
		return
	}
	if e = a.store.SetAgentPrimaryTag(r.PathValue("id"), r.PostForm.Get("primary_tag"), revision); e != nil {
		if errors.Is(e, ErrInvalid) || errors.Is(e, ErrConflict) {
			a.drawAgents(w, r, s, "", "Choose a currently granted exact access tag or clear the preference. Refresh the agent revision.")
			return
		}
		a.browserFail(w, r, e)
		return
	}
	http.Redirect(w, r, "/agents", 303)
}
func (a *App) editAgent(w http.ResponseWriter, r *http.Request, s Session) {
	revision, e := strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
	permission := r.PostForm.Get("permission")
	if e != nil || permission != "read" && permission != "write" {
		a.drawAgents(w, r, s, "", "Choose permissions and refresh the agent revision.")
		return
	}
	e = a.store.UpdateAgent(r.PathValue("id"), r.PostForm.Get("name"), agentFormTags(r), permission == "write", revision)
	if e != nil {
		if errors.Is(e, ErrConflict) {
			a.drawAgents(w, r, s, "", "Agent changed, was revoked, or needs OAuth reauthorization to increase permission. Review the current settings.")
			return
		}
		if errors.Is(e, ErrInvalid) {
			a.drawAgents(w, r, s, "", "Enter a valid name and at least one exact access tag.")
			return
		}
		a.browserFail(w, r, e)
		return
	}
	http.Redirect(w, r, settingsAgentsPath, 303)
}
func (a *App) purgeAgent(w http.ResponseWriter, r *http.Request, s Session) {
	revision, e := strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
	if e != nil || r.PostForm.Get("confirm") != "purge" {
		a.drawAgents(w, r, s, "", "Confirm removal of this revoked agent.")
		return
	}
	if e = a.store.PurgeAgent(r.PathValue("id"), revision); e != nil {
		if errors.Is(e, ErrConflict) {
			a.drawAgents(w, r, s, "", "Agent cannot be removed: its state changed or retained history refers to it.")
			return
		}
		a.browserFail(w, r, e)
		return
	}
	http.Redirect(w, r, settingsAgentsPath, 303)
}
func (a *App) revoke(w http.ResponseWriter, r *http.Request, s Session) {
	if e := a.store.Revoke(r.PathValue("id")); e != nil {
		a.browserFail(w, r, e)
		return
	}
	http.Redirect(w, r, settingsAgentsPath, 303)
}
func (a *App) image(w http.ResponseWriter, r *http.Request) {
	p := owner
	if _, e := a.session(r); e != nil {
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			http.Error(w, "not found", 404)
			return
		}
		p, _, e = a.authenticateMCP(tok)
		if e != nil {
			http.Error(w, "not found", 404)
			return
		}
	}
	im, b, e := a.store.Image(p, r.PathValue("id"))
	if e != nil {
		a.fail(w, e)
		return
	}
	w.Header().Set("Content-Type", im.MIME)
	w.Header().Set("Content-Disposition", "inline")
	w.Write(b)
}
func (a *App) changed(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for c := range a.clients {
		select {
		case c <- id:
		default:
			select {
			case <-c:
			default:
			}
			select {
			case c <- "":
			default:
			}
		}
	}
}
func (a *App) postDone(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	postID, e := strconv.ParseInt(r.PathValue("post"), 10, 64)
	v := r.FormValue("done")
	if e != nil || postID <= 0 || (v != "1" && v != "0") {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	after, e := discussionAfter(r)
	if e != nil || after >= postID {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	followUp := int64(0)
	if raw := r.FormValue("follow_up_post_id"); raw != "" {
		followUp, e = strconv.ParseInt(raw, 10, 64)
		if e != nil {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	if _, e = a.store.SetPostResolution(owner, id, postID, ResolutionInput{Done: v == "1", Evidence: r.FormValue("resolution_evidence"), Outcome: r.FormValue("resolution_outcome"), FollowUpPostID: followUp}); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(id)
	http.Redirect(w, r, discussionPageURL(id, after, fmt.Sprintf("post-%d", postID)), http.StatusSeeOther)
}
func (a *App) fork(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	var postID int64
	var e error
	if v := r.FormValue("post_id"); v != "" {
		postID, e = strconv.ParseInt(v, 10, 64)
		if e != nil || postID < 0 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	title := strings.TrimSpace(r.FormValue("title"))
	c, e := a.store.Fork(owner, Fork{ID: id, PostID: postID, Title: title, RequestID: "web:" + hash(title)})
	if e != nil {
		a.drawForkForm(w, r, s, id, postID, title, e)
		return
	}
	a.changed(id)
	a.changed(c.ID)
	http.Redirect(w, r, c.URL, http.StatusSeeOther)
}
