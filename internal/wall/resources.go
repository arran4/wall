package wall

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

type Resource struct {
	ID             string `json:"id"`
	CardID         string `json:"card_id"`
	Provider       string `json:"provider"`
	Origin         string `json:"origin"`
	Repository     string `json:"repository"`
	Kind           string `json:"kind"`
	Identifier     string `json:"identifier"`
	ParentID       string `json:"parent_id,omitempty"`
	ExpectedCommit string `json:"expected_commit,omitempty"`
	ExpectedBranch string `json:"expected_branch,omitempty"`
	CheckMinutes   int    `json:"check_minutes"`
	ScheduleMode   string `json:"schedule_mode"`
	ScheduleCron   string `json:"schedule_cron,omitempty"`
	ScheduleZone   string `json:"schedule_zone,omitempty"`
	nextDueMS      int64
	Revision       int64  `json:"revision"`
	URL            string `json:"url"`
	Paused         bool   `json:"paused"`
}
type ResourceObservation struct {
	CardID            string `json:"card_id,omitempty"`
	CardURL           string `json:"card_url,omitempty"`
	ID                string `json:"id"`
	ResourceID        string `json:"resource_id"`
	Revision          int64  `json:"revision"`
	Actor             string `json:"actor"`
	State             string `json:"state,omitempty"`
	Blocker           string `json:"blocker,omitempty"`
	EvidenceURL       string `json:"evidence_url,omitempty"`
	CheckedMS         int64  `json:"checked_ms"`
	ProviderUpdatedMS int64  `json:"provider_updated_ms,omitempty"`
	CommitSHA         string `json:"commit_sha,omitempty"`
	Branch            string `json:"branch,omitempty"`
	Classification    string `json:"classification"`
}
type ObserveResourceInput struct {
	ResourceID        string `json:"resource_id"`
	ExpectedRevision  int64  `json:"expected_revision"`
	EventID           string `json:"event_id"`
	State             string `json:"state,omitempty"`
	Blocker           string `json:"blocker,omitempty"`
	EvidenceURL       string `json:"evidence_url,omitempty"`
	CheckedMS         int64  `json:"checked_ms,omitempty"`
	ProviderUpdatedMS int64  `json:"provider_updated_ms,omitempty"`
	CommitSHA         string `json:"commit_sha,omitempty"`
	Branch            string `json:"branch,omitempty"`
}
type ResourceConfirmation struct {
	ObservationID    string `json:"observation_id"`
	ConfirmedMS      int64  `json:"confirmed_ms"`
	ResourceRevision int64  `json:"resource_revision"`
	CardRevision     int64  `json:"card_revision"`
	Outcome          string `json:"outcome"`
}
type ResourceMapping struct {
	RuleText  string         `json:"rule_text"`
	State     string         `json:"state"`
	Condition Condition      `json:"condition"`
	Action    RelationAction `json:"action"`
}
type ResourceView struct {
	CardURL string `json:"card_url,omitempty"`
	Resource
	CardTitle    string                `json:"card_title"`
	States       []string              `json:"states"`
	Latest       *ResourceObservation  `json:"latest,omitempty"`
	Verified     *ResourceObservation  `json:"verified,omitempty"`
	Confirmation *ResourceConfirmation `json:"confirmation,omitempty"`
	Mappings     []ResourceMapping     `json:"mappings,omitempty"`
	Due          bool                  `json:"due"`
	Pending      bool                  `json:"pending"`
	DueMS        int64                 `json:"due_ms"`
}
type ResourcesPage struct {
	Resources  []ResourceView `json:"resources"`
	NextOffset *int           `json:"next_offset,omitempty"`
}
type ResourceFilter struct {
	CardID  string `json:"card_id,omitempty"`
	DueOnly bool   `json:"due_only,omitempty"`
	Limit   int    `json:"limit,omitempty"`
	Offset  int    `json:"offset,omitempty"`
}

var repoPart = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
var fullCommit = regexp.MustCompile(`^([a-fA-F0-9]{40}|[a-fA-F0-9]{64})$`)

func numericResource(v string) bool {
	n, e := strconv.ParseUint(v, 10, 64)
	return e == nil && n > 0 && strconv.FormatUint(n, 10) == v
}
func safeResourceText(v string, max int) bool {
	if len(v) > max || strings.TrimSpace(v) != v {
		return false
	}
	for _, r := range v {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
func resourceStates(provider, kind string) []string {
	switch kind {
	case "issue":
		if provider == "github" || provider == "gitlab" {
			return []string{"open", "completed", "not_planned", "closed_unknown"}
		}
	case "pull":
		if provider == "github" {
			return []string{"open", "draft", "merged", "closed_unmerged"}
		}
	case "merge_request":
		if provider == "gitlab" {
			return []string{"open", "draft", "merged", "closed_unmerged"}
		}
	case "release":
		if provider == "github" || provider == "gitlab" {
			return []string{"draft", "published", "prerelease", "missing"}
		}
	case "tag":
		if provider == "github" || provider == "gitlab" {
			return []string{"present", "missing"}
		}
	case "workflow":
		if provider == "github" {
			return []string{"queued", "running", "success", "failure", "cancelled", "skipped", "timed_out", "action_required", "neutral"}
		}
	case "pipeline":
		if provider == "gitlab" {
			return []string{"queued", "running", "success", "failure", "cancelled", "skipped", "timed_out", "action_required", "neutral"}
		}
	case "job":
		if provider == "github" || provider == "gitlab" {
			return []string{"queued", "running", "success", "failure", "cancelled", "skipped", "timed_out", "action_required", "neutral"}
		}
	}
	return nil
}
func validTagReference(v string) bool {
	if v == "" || !safeResourceText(v, 200) || strings.ContainsAny(v, " ~^:?*[\\") || strings.Contains(v, "..") || strings.Contains(v, "@{") || strings.HasSuffix(v, ".") {
		return false
	}
	for _, part := range strings.Split(v, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return v != "@"
}
func (v *Resource) validate() error {
	if resourceStates(v.Provider, v.Kind) == nil {
		return ErrInvalid
	}
	if v.Origin == "" && v.Provider == "github" {
		v.Origin = "https://github.com"
	}
	u, e := url.Parse(v.Origin)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return ErrInvalid
	}
	v.Origin = "https://" + strings.ToLower(u.Host)
	if v.Provider == "github" && v.Origin != "https://github.com" {
		return ErrInvalid
	}
	parts := strings.Split(v.Repository, "/")
	if len(parts) < 2 || len(parts) > 8 || v.Provider == "github" && len(parts) != 2 {
		return ErrInvalid
	}
	for _, p := range parts {
		if !repoPart.MatchString(p) || p == "." || p == ".." {
			return ErrInvalid
		}
	}
	if v.Provider == "github" {
		v.Repository = strings.ToLower(v.Repository)
	}
	if v.Kind == "release" || v.Kind == "tag" {
		if !validTagReference(v.Identifier) {
			return ErrInvalid
		}
	} else if !numericResource(v.Identifier) {
		return ErrInvalid
	}
	if v.Provider == "github" && v.Kind == "job" {
		if !numericResource(v.ParentID) {
			return ErrInvalid
		}
	} else if v.ParentID != "" {
		return ErrInvalid
	}
	if v.ExpectedCommit != "" && !fullCommit.MatchString(v.ExpectedCommit) || !safeResourceText(v.ExpectedBranch, 200) {
		return ErrInvalid
	}
	v.ExpectedCommit = strings.ToLower(v.ExpectedCommit)
	if e := v.validateCheckSchedule(); e != nil {
		return e
	}
	v.URL = v.canonicalURL()
	return nil
}
func (v Resource) canonicalURL() string {
	root := v.Origin + "/" + v.Repository
	id := url.PathEscape(v.Identifier)
	if v.Provider == "github" {
		switch v.Kind {
		case "issue":
			return root + "/issues/" + id
		case "pull":
			return root + "/pull/" + id
		case "release":
			return root + "/releases/tag/" + id
		case "tag":
			return root + "/tree/" + id
		case "workflow":
			return root + "/actions/runs/" + id
		case "job":
			return root + "/actions/runs/" + v.ParentID + "/job/" + id
		}
	} else {
		switch v.Kind {
		case "issue":
			return root + "/-/issues/" + id
		case "merge_request":
			return root + "/-/merge_requests/" + id
		case "release":
			return root + "/-/releases/" + id
		case "tag":
			return root + "/-/tags/" + id
		case "pipeline":
			return root + "/-/pipelines/" + id
		case "job":
			return root + "/-/jobs/" + id
		}
	}
	return ""
}
func (v Resource) evidenceValid(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.User != nil || u.RawQuery != "" {
		return false
	}
	u.Fragment = ""
	return u.String() == v.URL
}
func (v Resource) validateObservation(o ObserveResourceInput) error {
	blockers := []string{"authentication_required", "rate_limited", "ambiguous", "unavailable"}
	if o.Blocker != "" {
		if !contains(blockers, o.Blocker) || o.State != "" || o.ProviderUpdatedMS != 0 || o.CommitSHA != "" || o.Branch != "" {
			return ErrInvalid
		}
		if o.EvidenceURL != "" && !v.evidenceValid(o.EvidenceURL) {
			return ErrInvalid
		}
	} else {
		if !contains(resourceStates(v.Provider, v.Kind), o.State) || !v.evidenceValid(o.EvidenceURL) {
			return ErrInvalid
		}
		if v.ExpectedCommit != "" && !strings.EqualFold(v.ExpectedCommit, o.CommitSHA) || v.ExpectedBranch != "" && v.ExpectedBranch != o.Branch {
			return ErrInvalid
		}
	}
	if o.CommitSHA != "" && !fullCommit.MatchString(o.CommitSHA) || !safeResourceText(o.Branch, 200) || o.CheckedMS < 0 || o.ProviderUpdatedMS < 0 {
		return ErrInvalid
	}
	return nil
}
