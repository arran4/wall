package wallclient

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/term"
)

func inputToken(reader io.Reader) (string, error) {
	b, e := io.ReadAll(io.LimitReader(reader, 1025))
	if e != nil || len(b) > 1024 {
		return "", errors.New("token unreadable")
	}
	value := strings.TrimSpace(string(b))
	if !tokenRE.MatchString(value) {
		return "", errors.New("invalid Wall CLI token format")
	}
	return value, nil
}

// AuthLogin is a subcommand `wall auth login` -- Save a verified owner CLI credential.
// Flags:
//
//	hostname: --hostname Wall HTTPS origin (or loopback development origin)
//	withToken: --with-token Read the token from stdin instead of a hidden terminal prompt
//	web: --web Authorize in the browser
//	noBrowser: --no-browser Print the browser URL without opening it
//	tenant: --tenant Explicit tenant ID for web login (empty for first account)
//	replace: --replace Explicitly replace a local credential for the same account (does not revoke the old token)
//	card: --card Request a single card ID or same-origin URL
//	allCards: --all-cards Explicitly request all-card scope for the limited owner CLI capabilities
//	permission: --permission Request append, read (attachments only), or append_read
//	duration: --duration Request 15m, 1h, 4h, 12h, 24h, 7d, 30d, 90d or 365d
//	deviceName: --device-name Request a descriptive device name (default hostname)
func AuthLogin(hostname string, withToken, replace, web, noBrowser bool, tenant, card string, allCards bool, permission, duration, deviceName string) error {
	origin, e := Origin(hostname)
	if e != nil {
		return e
	}
	requestFlags := card != "" || allCards || permission != "" || duration != "" || deviceName != ""
	if withToken && (web || noBrowser || tenant != "" || requestFlags) {
		return errors.New("choose web or token login, not both")
	}
	if noBrowser || tenant != "" || requestFlags {
		web = true
	}
	reader := bufio.NewReader(os.Stdin)
	interactive := term.IsTerminal(int(os.Stdin.Fd()))
	if !withToken && !web {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return errors.New("choose --web or --with-token for non-interactive login")
		}
		fmt.Fprint(os.Stderr, "Authenticate with: [1] Web (default) [2] Token: ")
		answer, err := reader.ReadString('\n')
		if err != nil {
			return errors.New("could not read login choice")
		}
		switch strings.TrimSpace(answer) {
		case "", "1":
			web = true
		case "2":
		default:
			return errors.New("unknown login choice")
		}
	}
	var token string
	var requested *deviceRequestDetails
	if web {
		var err error
		requested, err = requestedDevice(origin, card, permission, duration, deviceName, allCards, interactive, reader)
		if err != nil {
			return err
		}
		token, e = webLogin(origin, tenant, noBrowser, requested)
	} else if withToken {
		token, e = inputToken(os.Stdin)
	} else {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return errors.New("interactive token entry needs a terminal; use --with-token for protected stdin")
		}
		fmt.Fprint(os.Stderr, "Wall CLI token (input hidden): ")
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return errors.New("could not read token")
		}
		token, e = inputToken(strings.NewReader(string(b)))
	}
	if e != nil {
		return e
	}
	client, e := New(origin, token, nil)
	if e != nil {
		return e
	}
	saved := false
	if web {
		defer func() {
			if !saved {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if client.Revoke(ctx) != nil {
					fmt.Fprintln(os.Stderr, "Could not confirm revocation of the newly issued device token; revoke it in Wall Account settings.")
				}
			}
		}()
	}
	id, e := client.Identity(context.Background())
	if e != nil {
		return e
	}
	if web && id.TenantID != tenant {
		return errors.New("authenticated identity does not match browser login tenant")
	}
	if requested != nil {
		if (requested.Scope == "card" && id.Credential.CardID != requested.CardID) || id.Credential.Expires > time.Now().Add(time.Duration(requested.Minutes)*time.Minute+time.Minute).UnixMilli() {
			return errors.New("issued credential exceeds requested card or lifetime")
		}
		for _, scope := range id.Scope {
			if (scope == "post:append" && requested.Permission != "read") || (scope == "attachment:read" && requested.Permission != "append") {
				continue
			}
			return errors.New("issued credential exceeds requested capabilities")
		}
	}
	dir, e := ConfigDir()
	if e != nil {
		return e
	}
	if e = privateDir(dir, true); e != nil {
		return e
	}
	cred := Credential{Origin: origin, TenantID: id.TenantID, Account: id.Account, Token: token}
	existing, e := readCredential(filepath.Join(dir, filename(cred)))
	if e == nil && existing != cred && !replace {
		return errors.New("this Wall account already has a local credential; log out first or explicitly use --replace")
	}
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	if e == nil && existing != cred {
		fmt.Fprintln(os.Stderr, "Replacing local credential; revoke the previous device token in Wall if it is still active.")
	}
	if e = Save(dir, cred); e != nil {
		return e
	}
	saved = true
	return json.NewEncoder(os.Stdout).Encode(id)
}

func configured(host, account string) (string, Credential, *Client, error) {
	dir, e := ConfigDir()
	if e != nil {
		return "", Credential{}, nil, e
	}
	c, e := Load(dir, host, account)
	if e != nil {
		return "", Credential{}, nil, e
	}
	client, e := New(c.Origin, c.Token, nil)
	return dir, c, client, e
}

// AuthStatus is a subcommand `wall auth status` -- Show the verified account and scope, not the secret.
// Flags:
//
//	hostname: --hostname Wall HTTPS origin
//	account: --account Select a Wall account if multiple logins exist
func AuthStatus(hostname, account string) error {
	_, c, client, e := configured(hostname, account)
	if e != nil {
		return e
	}
	id, e := client.Identity(context.Background())
	if e != nil {
		return e
	}
	if id.TenantID != c.TenantID || id.Account != c.Account {
		return errors.New("authenticated identity does not match stored account")
	}
	return json.NewEncoder(os.Stdout).Encode(id)
}

// AuthLogout is a subcommand `wall auth logout` -- Revoke the credential and remove its local copy.
// Flags:
//
//	hostname: --hostname Wall HTTPS origin
//	account: --account Select a Wall account if multiple logins exist
//	localOnly: --local-only Explicitly remove only the local copy (for an already revoked or expired token)
func AuthLogout(hostname, account string, localOnly bool) error {
	dir, c, client, e := configured(hostname, account)
	if e != nil {
		return e
	}
	if !localOnly {
		if e = client.Revoke(context.Background()); e != nil {
			return fmt.Errorf("credential not removed; server revocation could not be confirmed: %w", e)
		}
	} else {
		fmt.Fprintln(os.Stderr, "Local copy only; revoke the device token in Wall if it is still active.")
	}
	return Remove(dir, c)
}

// PostAdd is a subcommand `wall post add` -- Append an owner comment with optional files.
// Flags:
//
//	hostname: --hostname Wall HTTPS origin (can be omitted with a canonical card URL)
//	account: --account Select a Wall account if multiple logins exist
//	bodyFile: --body-file Markdown file or - to read stdin
//	attach: --attach (type: []string) File to attach; repeat for multiple files
//	eventID: --event-id Stable event ID, identical for retries
//	card: @1 Card ID or canonical Wall card URL
func PostAdd(hostname, account, bodyFile string, attach []string, eventID, card string) error {
	if hostname == "" && strings.Contains(card, "://") {
		u, e := url.Parse(card)
		if e == nil && u.User == nil {
			hostname = u.Scheme + "://" + u.Host
		}
	}
	_, _, client, e := configured(hostname, account)
	if e != nil {
		return e
	}
	var body string
	if bodyFile == "-" {
		body, e = ReadBody(os.Stdin)
	} else if bodyFile != "" {
		info, err := os.Stat(bodyFile)
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("body file must be a readable regular file")
		}
		f, err := os.Open(bodyFile)
		if err != nil {
			return errors.New("could not open body file")
		}
		defer f.Close()
		actual, err := f.Stat()
		if err != nil || !actual.Mode().IsRegular() {
			return errors.New("body file changed or is not a regular file")
		}
		body, e = ReadBody(f)
	}
	if e != nil {
		return e
	}
	result, e := client.Append(context.Background(), card, body, eventID, attach)
	if e != nil {
		return e
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
