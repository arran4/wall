package wallclient

import (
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
func webLogin(origin, tenant string, noBrowser bool) (string, error) {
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
	if e := deviceRequest(ctx, h, origin, path+"start", struct{}{}, &start); e != nil {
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
