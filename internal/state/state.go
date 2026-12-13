package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/uDa4a100/claude-cage/internal/proc"
)

type State struct {
	CurrentRegion string    `json:"current_region"`
	SessionID     string    `json:"session_id"`
	Pid           int       `json:"pid"`
	Since         time.Time `json:"since"`
	Updated       time.Time `json:"updated"`
	Switches      int       `json:"switches"`
	LastReason    string    `json:"last_reason"`
}

type Store struct {
	mu  sync.Mutex
	dir string
	st  State
}

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{dir: dir}
	raw, err := os.ReadFile(s.path())
	if err == nil {
		_ = json.Unmarshal(raw, &s.st)
	}
	return s, nil
}

func (s *Store) path() string        { return filepath.Join(s.dir, "state.json") }
func (s *Store) JournalPath() string { return filepath.Join(s.dir, "journal.jsonl") }
func (s *Store) lockPath() string    { return filepath.Join(s.dir, "cage.pid") }

// AcquirePIDLock refuses a second supervisor for the same state dir.
// The returned release function removes the lock only if it is still ours.
func (s *Store) AcquirePIDLock() (func(), error) {
	raw, err := os.ReadFile(s.lockPath())
	if err == nil {
		if pid, perr := strconv.Atoi(strings.TrimSpace(string(raw))); perr == nil && pid > 0 && pid != os.Getpid() && proc.Alive(pid) {
			return nil, fmt.Errorf("another claude-cage is already running (pid %d)", pid)
		}
	}
	me := strconv.Itoa(os.Getpid())
	if err := os.WriteFile(s.lockPath(), []byte(me), 0o644); err != nil {
		return nil, fmt.Errorf("write lock: %w", err)
	}
	release := func() {
		raw, err := os.ReadFile(s.lockPath())
		if err == nil && strings.TrimSpace(string(raw)) == me {
			_ = os.Remove(s.lockPath())
		}
	}
	return release, nil
}

func (s *Store) Get() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st
}

func (s *Store) Update(fn func(*State)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.st)
	s.st.Updated = time.Now().UTC()
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	raw, err := json.MarshalIndent(s.st, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path())
}

func (s *Store) Journal(kind string, fields map[string]any) {
	ev := map[string]any{
		"ts":   time.Now().UTC().Format(time.RFC3339Nano),
		"kind": kind,
	}
	for k, v := range fields {
		ev[k] = v
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}
	f, err := os.OpenFile(s.JournalPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(raw, '\n'))
}
