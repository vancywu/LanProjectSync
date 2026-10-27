package engine

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
)

type Cache struct{ db *bolt.DB }

type cacheRecord struct {
	pathKey [32]byte
	stamp   string
	hash    string
}

func OpenCache(data string) (*Cache, error) {
	path := filepath.Join(data, "scan-cache.bolt")
	db, e := bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second})
	if e == nil {
		return &Cache{db}, nil
	}
	// A truncated bolt file must not stop the whole application. Keep it for
	// diagnosis and start a fresh hash cache; hashes are rebuilt on the next scan.
	if _, statErr := os.Stat(path); statErr == nil {
		_ = os.Remove(path + ".corrupt")
		if os.Rename(path, path+".corrupt") == nil {
			if db, e = bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second}); e == nil {
				return &Cache{db}, nil
			}
		}
	}
	return nil, e
}

func (c *Cache) Close() {
	if c != nil {
		c.db.Close()
	}
}

func cachePathKey(path string) [32]byte {
	return sha256.Sum256([]byte(strings.ToLower(path)))
}

type cacheReader struct {
	mu    sync.RWMutex
	cache *Cache
	tx    *bolt.Tx
}

func (c *Cache) reader() *cacheReader {
	if c == nil {
		return nil
	}
	tx, err := c.db.Begin(false)
	if err != nil {
		return nil
	}
	return &cacheReader{cache: c, tx: tx}
}

func (r *cacheReader) close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.tx != nil {
		_ = r.tx.Rollback()
		r.tx = nil
	}
	r.mu.Unlock()
}

func (r *cacheReader) get(path string, stamp string) (string, bool) {
	if r == nil {
		return "", false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.tx == nil {
		return "", false
	}
	b := r.tx.Bucket([]byte("hashes-v2"))
	if b == nil {
		return "", false
	}
	key := cachePathKey(path)
	value := b.Get(key[:])
	if len(value) < len(stamp)+1+64 || value[len(stamp)] != '\n' || string(value[:len(stamp)]) != stamp {
		return "", false
	}
	hash := string(value[len(stamp)+1:])
	return hash, len(hash) == 64
}

// putBatch releases the long-lived read transaction before a bbolt commit.
// bbolt can need to remap its database file while committing; holding the scan
// snapshot across a whole directory walk can block this writer once its 2048
// record batch fills, eventually stalling the scan and hash queues.
func (r *cacheReader) putBatch(entries []cacheRecord) {
	if r == nil || r.cache == nil || len(entries) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tx != nil {
		_ = r.tx.Rollback()
		r.tx = nil
	}
	r.cache.putBatch(entries)
	r.tx, _ = r.cache.db.Begin(false)
}

func (c *Cache) putBatch(entries []cacheRecord) {
	if c == nil || len(entries) == 0 {
		return
	}
	_ = c.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists([]byte("hashes-v2"))
		if err != nil {
			return err
		}
		for _, entry := range entries {
			value := make([]byte, 0, len(entry.stamp)+1+len(entry.hash))
			value = append(value, entry.stamp...)
			value = append(value, '\n')
			value = append(value, entry.hash...)
			if err := b.Put(entry.pathKey[:], value); err != nil {
				return err
			}
		}
		return nil
	})
}
