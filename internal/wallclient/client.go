// Package wallclient implements the distinct scoped owner CLI protocol.
package wallclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const tokenPrefix = "wall_cli_"
const maxReplyBytes = 2 << 20
const maxBodyBytes = 4 << 20

var cardIDRE = regexp.MustCompile("^[a-f0-9]{32}$")
var tokenRE = regexp.MustCompile("^wall_cli_[a-f0-9]{64}$")
var safeErrorRE = regexp.MustCompile("^[a-z_]{1,64}$")

type Credential struct {
	Origin   string `json:"origin"`
	TenantID string `json:"tenant_id"`
	Account  string `json:"account"`
	Token    string `json:"token"`
}

type Identity struct {
	Origin     string   `json:"origin"`
	TenantID   string   `json:"tenant_id"`
	Account    string   `json:"account"`
	Scope      []string `json:"scope"`
	Credential struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		CardID  string `json:"card_id,omitempty"`
		Expires int64  `json:"expires_ms"`
	} `json:"credential"`
}

func Origin(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, e := url.Parse(raw)
	if e != nil || u.User != nil || u.Opaque != "" || u.Hostname() == "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || (u.Path != "" && u.Path != "/") {
		return "", errors.New("provide a Wall HTTPS origin without path, query or credentials")
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1")) {
		return "", errors.New("Wall CLI requires HTTPS outside loopback")
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

func CardID(origin, raw string) (string, error) {
	if cardIDRE.MatchString(raw) {
		return raw, nil
	}
	u, e := url.Parse(raw)
	if e != nil || u.User != nil || u.Opaque != "" || u.RawPath != "" {
		return "", errors.New("provide a card ID or same-origin card URL")
	}
	o, e := Origin(u.Scheme + "://" + u.Host)
	id, ok := strings.CutPrefix(u.Path, "/cards/")
	if e != nil || o != origin || !ok || !cardIDRE.MatchString(id) {
		return "", errors.New("card URL must belong to the selected Wall origin")
	}
	return id, nil
}

type Client struct {
	origin, token string
	http          *http.Client
}

func New(origin, token string, transport http.RoundTripper) (*Client, error) {
	o, e := Origin(origin)
	if e != nil {
		return nil, e
	}
	if !tokenRE.MatchString(token) {
		return nil, errors.New("invalid Wall CLI token format")
	}
	return &Client{o, token, &http.Client{Transport: transport, Timeout: 6 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect refused") }}}, nil
}

func (c *Client) request(ctx context.Context, method, path, content string, body io.Reader, contentLength int64, out any) error {
	req, e := http.NewRequestWithContext(ctx, method, c.origin+path, body)
	if e != nil {
		return errors.New("invalid Wall request")
	}
	if body != nil && contentLength >= 0 {
		req.ContentLength = contentLength
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if content != "" {
		req.Header.Set("Content-Type", content)
	}
	res, e := c.http.Do(req)
	if e != nil {
		return errors.New("could not reach Wall; verify origin, TLS and connection (redirects are refused)")
	}
	defer res.Body.Close()
	data, e := io.ReadAll(io.LimitReader(res.Body, maxReplyBytes+1))
	if e != nil || len(data) > maxReplyBytes {
		return errors.New("Wall response unreadable or too large")
	}
	if bytes.Contains(data, []byte(c.token)) {
		return errors.New("Wall returned an unexpected credential-bearing response")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var v struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &v)
		if !safeErrorRE.MatchString(v.Error) {
			v.Error = "request_failed"
		}
		return fmt.Errorf("Wall API: HTTP %d (%s)", res.StatusCode, v.Error)
	}
	if e = json.Unmarshal(data, out); e != nil {
		return errors.New("Wall returned an invalid response")
	}
	return nil
}
func validCLIScopes(scopes []string) bool {
	seen := map[string]bool{}
	for _, scope := range scopes {
		if (scope != "post:append" && scope != "attachment:read") || seen[scope] {
			return false
		}
		seen[scope] = true
	}
	return len(seen) > 0
}
func (c *Client) Identity(ctx context.Context) (Identity, error) {
	var id Identity
	e := c.request(ctx, "GET", "/api/v1/cli/identity", "", nil, 0, &id)
	if e != nil {
		return id, e
	}
	o, e := Origin(id.Origin)
	if e != nil || o != c.origin || id.Credential.ID == "" || !validCLIScopes(id.Scope) {
		return Identity{}, errors.New("Wall identity or credential scope did not match")
	}
	return id, nil
}
func (c *Client) Revoke(ctx context.Context) error {
	var v struct {
		Revoked bool `json:"revoked"`
	}
	if e := c.request(ctx, "POST", "/api/v1/cli/revoke", "", nil, 0, &v); e != nil {
		return e
	}
	if !v.Revoked {
		return errors.New("Wall did not confirm token revocation")
	}
	return nil
}

type PostResult struct {
	ID              int64  `json:"id"`
	CardURL         string `json:"card_url"`
	PostURL         string `json:"post_url"`
	Replayed        bool   `json:"replayed"`
	ActivityRenewed bool   `json:"activity_renewed,omitempty"`
	Attachments     []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Size int64  `json:"size_bytes"`
		URL  string `json:"url"`
	} `json:"attachments,omitempty"`
}

func ReadBody(r io.Reader) (string, error) {
	b, e := io.ReadAll(io.LimitReader(r, maxBodyBytes+1))
	if e != nil || len(b) > maxBodyBytes {
		return "", errors.New("comment body could not be read or exceeds client limit")
	}
	return string(b), nil
}

func (c *Client) Append(ctx context.Context, cardRef, body, event string, paths []string) (PostResult, error) {
	return c.appendTo(ctx, "/api/v1/cli", cardRef, body, event, paths)
}

func (c *Client) appendTo(ctx context.Context, endpoint, cardRef, body, event string, paths []string) (PostResult, error) {
	var out PostResult
	card, e := CardID(c.origin, cardRef)
	if e != nil {
		return out, e
	}
	if event == "" || len(event) > 160 || strings.TrimSpace(event) != event || strings.ContainsAny(event, "\x00\r\n\t") {
		return out, errors.New("provide a stable --event-id (1–160 characters) for safe retries")
	}
	if len(body) > maxBodyBytes || (strings.TrimSpace(body) == "" && len(paths) == 0) {
		return out, errors.New("provide nonempty comment text or attachment files")
	}
	if e = c.submitMultipart(ctx, endpoint+"/cards/"+card+"/posts", [][2]string{{"event_id", event}, {"body", body}}, paths, &out); e != nil {
		return PostResult{}, e
	}

	if out.ID <= 0 || out.CardURL != c.origin+"/cards/"+card || !strings.HasPrefix(out.PostURL, c.origin+"/cards/"+card+"?") {
		return PostResult{}, errors.New("Wall returned an unexpected post receipt; retry with the same event ID")
	}
	return out, nil
}

// submitMultipart is shared by persistent append and one-shot job submission.
func (c *Client) submitMultipart(ctx context.Context, path string, fields [][2]string, paths []string, out any) error {
	// Open files before transmitting anything. Only regular files are accepted.
	// The operator explicitly identifies each file; never recursively read paths.
	var files []*os.File
	var fileSizes []int64
	var total int64
	defer func() {
		for _, f := range files {
			_ = f.Close()
		}
	}()
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("attachment must be a readable regular file")
		}
		f, err := os.Open(path)
		if err != nil {
			return errors.New("could not open attachment")
		}
		actual, err := f.Stat()
		if err != nil || !actual.Mode().IsRegular() {
			f.Close()
			return errors.New("attachment changed or is not a regular file")
		}
		name := filepath.Base(path)
		if strings.IndexFunc(name, unicode.IsControl) >= 0 || len(name) > 255 || actual.Size() <= 0 || actual.Size() > (512<<20)-total {
			f.Close()
			return errors.New("attachment name or size exceeds direct upload limits")
		}
		total += actual.Size()
		files = append(files, f)
		fileSizes = append(fileSizes, actual.Size())
	}
	read, write := io.Pipe()
	m := multipart.NewWriter(write)
	// Calculate exact multipart framing with the same boundary and known
	// regular-file sizes. The server need not reserve its maximum request
	// size for a tiny log, and no file contents are buffered here.
	var length byteCounter
	counter := multipart.NewWriter(&length)
	_ = counter.SetBoundary(m.Boundary())
	for _, field := range fields {
		_ = counter.WriteField(field[0], field[1])
	}
	for i, f := range files {
		_, e := counter.CreateFormFile("files", filepath.Base(f.Name()))
		if e != nil {
			_ = read.Close()
			_ = write.Close()
			return errors.New("invalid attachment name")
		}
		length += byteCounter(fileSizes[i])
	}
	_ = counter.Close()
	done := make(chan error, 1)
	go func() {
		var err error
		for _, field := range fields {
			if err = m.WriteField(field[0], field[1]); err != nil {
				break
			}
		}
		for _, f := range files {
			if err != nil {
				break
			}
			var part io.Writer
			part, err = m.CreateFormFile("files", filepath.Base(f.Name()))
			if err == nil {
				_, err = io.Copy(part, f)
			}
		}
		if err == nil {
			err = m.Close()
		}
		_ = write.CloseWithError(err)
		done <- err
	}()
	e := c.request(ctx, "POST", path, m.FormDataContentType(), read, int64(length), out)
	_ = read.Close()
	sendErr := <-done
	if e != nil {
		return e
	}
	if sendErr != nil {
		return errors.New("attachment transfer incomplete; retry using the same event ID")
	}
	return nil
}

type byteCounter int64

func (n *byteCounter) Write(b []byte) (int, error) { *n += byteCounter(len(b)); return len(b), nil }
