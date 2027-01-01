package privacy

import (
	"container/list"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"io"
	"path/filepath"
)

const (
	smartCacheFile = "scan-cache-v1.bin"
	maxScanEntries = 20000
	maxScanHits    = 64000
	maxScanFile    = 8 << 20
)

// No original text, replacement values, or placeholders are written. Bind
// metadata to the model revision and authenticate it before using any hit.
type scanHit struct {
	Start, End int
	Kind       string
}
type scanEntry struct {
	Key  [32]byte
	Hits []scanHit
}
type scanCache struct {
	path    string
	aead    cipher.AEAD
	entries map[[32]byte]*list.Element
	recent  list.List
	hits    int
	dirty   bool
}

func (c *scanCache) init(path string, key []byte) {
	c.path = path
	c.entries = make(map[[32]byte]*list.Element)
	derive := hmac.New(sha256.New, key)
	derive.Write([]byte("slimebot/smart-scan/v1/" + modelRevision))
	block, _ := aes.NewCipher(derive.Sum(nil))
	c.aead, _ = cipher.NewGCMWithRandomNonce(block)
	f, _, err := openMappingFile(path, maxScanFile)
	if err != nil {
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxScanFile+1))
	if err != nil || len(data) > maxScanFile {
		return
	}
	plain, err := c.aead.Open(nil, nil, data, nil)
	if err != nil {
		return
	}
	var entries []scanEntry
	if json.Unmarshal(plain, &entries) != nil {
		return
	}
	for _, e := range entries {
		c.put(e.Key, e.Hits)
	}
	c.dirty = false
}

func (c *scanCache) get(key [32]byte) ([]scanHit, bool) {
	e := c.entries[key]
	if e == nil {
		return nil, false
	}
	c.recent.MoveToBack(e)
	return e.Value.(scanEntry).Hits, true
}

func (c *scanCache) put(key [32]byte, hits []scanHit) {
	if _, ok := c.entries[key]; ok {
		return
	}
	c.dirty = true
	c.entries[key] = c.recent.PushBack(scanEntry{key, hits})
	c.hits += len(hits)
	for len(c.entries) > maxScanEntries || c.hits > maxScanHits {
		old := c.recent.Remove(c.recent.Front()).(scanEntry)
		delete(c.entries, old.Key)
		c.hits -= len(old.Hits)
	}
}

// Only the scanner worker writes. Snapshot immutable results under the lock,
// then do the encoding and atomic replacement outside it.
func (s *smartScanner) flush() {
	s.mu.Lock()
	c := &s.cache
	if !c.dirty {
		s.mu.Unlock()
		return
	}
	entries := make([]scanEntry, 0, len(c.entries))
	for e := c.recent.Front(); e != nil; e = e.Next() {
		entries = append(entries, e.Value.(scanEntry))
	}
	s.mu.Unlock()
	data, err := json.Marshal(entries)
	if err != nil || len(data)+c.aead.Overhead() > maxScanFile {
		return
	}
	encrypted := c.aead.Seal(nil, nil, data, nil)
	dir := filepath.Dir(c.path)
	if err := (&mappingDisk{dir: dir}).write(filepath.Base(c.path), encrypted); err == nil {
		c.dirty = false
	}
}
