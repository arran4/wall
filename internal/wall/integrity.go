package wall

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	wallDB "github.com/arran4/wall/internal/db"
)

const integrityLimit = 100
const integrityTimeout = 2 * time.Second

type IntegrityFinding struct {
	Category, Record, ID, CardID, CardTitle, Actual, Expected, Issue string
	Timer                                                            *TimerAudit
}

type IntegrityReport struct {
	Category              string
	CheckedMS             int64
	Findings              []IntegrityFinding
	Incomplete, Truncated bool
	DeepDatabase          bool
}

func integrityCategory(v string) bool {
	switch v {
	case "all", "schedules", "assignments", "references", "database":
		return true
	}
	return false
}

func (f IntegrityFinding) CardURL() string {
	// Do not turn a corrupt relative ID into a navigation target.
	if f.CardTitle == "" || (f.Timer != nil && !f.Timer.CardExists) || !tenantKeyPattern.MatchString(f.CardID) {
		return ""
	}
	return "/cards/" + f.CardID
}

func diagnosticTimestamp(ms int64, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	return time.UnixMilli(ms).In(loc).Format("2006-01-02 15:04:05.000 -07:00 MST") + " (" + loc.String() + ")"
}

func (r IntegrityReport) CheckedLabel(loc *time.Location) string {
	return diagnosticTimestamp(r.CheckedMS, loc)
}

func (f IntegrityFinding) CopyText(base string, loc *time.Location, checked string) string {
	if f.Timer != nil {
		return "Check: " + checked + "\n" + f.Timer.CopyText(base, loc) + "\nExpected: " + f.Expected
	}
	card := orUnknown(f.CardTitle)
	link := "No current card URL"
	if href := f.CardURL(); href != "" {
		link = strings.TrimRight(base, "/") + href
	}
	return fmt.Sprintf("Check: %s\nCategory: %s\nRecord: %s\nID: %s\nCard: %s\nCard ID: %s\nCard URL: %s\nActual: %s\nExpected: %s\nIssue: %s", checked, f.Category, f.Record, f.ID, card, orUnknown(f.CardID), link, f.Actual, f.Expected, f.Issue)
}

func (d pageData) IntegrityCopyText() string {
	report := d.Integrity
	if report == nil {
		return ""
	}
	var lines []string
	checked := report.CheckedLabel(d.Timezone)
	status := "Integrity & diagnostics · " + checked + "\nCategory: " + report.Category
	status += fmt.Sprintf("\nVisible findings: %d", len(report.Findings))
	if report.Incomplete {
		status += "\nSome checks did not finish."
	}
	if report.Truncated {
		status += "\nVisible results limited; more findings may exist."
	}
	if !report.DeepDatabase {
		status += "\nDeep SQLite checks not run; select Database to run them."
	}
	lines = append(lines, status)
	for _, row := range report.Findings {
		lines = append(lines, row.CopyText(d.BaseURL, d.Timezone, checked))
	}
	return strings.Join(lines, "\n\n---\n\n")
}

type integrityFilter struct{ Key, Name, URL string }

func (r IntegrityReport) Filters() []integrityFilter {
	options := []integrityFilter{{Key: "all", Name: "Overview"}, {Key: "schedules", Name: "Schedules"}, {Key: "assignments", Name: "Assignments"}, {Key: "references", Name: "References & rules"}, {Key: "database", Name: "Database"}}
	for i := range options {
		options[i].URL = settingsIntegrityPath + "?" + url.Values{"category": {options[i].Key}}.Encode()
	}
	return options
}

func (r *IntegrityReport) add(f IntegrityFinding) {
	if len(r.Findings) >= integrityLimit {
		r.Truncated = true
		return
	}
	r.Findings = append(r.Findings, f)
}

func (r *IntegrityReport) failed(category, check string) {
	r.Incomplete = true
	r.add(IntegrityFinding{Category: category, Record: check, ID: "—", Actual: "Check could not complete", Expected: "Read-only check completes", Issue: "The account snapshot could not be fully checked. Try the relevant filter again; no repair was attempted."})
}

// All diagnostics use a bounded read transaction on this account's Store.
// Neither the agent API nor a site-wide tenant registry can call this as an
// agent. SQLite's single connection serializes the snapshot with mutations.
func (s *Store) IntegrityAudit(ctx context.Context, p Principal, category string) (IntegrityReport, error) {
	if !p.Owner {
		return IntegrityReport{}, ErrScope
	}
	if !integrityCategory(category) {
		return IntegrityReport{}, ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, integrityTimeout)
	defer cancel()
	r := IntegrityReport{Category: category, CheckedMS: s.stamp()}
	tx, e := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		r.failed(category, "Account snapshot")
		return r, nil
	}
	defer tx.Rollback()
	if category == "all" || category == "schedules" {
		items, e := timerAudit(ctx, tx, integrityLimit+1)
		if e != nil {
			r.failed("schedules", "Timer check")
		}
		for _, item := range items {
			timer := item
			r.add(IntegrityFinding{Category: "schedules", Record: "Timer", ID: orUnknown(item.TimerID), CardID: item.CardID, CardTitle: item.CardLabel(), Actual: item.State + " · " + orUnknown(item.CardStatus), Expected: "Exactly one current timer matching a scheduled card and a valid explicit return destination; legacy unknown destinations require review", Issue: item.Issue, Timer: &timer})
		}
	}
	if category == "all" || category == "assignments" {
		r.collect(ctx, tx, "assignments", "Card assignment", integrityAssignments, oauthScope)
	}
	if category == "all" || category == "references" {
		r.collect(ctx, tx, "references", "Card / post references", integrityReferences)
		r.collect(ctx, tx, "references", "Linked rules", integrityRules, oauthScope)
	}
	if category == "all" || category == "database" {
		r.migrationAudit(ctx, tx)
	}
	// Page load / hourly checks do not scan all database pages. The owner
	// explicitly selects Database; the same deadline and cap apply.
	if category == "database" {
		r.DeepDatabase = true
		r.sqliteAudit(ctx, tx)
	}
	return r, nil
}

// Query rows always name the actual stable ID and relationship states; no
// comments, attachment bytes, secrets, credentials or inaccessible data.
func (r *IntegrityReport) collect(ctx context.Context, tx *sql.Tx, category, check, query string, args ...any) {
	args = append(args, integrityLimit+1)
	rows, e := tx.QueryContext(ctx, query, args...)
	if e != nil {
		r.failed(category, check)
		return
	}
	defer rows.Close()
	for rows.Next() {
		f := IntegrityFinding{Category: category}
		if e = rows.Scan(&f.Record, &f.ID, &f.CardID, &f.CardTitle, &f.Actual, &f.Expected, &f.Issue); e != nil {
			r.failed(category, check)
			return
		}
		r.add(f)
	}
	if rows.Err() != nil {
		r.failed(category, check)
	}
}

const integrityAssignments = `SELECT 'Card assignment', c.id, c.id,c.title,
       CASE WHEN x.agent_id IS NULL THEN 'No assignment; next actor assigned_agent'
            ELSE 'Agent '||x.agent_id||' / tag '||x.tag||' / next actor '||c.next_actor END,
       'An active assignment refers to an existing, non-revoked agent and an exact matching access anchor; assigned_agent also requires write scope',
       CASE WHEN x.agent_id IS NULL THEN 'Assigned-agent work has no assignee'
            WHEN a.id IS NULL THEN 'Assignment refers to a missing agent'
            WHEN a.revoked<>0 THEN 'Assigned agent is revoked'
            WHEN NOT EXISTS(SELECT 1 FROM tags t WHERE t.card_id=c.id AND t.tag=x.tag) THEN 'Card no longer carries the assignment anchor'
            WHEN NOT EXISTS(SELECT 1 FROM agent_tags t WHERE t.agent_id=x.agent_id AND t.tag=x.tag) THEN 'Agent no longer has the assignment anchor'
            ELSE 'Assigned-agent destination has no write grant' END
FROM cards c LEFT JOIN card_assignments x ON c.id=x.card_id
 LEFT JOIN agents a ON a.id=x.agent_id LEFT JOIN oauth_grants g ON g.id=a.id
WHERE (c.next_actor='assigned_agent' AND x.agent_id IS NULL)
 OR (x.agent_id IS NOT NULL AND (a.id IS NULL OR a.revoked<>0
 OR NOT EXISTS(SELECT 1 FROM tags t WHERE t.card_id=c.id AND t.tag=x.tag)
 OR NOT EXISTS(SELECT 1 FROM agent_tags t WHERE t.agent_id=x.agent_id AND t.tag=x.tag)
 OR (c.next_actor='assigned_agent' AND NOT COALESCE(g.scope=?,a.can_write))))
UNION ALL SELECT 'Card assignment',x.card_id,x.card_id,'','Agent '||x.agent_id,'Assignment refers to an existing card','Assignment record has no card'
 FROM card_assignments x LEFT JOIN cards c ON c.id=x.card_id WHERE c.id IS NULL
UNION ALL SELECT 'Primary access tag',x.agent_id,'','','Tag '||x.tag,'Primary tag is one of that agent’s grants','Primary access reference has no matching grant'
 FROM agent_primary_tags x LEFT JOIN agent_tags t ON t.agent_id=x.agent_id AND t.tag=x.tag WHERE t.agent_id IS NULL
ORDER BY 1,2 LIMIT ?`

const integrityReferences = `SELECT 'Post',CAST(p.id AS TEXT),p.card_id,'','Card missing','Post belongs to an existing card','Post references a missing card'
FROM posts p LEFT JOIN cards c ON c.id=p.card_id WHERE c.id IS NULL
UNION ALL SELECT 'Attachment',a.id,COALESCE(a.card_id,p.card_id,''),COALESCE(c.title,''),
 CASE WHEN a.post_id IS NOT NULL THEN 'Post '||a.post_id ELSE 'Card '||COALESCE(a.card_id,'missing') END,
 'Exactly one existing post or card parent','Attachment parent is missing or invalid'
 FROM attachments a LEFT JOIN posts p ON p.id=a.post_id LEFT JOIN cards c ON c.id=COALESCE(a.card_id,p.card_id)
 WHERE (a.post_id IS NULL AND a.card_id IS NULL) OR (a.post_id IS NOT NULL AND a.card_id IS NOT NULL)
 OR (a.post_id IS NOT NULL AND p.id IS NULL) OR c.id IS NULL
UNION ALL SELECT 'Attachment',a.id,COALESCE(a.card_id,p.card_id,''),COALESCE(c.title,''),'No stored chunks','Existing attachment has at least one data chunk','Attachment data reference is missing'
 FROM attachments a LEFT JOIN posts p ON p.id=a.post_id LEFT JOIN cards c ON c.id=COALESCE(a.card_id,p.card_id) WHERE NOT EXISTS(SELECT 1 FROM attachment_chunks h WHERE h.attachment_id=a.id)
UNION ALL SELECT DISTINCT 'Attachment chunks',h.attachment_id,'','','Missing attachment metadata','Each chunk belongs to an existing attachment','Chunk references nonexistent attachment'
 FROM attachment_chunks h LEFT JOIN attachments a ON a.id=h.attachment_id WHERE a.id IS NULL
UNION ALL SELECT 'Card link',l.id,l.card_id,'','Card missing','Card link belongs to an existing card','External link references a missing card'
 FROM card_links l LEFT JOIN cards c ON c.id=l.card_id WHERE c.id IS NULL
UNION ALL SELECT 'Monitored resource',l.id,l.card_id,'','Card missing','Resource belongs to an existing card','Resource references a missing card'
 FROM resource_links l LEFT JOIN cards c ON c.id=l.card_id WHERE c.id IS NULL
UNION ALL SELECT 'Fork',f.child_id,COALESCE(child.id,parent.id,''),COALESCE(child.title,parent.title,''),
 'Parent '||f.parent_id||' / child '||f.child_id||' / post '||COALESCE(CAST(f.post_id AS TEXT),'none'),
 'Existing distinct cards; an optional fork post belongs to the parent','Fork endpoints or parent post are inconsistent'
 FROM card_forks f LEFT JOIN cards child ON child.id=f.child_id LEFT JOIN cards parent ON parent.id=f.parent_id LEFT JOIN posts p ON p.id=f.post_id
 WHERE child.id IS NULL OR parent.id IS NULL OR f.parent_id=f.child_id OR (f.post_id IS NOT NULL AND (p.id IS NULL OR p.card_id<>f.parent_id))
UNION ALL SELECT 'Resolution follow-up',CAST(d.post_id AS TEXT),COALESCE(p.card_id,''),COALESCE(c.title,''),'Follow-up post '||d.follow_up_post_id,
 'Replacement references a distinct post on the same card','Resolution follow-up is inconsistent'
 FROM post_done d LEFT JOIN posts p ON p.id=d.post_id LEFT JOIN posts f ON f.id=d.follow_up_post_id LEFT JOIN cards c ON c.id=p.card_id
 WHERE d.follow_up_post_id IS NOT NULL AND (p.id IS NULL OR f.id IS NULL OR f.card_id<>p.card_id OR d.post_id=d.follow_up_post_id)
ORDER BY 1,2 LIMIT ?`

const integrityRules = `SELECT 'Linked rule',CAST(r.id AS TEXT),COALESCE(t.id,s.id,''),COALESCE(t.title,s.title,''),
 'Source '||r.source_id||' / target '||r.target_id||' / '||CASE WHEN r.enabled=1 THEN 'enabled' ELSE 'disabled' END,
 'Distinct existing endpoints; a grouped edge matches its group target; an enabled agent rule retains write scope on both endpoints',
 CASE WHEN s.id IS NULL OR t.id IS NULL OR r.source_id=r.target_id THEN 'Rule endpoints are missing or invalid'
      WHEN r.group_id IS NOT NULL AND (g.id IS NULL OR g.target_id<>r.target_id) THEN 'Rule group target is inconsistent'
      WHEN NOT json_valid(r.condition_json) OR NOT json_valid(r.target_condition_json) OR NOT json_valid(r.action_json) THEN 'Stored rule condition or action is not valid JSON'
      ELSE 'Rule creator’s current write grant or endpoint scope is unavailable; review before reuse' END
FROM card_relations r LEFT JOIN cards s ON s.id=r.source_id LEFT JOIN cards t ON t.id=r.target_id
 LEFT JOIN relation_groups g ON g.id=r.group_id LEFT JOIN agents a ON a.id=r.creator LEFT JOIN oauth_grants o ON o.id=a.id
WHERE s.id IS NULL OR t.id IS NULL OR r.source_id=r.target_id OR (r.group_id IS NOT NULL AND (g.id IS NULL OR g.target_id<>r.target_id))
 OR NOT json_valid(r.condition_json) OR NOT json_valid(r.target_condition_json) OR NOT json_valid(r.action_json)
 OR (r.enabled=1 AND r.creator IS NOT NULL AND (a.id IS NULL OR a.revoked<>0 OR NOT COALESCE(o.scope=?,a.can_write)
 OR NOT EXISTS(SELECT 1 FROM tags t1 JOIN agent_tags at ON at.tag=t1.tag WHERE t1.card_id=r.source_id AND at.agent_id=r.creator)
 OR NOT EXISTS(SELECT 1 FROM tags t2 JOIN agent_tags at ON at.tag=t2.tag WHERE t2.card_id=r.target_id AND at.agent_id=r.creator)))
UNION ALL SELECT 'Prerequisite group',g.id,g.target_id,COALESCE(c.title,''),'Target '||g.target_id,'Existing target, valid action JSON, and at least one enabled member if active','Missing target, invalid action JSON or active group without members'
 FROM relation_groups g LEFT JOIN cards c ON c.id=g.target_id WHERE c.id IS NULL OR NOT json_valid(g.action_json) OR (g.active=1 AND NOT EXISTS(SELECT 1 FROM card_relations r WHERE r.group_id=g.id AND r.enabled=1))
ORDER BY 1,2 LIMIT ?`

func expectedIntegrityMigrations() ([]int64, error) {
	m, e := wallDB.Migrations()
	if e != nil {
		return nil, e
	}
	names, e := fs.Glob(m, "*.sql")
	if e != nil {
		return nil, e
	}
	out := []int64{0, gooseBaselineVersion}
	// Migration names are zero-padded and fs.Glob is lexical, matching
	// Goose's numeric order. Deliberate gaps (36) are valid.
	for _, name := range names {
		prefix, _, ok := strings.Cut(name, "_")
		v, e := strconv.ParseInt(prefix, 10, 64)
		if !ok || e != nil || v <= out[len(out)-1] {
			return nil, ErrInvalid
		}
		out = append(out, v)
	}
	return out, nil
}
func (r *IntegrityReport) migrationAudit(ctx context.Context, tx *sql.Tx) {
	var marker int
	if e := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&marker); e != nil {
		r.failed("database", "Schema marker")
		return
	}
	if marker != gooseBaselineVersion {
		r.add(IntegrityFinding{Category: "database", Record: "Schema marker", ID: "PRAGMA user_version", Actual: strconv.Itoa(marker), Expected: strconv.Itoa(gooseBaselineVersion), Issue: "Legacy adoption marker does not match this binary"})
	}
	expected, e := expectedIntegrityMigrations()
	if e != nil {
		r.failed("database", "Supported migrations")
		return
	}
	rows, e := tx.QueryContext(ctx, "SELECT version_id,is_applied FROM goose_db_version ORDER BY id LIMIT ?", len(expected)+1)
	if e != nil {
		r.failed("database", "Goose history")
		return
	}
	defer rows.Close()
	var actual []string
	valid := true
	for rows.Next() {
		var v int64
		var applied bool
		if e = rows.Scan(&v, &applied); e != nil {
			r.failed("database", "Goose history")
			return
		}
		if len(actual) >= len(expected) || v != expected[len(actual)] || !applied {
			valid = false
		}
		actual = append(actual, fmt.Sprintf("%d(applied=%t)", v, applied))
	}
	if rows.Err() != nil {
		r.failed("database", "Goose history")
		return
	}
	if !valid || len(actual) != len(expected) {
		r.add(IntegrityFinding{Category: "database", Record: "Migration history", ID: "goose_db_version", Actual: strings.Join(actual, ", "), Expected: fmt.Sprint(expected) + " (all applied in order)", Issue: "Migration history is missing, out of order, unapplied or unknown"})
	}
}
func (r *IntegrityReport) sqliteAudit(ctx context.Context, tx *sql.Tx) {
	// Quick check avoids index-content verification; FK check reports
	// table, rowid and parent only. Never include invariant SQL or secret data.
	rows, e := tx.QueryContext(ctx, "PRAGMA quick_check(10)")
	if e != nil {
		r.failed("database", "SQLite quick_check")
	} else {
		for rows.Next() {
			var msg string
			if e = rows.Scan(&msg); e != nil {
				r.failed("database", "SQLite quick_check")
				break
			}
			if msg != "ok" {
				r.add(IntegrityFinding{Category: "database", Record: "SQLite quick check", ID: "quick_check", Actual: msg, Expected: "ok", Issue: "SQLite reported structural or constraint inconsistency"})
			}
		}
		if rows.Err() != nil {
			r.failed("database", "SQLite quick_check")
		}
		rows.Close()
	}
	rows, e = tx.QueryContext(ctx, "SELECT \"table\",rowid,parent,fkid FROM pragma_foreign_key_check LIMIT ?", integrityLimit+1)
	if e != nil {
		r.failed("database", "Foreign key check")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var table, parent string
		var rowid sql.NullInt64
		var fk int
		if e = rows.Scan(&table, &rowid, &parent, &fk); e != nil {
			r.failed("database", "Foreign key check")
			return
		}
		id := table
		if rowid.Valid {
			id += fmt.Sprintf(" rowid %d", rowid.Int64)
		}
		r.add(IntegrityFinding{Category: "database", Record: "Foreign key check", ID: id, Actual: fmt.Sprintf("Missing parent %s (FK %d)", parent, fk), Expected: "Existing referenced row", Issue: "SQLite foreign key check failed"})
	}
	if rows.Err() != nil {
		r.failed("database", "Foreign key check")
	}
}

func (a *App) integrityPage(w http.ResponseWriter, r *http.Request, s Session) {
	category := r.URL.Query().Get("category")
	title := "Integrity & diagnostics"
	if r.URL.Path == settingsSchedulesPath {
		category = "schedules"
		title = "Schedule integrity"
	} else if category == "" {
		category = "all"
	}
	report, e := a.store.IntegrityAudit(r.Context(), owner, category)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.draw(w, r, pageData{Title: title, View: "integrity-audit", CSRF: s.CSRF, Integrity: &report})
}
