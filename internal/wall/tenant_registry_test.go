package wall

import (
	"errors"
	"testing"
	"time"
)

func TestIndependentTenantInviteLifecycle(t *testing.T) {
	r, e := openTenantRegistry(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer r.close()
	now := time.Now()
	r.now = func() time.Time { return now }
	inv, token, e := r.createInvite(time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	var stored string
	if e = r.db.QueryRow("SELECT secret_hash FROM invites WHERE id=?", inv.ID).Scan(&stored); e != nil || stored == token || stored != hash(token) {
		t.Fatal("plaintext or invalid hash")
	}
	allow := func(name string) bool { return name != "existing" }
	if _, _, e = r.redeem(token, "existing", "synthetic-password-123", allow); !errors.Is(e, ErrConflict) {
		t.Fatal("duplicate account accepted", e)
	}
	id, s, e := r.redeem(token, "new-user", "synthetic-password-123", allow)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if !tenantKeyPattern.MatchString(id) || s.AccountName() != "new-user" {
		t.Fatal("wrong independent account")
	}
	if _, _, e = s.LoginAccount("new-user", "synthetic-password-123"); e != nil {
		t.Fatal(e)
	}
	if _, _, e = r.redeem(token, "second", "synthetic-password-123", allow); !errors.Is(e, ErrInvalid) {
		t.Fatal("invite replay accepted", e)
	}
	records, e := r.invites()
	if e != nil || len(records) != 1 || records[0].AcceptedTenant != id {
		t.Fatal("missing audit", e)
	}
	inv, token, e = r.createInvite(time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	if e = r.revokeInvite(inv.ID); e != nil {
		t.Fatal(e)
	}
	if _, _, e = r.redeem(token, "newer", "synthetic-password-123", allow); !errors.Is(e, ErrInvalid) {
		t.Fatal("revoked invite accepted", e)
	}
	_, token, e = r.createInvite(time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	now = now.Add(2 * time.Hour)
	if _, _, e = r.redeem(token, "newer", "synthetic-password-123", allow); !errors.Is(e, ErrInvalid) {
		t.Fatal("expired invite accepted", e)
	}
}

func TestInviteConcurrentRedemption(t *testing.T) {
	r, e := openTenantRegistry(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer r.close()
	_, token, e := r.createInvite(time.Hour)
	if e != nil {
		t.Fatal(e)
	}
	result := make(chan error, 2)
	for _, name := range []string{"first", "second"} {
		go func(name string) {
			_, s, e := r.redeem(token, name, "synthetic-password-123", func(string) bool { return true })
			if s != nil {
				s.Close()
			}
			result <- e
		}(name)
	}
	success, failure := 0, 0
	for range 2 {
		switch e := <-result; {
		case e == nil:
			success++
		case errors.Is(e, ErrInvalid):
			failure++
		default:
			t.Fatal(e)
		}
	}
	if success != 1 || failure != 1 {
		t.Fatal(success, failure)
	}
}
