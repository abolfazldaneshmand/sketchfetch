package sketchfab

import (
	"crypto/sha1"
	"encoding/hex"
	"os"
	"path/filepath"
	"sync"
)

var (
	cacheMu  sync.RWMutex
	cacheDir string
)

// SetCacheDir enables the on-disk response cache at dir. An empty dir disables it.
func SetCacheDir(dir string) {
	cacheMu.Lock()
	cacheDir = dir
	cacheMu.Unlock()
}

func cacheFile(u string) string {
	cacheMu.RLock()
	dir := cacheDir
	cacheMu.RUnlock()
	if dir == "" {
		return ""
	}
	sum := sha1.Sum([]byte(u))
	return filepath.Join(dir, hex.EncodeToString(sum[:]))
}

func cacheGet(u string) ([]byte, bool) {
	p := cacheFile(u)
	if p == "" {
		return nil, false
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, false
	}
	return b, true
}

func cachePut(u string, b []byte) {
	p := cacheFile(u)
	if p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, p)
}
