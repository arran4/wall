package wallclient

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Attachment struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	MIME        string `json:"mime"`
	Size        int64  `json:"size_bytes"`
	PostID      int64  `json:"post_id,omitempty"`
	LegacyImage bool   `json:"legacy_image,omitempty"`
}
type AttachmentPage struct {
	Evidence   []Attachment `json:"evidence"`
	NextOffset *int         `json:"next_offset,omitempty"`
}
type DownloadReceipt struct {
	CardID       string `json:"card_id"`
	AttachmentID string `json:"attachment_id"`
	Output       string `json:"output"`
	Size         int64  `json:"size_bytes"`
	SHA256       string `json:"sha256"`
}

func (c *Client) ListAttachments(ctx context.Context, card, search string, limit, offset int) (AttachmentPage, error) {
	var out AttachmentPage
	id, e := CardID(c.origin, card)
	if e != nil {
		return out, e
	}
	if limit < 0 || limit > 100 || offset < 0 || offset > 100000 || len(search) > 512 {
		return out, errors.New("invalid attachment list parameters")
	}
	q := url.Values{"search": {search}, "limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(offset)}}
	e = c.request(ctx, "GET", "/api/v1/cli/cards/"+id+"/attachments?"+q.Encode(), "", nil, 0, &out)
	return out, e
}
func validSHA256(raw string) bool {
	b, e := hex.DecodeString(raw)
	return e == nil && len(b) == sha256.Size && raw == strings.ToLower(raw)
}

// DownloadAttachment uses a same-origin request, verifies exact content length
// and digest, and publishes atomically without overwriting a destination.
// Filename is supplied by the caller, never derived from remote metadata.
func (c *Client) DownloadAttachment(ctx context.Context, cardRef, attachment, output, expected string) (DownloadReceipt, error) {
	var out DownloadReceipt
	card, e := CardID(c.origin, cardRef)
	if e != nil {
		return out, e
	}
	if !cardIDRE.MatchString(attachment) {
		return out, errors.New("provide a valid attachment ID")
	}
	if output == "" || (expected != "" && !validSHA256(expected)) {
		return out, errors.New("provide an output path and an optional lowercase SHA-256")
	}
	absolute, e := filepath.Abs(output)
	if e != nil {
		return out, errors.New("invalid output path")
	}
	dir, name := filepath.Dir(absolute), filepath.Base(absolute)
	resolved, e := filepath.EvalSymlinks(dir)
	if e != nil || resolved != dir {
		return out, errors.New("output parent must exist and not traverse symlinks")
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return out, errors.New("could not open output directory")
	}
	defer root.Close()
	if _, e = root.Lstat(name); !os.IsNotExist(e) {
		return out, errors.New("destination already exists or is inaccessible; will not overwrite")
	}
	req, e := http.NewRequestWithContext(ctx, "GET", c.origin+"/api/v1/cli/cards/"+card+"/attachments/"+attachment, nil)
	if e != nil {
		return out, errors.New("invalid Wall request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept-Encoding", "identity")
	res, e := c.http.Do(req)
	if e != nil {
		return out, errors.New("could not reach Wall; redirects are refused")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return out, fmt.Errorf("Wall download failed: HTTP %d", res.StatusCode)
	}
	digest := res.Header.Get("X-Wall-Content-SHA256")
	if len(res.Header.Values("X-Wall-Content-SHA256")) != 1 || !validSHA256(digest) || (expected != "" && expected != digest) || res.ContentLength < 0 || res.ContentLength == math.MaxInt64 || res.Header.Get("Content-Type") != "application/octet-stream" || (res.Header.Get("Content-Encoding") != "" && res.Header.Get("Content-Encoding") != "identity") {
		return out, errors.New("invalid Wall download metadata or expected digest mismatch")
	}
	var nonce [16]byte
	if _, e = rand.Read(nonce[:]); e != nil {
		return out, errors.New("could not prepare temporary output")
	}
	temp := ".wall-download-" + hex.EncodeToString(nonce[:])
	f, e := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return out, errors.New("could not create private temporary output")
	}
	defer root.Remove(temp)
	defer f.Close()
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(f, h), io.LimitReader(res.Body, res.ContentLength+1))
	if e != nil || n != res.ContentLength || hex.EncodeToString(h.Sum(nil)) != digest {
		return out, errors.New("download length or SHA-256 mismatch; no destination written")
	}
	if e = f.Sync(); e != nil {
		return out, errors.New("could not persist download")
	}
	if e = f.Close(); e != nil {
		return out, errors.New("could not close temporary output")
	}
	// A same-directory hard link is an atomic create-only publication. Root
	// anchors both names even if the parent is renamed. No symlink overwrite.
	if e = root.Link(temp, name); e != nil {
		return out, errors.New("destination could not be created; no overwrite attempted")
	}
	return DownloadReceipt{card, attachment, absolute, n, digest}, nil
}
func attachmentClient(host, account, card string) (*Client, error) {
	if host == "" && strings.Contains(card, "://") {
		u, e := url.Parse(card)
		if e == nil && u.User == nil {
			host = u.Scheme + "://" + u.Host
		}
	}
	_, cred, c, e := configured(host, account)
	if e != nil {
		return nil, e
	}
	id, e := c.Identity(context.Background())
	if e != nil {
		return nil, e
	}
	if id.TenantID != cred.TenantID || id.Account != cred.Account {
		return nil, errors.New("authenticated identity does not match stored account")
	}
	for _, scope := range id.Scope {
		if scope == "attachment:read" {
			return c, nil
		}
	}
	return nil, errors.New("credential has no attachment read permission; authorize a new scoped token")
}

// AttachmentList is a subcommand `wall attachment list` -- List visible attachments on a card.
// Flags:
//
//	hostname: --hostname Wall HTTPS origin (can be omitted with a canonical card URL)
//	account: --account Select a Wall account if multiple logins exist
//	search: --search Filter attachment names or MIME types
//	limit: --limit Maximum attachments in one page (0 uses server default)
//	offset: --offset Pagination offset
//	card: @1 Card ID or canonical Wall card URL
func AttachmentList(hostname, account, search string, limit, offset int, card string) error {
	c, e := attachmentClient(hostname, account, card)
	if e != nil {
		return e
	}
	result, e := c.ListAttachments(context.Background(), card, search, limit, offset)
	if e != nil {
		return e
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

// AttachmentDownload is a subcommand `wall attachment download` -- Download one attachment atomically, without overwriting.
// Flags:
//
//	hostname: --hostname Wall HTTPS origin (can be omitted with a canonical card URL)
//	account: --account Select a Wall account if multiple logins exist
//	output: --output Explicit destination file; must not already exist
//	sha256: --sha256 Optional independently expected SHA-256
//	card: @1 Card ID or canonical Wall card URL
//	attachment: @2 Attachment ID from attachment list
func AttachmentDownload(hostname, account, output, sha256, card, attachment string) error {
	c, e := attachmentClient(hostname, account, card)
	if e != nil {
		return e
	}
	result, e := c.DownloadAttachment(context.Background(), card, attachment, output, sha256)
	if e != nil {
		return e
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
