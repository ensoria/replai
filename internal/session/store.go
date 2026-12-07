package session

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	idPrefix      = "s"
	idRandomBytes = 4

	stateExt = ".json"
	logExt   = ".jsonl"
	lockExt  = ".lock"

	filePerm = 0o644
)

// Store persists sessions as JSON files under <project>/.replai/sessions.
type Store struct {
	Dir string
}

// storedSession binds the replay state to the committed prefix of its JSONL
// history. A missing offset identifies a session written by an older version.
type storedSession struct {
	*State
	LogBytes *int64 `json:"log_bytes,omitempty"`
}

// NewStore returns a store rooted at dir.
func NewStore(dir string) *Store {
	return &Store{Dir: dir}
}

// Create allocates a new session.
func (s *Store) Create(projectDir string) (*State, error) {
	for {
		buf := make([]byte, idRandomBytes)
		if _, err := rand.Read(buf); err != nil {
			return nil, err
		}
		id := idPrefix + hex.EncodeToString(buf)
		if _, err := os.Stat(s.statePath(id)); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		// Reserve the ID even after end so waiters can keep using one lock inode.
		lock, err := os.OpenFile(s.lockPath(id), os.O_CREATE|os.O_EXCL|os.O_RDWR, filePerm)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		_ = lock.Close()

		st := &State{ID: id, CreatedAt: time.Now().UTC(), ProjectDir: projectDir, Entries: []*Entry{}}
		var offset int64
		if err := s.save(&storedSession{State: st, LogBytes: &offset}); err != nil {
			_ = os.Remove(s.lockPath(id))
			return nil, err
		}
		return st, nil
	}
}

// Load reads the committed session state under the session lock.
func (s *Store) Load(id string) (*State, error) {
	var state *State
	err := s.withSession(id, func(saved *storedSession) error {
		state = saved.State
		return nil
	})
	return state, err
}

// Save replaces an existing session state while preserving its committed log.
func (s *Store) Save(st *State) error {
	return s.withSession(st.ID, func(saved *storedSession) error {
		saved.State = st
		return s.save(saved)
	})
}

func (s *Store) load(id string) (*storedSession, error) {
	data, err := os.ReadFile(s.statePath(id))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, sessionNotFound(id)
		}
		return nil, err
	}
	saved := &storedSession{State: &State{}}
	if err := json.Unmarshal(data, saved); err != nil {
		return nil, fmt.Errorf("session %q is corrupted: %w", id, err)
	}
	if saved.ID != id || (saved.LogBytes != nil && *saved.LogBytes < 0) {
		return nil, fmt.Errorf("session %q has invalid state or history offset", id)
	}
	return saved, nil
}

func (s *Store) save(saved *storedSession) error {
	data, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, saved.ID+"-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.statePath(saved.ID))
}

// Delete ends the session under its lock. The lock file remains for waiters.
func (s *Store) Delete(id string) error {
	return s.withLock(id, func() error {
		if err := os.Remove(s.statePath(id)); err != nil {
			if os.IsNotExist(err) {
				return sessionNotFound(id)
			}
			return err
		}
		path := s.logPath(id)
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("session %q ended; could not remove history %s: %w", id, path, err)
		}
		return nil
	})
}

// WithLock updates the replay state under the session lock.
func (s *Store) WithLock(id string, fn func(st *State) error) error {
	return s.WithLockAndLog(id, func(st *State) (*LogRecord, error) { return nil, fn(st) })
}

// WithLockAndLog commits the state and log record together by replacing the
// state file only after the corresponding log data has been synced.
func (s *Store) WithLockAndLog(id string, fn func(st *State) (*LogRecord, error)) error {
	return s.withSession(id, func(saved *storedSession) error {
		if err := s.sealHistory(saved); err != nil {
			return err
		}
		rec, err := fn(saved.State)
		if err != nil {
			return err
		}
		if rec != nil {
			offset, err := s.appendLog(id, *saved.LogBytes, rec)
			if err != nil {
				return err
			}
			saved.LogBytes = &offset
		}
		return s.save(saved)
	})
}

// sealHistory commits the legacy history boundary before a writer can append
// bytes that a reader would otherwise mistake for an existing log record.
func (s *Store) sealHistory(saved *storedSession) error {
	if saved.LogBytes != nil {
		return nil
	}
	_, offset, err := s.readLog(saved)
	if err != nil {
		return err
	}
	saved.LogBytes = &offset
	return s.save(saved)
}

func (s *Store) withSession(id string, fn func(*storedSession) error) error {
	return s.withLock(id, func() error {
		saved, err := s.load(id)
		if err != nil {
			return err
		}
		return fn(saved)
	})
}

func (s *Store) withLock(id string, fn func() error) error {
	if !validID(id) {
		return sessionNotFound(id)
	}
	// Avoid creating lock files for IDs that do not exist. The operation
	// checks the state again under the lock, since end may run in between.
	if _, err := os.Stat(s.statePath(id)); err != nil {
		if os.IsNotExist(err) {
			return sessionNotFound(id)
		}
		return err
	}
	lock, err := os.OpenFile(s.lockPath(id), os.O_CREATE|os.O_RDWR, filePerm)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN) }()
	return fn()
}

func sessionNotFound(id string) error {
	return fmt.Errorf("session %q not found; run `replai session start` first", id)
}

func validID(id string) bool {
	suffix, ok := strings.CutPrefix(id, idPrefix)
	if !ok || len(suffix) != hex.EncodedLen(idRandomBytes) {
		return false
	}
	for _, digit := range suffix {
		if (digit < '0' || digit > '9') && (digit < 'a' || digit > 'f') {
			return false
		}
	}
	return true
}

// LogRecord is one line of the session JSONL log.
type LogRecord struct {
	Time   time.Time       `json:"time"`
	Input  string          `json:"input"`
	Output json.RawMessage `json:"output"`
}

// AppendLog commits one log record without changing the replay state.
func (s *Store) AppendLog(id string, rec *LogRecord) error {
	return s.WithLockAndLog(id, func(*State) (*LogRecord, error) { return rec, nil })
}

func (s *Store) appendLog(id string, offset int64, rec *LogRecord) (int64, error) {
	data, err := json.Marshal(rec)
	if err != nil {
		return 0, err
	}
	f, err := os.OpenFile(s.logPath(id), os.O_CREATE|os.O_APPEND|os.O_WRONLY, filePerm)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if info.Size() < offset {
		return 0, fmt.Errorf("session %q history is shorter than its committed size", id)
	}
	if info.Size() > offset {
		if err := f.Truncate(offset); err != nil {
			return 0, err
		}
	}
	n, err := f.Write(append(data, '\n'))
	if err != nil {
		return 0, err
	}
	if err := f.Sync(); err != nil {
		return 0, err
	}
	return offset + int64(n), f.Close()
}

// ReadLog returns the committed history under the session lock.
func (s *Store) ReadLog(id string) ([]json.RawMessage, error) {
	var records []json.RawMessage
	err := s.withSession(id, func(saved *storedSession) error {
		var err error
		records, _, err = s.readLog(saved)
		return err
	})
	return records, err
}

func (s *Store) readLog(saved *storedSession) ([]json.RawMessage, int64, error) {
	records := []json.RawMessage{}
	if saved.LogBytes != nil && *saved.LogBytes == 0 {
		return records, 0, nil
	}
	f, err := os.Open(s.logPath(saved.ID))
	if err != nil {
		if os.IsNotExist(err) && saved.LogBytes == nil {
			return records, 0, nil
		}
		return nil, 0, err
	}
	defer f.Close()

	var reader io.Reader = f
	if saved.LogBytes != nil {
		reader = io.LimitReader(f, *saved.LogBytes)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, 0, err
	}
	size := int64(len(data))
	if saved.LogBytes != nil && size != *saved.LogBytes {
		return nil, 0, fmt.Errorf("session %q history is shorter than its committed size", saved.ID)
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		return nil, 0, fmt.Errorf("session %q history ends with an incomplete record", saved.ID)
	}
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		if len(line) == 0 {
			continue
		}
		if !json.Valid(line) {
			return nil, 0, fmt.Errorf("session %q history contains an invalid JSON record", saved.ID)
		}
		records = append(records, json.RawMessage(line))
	}
	return records, size, nil
}

func (s *Store) statePath(id string) string { return filepath.Join(s.Dir, id+stateExt) }
func (s *Store) logPath(id string) string   { return filepath.Join(s.Dir, id+logExt) }
func (s *Store) lockPath(id string) string  { return filepath.Join(s.Dir, id+lockExt) }
