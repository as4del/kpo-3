package persistence

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

var validID = regexp.MustCompile(`^[a-f0-9]{32}$`)

func ValidID(id string) bool { return validID.MatchString(id) }

func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

type Repository[T any] struct {
	dir string
	mu  sync.RWMutex
}

func New[T any](dir string) (*Repository[T], error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return &Repository[T]{dir: dir}, nil
}

func AtomicWrite(name string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(name), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), name)
}

func (r *Repository[T]) Put(id string, value T) error {
	if !ValidID(id) {
		return errors.New("invalid ID")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return AtomicWrite(filepath.Join(r.dir, id+".json"), b)
}

func (r *Repository[T]) Get(id string) (T, error) {
	var value T
	if !ValidID(id) {
		return value, os.ErrNotExist
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	b, err := os.ReadFile(filepath.Join(r.dir, id+".json"))
	if err == nil {
		err = json.Unmarshal(b, &value)
	}
	return value, err
}

func (r *Repository[T]) All() ([]T, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return nil, err
	}
	values := make([]T, 0)
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(r.dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var value T
		if err := json.Unmarshal(b, &value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, nil
}
