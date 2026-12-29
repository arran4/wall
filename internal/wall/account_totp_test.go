package wall

import (
	"errors"
	"github.com/pquerna/otp/totp"
	"testing"
	"time"
)

func TestTOTPActivationRecoveryReplayAndRotation(t *testing.T) {
	s, now := newStore(t)
	if e := s.BootstrapAccount("fixture", "synthetic-password-123"); e != nil {
		t.Fatal(e)
	}
	old, session, e := s.LoginAccount("fixture", "synthetic-password-123")
	if e != nil {
		t.Fatal(e)
	}
	peer, peerSession, e := s.LoginAccount("fixture", "synthetic-password-123")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.beginTOTP(session, "wrong"); !errors.Is(e, ErrInvalid) {
		t.Fatal("invalid password accepted")
	}
	secret, e := s.beginTOTP(session, "synthetic-password-123")
	if e != nil {
		t.Fatal(e)
	}
	if s.hasTOTP() {
		t.Fatal("unverified factor enabled")
	}
	code, e := totp.GenerateCode(secret, *now)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.activateTOTP(peerSession, code); !errors.Is(e, ErrInvalid) {
		t.Fatal("challenge crossed sessions", e)
	}
	if _, _, e = s.activateTOTP(session, "invalid"); !errors.Is(e, ErrInvalid) {
		t.Fatal("invalid code accepted", e)
	}
	token, codes, e := s.activateTOTP(session, code)
	if e != nil || len(codes) != 10 || !s.hasTOTP() {
		t.Fatal("activation", e)
	}
	for _, tkn := range []string{old, peer} {
		if _, e = s.Session(tkn); e == nil {
			t.Fatal("old session remained active")
		}
	}
	active, e := s.Session(token)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.LoginAccount("fixture", "synthetic-password-123"); !errors.Is(e, ErrInvalid) {
		t.Fatal("password bypass", e)
	}
	if _, _, e = s.loginAccountWithFactor("fixture", "synthetic-password-123", code, sessionLifetime); !errors.Is(e, ErrInvalid) {
		t.Fatal("activation code replay", e)
	}
	if _, e = s.ChangeAccount(active, "synthetic-password-123", "renamed", "different-password-123", "different-password-123"); !errors.Is(e, ErrInvalid) {
		t.Fatal("factor bypass account rotation")
	}
	*now = now.Add(30 * time.Second)
	code, e = totp.GenerateCode(secret, *now)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.loginAccountWithFactor("fixture", "synthetic-password-123", code, sessionLifetime); e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.loginAccountWithFactor("fixture", "synthetic-password-123", code, sessionLifetime); !errors.Is(e, ErrInvalid) {
		t.Fatal("login replay", e)
	}
	var stored string
	if e = s.db.QueryRow("SELECT hash FROM account_recovery_codes WHERE hash=?", hash(codes[0])).Scan(&stored); e != nil || stored == codes[0] {
		t.Fatal("raw recovery code or missing hash", e)
	}
	if _, _, e = s.loginAccountWithFactor("fixture", "synthetic-password-123", codes[0], sessionLifetime); e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.loginAccountWithFactor("fixture", "synthetic-password-123", codes[0], sessionLifetime); !errors.Is(e, ErrInvalid) {
		t.Fatal("recovery replay", e)
	}
	if _, e = s.disableTOTP(active, "synthetic-password-123", ""); !errors.Is(e, ErrInvalid) {
		t.Fatal("factor removal bypass", e)
	}
	fresh, e := s.disableTOTP(active, "synthetic-password-123", codes[1])
	if e != nil || s.hasTOTP() {
		t.Fatal("disable", e)
	}
	if _, e = s.Session(token); e == nil {
		t.Fatal("old session survived disable")
	}
	if _, e = s.Session(fresh); e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.LoginAccount("fixture", "synthetic-password-123"); e != nil {
		t.Fatal(e)
	}
}
func TestTOTPEnrollmentExpiresAndTenantIsolation(t *testing.T) {
	s1, clock := newStore(t)
	s2, _ := newStore(t)
	for _, s := range []*Store{s1, s2} {
		if e := s.BootstrapAccount("same-fixture", "synthetic-password-123"); e != nil {
			t.Fatal(e)
		}
	}
	_, ss, e := s1.LoginAccount("same-fixture", "synthetic-password-123")
	if e != nil {
		t.Fatal(e)
	}
	_, ss2, e := s2.LoginAccount("same-fixture", "synthetic-password-123")
	if e != nil {
		t.Fatal(e)
	}
	secret, e := s1.beginTOTP(ss, "synthetic-password-123")
	if e != nil {
		t.Fatal(e)
	}
	code, e := totp.GenerateCode(secret, *clock)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = s2.activateTOTP(ss2, code); !errors.Is(e, ErrInvalid) {
		t.Fatal("foreign activation accepted", e)
	}
	*clock = clock.Add(11 * time.Minute)
	code, e = totp.GenerateCode(secret, *clock)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = s1.activateTOTP(ss, code); !errors.Is(e, ErrInvalid) {
		t.Fatal("expired pending accepted", e)
	}
	if s1.hasTOTP() || s2.hasTOTP() {
		t.Fatal("unverified factor active")
	}
}
