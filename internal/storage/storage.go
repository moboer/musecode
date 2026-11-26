// Package storage is AD-06(b): a StorageProvider abstraction. Phase 1
// ships the local-disk implementation; MinIO/S3 plugs in behind the same
// interface in phase 3. Physical paths are never exposed to callers.
package storage

import (
	"os"
	"path/filepath"
	"strings"
)

type Provider interface {
	Put(key string, data []byte) error
	Get(key string) ([]byte, error)
	Delete(key string) error
}

type LocalProvider struct{ root string }

func NewLocal(root string) (*LocalProvider, error) {
	if err := os.MkdirAll(root, 0o750); err != nil {
		return nil, err
	}
	return &LocalProvider{root: root}, nil
}

func (p *LocalProvider) path(key string) string {
	clean := filepath.Clean("/" + key)
	return filepath.Join(p.root, strings.TrimPrefix(clean, "/"))
}

func (p *LocalProvider) Put(key string, data []byte) error {
	fp := p.path(key)
	if err := os.MkdirAll(filepath.Dir(fp), 0o750); err != nil {
		return err
	}
	return os.WriteFile(fp, data, 0o640)
}

func (p *LocalProvider) Get(key string) ([]byte, error) { return os.ReadFile(p.path(key)) }

func (p *LocalProvider) Delete(key string) error { return os.Remove(p.path(key)) }
