package wallclient

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func ConfigDir() (string, error) {
	d, e := os.UserConfigDir()
	if e != nil {
		return "", errors.New("cannot determine XDG configuration directory")
	}
	return filepath.Join(d, "wall"), nil
}

func privateDir(dir string, create bool) error {
	if create {
		if e := os.MkdirAll(dir, 0700); e != nil {
			return errors.New("could not create private Wall configuration directory")
		}
	}
	i, e := os.Lstat(dir)
	if e != nil {
		return e
	}
	if !i.IsDir() || i.Mode().Perm() != 0700 || i.Mode()&os.ModeSymlink != 0 {
		return errors.New("Wall configuration directory must be a private real directory (mode 0700)")
	}
	return nil
}

func filename(c Credential) string {
	h := sha256.Sum256([]byte(c.Origin + "\x00" + c.TenantID + "\x00" + c.Account))
	return "credential-" + hex.EncodeToString(h[:]) + ".json"
}
func validate(c Credential) error {
	o, e := Origin(c.Origin)
	if e != nil || o != c.Origin || !tokenRE.MatchString(c.Token) || strings.ContainsAny(c.Account, "\x00\r\n") || (c.TenantID != "" && !cardIDRE.MatchString(c.TenantID)) {
		return errors.New("invalid Wall credential record")
	}
	return nil
}
func Save(dir string, c Credential) error {
	if e := validate(c); e != nil {
		return e
	}
	if e := privateDir(dir, true); e != nil {
		return e
	}
	dest := filepath.Join(dir, filename(c))
	if i, e := os.Lstat(dest); e == nil && (!i.Mode().IsRegular() || i.Mode().Perm() != 0600) {
		return errors.New("refusing to replace an unsafe Wall credential file")
	} else if e != nil && !os.IsNotExist(e) {
		return e
	}
	f, e := os.CreateTemp(dir, ".credential-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = json.NewEncoder(f).Encode(c); e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return errors.New("could not save Wall credential")
	}
	if e = os.Rename(f.Name(), dest); e != nil {
		return errors.New("could not atomically store Wall credential")
	}
	root, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer root.Close()
	return root.Sync()
}
func readCredential(path string) (Credential, error) {
	var c Credential
	i, e := os.Lstat(path)
	if e != nil {
		return c, e
	}
	if !i.Mode().IsRegular() || i.Mode().Perm() != 0600 || i.Size() > 8192 {
		return c, errors.New("Wall credential file must be a private regular file (mode 0600)")
	}
	f, e := os.Open(path)
	if e != nil {
		return c, e
	}
	defer f.Close()
	actual, e := f.Stat()
	if e != nil || !os.SameFile(i, actual) {
		return c, errors.New("Wall credential changed while opening")
	}
	b, e := io.ReadAll(io.LimitReader(f, 8193))
	if e != nil || len(b) > 8192 || json.Unmarshal(b, &c) != nil {
		return c, errors.New("could not read Wall credential")
	}
	if e = validate(c); e != nil || filename(c) != filepath.Base(path) {
		return Credential{}, errors.New("Wall credential record does not match its host/account filename")
	}
	return c, nil
}
func Load(dir, origin, account string) (Credential, error) {
	o, e := Origin(origin)
	if e != nil {
		return Credential{}, e
	}
	if e = privateDir(dir, false); e != nil {
		return Credential{}, e
	}
	items, e := os.ReadDir(dir)
	if e != nil {
		return Credential{}, e
	}
	var matches []Credential
	for _, item := range items {
		if !strings.HasPrefix(item.Name(), "credential-") || !strings.HasSuffix(item.Name(), ".json") {
			continue
		}
		c, e := readCredential(filepath.Join(dir, item.Name()))
		if e != nil {
			return Credential{}, e
		}
		if c.Origin == o && (account == "" || c.Account == account) {
			matches = append(matches, c)
		}
	}
	if len(matches) == 0 {
		return Credential{}, errors.New("no Wall login for this origin/account")
	}
	if len(matches) > 1 {
		return Credential{}, fmt.Errorf("multiple Wall logins for this origin; specify --account")
	}
	return matches[0], nil
}
func Remove(dir string, c Credential) error {
	if e := validate(c); e != nil {
		return e
	}
	if e := privateDir(dir, false); e != nil {
		return e
	}
	path := filepath.Join(dir, filename(c))
	current, e := readCredential(path)
	if e != nil {
		return e
	}
	if current != c {
		return errors.New("Wall credential changed; will not remove it")
	}
	return os.Remove(path)
}
