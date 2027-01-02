package wall

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"mime/multipart"
	_ "modernc.org/sqlite"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/arran4/wall/internal/db/sqlc"
)

//go:embed schema.sql
var schema string

//go:embed schema-v2.sql
var schemaV2 string

//go:embed schema-v3.sql
var schemaV3 string

//go:embed schema-v4.sql
var schemaV4 string

//go:embed schema-v5.sql
var schemaV5 string

//go:embed schema-v6.sql
var schemaV6 string

//go:embed schema-v7.sql
var schemaV7 string

//go:embed schema-v8.sql
var schemaV8 string

//go:embed schema-v9.sql
var schemaV9 string

//go:embed schema-v10.sql
var schemaV10 string

//go:embed schema-v11.sql
var schemaV11 string

//go:embed schema-v12.sql
var schemaV12 string

//go:embed schema-v13.sql
var schemaV13 string

//go:embed schema-card-assignments.sql
var schemaCardAssignments string

//go:embed schema-v14.sql
var schemaV14 string

//go:embed schema-v17.sql
var schemaCommentKind string
var ErrNotFound = errors.New("card or attachment not found")
var ErrInvalid = errors.New("invalid request")
var ErrScope = errors.New("outside allowed scope")
var ErrConflict = errors.New("conflict")

type Principal struct {
	ID, Name string
	Owner    bool
}

var owner = Principal{"owner", "Owner", true}

type Store struct {
	outboundMu   sync.Mutex
	maxPostBytes atomic.Int64
	disk         *diskGate
	diskPath     string
	db           *sql.DB
	queries      *sqlc.Queries
	mu           sync.Mutex
	now          func() time.Time
}

func OpenStore(db *sql.DB, clocks ...func() time.Time) (*Store, error) {
	db.SetMaxOpenConns(1)
	s := &Store{db: db, queries: sqlc.New(db), now: time.Now, disk: newDiskGate()}
	if len(clocks) > 0 {
		s.now = clocks[0]
	}
	if err := migrateStore(db); err != nil {
		return nil, err
	}
	var seq int
	var dbName string
	if err := db.QueryRow("PRAGMA database_list").Scan(&seq, &dbName, &s.diskPath); err != nil {
		return nil, err
	}
	if err := s.pruneStages(); err != nil {
		return nil, err
	}
	return s, nil
}
func (s *Store) Close() error { return s.db.Close() }
func (s *Store) stamp() int64 { return s.now().UnixMilli() }
func randomID(n int) (string, error) {
	b := make([]byte, n)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return hex.EncodeToString(b), nil
}
func hash(v string) string { h := sha256.Sum256([]byte(v)); return hex.EncodeToString(h[:]) }

type Card struct {
	Description           string          `json:"description,omitempty"`
	ReferenceRevision     int64           `json:"reference_revision"`
	NextActor             string          `json:"next_actor"`
	StatusReason          string          `json:"status_reason,omitempty"`
	WaitingKind           string          `json:"waiting_kind,omitempty"`
	RoutingIssue          string          `json:"routing_issue,omitempty"`
	ID                    string          `json:"id"`
	Title                 string          `json:"title"`
	Status                string          `json:"status"`
	Link                  string          `json:"link,omitempty"`
	Namespace             string          `json:"namespace,omitempty"`
	ExternalID            string          `json:"external_id,omitempty"`
	Created               int64           `json:"created_ms"`
	Updated               int64           `json:"updated_ms"`
	Revision              int64           `json:"revision"`
	Schedule              *ScheduledCard  `json:"schedule,omitempty"`
	DeferUntil            int64           `json:"defer_until_ms"`
	Tags                  []string        `json:"tags"`
	Labels                []string        `json:"labels"`
	Unread                bool            `json:"unread"`
	ReadRecorded          bool            `json:"-"`
	ReadState             string          `json:"read_state,omitempty"`
	ReadStateSince        *int64          `json:"read_state_since_ms,omitempty"`
	FirstRecordedOpen     *int64          `json:"first_recorded_open_ms,omitempty"`
	StatusChanged         *int64          `json:"status_changed_ms,omitempty"`
	URL                   string          `json:"url"`
	ActionCount           int             `json:"action_count,omitempty"`
	SkippedActions        int             `json:"skipped_actions,omitempty"`
	OpenActions           int             `json:"open_actions,omitempty"`
	OpenLegacyComments    int             `json:"open_legacy_comments,omitempty"`
	Assignment            *CardAssignment `json:"assignment,omitempty"`
	Activity              *CardActivity   `json:"activity,omitempty"`
	PreferredAgent        string          `json:"-"`
	ClaimPending          bool            `json:"claim_pending,omitempty"`
	CanClaim              bool            `json:"can_claim,omitempty"`
	OwnerAttention        bool            `json:"owner_attention,omitempty"`
	OwnerAttentionPostURL string          `json:"-"`
	Disposition           cardDisposition `json:"-"`
}
type Post struct {
	BodyRevision            int64           `json:"-"`
	EditedAt                int64           `json:"edited_ms,omitempty"`
	AgentSeenAt             int64           `json:"-"`
	OwnerEditable           bool            `json:"-"`
	OwnAuthored             bool            `json:"-"`
	MetadataEvents          []MetadataEvent `json:"metadata_events,omitempty"`
	AcknowledgedThroughPost *int64          `json:"acknowledged_through_post,omitempty"`
	IntendedActor           string          `json:"intended_actor,omitempty"`
	OwnerAttention          bool            `json:"owner_attention,omitempty"`
	ViaCLI                  bool            `json:"via_cli,omitempty"`
	AgentCLIGrantID         string          `json:"agent_cli_grant_id,omitempty"`
	JobUploadID             string          `json:"job_upload_id,omitempty"`
	ScriptJobID             string          `json:"script_job_id,omitempty"`
	AttentionPending        bool            `json:"-"`
	Labels                  []string        `json:"labels,omitempty"`
	SupersededPostIDs       []int64         `json:"superseded_post_ids,omitempty"` // Append receipt, not a mutable projection.
	CardRevision            int64           `json:"card_revision,omitempty"`
	ScheduleTimerID         string          `json:"schedule_timer_id,omitempty"`
	CardStatus              string          `json:"card_status,omitempty"`
	NextActor               string          `json:"next_actor,omitempty"`
	CardURL                 string          `json:"card_url,omitempty"`
	PostURL                 string          `json:"post_url,omitempty"`

	ID                    int64           `json:"id"`
	Actor                 string          `json:"actor"`
	Author                string          `json:"author"`
	Body                  string          `json:"body"`
	Private               bool            `json:"agent_note"`
	Created               int64           `json:"created_ms"`
	Done                  bool            `json:"done"`
	Kind                  string          `json:"kind,omitempty"`
	SourceRefs            []string        `json:"source_refs,omitempty"`
	ResolvedAt            int64           `json:"resolved_ms,omitempty"`
	ResolvedBy            string          `json:"resolved_by,omitempty"`
	ResolvedAuthor        string          `json:"resolved_author,omitempty"`
	ResolvedEvidence      string          `json:"resolved_evidence,omitempty"`
	ResolutionOutcome     string          `json:"resolution_outcome,omitempty"`
	FollowUpPostID        int64           `json:"follow_up_post_id,omitempty"`
	FollowUpPostURL       string          `json:"follow_up_post_url,omitempty"`
	DisplayAuthor         string          `json:"display_author,omitempty"`
	ResolvedDisplayAuthor string          `json:"resolved_display_author,omitempty"`
	Presented             bool            `json:"-"`
	Folded                bool            `json:"-"`
	HistoryFold           bool            `json:"-"`
	Images                []ImageRef      `json:"images"`
	Attachments           []AttachmentRef `json:"attachments,omitempty"`
}
type ImageRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	MIME string `json:"mime"`
	URL  string `json:"url"`
}
type Thread struct {
	WaitingEvidence []queueBlocker      `json:"waiting_evidence,omitempty"`
	ExposureChanged bool                `json:"-"`
	MetadataHistory MetadataHistory     `json:"metadata_history"`
	Prerequisites   []PrerequisiteGroup `json:"prerequisites"`
	Reference       CardReference       `json:"reference"`
	ReadThrough     int64               `json:"-"`
	OtherPostCount  int64               `json:"-"`
	Links           []CardLink          `json:"links"`
	Card            Card                `json:"card"`
	Posts           []Post              `json:"posts"`
	NextAfter       int64               `json:"next_after,omitempty"`
	Parent          *ForkLink           `json:"parent,omitempty"`
	Children        []ForkLink          `json:"children"`
	AttentionPosts  []int64             `json:"-"`
}
type Filter struct {
	Status        string `json:"status,omitempty"`
	Search        string `json:"search,omitempty"`
	Tag           string `json:"tag,omitempty"`
	Label         string `json:"label,omitempty"`
	TagQuery      string `json:"tag_query,omitempty"`
	LabelQuery    string `json:"label_query,omitempty"`
	LinkQuery     string `json:"link_query,omitempty"`
	Namespace     string `json:"namespace,omitempty"`
	ExternalID    string `json:"external_id,omitempty"`
	Deferred      bool   `json:"deferred,omitempty"`
	Unread        bool   `json:"unread,omitempty"`
	Assigned      bool   `json:"assigned,omitempty"`
	TriagePending bool   `json:"triage_pending,omitempty"`
	Since         int64  `json:"updated_since_ms,omitempty"`
	Limit         int    `json:"limit,omitempty"`
	Offset        int    `json:"offset,omitempty"`
}
type Page struct {
	ReadThrough map[string]int64 `json:"-"`
	Cards       []Card           `json:"cards"`
	NextOffset  *int             `json:"next_offset,omitempty"`
}
type Put struct {
	browserCaptureStages    []stageStatus
	browserCapturePrincipal Principal
	EventID                 string                   `json:"event_id,omitempty"`
	Prerequisites           *PrerequisiteDeclaration `json:"prerequisites,omitempty"`
	StatusReason            string                   `json:"status_reason,omitempty" jsonschema:"Reason required for new hold; blocked requires a reason or an active unsatisfied release prerequisite."`
	WaitingKind             *string                  `json:"waiting_kind,omitempty" jsonschema:"Optional explicit blocked classification: external_reply, access_or_capability, agent_unavailable, manual_other, or unknown to clear. Requires status blocked and nonempty status_reason. Omission preserves current classification."`
	NextActor               string                   `json:"-"`
	Title                   string                   `json:"title"`
	Status                  string                   `json:"status,omitempty"`
	Link                    string                   `json:"link,omitempty"`
	Namespace               string                   `json:"namespace,omitempty"`
	ExternalID              string                   `json:"external_id,omitempty"`
	Tags                    []string                 `json:"tags,omitempty"`
	Labels                  []string                 `json:"labels,omitempty"`
	DeferUntil              int64                    `json:"defer_until_ms,omitempty"`
}
type Update struct {
	Prerequisites    *PrerequisiteDeclaration `json:"prerequisites,omitempty"`
	StatusReason     string                   `json:"status_reason,omitempty" jsonschema:"Reason required for new hold; blocked requires a reason or an active unsatisfied release prerequisite."`
	NextActor        *string                  `json:"next_actor,omitempty" jsonschema:"Route to owner (human account owner, not creator), assigned_agent or none. Requires current expected_revision and stable event_id for agent updates."`
	ExpectedRevision *int64                   `json:"expected_revision,omitempty" jsonschema:"Current card revision from wall_get_card; required when next_actor or event_id is set."`
	EventID          string                   `json:"event_id,omitempty" jsonschema:"Stable caller-generated event ID; required with next_actor for agent updates. Reuse exact payload and ID when retrying."`
	ID               string                   `json:"id"`
	Title            *string                  `json:"title,omitempty"`
	Status           *string                  `json:"status,omitempty"`
	Link             *string                  `json:"link,omitempty"`
	Tags             *[]string                `json:"tags,omitempty"`
	Labels           *[]string                `json:"labels,omitempty"`
	DeferUntil       *int64                   `json:"defer_until_ms,omitempty"`
	WaitingKind      *string                  `json:"waiting_kind,omitempty" jsonschema:"Optional explicit blocked classification: external_reply, access_or_capability, agent_unavailable, manual_other, or unknown to clear. Requires status blocked and nonempty status_reason. Omission preserves current classification."`
}
type ImageInput struct {
	Name string
	Data []byte
}

var tagRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:/@+\-]{0,95}$`)

func tagsValid(ts []string) ([]string, error) {
	if len(ts) > 40 {
		return nil, ErrInvalid
	}
	seen := map[string]bool{}
	out := []string{}
	for _, t := range ts {
		t = strings.TrimSpace(t)
		if !tagRE.MatchString(t) || strings.HasPrefix(t, "defer:") {
			return nil, ErrInvalid
		}
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out, nil
}
func contains(ts []string, t string) bool {
	for _, v := range ts {
		if v == t {
			return true
		}
	}
	return false
}
func linkValid(v string) bool {
	if v == "" {
		return true
	}
	u, e := url.Parse(v)
	return e == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil && len(v) <= 2048
}
func scope(p Principal) (string, []any) {
	if p.Owner {
		return "1=1", nil
	}
	return "EXISTS(SELECT 1 FROM tags t JOIN agent_tags a ON a.tag=t.tag JOIN agents g ON g.id=a.agent_id WHERE t.card_id=c.id AND a.agent_id=? AND g.revoked=0)", []any{p.ID}
}
func (s *Store) grants(p Principal) ([]string, error) {
	return grants(s.db, p)
}
func grants(q cardQueryer, p Principal) ([]string, error) {
	rows, e := q.Query("SELECT t.tag FROM agent_tags t JOIN agents a ON a.id=t.agent_id WHERE a.id=? AND a.revoked=0 ORDER BY tag", p.ID)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var t string
		if e = rows.Scan(&t); e != nil {
			return nil, e
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

const cols = "c.id,c.title,c.status,COALESCE((SELECT l.url FROM card_links l WHERE l.card_id=c.id AND l.relationship='primary'),''),c.namespace,c.external_id,c.created,c.updated," + timedDueColumn + ",c.revision,c.next_actor,COALESCE((SELECT description FROM card_reference_revisions n WHERE n.card_id=c.id ORDER BY revision DESC LIMIT 1),''),COALESCE((SELECT MAX(revision) FROM card_reference_revisions n WHERE n.card_id=c.id),0)"

type scanner interface{ Scan(...any) error }

func scanCard(r scanner) (Card, error) {
	var c Card
	e := r.Scan(&c.ID, &c.Title, &c.Status, &c.Link, &c.Namespace, &c.ExternalID, &c.Created, &c.Updated, &c.DeferUntil, &c.Revision, &c.NextActor, &c.Description, &c.ReferenceRevision)
	return c, e
}
func (s *Store) get(p Principal, id string) (Card, error) {
	return getCard(s.db, p, id)
}
func getCard(db cardQueryer, p Principal, id string) (Card, error) {
	q, a := scope(p)
	a = append([]any{id}, a...)
	c, e := scanCard(db.QueryRow("SELECT "+cols+" FROM cards c WHERE c.id=? AND "+q, a...))
	if errors.Is(e, sql.ErrNoRows) {
		e = ErrNotFound
	}
	return c, e
}

type cardQueryer interface {
	sqlc.DBTX
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
}

func (s *Store) enrich(p Principal, c *Card) error {
	if e := enrichCard(s.db, p, c); e != nil {
		return e
	}
	return enrichActivity(s.db, p, c, s.stamp())
}

func enrichCard(q cardQueryer, p Principal, c *Card) error {
	rows, e := q.Query("SELECT tag FROM tags WHERE card_id=? ORDER BY tag", c.ID)
	if e != nil {
		return e
	}
	c.Tags = []string{}
	for rows.Next() {
		var t string
		if e = rows.Scan(&t); e != nil {
			rows.Close()
			return e
		}
		c.Tags = append(c.Tags, t)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	rows, e = q.Query("SELECT label FROM card_labels WHERE card_id=? ORDER BY label", c.ID)
	if e != nil {
		return e
	}
	c.Labels = []string{}
	for rows.Next() {
		var l string
		if e = rows.Scan(&l); e != nil {
			rows.Close()
			return e
		}
		c.Labels = append(c.Labels, l)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	c.URL = "/cards/" + c.ID
	if c.Schedule, e = currentSchedule(q, c.ID); e != nil {
		return e
	}
	c.DeferUntil = 0
	if c.Schedule != nil {
		c.DeferUntil = c.Schedule.DueMS
	}
	if e = q.QueryRow("SELECT COALESCE((SELECT reason FROM card_status_history WHERE card_id=? ORDER BY revision DESC LIMIT 1),''),(SELECT created FROM card_status_history WHERE card_id=? AND to_status=? AND from_status<>to_status ORDER BY revision DESC LIMIT 1),COALESCE((SELECT CASE WHEN to_status='blocked' THEN waiting_kind END FROM card_status_history WHERE card_id=? ORDER BY revision DESC LIMIT 1),'')", c.ID, c.ID, c.Status, c.ID).Scan(&c.StatusReason, &c.StatusChanged, &c.WaitingKind); e != nil {
		return e
	}
	if c.Status != "blocked" {
		c.WaitingKind = ""
	} else if c.WaitingKind == "" {
		c.WaitingKind = WaitingUnknown
	}
	if c.ActionCount, c.OpenActions, c.OpenLegacyComments, c.SkippedActions, e = countComments(q, c.ID); e != nil {
		return e
	}
	if e = enrichAssignment(q, p, c); e != nil {
		return e
	}
	c.RoutingIssue = ""
	// Scope of the diagnostic is owner or visible own assignment. A visible
	// shared card is never authority to reveal another assignment's eligibility.
	if c.NextActor == NextAssignedAgent && (p.Owner || c.Assignment != nil && c.Assignment.AgentID == p.ID) {
		_, eligible, err := actionAssignee(q, c.ID)
		if err != nil {
			return err
		}
		if !eligible {
			c.RoutingIssue = "assigned_agent_not_eligible"
		}
	}

	if e = enrichAgentPreference(q, p, c); e != nil {
		return e
	}
	if e = enrichClaimOffer(q, p, c); e != nil {
		return e
	}
	if e := enrichReadState(q, p, c); e != nil {
		return e
	}
	return enrichCardDisposition(q, p, c)
}
func (s *Store) List(p Principal, f Filter) (Page, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listLocked(p, f)
}
func (s *Store) listLocked(p Principal, f Filter) (Page, error) {
	out := Page{Cards: []Card{}}
	if f.Status == "" {
		f.Status = "inbox"
	}
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 100 || f.Offset < 0 || f.Offset > 100000 || len(f.Search) > maxCardSearch {
		return out, ErrInvalid
	}
	q, a := scope(p)
	where := []string{q}
	add := func(q string, v ...any) { where = append(where, q); a = append(a, v...) }
	if f.Deferred {
		if f.Status != "inbox" && f.Status != "all" && f.Status != "hold" {
			return out, ErrInvalid
		}
		f.Status = "hold"
	}
	f.Status = canonicalStatus(f.Status)
	if f.Status != "all" {
		if !statusValid(f.Status) {
			return out, ErrInvalid
		}
		add("c.status=?", f.Status)
	}
	if f.Assigned || f.TriagePending {
		query, args := cardAssignmentPredicate(p, f.TriagePending)
		add(query, args...)
	}
	if f.Label != "" {
		add("EXISTS(SELECT 1 FROM card_labels WHERE card_id=c.id AND label=?)", f.Label)
	}
	if f.Tag != "" {
		add("EXISTS(SELECT 1 FROM tags WHERE card_id=c.id AND tag=?)", f.Tag)
	}
	if query, args, e := compileTagQuery(f.TagQuery, false); e != nil {
		return out, e
	} else if query != "" {
		add(query, args...)
	}
	if query, args, e := compileTagQuery(f.LabelQuery, true); e != nil {
		return out, e
	} else if query != "" {
		add(query, args...)
	}
	if f.Namespace != "" {
		canonical, _, e := resolveNamespace(s.db, f.Namespace)
		if e != nil {
			return out, e
		}
		add("c.namespace=?", canonical)
	}
	if f.ExternalID != "" {
		add("c.external_id=?", f.ExternalID)
	}
	if f.Since > 0 {
		add("c.updated>=?", f.Since)
	}
	if query, args, e := compileLinkQuery(f.LinkQuery); e != nil {
		return out, e
	} else if query != "" {
		add(query, args...)
	}
	query, args, order, e := compileCardSearchOrder(p, f.Search, s.stamp())
	if e != nil {
		return out, e
	} else if query != "" {
		add(query, args...)
	}
	if f.Unread {
		query, args := cardUnreadPredicate(p)
		add(query, args...)
	}
	a = append(a, f.Limit+1, f.Offset)
	rows, e := s.db.Query("SELECT "+cols+" FROM cards c WHERE "+strings.Join(where, " AND ")+" ORDER BY "+order.sql()+" LIMIT ? OFFSET ?", a...)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		c, e := scanCard(rows)
		if e != nil {
			rows.Close()
			return out, e
		}
		out.Cards = append(out.Cards, c)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(out.Cards) > f.Limit {
		out.Cards = out.Cards[:f.Limit]
		v := f.Offset + f.Limit
		out.NextOffset = &v
	}
	for i := range out.Cards {
		if e = s.enrich(p, &out.Cards[i]); e != nil {
			return out, e
		}
		if p.Owner {
			// This read watermark belongs to the list snapshot, not the durable
			// Card representation or idempotent mutation result.
			var through int64
			if e = s.db.QueryRow("SELECT COALESCE(MAX(id),0) FROM posts WHERE card_id=?", out.Cards[i].ID).Scan(&through); e != nil {
				return out, e
			}
			if out.ReadThrough == nil {
				out.ReadThrough = map[string]int64{}
			}
			out.ReadThrough[out.Cards[i].ID] = through
		}
	}
	return out, nil
}
func (s *Store) Get(p Principal, id string, after int64, limit int, metadataBefore ...int64) (Thread, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out Thread
	c, e := s.get(p, id)
	if e != nil {
		return out, e
	}
	if e = s.enrich(p, &c); e != nil {
		return out, e
	}
	out.Card = c
	out.WaitingEvidence, e = s.waitingEvidence(s.db, c, c, workflowStatusAuthority{Actor: p}, false)
	if e != nil {
		return out, e
	}
	// Browser title notifications use the whole card, not the paginated
	// thread or the read cursor. Posts are append-only. Exclude the viewer's
	// own actor (including owner CLI), and use the exact visibility predicate.
	if p.Owner {
		if e = s.db.QueryRow("SELECT COUNT(*) FROM posts WHERE card_id=? AND actor<>? AND (? OR private=0 OR actor=?)", id, p.ID, p.Owner, p.ID).Scan(&out.OtherPostCount); e != nil {
			return out, e
		}
	}
	var before int64
	if len(metadataBefore) > 0 {
		before = metadataBefore[0]
	}
	out.MetadataHistory, e = s.metadataHistory(p, id, 0, before)
	if e != nil {
		return out, e
	}
	out.Prerequisites, e = prerequisiteGroups(s.db, p, id)
	if e != nil {
		return out, e
	}
	out.Reference, e = latestCardReference(s.queries, id)
	if e != nil {
		return out, e
	}
	if out.Reference.Revision != 0 {
		out.Reference.DisplayAuthor, e = canonicalAgentLabel(s.db, out.Reference.Actor, out.Reference.Author)
		if e != nil {
			return out, e
		}
	}
	out.Links, e = s.cardLinks(id)
	if e != nil {
		return out, e
	}

	out.Parent, out.Children, e = s.forkLinks(p, id)
	if e != nil {
		return out, e
	}
	out.Posts = []Post{}
	if limit <= 0 {
		limit = 100
	}
	if limit > 200 || after < 0 {
		return out, ErrInvalid
	}
	out.Posts, out.NextAfter, out.ExposureChanged, e = s.scanExposedPosts(p, id, limit, "SELECT "+visiblePostColumns+" FROM posts WHERE card_id=? AND id>? AND (? OR private=0 OR actor=?) ORDER BY id LIMIT ?", id, after, p.Owner, p.ID, limit+1)
	if e != nil {
		return out, e
	}
	if e = s.decorateVisiblePosts(foldScope{principal: p, cardID: id}, out.Posts); e != nil {
		return out, e
	}
	for _, post := range out.Posts {
		out.ReadThrough = post.ID
		if post.AttentionPending {
			out.AttentionPosts = append(out.AttentionPosts, post.ID)
		}
	}
	return out, nil
}

const visiblePostColumns = "id,actor,author,body,private,created,EXISTS(SELECT 1 FROM post_done d WHERE d.post_id=posts.id),kind,summary_refs,COALESCE(intended_actor,''),owner_attention,owner_attention_ack,COALESCE((SELECT resolved_ms FROM post_done WHERE post_id=posts.id),0),COALESCE((SELECT resolved_by FROM post_done WHERE post_id=posts.id),''),COALESCE((SELECT resolved_author FROM post_done WHERE post_id=posts.id),''),COALESCE((SELECT evidence FROM post_done WHERE post_id=posts.id),''),COALESCE((SELECT outcome FROM post_done WHERE post_id=posts.id),''),COALESCE((SELECT follow_up_post_id FROM post_done WHERE post_id=posts.id),0)"

func scanVisiblePosts(rows *sql.Rows, principal Principal, limit int) ([]Post, int64, error) {
	defer rows.Close()
	posts := []Post{}
	pageBytes := 0
	var cursor int64
	for rows.Next() {
		var v Post
		var refs string
		var attentionAck bool
		if e := rows.Scan(&v.ID, &v.Actor, &v.Author, &v.Body, &v.Private, &v.Created, &v.Done, &v.Kind, &refs, &v.IntendedActor, &v.OwnerAttention, &attentionAck, &v.ResolvedAt, &v.ResolvedBy, &v.ResolvedAuthor, &v.ResolvedEvidence, &v.ResolutionOutcome, &v.FollowUpPostID); e != nil {
			return nil, 0, e
		}
		if len(posts) >= limit || (len(posts) > 0 && pageBytes+len(v.Body) > maxPostPageBytes) {
			cursor = posts[len(posts)-1].ID
			break
		}
		pageBytes += len(v.Body)
		v.AttentionPending = principal.Owner && v.OwnerAttention && !attentionAck
		var e error
		v.SourceRefs, e = parseSummaryRefs(refs)
		if e != nil {
			return nil, 0, e
		}
		v.Images = []ImageRef{}
		posts = append(posts, v)
	}
	return posts, cursor, rows.Err()
}

func (s *Store) decorateVisiblePosts(scope foldScope, posts []Post) error {
	if e := s.projectPostFolds(scope, posts); e != nil {
		return e
	}
	for i := range posts {
		post := &posts[i]
		history, e := s.metadataHistory(scope.principal, scope.cardID, post.ID, 0)
		if e != nil {
			return e
		}
		if len(history.Events) > 0 {
			post.MetadataEvents = history.Events
		}
		post.Labels, e = s.queries.ListPostLabels(context.Background(), post.ID)
		if e != nil {
			return e
		}
		if len(post.Labels) == 0 {
			post.Labels = nil
		}
		if post.Actor == "owner" {
			if e = s.db.QueryRow("SELECT COALESCE((SELECT body_revision FROM owner_comment_edits WHERE post_id=?),0),COALESCE((SELECT edited_ms FROM owner_comment_edits WHERE post_id=?),0),COALESCE((SELECT agent_seen_ms FROM owner_comment_edits WHERE post_id=?),0)", post.ID, post.ID, post.ID).Scan(&post.BodyRevision, &post.EditedAt, &post.AgentSeenAt); e != nil {
				return e
			}
		}
		if post.FollowUpPostID != 0 {
			post.FollowUpPostURL = postURL(scope.cardID, post.FollowUpPostID)
		}
		if e = s.db.QueryRow("SELECT COALESCE((SELECT grant_id FROM agent_cli_posts WHERE post_id=?),'')", post.ID).Scan(&post.AgentCLIGrantID); e != nil {
			return e
		}
		if e = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM owner_cli_posts WHERE post_id=?)", post.ID).Scan(&post.ViaCLI); e != nil {
			return e
		}
		if e = s.db.QueryRow("SELECT COALESCE((SELECT id FROM job_upload_grants WHERE post_id=?),''),COALESCE((SELECT job_id FROM job_upload_grants WHERE post_id=?),'')", post.ID, post.ID).Scan(&post.JobUploadID, &post.ScriptJobID); e != nil {
			return e
		}
		// Browser owners are tenant-local principals: the installation routes
		// each account to its own Store. Compare the recorded actor to the
		// scoped viewer, never a display name or an agent access tag.
		// Delegated/CLI evidence keeps its own provenance instead of "You".
		post.OwnAuthored = scope.principal.Owner && post.Actor == scope.principal.ID &&
			!post.Private && post.Kind != CommentSummary && !post.ViaCLI &&
			post.AgentCLIGrantID == "" && post.JobUploadID == ""
		post.OwnerEditable = scope.principal.Owner && post.Actor == "owner" && !post.Private && post.Kind != "summary" && !post.ViaCLI && post.JobUploadID == "" && post.BodyRevision > 0 && post.AgentSeenAt == 0
		if post.DisplayAuthor, e = canonicalAgentLabel(s.db, post.Actor, post.Author); e != nil {
			return e
		}
		if post.ResolvedBy != "" {
			if post.ResolvedDisplayAuthor, e = canonicalAgentLabel(s.db, post.ResolvedBy, post.ResolvedAuthor); e != nil {
				return e
			}
		}
		images, e := s.queries.ListPostLegacyImages(context.Background(), sql.NullInt64{Int64: post.ID, Valid: true})
		if e != nil {
			return e
		}
		for _, row := range images {
			post.Images = append(post.Images, ImageRef{ID: row.ID, Name: row.Name, MIME: row.Mime, URL: "/images/" + row.ID})
		}
		post.Attachments, e = s.postAttachments(post.ID)
		if e != nil {
			return e
		}
	}
	return nil
}

func (s *Store) Put(p Principal, v Put) (Card, error) {
	return s.put(p, v, "", nil, PostMetadata{}, nil, false)
}
func (s *Store) put(p Principal, v Put, body string, assignment *CardAssignment, meta PostMetadata, files []*multipart.FileHeader, requireInitial bool) (Card, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return Card{}, e
	}
	defer tx.Rollback()
	out, e := s.putTx(tx, p, v, body, assignment, meta, files, requireInitial)
	if e != nil {
		return out, e
	}
	return out, tx.Commit()
}

func (s *Store) putTx(tx *sql.Tx, p Principal, v Put, body string, assignment *CardAssignment, meta PostMetadata, files []*multipart.FileHeader, requireInitial bool, batchReceipt ...bool) (Card, error) {
	var c Card
	if e := requireWrite(tx, p); e != nil {
		return c, e
	}
	// Resolve omission in the same write transaction as grant checks, so
	// revoked/renamed grants cannot turn an old preference into access.
	if !p.Owner && v.Namespace == "" && v.ExternalID != "" {
		allowed, e := grants(tx, p)
		if e != nil {
			return c, e
		}
		primary, e := agentPrimaryTag(tx, p, allowed)
		if e != nil {
			return c, e
		}
		if primary == "" {
			return c, fmt.Errorf("%w: multiple grants require a primary tag or explicit namespace", ErrInvalid)
		}
		v.Namespace = primary
		if len(v.Tags) == 0 {
			v.Tags = []string{primary}
		}
	}
	v.Title = strings.TrimSpace(v.Title)
	if len(v.Title) == 0 || len(v.Title) > 200 || !linkValid(v.Link) || v.DeferUntil < 0 || len(v.ExternalID) > 160 || len(v.Namespace) > 96 {
		return c, ErrInvalid
	}
	var declarationDigest string
	directDeclaration := v.Prerequisites != nil && !p.Owner && (len(batchReceipt) == 0 || !batchReceipt[0])
	if directDeclaration {
		if v.EventID == "" {
			return c, ErrInvalid
		}
		var e error
		declarationDigest, e = mutationDigest(v.EventID, struct {
			Put       Put
			Body      string
			Kind      string
			NextActor string
		}{v, body, meta.Kind, v.NextActor})
		if e != nil {
			return c, e
		}
	} else if v.EventID != "" {
		return c, ErrInvalid
	}
	if v.Prerequisites != nil && (v.Prerequisites.Operation != "create" || v.DeferUntil != 0 || v.Status != "" && v.Status != "inbox" || v.ExternalID == "") {
		return c, ErrInvalid
	}
	if v.Status == "" {
		v.Status = "inbox"
	}
	v.Status = canonicalStatus(v.Status)
	restoreStatus := ""
	if v.DeferUntil > 0 {
		if v.DeferUntil <= s.stamp() || terminalStatus(v.Status) || v.Status == "hold" || v.Status == "scheduled" {
			return c, ErrInvalid
		}
		restoreStatus = v.Status
		v.Status = "scheduled"
	} else if v.Status == "scheduled" {
		return c, ErrInvalid
	}
	if e := validateWaitingKind(v.Status, v.StatusReason, v.WaitingKind); e != nil {
		return c, e
	}
	if e := validateWorkflowStatus("", v.Status, v.StatusReason, workflowStatusAuthority{Actor: p, Source: "manual", OwnerAuthorized: p.Owner, ExplicitReopen: p.Owner}); e != nil {
		return c, e
	}
	ts, e := tagsValid(v.Tags)
	if e != nil {
		return c, e
	}
	labels, e := tagsValid(v.Labels)
	if e != nil {
		return c, e
	}
	namespace, namespaceTag, e := resolveNamespace(tx, v.Namespace)
	if e != nil {
		return c, e
	}
	if !p.Owner {
		allow, e := grants(tx, p)
		if e != nil {
			return c, e
		}
		if v.Namespace == "" || !contains(allow, namespaceTag) {
			return c, ErrScope
		}
		for _, t := range ts {
			if !contains(allow, t) {
				return c, ErrScope
			}
		}
	}
	if (v.ExternalID == "") != (v.Namespace == "") || v.Namespace != "" && !contains(ts, namespaceTag) {
		return c, ErrInvalid
	}
	if e = currentAccessTags(tx, ts); e != nil {
		return c, e
	}
	v.Namespace = namespace
	if v.ExternalID != "" {
		var id string
		e = tx.QueryRow("SELECT id FROM cards WHERE namespace=? AND external_id=?", v.Namespace, v.ExternalID).Scan(&id)
		if e == nil {
			if directDeclaration {
				var oldDigest, oldTarget string
				err := tx.QueryRow("SELECT rr.digest,r.target_id FROM relation_create_receipts rr JOIN card_relations r ON r.id=rr.rule_id WHERE rr.actor=? AND rr.event_id=?", p.ID, v.EventID).Scan(&oldDigest, &oldTarget)
				if errors.Is(err, sql.ErrNoRows) || err == nil && (oldDigest != declarationDigest || oldTarget != id) {
					return c, ErrConflict
				}
				if err != nil {
					return c, err
				}
				for _, src := range v.Prerequisites.All {
					if err = checkRelationGrant(tx, p, src.ID, id); err != nil {
						return c, err
					}
				}
			}
			if !requireInitial && (body != "" || assignment != nil || len(files) > 0) {
				return c, fmt.Errorf("%w: card with external ID already exists", ErrConflict)
			}
			c, e = getCard(tx, p, id)
			if e != nil {
				return c, ErrScope
			}
			e = enrichCard(tx, p, &c)
			return c, e
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return c, e
		}
	}
	if directDeclaration {
		var existing int
		if e = tx.QueryRow("SELECT count(*) FROM relation_create_receipts WHERE actor=? AND event_id=?", p.ID, v.EventID).Scan(&existing); e != nil {
			return c, e
		}
		if existing != 0 {
			return c, ErrConflict
		}
	}
	if v.NextActor != "" && !nextActorValid(v.NextActor) {
		return c, ErrInvalid
	}
	if requireInitial && terminalStatus(v.Status) {
		return c, fmt.Errorf("%w: create a discussion with an unresolved initial post; resolve completed actions separately", ErrInvalid)
	}
	id, e := randomID(16)
	if e != nil {
		return c, e
	}
	now := s.stamp()
	if v.NextActor != "" && !p.Owner {
		assignment, e = creationAssignment(tx, p, ts, v.Namespace)
		if e != nil {
			return c, e
		}
	}
	next := v.NextActor
	if next == "" {
		next = NextOwner
	}
	if terminalStatus(v.Status) {
		next = NextNone
	}
	if next == NextAssignedAgent && assignment == nil {
		return c, ErrConflict
	}
	if assignment != nil && p.Owner {
		copy := *assignment
		copy.Pending = true
		assignment = &copy
	}
	if e = validateAssignment(tx, assignment); e != nil {
		return c, e
	}
	waitStatus := v.Status
	if restoreStatus != "" {
		waitStatus = restoreStatus
	}
	if e = s.validateWaitingReason(tx, Card{}, Card{Status: waitStatus}, v.StatusReason, workflowStatusAuthority{Actor: p, Source: "manual", OwnerAuthorized: p.Owner}); e != nil {
		return c, e
	}
	if _, e = tx.Exec("INSERT INTO cards(id,title,status,namespace,external_id,created,updated,next_actor) VALUES(?,?,?,?,?,?,?,?)", id, v.Title, v.Status, v.Namespace, v.ExternalID, now, now, next); e != nil {
		return c, e
	}
	if restoreStatus != "" {
		if _, e = appendTimer(tx, p, id, v.DeferUntil, now, Condition{}, RelationAction{Status: restoreStatus, NextActor: next, StatusReason: v.StatusReason}); e != nil {
			return c, e
		}
	}
	if e = setPrimaryLink(tx, id, v.Link); e != nil {
		return c, e
	}
	for _, t := range ts {
		if _, e = tx.Exec("INSERT INTO tags VALUES(?,?)", id, t); e != nil {
			return c, e
		}
	}
	for _, l := range labels {
		if _, e = tx.Exec("INSERT INTO card_labels VALUES(?,?)", id, l); e != nil {
			return c, e
		}
	}
	if e = recordStatusTransition(tx, Card{}, Card{ID: id, Status: v.Status, Revision: 1}, v.StatusReason, workflowStatusAuthority{Actor: p, Source: "manual", OwnerAuthorized: p.Owner, ExplicitReopen: p.Owner, WaitingKind: v.WaitingKind}, now); e != nil {
		return c, e
	}
	if assignment != nil {
		if _, e = tx.Exec("INSERT INTO card_assignments(card_id,agent_id,tag,pending) VALUES(?,?,?,?)", id, assignment.AgentID, assignment.Tag, assignment.Pending); e != nil {
			return c, e
		}
	}
	if e = recordChange(tx, id, "card_created", 0, "", ""); e != nil {
		return c, e
	}
	var metadataPost int64
	if body != "" || len(files) > 0 || len(v.browserCaptureStages) > 0 {
		if e = s.validatePostText(body); e != nil {
			return c, e
		}
		meta, refs, done, e := normalizePostMetadata(p, false, "", meta)
		if e != nil {
			return c, e
		}
		if meta.Kind == CommentAction && !done && v.Status == "done" {
			return c, ErrOpenActions
		}
		intent := ""
		if meta.Kind == CommentAction && next != NextNone && v.NextActor != "" {
			intent = next
		}
		res, e := tx.Exec("INSERT INTO posts(card_id,actor,author,body,private,created,kind,summary_refs,intended_actor,owner_attention) VALUES(?,?,?,?,0,?,?,?,NULLIF(?,''),?)", id, p.ID, p.Name, body, now, meta.Kind, refs, intent, meta.OwnerAttention)
		if e != nil {
			return c, e
		}
		post, e := res.LastInsertId()
		if e != nil {
			return c, e
		}
		metadataPost = post
		if e = putPostLabels(s.queries.WithTx(tx), post, meta.Labels); e != nil {
			return c, e
		}
		if len(files) > 0 {
			buf := make([]byte, attachmentChunkBytes)
			for _, file := range files {
				if _, e = insertAttachment(tx, post, file, buf); e != nil {
					return c, e
				}
			}
		}
		for _, staged := range v.browserCaptureStages {
			if _, e = insertStagedAttachment(tx, v.browserCapturePrincipal, "", post, staged, s.stamp()); e != nil {
				return c, e
			}
		}
		if e = recordChange(tx, id, "post_appended", post, "", ""); e != nil {
			return c, e
		}
		if done {
			if _, e = writePostResolutionOutcome(tx, p, post, true, now, meta.ResolutionEvidence, initialResolutionOutcome(meta.Kind), 0); e != nil {
				return c, e
			}
			if e = recordChange(tx, id, "post_resolved", post, "", ""); e != nil {
				return c, e
			}
		}
		if meta.Kind == CommentAction {
			if e = s.applyCommentRouting(tx, p, id); e != nil {
				return c, e
			}
		}
	}
	if e = recordCardMetadata(tx, p, id, 1, metadataPost, now, "create", nil, ts, nil, labels); e != nil {
		return c, e
	}
	c, e = getCard(tx, p, id)
	if e == nil {
		e = enrichCard(tx, p, &c)
	}
	if e == nil && v.Prerequisites != nil {
		c, e = s.compilePrerequisites(tx, p, c, v.Prerequisites)
		if e == nil && directDeclaration {
			var ruleID int64
			if e = tx.QueryRow("SELECT r.id FROM card_relations r JOIN relation_groups g ON g.id=r.group_id WHERE r.target_id=? AND r.enabled=1 AND g.active=1 ORDER BY r.id LIMIT 1", c.ID).Scan(&ruleID); e != nil {
				return c, e
			}
			if _, e = tx.Exec("INSERT INTO relation_create_receipts(actor,event_id,digest,rule_id) VALUES(?,?,?,?)", p.ID, v.EventID, declarationDigest, ruleID); e != nil {
				return c, e
			}
		}
	}
	return c, e
}
func (s *Store) Update(p Principal, v Update) (Card, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return Card{}, e
	}
	defer tx.Rollback()
	out, e := s.updateTx(tx, p, v)
	if e != nil {
		return out, e
	}
	return out, tx.Commit()
}

func (s *Store) updateTx(tx *sql.Tx, p Principal, v Update, batchReceipt ...bool) (Card, error) {
	c, e := getCard(tx, p, v.ID)
	if e != nil {
		return c, e
	}
	if e := requireWrite(tx, p); e != nil {
		return c, e
	}
	if v.Prerequisites != nil && (v.ExpectedRevision == nil || (!p.Owner && v.EventID == "" && (len(batchReceipt) == 0 || !batchReceipt[0])) || v.Status != nil || v.NextActor != nil || v.DeferUntil != nil) {
		return c, ErrInvalid
	}
	if v.NextActor != nil {
		if v.ExpectedRevision == nil {
			return c, fmt.Errorf("%w: expected_revision is required with next_actor", ErrInvalid)
		}
		if !p.Owner && v.EventID == "" && (len(batchReceipt) == 0 || !batchReceipt[0]) {
			return c, fmt.Errorf("%w: event_id is required with next_actor; reuse a stable event ID for retries", ErrInvalid)
		}
		if !nextActorValid(*v.NextActor) {
			return c, fmt.Errorf("%w: next_actor must be owner, assigned_agent or none", ErrInvalid)
		}
	}
	if v.ExpectedRevision != nil && *v.ExpectedRevision < 1 {
		return c, fmt.Errorf("%w: expected_revision must be a positive card revision", ErrInvalid)
	}
	if v.EventID != "" && v.ExpectedRevision == nil {
		return c, fmt.Errorf("%w: expected_revision is required with event_id", ErrInvalid)
	}
	digest, e := mutationDigest(v.EventID, v)
	if e != nil {
		return c, e
	}
	var prior Card
	if found, err := lookupMutation(tx, p, c.ID, "update", v.EventID, digest, &prior); found || err != nil {
		return prior, err
	}
	if v.ExpectedRevision != nil && *v.ExpectedRevision != c.Revision {
		return c, fmt.Errorf("%w: card revision changed; refresh the card", ErrConflict)
	}
	if e = enrichCard(tx, p, &c); e != nil {
		return c, e
	}
	before := c
	if v.Title != nil {
		c.Title = strings.TrimSpace(*v.Title)
		if len(c.Title) == 0 || len(c.Title) > 200 {
			return c, ErrInvalid
		}
	}
	auth := workflowStatusAuthority{Actor: p, Source: "manual", OwnerAuthorized: p.Owner, ExplicitReopen: p.Owner || c.Status == "done", WaitingKind: v.WaitingKind}
	if v.WaitingKind != nil {
		if v.Status == nil || v.DeferUntil != nil {
			return c, fmt.Errorf("%w: waiting_kind requires an explicit blocked status and no scheduling update", ErrInvalid)
		}
		if e = validateWaitingKind(*v.Status, v.StatusReason, v.WaitingKind); e != nil {
			return c, e
		}
		if v.ExpectedRevision == nil || !p.Owner && v.EventID == "" && (len(batchReceipt) == 0 || !batchReceipt[0]) {
			return c, fmt.Errorf("%w: waiting_kind requires expected_revision and a stable event_id for agent updates", ErrInvalid)
		}
	}
	if v.Status != nil {
		status := canonicalStatus(*v.Status)
		if (ownerStatus(c.Status) || ownerStatus(status)) && c.Status != status && v.ExpectedRevision == nil {
			return c, ErrConflict
		}
		if e = validateWorkflowStatus(c.Status, status, v.StatusReason, auth); e != nil {
			return c, e
		}
		if status == "done" && c.OpenActions > 0 {
			return c, ErrOpenActions
		}
		if status == "done" && c.Status != "done" && c.SkippedActions > 0 {
			// A waiver closes an action without proving the discussion's
			// objective. Only an explicit owner decision can confirm that the
			// distinct overall objective was independently completed.
			if !p.Owner {
				return c, ErrScope
			}
			if v.ExpectedRevision == nil || strings.TrimSpace(v.StatusReason) == "" {
				return c, fmt.Errorf("%w: record verified overall completion with a reason and current revision", ErrInvalid)
			}
		}
		c.Status = status
	} else if v.StatusReason != "" {
		return c, ErrInvalid
	}
	if v.NextActor != nil {
		if c.Status == "blocked" && *v.NextActor == before.NextActor {
			e = validateTimerReturnActor(tx, p, before, *v.NextActor)
		} else {
			e = validateNextActor(tx, p, c, *v.NextActor)
		}
		if e != nil {
			return c, e
		}
		c.NextActor = *v.NextActor
	}
	if terminalStatus(c.Status) {
		if v.NextActor != nil && *v.NextActor != NextNone {
			return c, ErrInvalid
		}
		c.NextActor = NextNone
	} else if terminalStatus(before.Status) && v.NextActor == nil {
		c.NextActor = NextOwner
	}

	if v.Link != nil {
		if !linkValid(*v.Link) {
			return c, ErrInvalid
		}
		c.Link = *v.Link
	}
	if v.DeferUntil != nil {
		if *v.DeferUntil < 0 {
			return c, ErrInvalid
		}
		if *v.DeferUntil > 0 {
			if *v.DeferUntil <= s.stamp() || terminalStatus(c.Status) || c.Status == "hold" {
				return c, ErrInvalid
			}
			action := RelationAction{Status: c.Status, NextActor: c.NextActor, StatusReason: v.StatusReason}
			if before.Status == "blocked" && action.StatusReason == "" {
				action.StatusReason = before.StatusReason
			}
			if action.Status == "scheduled" && before.Status != "scheduled" {
				action.Status = before.Status
			}
			if before.Status == "blocked" && action.Status != "blocked" {
				return c, ErrConflict
			}
			var cond Condition
			if before.Status == "scheduled" {
				timer, err := pendingTimer(tx, c.ID)
				if err != nil {
					return c, ErrConflict
				}
				action, cond = timer.Action, timer.Condition
			}
			if before.Status != "blocked" && before.Status != "scheduled" && action.Status == "blocked" {
				prospective := c
				prospective.Status = "blocked"
				if e = s.validateWaitingReason(tx, before, prospective, action.StatusReason, auth); e != nil {
					return c, e
				}
			}
			if e = checkScheduleAuthority(p, action); e != nil {
				return c, e
			}
			if !p.Owner && (v.ExpectedRevision == nil || v.EventID == "" && (len(batchReceipt) == 0 || !batchReceipt[0])) {
				return c, ErrInvalid
			}
			if e = validateTimerReturnActor(tx, p, before, action.NextActor); e != nil {
				return c, e
			}
			if e = cancelPendingTimer(tx, c.ID, "rescheduled by legacy API", s.stamp()); e != nil {
				return c, e
			}
			if _, e = appendTimer(tx, p, c.ID, *v.DeferUntil, s.stamp(), cond, action); e != nil {
				return c, e
			}
			c.Status = "scheduled"
			c.DeferUntil = *v.DeferUntil
		} else {
			if before.Status == "scheduled" && c.Status == "scheduled" {
				return c, fmt.Errorf("%w: clearing a schedule requires an explicit target status", ErrInvalid)
			}
			c.DeferUntil = 0
		}
	}
	if c.Status == "scheduled" && before.Status != "scheduled" {
		if e = requirePendingTimer(tx, c.ID); e != nil {
			return c, e
		}
	}
	if before.Status == "scheduled" && c.Status != "scheduled" {
		if !p.Owner && (v.ExpectedRevision == nil || v.EventID == "" && (len(batchReceipt) == 0 || !batchReceipt[0])) {
			return c, ErrInvalid
		}
		if e = cancelPendingTimer(tx, c.ID, "status changed", s.stamp()); e != nil {
			return c, e
		}
		c.DeferUntil = 0
		c.Schedule = nil
	}
	var ts []string
	if v.Tags != nil {
		ts, e = tagsValid(*v.Tags)
		if e != nil {
			return c, e
		}

		_, namespaceTag, e := resolveNamespace(tx, c.Namespace)
		if e != nil {
			return c, e
		}
		if c.Namespace != "" && !contains(ts, namespaceTag) {
			return c, ErrInvalid
		}
		if !p.Owner {
			allow, e := grants(tx, p)
			if e != nil {
				return c, e
			}
			for _, t := range ts {
				if !contains(allow, t) && !contains(c.Tags, t) {
					return c, ErrScope
				}
			}
			for _, t := range c.Tags {
				if strings.HasPrefix(t, "defer:") {
					continue
				}
				if !contains(allow, t) && !contains(ts, t) {
					return c, ErrScope
				}
			}
			has := false
			for _, t := range ts {
				if contains(allow, t) {
					has = true
				}
			}
			if !has {
				return c, ErrScope
			}
		}
		if e = currentAccessTags(tx, ts); e != nil {
			return c, e
		}
	}
	previousTags := []string{}
	for _, t := range before.Tags {
		if !strings.HasPrefix(t, "defer:") {
			previousTags = append(previousTags, t)
		}
	}
	labels := before.Labels
	if v.Labels != nil {
		labels, e = tagsValid(*v.Labels)
		if e != nil {
			return c, e
		}
	}
	labelsChanged := !slices.Equal(labels, before.Labels)
	blockerChanged := v.Status != nil && (c.Status == "blocked" || c.Status == "hold") && before.Status == c.Status && strings.TrimSpace(v.StatusReason) != "" && (strings.TrimSpace(v.StatusReason) != before.StatusReason || v.WaitingKind != nil && effectiveWaitingKind(before, c.Status, v.WaitingKind) != before.WaitingKind)
	if blockerChanged && (v.ExpectedRevision == nil || !p.Owner && v.EventID == "" && (len(batchReceipt) == 0 || !batchReceipt[0])) {
		return c, ErrInvalid
	}
	if blockerChanged && c.Status == "hold" && !p.Owner {
		return c, ErrScope
	}
	tagsChanged := v.Tags != nil && !slices.Equal(ts, previousTags)
	changed := c.Title != before.Title || c.Status != before.Status || c.Link != before.Link ||
		c.DeferUntil != before.DeferUntil || v.DeferUntil != nil && *v.DeferUntil > 0 || c.NextActor != before.NextActor || tagsChanged || labelsChanged || blockerChanged

	if !changed && v.EventID == "" && v.Prerequisites == nil {
		return before, nil
	}
	if changed {
		c.Updated = s.stamp()
		res, err := tx.Exec("UPDATE cards SET title=?,status=?,next_actor=?,updated=?,revision=revision+1 WHERE id=? AND revision=?", c.Title, c.Status, c.NextActor, c.Updated, c.ID, before.Revision)
		if err != nil {
			return c, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return c, err
		}
		if n != 1 {
			return c, fmt.Errorf("%w: card revision changed; refresh the card", ErrConflict)
		}
		if c.Link != before.Link {
			if e = setPrimaryLink(tx, c.ID, c.Link); e != nil {
				return c, e
			}
		}
		c.Revision++
	} else {
		var revision int64
		if e = tx.QueryRow("SELECT revision FROM cards WHERE id=?", c.ID).Scan(&revision); e != nil {
			return c, e
		}
		if revision != before.Revision {
			return c, fmt.Errorf("%w: card revision changed; refresh the card", ErrConflict)
		}
	}
	if tagsChanged {
		oldScope, err := scopedAgents(tx, c.ID)
		if err != nil {
			return c, err
		}
		if _, e = tx.Exec("DELETE FROM tags WHERE card_id=?", c.ID); e != nil {
			return c, e
		}
		for _, t := range ts {
			if _, e = tx.Exec("INSERT INTO tags VALUES(?,?)", c.ID, t); e != nil {
				return c, e
			}
		}
		newScope, err := scopedAgents(tx, c.ID)
		if err != nil {
			return c, err
		}
		if e = invalidateChangedScopes(tx, oldScope, newScope); e != nil {
			return c, e
		}
	}
	if v.Status != nil {
		prospective := c
		prospective.Labels = labels
		if e = s.validateWaitingReason(tx, before, prospective, v.StatusReason, auth); e != nil {
			return c, e
		}
	}
	if labelsChanged {
		if _, e = tx.Exec("DELETE FROM card_labels WHERE card_id=?", c.ID); e != nil {
			return c, e
		}
		for _, l := range labels {
			if _, e = tx.Exec("INSERT INTO card_labels VALUES(?,?)", c.ID, l); e != nil {
				return c, e
			}
		}
	}
	if changed {
		metadataTags := previousTags
		if tagsChanged {
			metadataTags = ts
		}
		if e = recordCardMetadata(tx, p, c.ID, c.Revision, 0, c.Updated, "update", previousTags, metadataTags, before.Labels, labels); e != nil {
			return c, e
		}
		if e = recordStatusTransition(tx, before, c, v.StatusReason, auth, s.stamp()); e != nil {
			return c, e
		}
		if c.NextActor == NextAssignedAgent && v.NextActor != nil && c.NextActor != before.NextActor {
			if e = validateNextActor(tx, p, c, c.NextActor); e != nil {
				return c, e
			}
		}
		if e = recordChange(tx, c.ID, "card_updated", 0, "", ""); e != nil {
			return c, e
		}
	}
	if e = enrichCard(tx, p, &c); e != nil {
		return c, e
	}
	if changed {
		if e = s.applyRelations(tx, p, before, c); e != nil {
			return c, e
		}
	}
	if v.Prerequisites != nil {
		c, e = s.compilePrerequisites(tx, p, c, v.Prerequisites)
		if e != nil {
			return c, e
		}
	}
	if e = recordMutation(tx, p, c.ID, "update", v.EventID, digest, c); e != nil {
		return c, e
	}
	return c, nil
}

const MaxImageBytes = 4 << 20

func validImage(v ImageInput) (string, string, error) {
	if len(v.Data) == 0 || len(v.Data) > MaxImageBytes {
		return "", "", ErrInvalid
	}
	cfg, kind, e := image.DecodeConfig(bytes.NewReader(v.Data))
	if e != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 40000000 {
		return "", "", ErrInvalid
	}
	mime := map[string]string{"png": "image/png", "jpeg": "image/jpeg", "gif": "image/gif"}[kind]
	name := path.Base(strings.ReplaceAll(v.Name, "\\", "/"))
	if mime == "" || name == "." || name == "/" || len(name) > 140 || strings.ContainsAny(name, "\r\n\x00") {
		return "", "", ErrInvalid
	}
	return mime, name, nil
}
func (s *Store) Append(p Principal, id, body string, private bool, images []ImageInput) (Post, error) {
	return s.AppendEvent(p, id, body, private, images, "")
}

// AppendEvent appends once for an optional source event ID, including images.
func (s *Store) AppendEvent(p Principal, id, body string, private bool, images []ImageInput, eventID string) (Post, error) {
	return s.AppendEventWithDone(p, id, body, private, images, eventID, false)
}

// AppendEventWithDone sets the initial resolution in the same transaction as
// the new post. A retry cannot change a subsequent owner resolution.
func (s *Store) AppendEventWithDone(p Principal, id, body string, private bool, images []ImageInput, eventID string, done bool) (Post, error) {
	return s.AppendEventWithMetadata(p, id, body, private, images, eventID, PostMetadata{Done: &done})
}

func (s *Store) AppendEventAcknowledging(p Principal, id, body string, private bool, images []ImageInput, eventID string, done bool, ack AppendAcknowledgement) (Post, error) {
	return s.AppendEventWithMetadata(p, id, body, private, images, eventID, PostMetadata{Done: &done, Acknowledgement: ack})
}

func (s *Store) AppendEventWithMetadata(p Principal, id, body string, private bool, images []ImageInput, eventID string, meta PostMetadata) (Post, error) {
	return s.appendEventMetadataFiles(p, id, body, private, images, nil, eventID, nil, DefaultAttachmentLimits(), meta)
}
func (s *Store) appendEventFiles(p Principal, id, body string, private bool, images []ImageInput, files []FileInput, eventID string, done bool, uploadIDs []string, limits AttachmentLimits, ack AppendAcknowledgement) (Post, error) {
	return s.appendEventMetadataFiles(p, id, body, private, images, files, eventID, uploadIDs, limits, PostMetadata{Done: &done, Acknowledgement: ack})
}
func (s *Store) appendEventMetadataFiles(p Principal, id, body string, private bool, images []ImageInput, files []FileInput, eventID string, uploadIDs []string, limits AttachmentLimits, meta PostMetadata) (Post, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return Post{}, e
	}
	defer tx.Rollback()
	var diskRelease func()
	defer func() {
		if diskRelease != nil {
			diskRelease()
		}
	}()
	out, e := s.appendEventMetadataFilesTx(tx, p, id, body, private, images, files, eventID, uploadIDs, limits, meta, true, &diskRelease)
	if e != nil {
		return out, e
	}
	return out, tx.Commit()
}

func (s *Store) appendEventMetadataFilesTx(tx *sql.Tx, p Principal, id, body string, private bool, images []ImageInput, files []FileInput, eventID string, uploadIDs []string, limits AttachmentLimits, meta PostMetadata, recordReceipt bool, diskRelease ...*func()) (Post, error) {
	var out Post
	card, e := getCard(tx, p, id)
	if e != nil {
		return out, e
	}
	if e := requireWrite(tx, p); e != nil {
		return out, e
	}
	body = strings.TrimSpace(body)
	if e = s.validatePostText(body); e != nil {
		return out, e
	}
	if (body == "" && len(images) == 0 && len(files) == 0 && len(uploadIDs) == 0) || len(images) > 3 || p.Owner && private {
		return out, ErrInvalid
	}
	for _, im := range images {
		if _, _, e := validImage(im); e != nil {
			return out, e
		}
	}
	directLimits := mcpDirectLimits(limits)
	if meta.ReplyDisposition != "" && p.Owner {
		directLimits = limits.browserLimits() // Browser uploads already have their configured multipart bound.
	}
	if limits.exceedsCount(len(images)+len(files)+len(uploadIDs)) || len(uploadIDs) > 0 && len(files) > 0 || (len(files) > 0 || len(uploadIDs) > 0) && eventID == "" {
		return out, ErrInvalid
	}
	var total int64
	for _, im := range images {
		total += int64(len(im.Data))
	}
	if total > directLimits.remaining(0) {
		return out, ErrInvalid
	}
	for _, f := range files {
		if _, e := attachmentName(f.Name); e != nil || f.Reader == nil || f.Size <= 0 || f.Size > directLimits.MaxFileBytes || f.Size > directLimits.remaining(total) {
			return out, ErrInvalid
		}
		total += f.Size
	}
	ack := meta.Acknowledgement
	if e := ack.validate(p); e != nil {
		return out, e
	}
	skipAck := ack.AcknowledgePriorPosts != nil && !*ack.AcknowledgePriorPosts
	meta.allowSupersession = recordReceipt
	meta, refs, done, e := normalizePostMetadata(p, private, eventID, meta)
	if e != nil {
		return out, e
	}
	digest, e := mutationDigest(eventID, struct {
		Body                string
		Private             bool
		Images              []ImageInput
		Done                bool                  `json:",omitempty"` // Preserve the digest for legacy unresolved events.
		SkipAcknowledgement bool                  `json:",omitempty"`
		ReadThroughPost     *int64                `json:",omitempty"`
		Files               []FileInput           `json:",omitempty"`
		UploadIDs           []string              `json:",omitempty"`
		Kind                string                `json:",omitempty"`
		SourceRefs          []string              `json:",omitempty"`
		ResolutionEvidence  string                `json:",omitempty"`
		NextActor           string                `json:",omitempty"`
		ExpectedRevision    *int64                `json:",omitempty"`
		ReplyDisposition    string                `json:",omitempty"`
		OwnerAttention      bool                  `json:",omitempty"`
		Labels              []string              `json:",omitempty"`
		ReplySchedule       *scheduleConfirmation `json:",omitempty"`
		ReplyAgent          string                `json:",omitempty"`
		SupersedesPostIDs   []int64               `json:",omitempty"`
		SupersedeReason     string                `json:",omitempty"`
	}{body, private, images, done, skipAck, ack.ReadThroughPost, files, uploadIDs, commentKindDigest(meta.Kind), meta.SourceRefs, meta.ResolutionEvidence, meta.NextActor, meta.ExpectedRevision, meta.ReplyDisposition, meta.OwnerAttention, meta.Labels, meta.ReplySchedule, meta.ReplyAgent, meta.SupersedesPostIDs, meta.SupersedeReason})
	if e != nil {
		return out, e
	}
	if recordReceipt {
		if found, err := lookupMutation(tx, p, id, "append", eventID, digest, &out); found || err != nil {
			if err == nil {
				if out.Kind == "" {
					out.Kind = CommentLegacy
				}
				out.DisplayAuthor, err = canonicalAgentLabel(tx, out.Actor, out.Author)
			}
			return out, err
		}
	}
	for _, old := range meta.SupersedesPostIDs {
		var valid bool
		if e = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM posts p LEFT JOIN post_done d ON d.post_id=p.id WHERE p.card_id=? AND p.id=? AND p.private=0 AND p.kind='action' AND d.post_id IS NULL)", id, old).Scan(&valid); e != nil {
			return out, e
		}
		if !valid {
			return out, errSupersedeSelection
		}
	}
	if meta.ReplyAgent != "" && meta.ReplyDisposition != ReplyQueueAgent {
		return out, ErrInvalid
	}
	if meta.ReplyDisposition != "" {
		if private || !p.Owner || eventID == "" || meta.ExpectedRevision == nil || *meta.ExpectedRevision < 1 || meta.NextActor != "" || done {
			return out, ErrInvalid
		}
		if *meta.ExpectedRevision != card.Revision {
			return out, errReplyStale
		}
		if e = validateReplyDisposition(tx, p, card, meta); e != nil {
			return out, e
		}
	} else if meta.NextActor != "" {
		if private {
			return out, fmt.Errorf("%w: agent_note cannot be combined with next_actor", ErrInvalid)
		}
		if eventID == "" {
			return out, fmt.Errorf("%w: event_id is required with next_actor; reuse a stable event ID for retries", ErrInvalid)
		}
		if meta.ExpectedRevision == nil || *meta.ExpectedRevision < 1 {
			return out, fmt.Errorf("%w: expected_revision must be the current positive card revision with next_actor", ErrInvalid)
		}
		if !nextActorValid(meta.NextActor) {
			return out, fmt.Errorf("%w: next_actor must be owner, assigned_agent or none", ErrInvalid)
		}
		if *meta.ExpectedRevision != card.Revision {
			return out, fmt.Errorf("%w: card revision changed; refresh the card", ErrConflict)
		}
		if e = validateNextActor(tx, p, card, meta.NextActor); e != nil {
			return out, e
		}
	} else if meta.ExpectedRevision != nil {
		return out, fmt.Errorf("%w: expected_revision on append requires next_actor", ErrInvalid)
	}
	route := meta.NextActor
	if meta.ReplyDisposition == ReplySchedule && meta.ReplySchedule != nil {
		route = meta.ReplySchedule.Actor
	} else if meta.ReplyDisposition == ReplyQueueAgent {
		route = NextAssignedAgent
	} else if meta.ReplyDisposition == ReplyQueueOwner {
		route = NextOwner
	} else if meta.ReplyDisposition == ReplyQueueNone {
		route = NextNone
	} else if route == "" && !private && meta.ReplyDisposition == "" {
		route, e = defaultOwnerReplyDestination(tx, p, card, meta)
		if e != nil {
			return out, e
		}
	}
	if e = checkAcknowledgement(tx, p, id, ack); e != nil {
		return out, e
	}
	stagePrincipal := p
	if browserStage(meta.browserStagePrincipal) && p.Owner {
		stagePrincipal = meta.browserStagePrincipal
	}
	staged, stagedBytes, e := selectStaged(tx, stagePrincipal, id, uploadIDs, limits, s.stamp(), total)
	if e != nil {
		return out, e
	}
	release, e := s.reserveAttachmentDisk(stagedBytes-total, 0)
	if e != nil {
		return out, e
	}
	if len(diskRelease) > 0 && diskRelease[0] != nil {
		*diskRelease[0] = release
	} else {
		defer release()
	}
	now := s.stamp()
	intent := ""
	if meta.Kind == CommentAction && route != NextNone {
		intent = route
		if meta.ReplyDisposition == ReplyUnchanged {
			intent = card.NextActor
			if intent == NextNone {
				intent = ""
			}
		}
	}
	res, e := tx.Exec("INSERT INTO posts(card_id,actor,author,body,private,created,kind,summary_refs,intended_actor,owner_attention) VALUES(?,?,?,?,?,?,?,?,NULLIF(?,''),?)", id, p.ID, p.Name, body, private, now, meta.Kind, refs, intent, meta.OwnerAttention)
	if e != nil {
		return out, e
	}
	pid, e := res.LastInsertId()
	if e != nil {
		return out, e
	}
	if e = putPostLabels(s.queries.WithTx(tx), pid, meta.Labels); e != nil {
		return out, e
	}
	out = Post{ID: pid, Author: p.Name, Actor: p.ID, Body: body, Private: private, Created: now, Done: done, Kind: meta.Kind, SourceRefs: meta.SourceRefs, IntendedActor: intent, OwnerAttention: meta.OwnerAttention, Labels: meta.Labels, Images: []ImageRef{}}
	if out.DisplayAuthor, e = canonicalAgentLabel(tx, p.ID, p.Name); e != nil {
		return out, e
	}
	for _, im := range images {
		mime, name, e := validImage(im)
		if e != nil {
			return out, e
		}
		iid, e := randomID(16)
		if e != nil {
			return out, e
		}
		q := s.queries.WithTx(tx)
		if e = q.InsertLegacyImage(context.Background(), sqlc.InsertLegacyImageParams{ID: iid, PostID: sql.NullInt64{Int64: pid, Valid: true}, Name: name, Mime: mime, Size: int64(len(im.Data))}); e != nil {
			return out, e
		}
		if e = insertAttachmentChunks(q, iid, int64(len(im.Data)), bytes.NewReader(im.Data), make([]byte, min(attachmentChunkBytes, len(im.Data)))); e != nil {
			return out, e
		}
		out.Images = append(out.Images, ImageRef{ID: iid, Name: name, MIME: mime, URL: "/images/" + iid})
	}
	if len(files) > 0 {
		buf := make([]byte, attachmentChunkBytes)
		for _, f := range files {
			ref, e := insertAttachmentReader(tx, pid, f.Name, f.Size, f.Reader, buf)
			if e != nil {
				return Post{}, e
			}
			out.Attachments = append(out.Attachments, ref)
		}
	}
	for _, v := range staged {
		ref, e := insertStagedAttachment(tx, stagePrincipal, id, pid, v, s.stamp())
		if e != nil {
			return Post{}, e
		}
		out.Attachments = append(out.Attachments, ref)
	}
	// A private note must not advance the shared card timestamp or revision.
	if !private {
		if _, e = tx.Exec("UPDATE cards SET updated=? WHERE id=?", now, id); e != nil {
			return out, e
		}
	}
	actor := ""
	if private {
		actor = p.ID
	}
	if e = recordChange(tx, id, "post_appended", pid, actor, ""); e != nil {
		return out, e
	}
	if done {
		if _, e = writePostResolutionOutcome(tx, p, pid, true, now, meta.ResolutionEvidence, initialResolutionOutcome(meta.Kind), 0); e != nil {
			return out, e
		}
		out.ResolvedAt, out.ResolvedBy, out.ResolvedAuthor = now, p.ID, p.Name
		out.ResolvedEvidence, out.ResolvedDisplayAuthor = meta.ResolutionEvidence, out.DisplayAuthor
		out.ResolutionOutcome = initialResolutionOutcome(meta.Kind)
		if e = recordChange(tx, id, "post_resolved", pid, actor, ""); e != nil {
			return out, e
		}
	}
	// The replacement and all resolutions are committed by the same transaction.
	// Validate targets before appending, then write audit history using the actual
	// new post ID. Routing/rule effects run only after the complete operation.
	for _, old := range meta.SupersedesPostIDs {
		if old >= pid {
			return out, ErrInvalid
		}
		changed, err := writePostResolutionOutcome(tx, p, old, true, now, meta.SupersedeReason, "superseded", pid)
		if err != nil {
			return out, err
		}
		if !changed {
			return out, ErrConflict
		}
		if e = recordChange(tx, id, "post_resolved", old, "", ""); e != nil {
			return out, e
		}
	}
	out.SupersededPostIDs = meta.SupersedesPostIDs
	if meta.ReplyDisposition != "" {
		if out.ScheduleTimerID, e = s.applyReplyDisposition(tx, p, id, meta); e != nil {
			return out, e
		}
	} else if !private && (meta.Kind == CommentAction || route != "") {
		if e = s.applyCommentRoutingWithNextActor(tx, p, id, route); e != nil {
			return out, e
		}
	}
	if !private && (meta.Kind != CommentLegacy || route != "" || meta.ReplyDisposition != "") {
		current, err := getCard(tx, p, id)
		if err != nil {
			return out, err
		}
		out.CardRevision = current.Revision
		out.CardStatus = current.Status
		out.NextActor = current.NextActor
	}
	if out.AcknowledgedThroughPost, e = acknowledgePriorPosts(tx, p, id, pid, ack, s.stamp()); e != nil {
		return out, e
	}
	if recordReceipt {
		if e = recordMutation(tx, p, id, "append", eventID, digest, out); e != nil {
			return out, e
		}
	}
	return out, nil
}
func (s *Store) MarkRead(p Principal, id string, through int64) error {
	return s.markRead(p, id, through, through == 0, false)
}

// MarkReadThrough is bounded by the card snapshot actually presented to the
// owner; messages arriving after that snapshot remain unread.
func (s *Store) MarkReadThrough(p Principal, id string, through int64) error {
	if through < 0 {
		return ErrInvalid
	}
	return s.markRead(p, id, through, false, false)
}

// Opening a rendered page updates only read state. Older browser clients may
// send the visible notice IDs; these are validated but are not acknowledgments.
func (s *Store) MarkOpened(p Principal, id string, through int64, notices []int64) error {
	if through < 0 || len(notices) > 200 {
		return ErrInvalid
	}
	for _, notice := range notices {
		if notice <= 0 || notice > through {
			return ErrInvalid
		}
	}
	return s.markRead(p, id, through, false, true)
}
func (s *Store) markRead(p Principal, id string, through int64, all bool, opened bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.requireWrite(p); e != nil {
		return e
	}
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = markReadTx(tx, p, id, through, all, opened, s.stamp()); e != nil {
		return e
	}
	return tx.Commit()
}

// Shared by single and explicit bounded bulk acknowledgment.
func markReadTx(tx *sql.Tx, p Principal, id string, through int64, all bool, opened bool, stamp int64) error {
	if _, e := getCard(tx, p, id); e != nil {
		return e
	}
	var last int64
	if e := tx.QueryRow("SELECT COALESCE(MAX(id),0) FROM posts WHERE card_id=? AND (? OR private=0 OR actor=?) AND (? OR id<=?)", id, p.Owner, p.ID, all, through).Scan(&last); e != nil {
		return e
	}
	_, e := tx.Exec(acknowledgeReadSQL, id, p.ID, last, stamp, openedTimestamp(opened, stamp))
	return e
}

// MarkUnread explicitly marks a card unread for this actor, even when there
// are no posts from other actors. MarkRead advances the cursor out of -1.
func (s *Store) MarkUnread(p Principal, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.requireWrite(p); e != nil {
		return e
	}
	return markUnreadDB(s.db, p, id, s.stamp())
}
func markUnreadDB(q cardQueryer, p Principal, id string, stamp int64) error {
	if _, e := getCard(q, p, id); e != nil {
		return e
	}
	_, e := q.ExecContext(context.Background(), "INSERT INTO reads(card_id,actor,last_post,marked_unread_ms) VALUES(?,?,-1,?) ON CONFLICT(card_id,actor) DO UPDATE SET last_post=-1,marked_unread_ms=excluded.marked_unread_ms", id, p.ID, stamp)
	return e
}

func (s *Store) Image(p Principal, id string) (ImageRef, []byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.attachmentImage(p, id)
}
