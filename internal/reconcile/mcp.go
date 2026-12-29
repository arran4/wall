package reconcile

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// WallBackend adapts a caller-owned MCP session. The caller supplies credentials
// through the SDK transport; this adapter never stores them. Only title, status,
// link, deferral timestamp and selected public append-only posts are exchanged.
type WallBackend struct{ Session *mcp.ClientSession }

type wallCard struct {
	ID, Title, Status, Link string
	Revision                int64
	DeferUntil              int64 `json:"defer_until_ms"`
}
type wallAttachment struct {
	ID, Name string
	Size     int64 `json:"size_bytes"`
}
type wallPost struct {
	ID          int64
	Body        string
	Private     bool `json:"agent_note"`
	Attachments []wallAttachment
}
type wallThread struct {
	Card      wallCard
	Posts     []wallPost
	NextAfter int64 `json:"next_after"`
}

func (w WallBackend) call(ctx context.Context, name string, args map[string]any, out any) error {
	if w.Session == nil {
		return ErrInvalid
	}
	r, err := w.Session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return err
	}
	if r.IsError {
		// Never expose remote error text, which might contain private data.
		var msg string
		for _, c := range r.Content {
			if t, ok := c.(*mcp.TextContent); ok {
				msg += t.Text
			}
		}
		if strings.Contains(msg, "card revision changed; refresh the card") {
			return ErrConflict
		}
		return ErrUnavailable
	}
	b, err := json.Marshal(r.StructuredContent)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}
func cardSnapshot(c wallCard) Snapshot {
	return Snapshot{ID: c.ID, Revision: strconv.FormatInt(c.Revision, 10), Fields: Fields{"title": c.Title, "status": c.Status, "link": c.Link, "defer_until_ms": strconv.FormatInt(c.DeferUntil, 10)}}
}
func (w WallBackend) Get(ctx context.Context, id string) (Snapshot, error) {
	var t wallThread
	err := w.call(ctx, "wall_get_card", map[string]any{"id": id, "limit": 1}, &t)
	return cardSnapshot(t.Card), err
}
func (w WallBackend) Apply(ctx context.Context, op Operation) (Snapshot, error) {
	rev, err := strconv.ParseInt(op.ExpectedRevision, 10, 64)
	if err != nil {
		return Snapshot{}, ErrInvalid
	}
	args := map[string]any{"id": op.ID, "event_id": op.EventID, "expected_revision": rev}
	for k, v := range op.Patch {
		switch k {
		case "title", "status", "link":
			args[k] = v
		case "defer_until_ms":
			ms, err := strconv.ParseInt(v, 10, 64)
			if err != nil || ms < 0 {
				return Snapshot{}, ErrInvalid
			}
			args[k] = ms
		default:
			return Snapshot{}, ErrInvalid
		}
	}
	var c wallCard
	err = w.call(ctx, "wall_update_card", args, &c)
	return cardSnapshot(c), err
}
func (w WallBackend) Create(ctx context.Context, namespace, externalID, title, status, initialPost string, tags []string) (Snapshot, error) {
	var c wallCard
	err := w.call(ctx, "wall_upsert_card", map[string]any{"namespace": namespace, "external_id": externalID, "title": title, "status": status, "tags": tags, "initial_post": initialPost, "next_actor": "owner"}, &c)
	return cardSnapshot(c), err
}
func postRevision(p wallPost) string {
	b, _ := json.Marshal(p)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func (w WallBackend) findPost(ctx context.Context, card, post string) (wallPost, error) {
	id, err := strconv.ParseInt(post, 10, 64)
	if err != nil || id < 1 {
		return wallPost{}, ErrInvalid
	}
	var t wallThread
	err = w.call(ctx, "wall_get_card", map[string]any{"id": card, "after_post": id - 1, "limit": 1}, &t)
	if err != nil {
		return wallPost{}, err
	}
	if len(t.Posts) != 1 || t.Posts[0].ID != id || t.Posts[0].Private {
		return wallPost{}, ErrUnavailable
	}
	return t.Posts[0], nil
}
func (w WallBackend) file(ctx context.Context, a wallAttachment) (SharedFile, error) {
	if a.Size < 0 || a.Size > 4*1024*1024 {
		return SharedFile{}, ErrInvalid
	}
	var data []byte
	for {
		var r struct {
			Attachment wallAttachment
			Offset     int64 `json:"offset_bytes"`
			Next       int64 `json:"next_offset_bytes"`
			EOF        bool
			Base64     string
		}
		err := w.call(ctx, "wall_get_attachment", map[string]any{"id": a.ID, "offset_bytes": len(data), "limit_bytes": 256 * 1024}, &r)
		if err != nil {
			return SharedFile{}, err
		}
		chunk, err := base64.StdEncoding.DecodeString(r.Base64)
		if err != nil || r.Attachment != a || r.Offset != int64(len(data)) || r.Next != r.Offset+int64(len(chunk)) || r.Next > a.Size {
			return SharedFile{}, ErrInvalid
		}
		data = append(data, chunk...)
		if r.EOF {
			if int64(len(data)) != a.Size {
				return SharedFile{}, ErrInvalid
			}
			break
		}
		if len(chunk) == 0 {
			return SharedFile{}, ErrInvalid
		}
	}
	h := sha256.Sum256(data)
	return SharedFile{ID: a.ID, Name: a.Name, SHA256: hex.EncodeToString(h[:]), Bytes: data}, nil
}
func (w WallBackend) ReadShared(ctx context.Context, card, post string, ids []string) (PostContent, error) {
	p, err := w.findPost(ctx, card, post)
	if err != nil {
		return PostContent{}, err
	}
	out := PostContent{ID: post, Revision: postRevision(p), Body: p.Body}
	total := 0
	for _, id := range ids {
		var ref *wallAttachment
		for _, a := range p.Attachments {
			if a.ID == id {
				ref = &a
				break
			}
		}
		if ref == nil {
			return PostContent{}, ErrUnavailable
		}
		f, err := w.file(ctx, *ref)
		if err != nil {
			return PostContent{}, err
		}
		total += len(f.Bytes)
		if total > 4*1024*1024 {
			return PostContent{}, ErrInvalid
		}
		out.Files = append(out.Files, f)
	}
	return out, nil
}
func (w WallBackend) AppendShared(ctx context.Context, card, event string, p PostContent) (PostContent, error) {
	if p.Private || event == "" {
		return PostContent{}, ErrInvalid
	}
	args := map[string]any{"id": card, "event_id": event, "body": p.Body, "acknowledge_prior_posts": false}
	var files []map[string]string
	for _, f := range p.Files {
		files = append(files, map[string]string{"name": f.Name, "base64": base64.StdEncoding.EncodeToString(f.Bytes)})
	}
	if len(files) > 0 {
		args["files"] = files
	}
	var post wallPost
	if err := w.call(ctx, "wall_append_post", args, &post); err != nil {
		return PostContent{}, err
	}
	ids := make([]string, len(post.Attachments))
	for i, a := range post.Attachments {
		ids[i] = a.ID
	}
	out, err := w.ReadShared(ctx, card, strconv.FormatInt(post.ID, 10), ids)
	if err != nil {
		return PostContent{}, fmt.Errorf("append receipt read: %w", err)
	}
	return out, nil
}
