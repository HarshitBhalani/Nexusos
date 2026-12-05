// Package storage keeps file contents (doc 02 §7). Keys are tenant-prefixed
// (tenants/{tenant_id}/{kind}/{file_id}); the database row in `files` is the
// source of truth for who may read a file. Clients never get a key alone: they
// get a short-lived signed URL (Signer) after a permission check.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

// ErrNotFound is returned when no object exists at the key.
var ErrNotFound = errors.New("storage: object not found")

// ErrTooLarge is returned when a write exceeds its limit; nothing is stored.
var ErrTooLarge = errors.New("storage: object exceeds the size limit")

// Store is the object store. Put replaces any existing object atomically.
type Store interface {
	Put(ctx context.Context, key string, r io.Reader, maxBytes int64) (int64, error)
	Open(ctx context.Context, key string) (io.ReadCloser, int64, error)
	Delete(ctx context.Context, key string) error
}

var keyPattern = regexp.MustCompile(`^tenants/[0-9a-f-]{36}/[a-z_]{2,32}/[0-9a-f-]{36}$`)

// ValidKey reports whether key has the tenant-prefixed shape. Keys are built
// by the server from UUIDs only, so path traversal is impossible by shape.
func ValidKey(key string) bool { return keyPattern.MatchString(key) }

// Key builds the storage key of a file.
func Key(tenantID, kind, fileID string) string {
	return "tenants/" + tenantID + "/" + kind + "/" + fileID
}

// Local stores objects as files under Dir. Suitable for development and a
// single-node deployment; it is not shared between hosts.
type Local struct{ Dir string }

func NewLocal(dir string) (*Local, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o750); err != nil {
		return nil, fmt.Errorf("storage dir: %w", err)
	}
	return &Local{Dir: abs}, nil
}

func (l *Local) path(key string) (string, error) {
	if !ValidKey(key) {
		return "", fmt.Errorf("storage: invalid key %q", key)
	}
	return filepath.Join(l.Dir, filepath.FromSlash(key)), nil
}

func (l *Local) Put(ctx context.Context, key string, r io.Reader, maxBytes int64) (int64, error) {
	p, err := l.path(key)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".upload-*")
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // no-op after a successful rename
	// Read one byte past the limit to detect oversize bodies.
	n, err := io.Copy(tmp, io.LimitReader(ctxReader{ctx, r}, maxBytes+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, err
	}
	if n > maxBytes {
		return 0, ErrTooLarge
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		return 0, err
	}
	return n, nil
}

func (l *Local) Open(_ context.Context, key string) (io.ReadCloser, int64, error) {
	p, err := l.path(key)
	if err != nil {
		return nil, 0, err
	}
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	return f, st.Size(), nil
}

func (l *Local) Delete(_ context.Context, key string) error {
	p, err := l.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// ctxReader stops a copy when the request is cancelled.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
