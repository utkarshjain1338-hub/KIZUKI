package security

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/utkarshjain1338-hub/KIZUKI/internal/domain"
)

func TestEnsureSecureDir_RejectsSymlinksAndEnforces0700(t *testing.T) {
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	if err := os.Mkdir(realDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	linkDir := filepath.Join(base, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	if err := EnsureSecureDir(linkDir); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for symlink dir, got %v", err)
	}

	// Ensure realDir gets tightened to 0700.
	if err := EnsureSecureDir(realDir); err != nil {
		t.Fatalf("EnsureSecureDir(realDir): %v", err)
	}
	info, err := os.Stat(realDir)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("expected 0700 perm, got %o", info.Mode().Perm())
	}
}

func TestOpenVaultRoot_BlocksPathTraversal(t *testing.T) {
	vaultDir := filepath.Join(t.TempDir(), "vault")
	root, err := OpenVaultRoot(vaultDir)
	if err != nil {
		t.Fatalf("OpenVaultRoot: %v", err)
	}
	defer func() { _ = root.Close() }()

	if _, err := root.Open("../escape.txt"); err == nil {
		t.Fatalf("expected os.Root to block ../escape.txt")
	}
}

func TestPolicyEngine_DefenseInDepthAndScrubbing(t *testing.T) {
	pe, err := NewPolicyEngine(PolicyConfig{
		Mode:            "allowlist",
		AllowedDomains:  []string{"go.dev", "docs.python.org"},
		ExcludedDomains: []string{"mail.go.dev"},
		ExcludedRegexes: []string{`/private/`},
	})
	if err != nil {
		t.Fatalf("NewPolicyEngine: %v", err)
	}

	cases := []struct {
		name      string
		url       string
		incognito bool
		wantOK    bool
		wantURI   string
	}{
		{"incognito dropped", "https://go.dev/doc", true, false, ""},
		{"loopback blocked", "http://127.0.0.1:8080/admin", false, false, ""},
		{"rfc1918 blocked", "http://192.168.1.10/docs", false, false, ""},
		{"sensitive path blocked", "https://go.dev/login?next=/doc", false, false, ""},
		{"excluded subdomain", "https://mail.go.dev/inbox", false, false, ""},
		{"excluded regex", "https://go.dev/private/notes", false, false, ""},
		{"non-allowlisted", "https://example.com/article", false, false, ""},
		{"allowed + scrubbed", "https://pkg.go.dev/net/http?token=abc&utm_source=x&q=ServeMux#frag", false, true, "https://pkg.go.dev/net/http?q=ServeMux"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec := pe.Evaluate(tc.url, tc.incognito)
			if dec.Allowed != tc.wantOK {
				t.Fatalf("Allowed=%v (reason=%s), want %v", dec.Allowed, dec.Reason, tc.wantOK)
			}
			if tc.wantOK && dec.CanonicalURI != tc.wantURI {
				t.Fatalf("CanonicalURI=%q, want %q", dec.CanonicalURI, tc.wantURI)
			}
		})
	}
}
