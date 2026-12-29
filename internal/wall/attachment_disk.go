package wall

import (
	"errors"
	"fmt"
	"math"
	"os"
	"sync"
)

var errAttachmentDisk = errors.New("insufficient available disk space for attachment transfer")

// Admission is an estimate, not a promise of future free space. Track active
// requests across stores in this installation, keyed by physical volume.
type diskGate struct {
	mu     sync.Mutex
	active map[string]int64
	probe  func(string) (string, int64, error)
}

const attachmentDiskHeadroom int64 = 64 << 20

func newDiskGate() *diskGate { return &diskGate{active: map[string]int64{}, probe: diskAvailable} }
func (g *diskGate) reserve(path string, n int64) (func(), error) {
	if path == "" || n == 0 {
		return func() {}, nil
	}
	if n < 0 {
		return nil, errAttachmentDisk
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	volume, free, e := g.probe(path)
	if e != nil {
		return nil, fmt.Errorf("%w: storage capacity could not be measured", errAttachmentDisk)
	}
	if free < attachmentDiskHeadroom || g.active[volume] > free-attachmentDiskHeadroom || n > free-attachmentDiskHeadroom-g.active[volume] {
		return nil, errAttachmentDisk
	}
	g.active[volume] += n
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.active[volume] -= n
			if g.active[volume] == 0 {
				delete(g.active, volume)
			}
		})
	}, nil
}

// SQLite page allocation, journal/WAL and temporary duplicate attachment
// chunks can require more than the incoming payload. Conservative admission
// also leaves an independent 64MiB floor; external writers can still change
// capacity, so every actual write must handle SQLite/OS errors.
func dbAttachmentEstimate(n int64) int64 {
	if n <= 0 {
		return 0
	}
	if n > (math.MaxInt64-(8<<20))/3 {
		return math.MaxInt64
	}
	return 3*n + (8 << 20)
}
func (s *Store) reserveAttachmentDisk(dbBytes, tempBytes int64) (func(), error) {
	releaseDB, e := s.disk.reserve(s.diskPath, dbAttachmentEstimate(dbBytes))
	if e != nil {
		return nil, e
	}
	releaseTmp, e := s.disk.reserve(os.TempDir(), tempBytes)
	if e != nil {
		releaseDB()
		return nil, e
	}
	return func() { releaseTmp(); releaseDB() }, nil
}
