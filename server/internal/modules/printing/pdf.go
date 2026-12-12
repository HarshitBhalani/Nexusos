package printing

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
)

type PDFRenderer interface {
	RenderPDF(ctx context.Context, html string) ([]byte, error)
}

// ChromiumRenderer renders HTML to PDF using a local Chrome / Chromium / Edge binary.
type ChromiumRenderer struct {
	Binary string
}

func NewChromiumRenderer(binary string) *ChromiumRenderer {
	return &ChromiumRenderer{Binary: strings.TrimSpace(binary)}
}

func findBrowser(explicit string) (string, bool) {
	if explicit != "" {
		if _, err := os.Stat(explicit); err == nil {
			return explicit, true
		}
		if p, err := exec.LookPath(explicit); err == nil {
			return p, true
		}
	}
	if envBin := strings.TrimSpace(os.Getenv("CHROME_BIN")); envBin != "" {
		if _, err := os.Stat(envBin); err == nil {
			return envBin, true
		}
		if p, err := exec.LookPath(envBin); err == nil {
			return p, true
		}
	}
	for _, name := range []string{"google-chrome", "chromium", "chromium-browser", "chrome", "msedge"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, true
		}
	}
	for _, candidate := range []string{
		`C:\Program Files\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
		`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
		`/usr/bin/google-chrome`,
		`/usr/bin/chromium`,
		`/usr/bin/chromium-browser`,
	} {
		if _, err := os.Stat(candidate); err == nil {
			return candidate, true
		}
	}
	return "", false
}

func (c *ChromiumRenderer) RenderPDF(ctx context.Context, html string) ([]byte, error) {
	bin, ok := findBrowser(c.Binary)
	if !ok {
		return nil, apperr.New(apperr.KindUnavailable, "PDF_UNAVAILABLE",
			"Headless browser binary not available on this host for PDF generation.")
	}

	tmpDir, err := os.MkdirTemp("", "nexusos-print-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	htmlPath := filepath.Join(tmpDir, "doc.html")
	pdfPath := filepath.Join(tmpDir, "doc.pdf")
	profileDir := filepath.Join(tmpDir, "profile")
	if err := os.WriteFile(htmlPath, []byte(html), 0o600); err != nil {
		return nil, err
	}

	slash := filepath.ToSlash(htmlPath)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	fileURL := (&url.URL{Scheme: "file", Path: slash}).String()

	runCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, bin,
		"--headless=new",
		"--disable-gpu",
		"--no-sandbox",
		"--disable-dev-shm-usage",
		"--no-first-run",
		"--no-default-browser-check",
		"--no-pdf-header-footer",
		"--user-data-dir="+profileDir,
		"--print-to-pdf="+pdfPath,
		fileURL,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("chromium print-to-pdf: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	pdfBytes, err := os.ReadFile(pdfPath)
	if err != nil {
		return nil, fmt.Errorf("read generated pdf: %w", err)
	}
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
		return nil, fmt.Errorf("invalid pdf output generated")
	}
	return pdfBytes, nil
}
