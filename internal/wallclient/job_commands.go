package wallclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"
)

var jobTokenRE = regexp.MustCompile(`^wall_job_[a-f0-9]{64}$`)
var jobIDRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,119}$`)

type jobGrant struct {
	ID             string `json:"id"`
	Actor          string `json:"issuer_id"`
	CardID         string `json:"card_id"`
	JobID          string `json:"job_id"`
	Created        int64  `json:"created_ms"`
	Expires        int64  `json:"expires_ms"`
	ExpiresUTC     string `json:"expires_utc"`
	UploadURL      string `json:"upload_url"`
	ReturnRevision int64  `json:"return_revision,omitempty"`
}

type jobReceipt struct {
	PostResult
	GrantID     string `json:"grant_id"`
	JobID       string `json:"job_id"`
	Disposition string `json:"disposition,omitempty"`
	IssuerID    string `json:"issuer_id,omitempty"`
	ExpiresUTC  string `json:"expires_utc,omitempty"`
}

func readJobGrant(path string) (jobGrant, error) {
	var g jobGrant
	var r io.Reader = os.Stdin
	if path == "-" {
		if term.IsTerminal(int(os.Stdin.Fd())) {
			return g, errors.New("use protected redirected stdin, not interactive input")
		}
	} else {
		i, err := os.Lstat(path)
		if err != nil || !i.Mode().IsRegular() || i.Mode().Perm() != 0600 {
			return g, errors.New("grant must be a private regular file (mode 0600) or protected stdin")
		}
		f, err := os.Open(path)
		if err != nil {
			return g, errors.New("cannot open private grant")
		}
		defer f.Close()
		actual, err := f.Stat()
		if err != nil || !os.SameFile(i, actual) || actual.Mode().Perm() != 0600 {
			return g, errors.New("grant changed while opening")
		}
		r = f
	}
	b, err := io.ReadAll(io.LimitReader(r, 8193))
	if err != nil || len(b) > 8192 || json.Unmarshal(b, &g) != nil {
		return jobGrant{}, errors.New("cannot read private job grant JSON")
	}
	return g, nil
}

func (g jobGrant) validate(origin, card string, now time.Time) (string, error) {
	if !cardIDRE.MatchString(g.ID) || !cardIDRE.MatchString(g.CardID) || g.CardID != card || !jobIDRE.MatchString(g.JobID) || !cardIDRE.MatchString(g.Actor) || g.Created <= 0 || g.Expires <= g.Created || g.Expires-g.Created != (48*time.Hour).Milliseconds() || g.ExpiresUTC != time.UnixMilli(g.Expires).UTC().Format(time.RFC3339Nano) || g.ReturnRevision < 0 {
		return "", errors.New("invalid job grant metadata or wrong card")
	}
	if now.UnixMilli() >= g.Expires {
		return "", errors.New("job grant expired; result files retained")
	}
	u, err := url.Parse(g.UploadURL)
	if err != nil || u.User != nil || u.Opaque != "" || u.RawPath != "" || u.RawFragment != "" || !jobTokenRE.MatchString(u.Fragment) || g.UploadURL != origin+"/api/v1/job-results/"+g.ID+"#"+u.Fragment {
		return "", errors.New("invalid private grant or wrong Wall origin")
	}
	return u.Fragment, nil
}

// JobSubmit is a subcommand `wall job submit` -- Submit one result with an ephemeral private grant without accessing any saved login.
// Flags:
//
//	hostname: --hostname Explicit Wall HTTPS origin (loopback HTTP for development only)
//	grantFile: --grant-file Private grant JSON file, mode 0600, or - for protected stdin
//	bodyFile: --body-file Markdown file or - for stdin, unless grant uses stdin
//	attach: --attach (type: []string) File to attach; repeat for multiple files
//	card: @1 Exact card ID or canonical same-origin card URL
func JobSubmit(hostname, grantFile, bodyFile string, attach []string, card string) error {
	if hostname == "" || grantFile == "" || card == "" || grantFile == "-" && bodyFile == "-" {
		return errors.New("specify --hostname, --grant-file and card; stdin can supply the grant or body, not both")
	}
	origin, err := Origin(hostname)
	if err != nil {
		return err
	}
	card, err = CardID(origin, card)
	if err != nil {
		return err
	}
	g, err := readJobGrant(grantFile)
	if err != nil {
		return err
	}
	token, err := g.validate(origin, card, time.Now())
	if err != nil {
		return err
	}
	if grantFile != "-" {
		grantInfo, err := os.Stat(grantFile)
		if err != nil {
			return errors.New("private grant changed or disappeared")
		}
		for _, path := range append(append([]string{}, attach...), bodyFile) {
			if path == "" || path == "-" {
				continue
			}
			if i, e := os.Stat(path); e == nil && os.SameFile(i, grantInfo) {
				return errors.New("refusing to upload the private grant itself")
			}
		}
	}
	var body string
	if bodyFile != "" {
		var r io.Reader = os.Stdin
		if bodyFile != "-" {
			info, err := os.Stat(bodyFile)
			if err != nil || !info.Mode().IsRegular() {
				return errors.New("result body must be a readable regular file")
			}
			f, err := os.Open(bodyFile)
			if err != nil {
				return errors.New("cannot open result body")
			}
			defer f.Close()
			actual, err := f.Stat()
			if err != nil || !os.SameFile(info, actual) {
				return errors.New("result body changed while opening")
			}
			r = f
		}
		body, err = ReadBody(r)
		if err != nil {
			return err
		}
	}
	if strings.TrimSpace(body) == "" && len(attach) == 0 {
		return errors.New("provide nonempty result text or attachments")
	}
	if strings.Contains(body, token) {
		return errors.New("refusing to upload a result containing its grant secret")
	}
	c := &Client{origin: origin, token: token, http: &http.Client{Timeout: 6 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect refused") }}}
	var receipt jobReceipt
	if err = c.submitMultipart(context.Background(), "/api/v1/job-results/"+g.ID, [][2]string{{"card_id", card}, {"job_id", g.JobID}, {"return_revision", strconv.FormatInt(g.ReturnRevision, 10)}, {"issuer_id", g.Actor}, {"expires_ms", strconv.FormatInt(g.Expires, 10)}, {"body", body}}, attach, &receipt); err != nil {
		return err
	}
	cardURL := origin + "/cards/" + card
	if receipt.ID <= 0 || receipt.CardURL != cardURL || receipt.PostURL != fmt.Sprintf("%s?after=%d#post-%d", cardURL, receipt.ID-1, receipt.ID) || receipt.GrantID != g.ID || receipt.JobID != g.JobID || len(receipt.Attachments) != len(attach) || receipt.IssuerID != g.Actor || receipt.ExpiresUTC != g.ExpiresUTC {
		return errors.New("Wall returned an unexpected job receipt; retain files and retry unchanged")
	}
	if g.ReturnRevision != 0 && receipt.Disposition != "returned" && receipt.Disposition != "guard_rejected" || g.ReturnRevision == 0 && receipt.Disposition != "" {
		return errors.New("Wall returned an unexpected route disposition; retain files and review the original grant")
	}
	receipt.IssuerID = g.Actor
	receipt.ExpiresUTC = g.ExpiresUTC
	return json.NewEncoder(os.Stdout).Encode(receipt)
}
