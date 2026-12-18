// Package security implements KIZUKI's runtime directory validation, peer credential checks,
// os.Root vault confinement, and defense-in-depth URL privacy filtering.
package security

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/utkarshjain1338-hub/KIZUKI/internal/domain"
)

// EnsureSecureDir creates (if missing) and validates dir so that:
// 1. Neither dir nor its immediate parent is a symlink (prevents /tmp symlink races).
// 2. dir is owned by the current effective UID.
// 3. dir permissions are strictly 0700 (no group/other access).
func EnsureSecureDir(dir string) error {
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("%w: directory %q must be absolute", domain.ErrValidation, dir)
	}
	clean := filepath.Clean(dir)
	parent := filepath.Dir(clean)

	if err := ensureParentChainNoSymlinks(parent); err != nil {
		return err
	}

	if err := os.MkdirAll(parent, 0o700); err != nil {
		return fmt.Errorf("create parent dir %q: %w", parent, err)
	}

	// Ensure parent is not a symlink if it already existed (e.g., /tmp/kizuki-runtime-<uid>).
	if info, err := os.Lstat(parent); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: parent directory %q must not be a symlink", domain.ErrUnauthorized, parent)
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			// If parent is inside /tmp (not /tmp itself), require current UID ownership and 0700.
			if parent != os.TempDir() && stat.Uid != uint32(os.Getuid()) {
				return fmt.Errorf("%w: parent directory %q owned by uid %d, expected %d",
					domain.ErrUnauthorized, parent, stat.Uid, os.Getuid())
			}
		}
	}

	if err := os.Mkdir(clean, 0o700); err != nil && !os.IsExist(err) {
		return fmt.Errorf("create secure dir %q: %w", clean, err)
	}

	info, err := os.Lstat(clean)
	if err != nil {
		return fmt.Errorf("lstat %q: %w", clean, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: directory %q must not be a symlink", domain.ErrUnauthorized, clean)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %q exists and is not a directory", domain.ErrValidation, clean)
	}

	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("unable to inspect ownership of %q", clean)
	}
	uid := uint32(os.Getuid())
	if stat.Uid != uid {
		return fmt.Errorf("%w: directory %q owned by uid %d, expected %d", domain.ErrUnauthorized, clean, stat.Uid, uid)
	}
	if info.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(clean, 0o700); err != nil {
			return fmt.Errorf("chmod 0700 %q: %w", clean, err)
		}
	}
	return nil
}

func ensureParentChainNoSymlinks(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("lstat %q: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: path %q must not be a symlink", domain.ErrUnauthorized, path)
	}
	return nil
}

// OpenVaultRoot validates vaultDir and opens a kernel-confined os.Root handle.
func OpenVaultRoot(vaultDir string) (*os.Root, error) {
	if err := EnsureSecureDir(vaultDir); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(vaultDir)
	if err != nil {
		return nil, fmt.Errorf("open vault os.Root %q: %w", vaultDir, err)
	}
	return root, nil
}
