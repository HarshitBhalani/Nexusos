// Package buildinfo holds values injected at build time via -ldflags.
package buildinfo

// Set with: -ldflags "-X github.com/nexusos/nexusos/server/internal/platform/buildinfo.Version=1.2.3"
var (
	Version = "dev"
	Commit  = "none"
)
