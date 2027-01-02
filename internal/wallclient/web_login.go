package wallclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var deviceCodeRE = regexp.MustCompile("^[a-f0-9]{12}$")
var deviceVerifierRE = regexp.MustCompile("^[a-f0-9]{64}$")
var tenantRE = regexp.MustCompile("^[a-f0-9]{32}$")

func deviceRequest(ctx context.Context, h *http.Client, origin, path string, input, output any) error {
	b, e := json.Marshal(input)
	if e != nil {
		return errors.New("invalid device request")
	}
	req, e := http.NewRequestWithContext(ctx, "POST", origin+path, bytes.NewReader(b))
	if e != nil {
		return errors.New("invalid device origin")
	}
	req.Header.Set("Content-Type", "application/json")
	res, e := h.Do(req)
	if e != nil {
		return errors.New("could not reach Wall for browser login (redirects refused)")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("Wall browser login request failed (HTTP %d)", res.StatusCode)
	}
	data, e := io.ReadAll(io.LimitReader(res.Body, 16385))
	if e != nil || len(data) > 16384 || json.Unmarshal(data, output) != nil {
		return errors.New("invalid browser login response")
	}
	return nil
}

type deviceRequestDetails struct {
	Scope      string `json:"scope"`
	CardID     string `json:"card_id,omitempty"`
	Name       string `json:"name"`
	Permission string `json:"permission"`
	Minutes    int    `json:"lifetime_minutes"`
}

var deviceDurations = map[string]int{"15m": 15, "1h": 60, "4h": 240, "12h": 720, "24h": 1440, "7d": 10080, "30d": 43200, "90d": 129600, "365d": 525600}

func requestedDevice(origin, card, permission, duration, name string, allCards, interactive bool, reader *bufio.Reader) (*deviceRequestDetails, error) {
	explicit := card != "" || permission != "" || duration != "" || name != "" || allCards
	if !explicit && !interactive {
		return nil, nil
	} // Old headless workflow: guided browser entry.
	if card != "" && allCards {
		return nil, errors.New("choose a single card or --all-cards, never both")
	}
	prompt := func(message string) (string, error) {
		if !interactive {
			return "", errors.New("explicit device request requires card/all-cards, permission and duration")
		}
		fmt.Fprint(os.Stderr, message)
		answer, e := reader.ReadString('\n')
		if e != nil {
			return "", errors.New("could not read device request")
		}
		return strings.TrimSpace(answer), nil
	}
	if card == "" && !allCards {
		answer, e := prompt("Access scope: enter a card URL/ID, or type ALL for all cards (limited selected capabilities): ")
		if e != nil {
			return nil, e
		}
		if answer == "ALL" {
			allCards = true
		} else {
			card = answer
		}
	}
	if permission == "" {
		answer, e := prompt("Capability: append (information/files), read (attachments only), or append_read: ")
		if e != nil {
			return nil, e
		}
		permission = answer
	}
	if duration == "" {
		answer, e := prompt("Lifetime: 15m, 1h, 4h, 12h (short), 24h, 7d, 30d (mid), 90d, 365d (long): ")
		if e != nil {
			return nil, e
		}
		duration = answer
	}
	minutes, ok := deviceDurations[duration]
	if !ok {
		return nil, errors.New("choose an explicit supported lifetime with units")
	}
	if permission != "read" && permission != "append" && permission != "append_read" {
		return nil, errors.New("unsupported capability (current CLI supports append and attachment read only)")
	}
	if name == "" {
		name, _ = os.Hostname()
		if name == "" {
			name = "Wall CLI"
		}
	}
	scope := "all"
	id := ""
	if !allCards {
		scope = "card"
		var e error
		id, e = CardID(origin, card)
		if e != nil {
			return nil, e
		}
	}
	return &deviceRequestDetails{Scope: scope, CardID: id, Name: name, Permission: permission, Minutes: minutes}, nil
}
func webLogin(origin, tenant string, noBrowser bool, requested *deviceRequestDetails) (string, error) {
	prefix := ""
	if tenant != "" {
		if !tenantRE.MatchString(tenant) {
			return "", errors.New("invalid tenant ID")
		}
		prefix = "/t/" + tenant
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	h := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect refused") }}
	var start struct {
		Code     string `json:"user_code"`
		Verifier string `json:"device_verifier"`
		URL      string `json:"verification_url"`
		Tenant   string `json:"tenant_id"`
		Expires  int64  `json:"expires_ms"`
		Interval int    `json:"interval_seconds"`
	}
	path := prefix + "/api/v1/cli/device/"
	if e := deviceRequest(ctx, h, origin, path+"start", struct {
		Request *deviceRequestDetails `json:"request,omitempty"`
	}{requested}, &start); e != nil {
		return "", e
	}
	if !deviceCodeRE.MatchString(start.Code) || !deviceVerifierRE.MatchString(start.Verifier) || start.URL != origin+prefix+"/cli-login" || start.Tenant != tenant || start.Interval < 3 || start.Interval > 30 {
		return "", errors.New("Wall returned an invalid browser login challenge")
	}
	expires := time.UnixMilli(start.Expires)
	if !expires.After(time.Now()) || expires.After(time.Now().Add(11*time.Minute)) {
		return "", errors.New("Wall browser login expiry invalid; check system time")
	}
	request := map[string]string{"device_verifier": start.Verifier}
	acquired := false
	defer func() {
		if !acquired {
			c, done := context.WithTimeout(context.Background(), 3*time.Second)
			defer done()
			_ = deviceRequest(c, h, origin, path+"cancel", request, new(any))
		}
	}()
	fmt.Fprintf(os.Stderr, "Open %s and enter code %s. Expires in up to 10 minutes. Ctrl-C cancels.\n", start.URL, start.Code)
	if !noBrowser {
		var args []string
		switch runtime.GOOS {
		case "darwin":
			args = []string{"open", start.URL}
		case "linux", "freebsd", "openbsd", "netbsd":
			args = []string{"xdg-open", start.URL}
		}
		if len(args) > 0 {
			if cmd := exec.Command(args[0], args[1:]...); cmd.Start() == nil {
				go cmd.Wait()
			}
		}
	}
	ticker := time.NewTicker(time.Duration(start.Interval) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", errors.New("browser login cancelled or expired")
		case <-ticker.C:
		}
		if !time.Now().Before(expires) {
			return "", errors.New("browser login expired")
		}
		var response struct {
			State  string `json:"state"`
			Token  string `json:"token"`
			Tenant string `json:"tenant_id"`
		}
		if e := deviceRequest(ctx, h, origin, path+"exchange", request, &response); e != nil {
			return "", e
		}
		if response.Tenant != tenant {
			return "", errors.New("browser login tenant mismatch")
		}
		switch response.State {
		case "pending":
			if response.Token != "" {
				return "", errors.New("unexpected pending credential")
			}
		case "approved":
			if !tokenRE.MatchString(response.Token) {
				return "", errors.New("invalid issued credential")
			}
			acquired = true
			return response.Token, nil
		case "denied":
			return "", errors.New("browser login denied")
		case "expired":
			return "", errors.New("browser login expired")
		default:
			return "", errors.New("invalid browser login state")
		}
	}
}
