package reconcile

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// FileStore is a single-writer, local checkpoint file. The containing
// directory must already exist and be private (no group/other permissions).
// It contains task mappings/baselines/conflicts, never access credentials.
type FileStore struct {
	Path string
}

func (f FileStore) checkParent() error {
	if f.Path == "" {
		return ErrInvalid
	}
	d, err := os.Lstat(filepath.Dir(f.Path))
	if err != nil {
		return err
	}
	if !d.IsDir() || d.Mode().Perm()&0077 != 0 {
		return ErrInvalid
	}
	return nil
}
func (f FileStore) checkFile() error {
	fi, err := os.Lstat(f.Path)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0077 != 0 {
		return ErrInvalid
	}
	return nil
}
func (f FileStore) Load() (State, error) {
	if err := f.checkParent(); err != nil {
		return State{}, err
	}
	if err := f.checkFile(); errors.Is(err, os.ErrNotExist) {
		return newState(), nil
	} else if err != nil {
		return State{}, err
	}
	b, err := os.ReadFile(f.Path)
	if err != nil {
		return State{}, err
	}
	var s State
	if err = json.Unmarshal(b, &s); err != nil {
		return State{}, err
	}
	if s.Version != 1 || s.Bindings == nil || s.Cursors == nil {
		return State{}, ErrInvalid
	}
	return s, nil
}
func (f FileStore) Save(s State) error {
	if err := f.checkParent(); err != nil {
		return err
	}
	if err := f.checkFile(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if s.Version != 1 || s.Bindings == nil || s.Cursors == nil {
		return ErrInvalid
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(f.Path)
	tmp, err := os.CreateTemp(dir, ".reconcile-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err = tmp.Write(b); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), f.Path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
