package chat

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	sbruntime "slimebot/internal/runtime"
	"slimebot/internal/tools"
)

const secretFileTTL = time.Hour
const secretDirPrefix = "slimebot-secret-"

// secretFileStore owns temporary credentials for one host process.
type secretFileStore struct {
	mu     sync.Mutex
	dirs   map[string]*time.Timer
	closed bool
	ttl    time.Duration
}

func secretStoreDirectory() (string, error) {
	return filepath.Abs(filepath.Join(sbruntime.SlimeBotHomeDir(), "runtime", "secrets"))
}

// sweepOrphanedSecretFiles removes expired submissions left by a host crash.
func (s *ChatService) SweepOrphanedSecretFiles() error {
	base, err := secretStoreDirectory()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(base)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	store := &s.agent.secrets
	store.mu.Lock()
	defer store.mu.Unlock()
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), secretDirPrefix) {
			continue
		}
		info, statErr := entry.Info()
		if statErr != nil {
			continue
		}
		dir := filepath.Join(base, entry.Name())
		if store.dirs[dir] != nil {
			continue
		}
		remaining := time.Until(info.ModTime().Add(secretFileTTL))
		if remaining > 0 {
			store.track(dir, remaining)
		} else if removeErr := os.RemoveAll(dir); removeErr != nil {
			err = errors.Join(err, removeErr)
			store.track(dir, time.Minute)
		}
	}
	return err
}

func (s *secretFileStore) save(request tools.SecretRequest, payload tools.SecretPayload) (map[string]string, error) {
	defer payload.Clear()
	if !request.ValidatePayload(payload) {
		return nil, errors.New("invalid secret submission")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("secret store closed")
	}
	base, err := secretStoreDirectory()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return nil, err
	}
	dir, err := makePrivateSecretDir(base)
	if err != nil {
		return nil, err
	}
	ttl := s.ttl
	if ttl <= 0 {
		ttl = secretFileTTL
	}
	// Track the directory even if a partial write and its immediate cleanup both fail.
	s.track(dir, ttl)
	files := make(map[string]string, len(payload))
	for name, value := range payload {
		if len(value) == 0 {
			continue
		}
		file, err := os.CreateTemp(dir, "value-")
		if err == nil {
			_, writeErr := file.Write(value)
			clear(value)
			err = errors.Join(writeErr, file.Close())
		}
		if err != nil {
			if os.RemoveAll(dir) == nil {
				s.dirs[dir].Stop()
				delete(s.dirs, dir)
			}
			return nil, err
		}
		files[name] = file.Name()
	}
	return files, nil
}

func (s *secretFileStore) track(dir string, ttl time.Duration) {
	if s.dirs == nil {
		s.dirs = make(map[string]*time.Timer)
	}
	s.dirs[dir] = time.AfterFunc(ttl, func() { s.expire(dir) })
}

func (s *secretFileStore) expire(dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirs[dir] == nil {
		return
	}
	if os.RemoveAll(dir) != nil && !s.closed {
		s.track(dir, time.Minute)
		return
	}
	delete(s.dirs, dir)
}

func (s *secretFileStore) cleanup() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	var cleanupErr error
	for dir, timer := range s.dirs {
		timer.Stop()
		if err := os.RemoveAll(dir); err != nil {
			cleanupErr = errors.Join(cleanupErr, err)
			continue
		}
		delete(s.dirs, dir)
	}
	return cleanupErr
}
