package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	tid = "6f1c2a1e-3b4d-4c5e-8f60-718293a4b5c6"
	fid = "0a1b2c3d-4e5f-4061-8273-8495a6b7c8d9"
)

func TestLocalStore(t *testing.T) {
	ctx := context.Background()
	st, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key := Key(tid, "import", fid)

	if _, _, err := st.Open(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("open missing: %v", err)
	}
	n, err := st.Put(ctx, key, strings.NewReader("hello"), 5)
	if err != nil || n != 5 {
		t.Fatalf("put: %d %v", n, err)
	}
	rc, size, err := st.Open(ctx, key)
	if err != nil || size != 5 {
		t.Fatalf("open: %d %v", size, err)
	}
	b, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(b) != "hello" {
		t.Fatalf("read %q", b)
	}

	// Oversize writes store nothing and keep the previous object.
	if _, err := st.Put(ctx, key, bytes.NewReader(make([]byte, 6)), 5); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversize: %v", err)
	}
	rc, size, _ = st.Open(ctx, key)
	_ = rc.Close()
	if size != 5 {
		t.Fatalf("previous object lost: %d", size)
	}
	entries, _ := os.ReadDir(filepath.Join(st.Dir, "tenants", tid, "import"))
	if len(entries) != 1 {
		t.Fatalf("temp files left behind: %v", entries)
	}

	for _, bad := range []string{"../etc/passwd", "tenants/" + tid + "/import/../../x", "tenants/x/import/" + fid, ""} {
		if _, err := st.Put(ctx, bad, strings.NewReader("x"), 1); err == nil {
			t.Fatalf("accepted key %q", bad)
		}
	}

	if err := st.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(ctx, key); err != nil {
		t.Fatalf("delete twice: %v", err)
	}
}

func TestSigner(t *testing.T) {
	s := NewSigner(bytes.Repeat([]byte{7}, 32))
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	key := Key(tid, "product_image", fid)

	tok, exp := s.Sign(Grant{Op: "get", Key: key, ContentType: "image/png", Inline: true}, 5*time.Minute)
	if !exp.Equal(now.Add(5 * time.Minute)) {
		t.Fatalf("exp %v", exp)
	}
	g, err := s.Verify(tok, "get")
	if err != nil || g.Key != key || g.ContentType != "image/png" || !g.Inline {
		t.Fatalf("verify: %+v %v", g, err)
	}
	if _, err := s.Verify(tok, "put"); !errors.Is(err, ErrBadToken) {
		t.Fatal("op not enforced")
	}

	payload, mac, _ := strings.Cut(tok, ".")
	other, _ := NewSigner(bytes.Repeat([]byte{8}, 32)).Sign(Grant{Op: "get", Key: key}, time.Hour)
	otherPayload, _, _ := strings.Cut(other, ".")
	for name, bad := range map[string]string{
		"tampered payload": otherPayload + "." + mac,
		"tampered mac":     payload + "." + strings.Repeat("A", len(mac)),
		"no separator":     payload,
		"empty":            "",
	} {
		if _, err := s.Verify(bad, "get"); !errors.Is(err, ErrBadToken) {
			t.Fatalf("%s accepted", name)
		}
	}

	now = now.Add(5 * time.Minute)
	if _, err := s.Verify(tok, "get"); !errors.Is(err, ErrBadToken) {
		t.Fatal("expired token accepted")
	}
}
