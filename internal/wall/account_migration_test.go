package wall

import (
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	wallDB "github.com/arran4/wall/internal/db"
	"github.com/pquerna/otp/totp"
)

func TestAccountFactorsMigrationRetainsIndependentAccounts(t *testing.T) {
	files, err := wallDB.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		t.Fatal(err)
	}
	previous := fstest.MapFS{}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".sql") || strings.HasSuffix(name, "_account_factors.sql") {
			continue
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			t.Fatal(err)
		}
		previous[name] = &fstest.MapFile{Data: data}
	}
	now := time.Unix(1700000000, 0)
	clock := func() time.Time { return now }
	const password = "synthetic-password-123"
	for i, username := range []string{"first-fixture", "second-fixture"} {
		filename := filepath.Join(t.TempDir(), "wall.sqlite")
		db, err := sql.Open("sqlite", filename)
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		if err := migrateStoreWith(db, previous); err != nil {
			t.Fatal(err)
		}
		credential, err := passwordHash(password)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO owner(id,password,username) VALUES(1,?,?)", credential, username); err != nil {
			t.Fatal(err)
		}
		token := strings.Repeat("a", 64)
		if _, err := db.Exec("INSERT INTO sessions VALUES(?,?,?)", hash(token), "fixture-csrf", now.Add(time.Hour).UnixMilli()); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		db, err = sql.Open("sqlite", filename)
		if err != nil {
			t.Fatal(err)
		}
		s, err := OpenStore(db, clock)
		if err != nil {
			t.Fatal(err)
		}
		if s.AccountName() != username || s.hasTOTP() {
			t.Fatal("account changed during migration")
		}
		preserved, err := s.Session(token)
		if err != nil || preserved.CSRF != "fixture-csrf" {
			t.Fatal("session changed", err)
		}
		_, session, err := s.LoginAccount(username, password)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			secret, err := s.beginTOTP(session, password)
			if err != nil {
				t.Fatal(err)
			}
			code, err := totp.GenerateCode(secret, now)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := s.activateTOTP(session, code); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		db, err = sql.Open("sqlite", filename)
		if err != nil {
			t.Fatal(err)
		}
		if err := migrateStoreWith(db, previous); err == nil {
			t.Fatal("downgrade allowed")
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		db, err = sql.Open("sqlite", filename)
		if err != nil {
			t.Fatal(err)
		}
		s, err = OpenStore(db, clock)
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = s.LoginAccount(username, password)
		if i == 0 && !errors.Is(err, ErrInvalid) {
			t.Fatal("factor bypass after restart", err)
		}
		if i == 1 && err != nil {
			t.Fatal("independent account login affected", err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
