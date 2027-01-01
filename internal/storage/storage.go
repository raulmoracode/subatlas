// Package storage resolves local directories and manages the desktop shortcut
// for subatlas.
package storage

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Environment bundles the OS-specific inputs used for path resolution so they
// can be simulated in tests.
type Environment struct {
	GOOS     string
	HomeDir  string
	Getenv   func(string) string
	ReadFile func(string) ([]byte, error)
	Stat     func(string) (os.FileInfo, error)
}

// SystemEnvironment returns an Environment backed by the real operating system.
func SystemEnvironment() Environment {
	return Environment{
		GOOS:     runtime.GOOS,
		Getenv:   os.Getenv,
		ReadFile: os.ReadFile,
		Stat:     os.Stat,
	}
}

// ResolveHome returns HomeDir when set, otherwise the user's home directory.
func (e Environment) ResolveHome() (string, error) {
	if e.HomeDir != "" {
		return e.HomeDir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	if home == "" {
		return "", errors.New("resolve home directory: empty home directory")
	}
	return home, nil
}

// ResolveBaseDir returns the absolute base directory: out when non-empty
// (expanding a leading "~/" or "~\" against home), otherwise <home>/subatlas.
func (e Environment) ResolveBaseDir(out string) (string, error) {
	home, err := e.ResolveHome()
	if err != nil {
		return "", fmt.Errorf("resolve base directory: %w", err)
	}
	if out == "" {
		out = filepath.Join(home, "subatlas")
	} else if strings.HasPrefix(out, "~/") || strings.HasPrefix(out, `~\`) {
		out = filepath.Join(home, out[2:])
	}
	abs, err := filepath.Abs(out)
	if err != nil {
		return "", fmt.Errorf("resolve base directory %q: %w", out, err)
	}
	return abs, nil
}

// ResolveDesktopDir returns the user's real desktop directory for the
// environment's operating system.
func (e Environment) ResolveDesktopDir() (string, error) {
	home, err := e.ResolveHome()
	if err != nil {
		return "", fmt.Errorf("resolve desktop directory: %w", err)
	}
	switch e.GOOS {
	case "windows":
		for _, key := range []string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial", "USERPROFILE"} {
			root := e.getenv(key)
			if root == "" {
				continue
			}
			candidate := filepath.Join(root, "Desktop")
			if e.isDir(candidate) {
				return candidate, nil
			}
		}
		return filepath.Join(home, "Desktop"), nil
	case "linux":
		return e.resolveLinuxDesktopDir(home), nil
	default:
		return filepath.Join(home, "Desktop"), nil
	}
}

func (e Environment) resolveLinuxDesktopDir(home string) string {
	configHome := e.getenv("XDG_CONFIG_HOME")
	if configHome == "" {
		configHome = filepath.Join(home, ".config")
	}
	data, err := e.readFile(filepath.Join(configHome, "user-dirs.dirs"))
	if err != nil {
		return filepath.Join(home, "Desktop")
	}
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if !strings.HasPrefix(line, "XDG_DESKTOP_DIR=") {
			continue
		}
		value := strings.TrimSpace(strings.TrimPrefix(line, "XDG_DESKTOP_DIR="))
		if len(value) >= 2 && strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`) {
			value = value[1 : len(value)-1]
		}
		value = strings.ReplaceAll(value, "${HOME}", home)
		value = strings.ReplaceAll(value, "$HOME", home)
		if value == "" || !filepath.IsAbs(value) {
			continue
		}
		value = filepath.Clean(value)
		if e.isDir(value) {
			return value
		}
	}
	return filepath.Join(home, "Desktop")
}

func (e Environment) getenv(key string) string {
	if e.Getenv == nil {
		return os.Getenv(key)
	}
	return e.Getenv(key)
}

func (e Environment) readFile(path string) ([]byte, error) {
	if e.ReadFile == nil {
		return os.ReadFile(path)
	}
	return e.ReadFile(path)
}

func (e Environment) isDir(path string) bool {
	info, err := e.stat(path)
	return err == nil && info != nil && info.IsDir()
}

func (e Environment) stat(path string) (os.FileInfo, error) {
	if e.Stat == nil {
		return os.Stat(path)
	}
	return e.Stat(path)
}

// EnsureBaseDir creates baseDir (mode 0755) when it does not exist yet.
func EnsureBaseDir(baseDir string) error {
	if strings.TrimSpace(baseDir) == "" {
		return errors.New("create base directory: empty path")
	}
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return fmt.Errorf("create base directory %q: %w", baseDir, err)
	}
	return nil
}

// ResetDomainDir recreates <baseDir>/<folderName> as an empty directory,
// preserving siblings. It never removes anything outside baseDir.
func ResetDomainDir(baseDir, folderName string) (string, error) {
	if strings.TrimSpace(baseDir) == "" {
		return "", errors.New("reset domain directory: base directory is empty")
	}
	if err := validateFolderName(folderName); err != nil {
		return "", fmt.Errorf("reset domain directory: %w", err)
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", fmt.Errorf("resolve base directory %q: %w", baseDir, err)
	}
	dir := filepath.Join(absBase, folderName)
	if !pathWithinBase(absBase, dir) {
		return "", fmt.Errorf("reset domain directory: %q escapes base directory %q", folderName, absBase)
	}
	if err := EnsureBaseDir(absBase); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	switch {
	case err == nil:
		if info.Mode()&os.ModeSymlink != 0 {
			// Remove only the link itself; its target is never touched.
			if err := os.Remove(dir); err != nil {
				return "", fmt.Errorf("remove domain symlink %q: %w", dir, err)
			}
		} else if err := os.RemoveAll(dir); err != nil {
			return "", fmt.Errorf("remove domain directory %q: %w", dir, err)
		}
	case !errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("inspect domain directory %q: %w", dir, err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create domain directory %q: %w", dir, err)
	}
	return dir, nil
}

func validateFolderName(folderName string) error {
	if folderName == "" {
		return errors.New("folder name is empty")
	}
	if folderName == "." || folderName == ".." {
		return fmt.Errorf("invalid folder name %q", folderName)
	}
	if strings.ContainsRune(folderName, 0) {
		return fmt.Errorf("invalid folder name %q: contains NUL", folderName)
	}
	if strings.ContainsAny(folderName, `/\`) {
		return fmt.Errorf("invalid folder name %q: contains path separator", folderName)
	}
	if strings.Contains(folderName, "..") {
		return fmt.Errorf("invalid folder name %q: contains \"..\"", folderName)
	}
	if filepath.IsAbs(folderName) || filepath.VolumeName(folderName) != "" || filepath.Base(folderName) != folderName {
		return fmt.Errorf("invalid folder name %q: must be a single path component", folderName)
	}
	return nil
}

func pathWithinBase(baseDir, target string) bool {
	rel, err := filepath.Rel(baseDir, target)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || filepath.IsAbs(rel) {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// ShortcutOptions configures EnsureShortcut.
type ShortcutOptions struct {
	GOOS       string
	DesktopDir string
	BaseDir    string
	// WindowsShortcut is injectable for tests. If nil, use PowerShell + WScript.Shell
	// with target/link passed via environment variables (no shell interpolation of paths).
	WindowsShortcut func(linkPath, targetPath string) error
}

// EnsureShortcut creates or updates the desktop shortcut named "subatlas" and
// returns its path. On Windows it creates <DesktopDir>/subatlas.lnk; elsewhere
// it maintains a symlink <DesktopDir>/subatlas pointing to BaseDir.
func EnsureShortcut(opts ShortcutOptions) (string, error) {
	if strings.TrimSpace(opts.DesktopDir) == "" {
		return "", errors.New("ensure shortcut: desktop directory is empty")
	}
	if strings.TrimSpace(opts.BaseDir) == "" {
		return "", errors.New("ensure shortcut: base directory is empty")
	}
	if opts.GOOS == "windows" {
		return ensureWindowsShortcut(opts)
	}
	return ensureSymlinkShortcut(opts)
}

func ensureWindowsShortcut(opts ShortcutOptions) (string, error) {
	if err := os.MkdirAll(opts.DesktopDir, 0o755); err != nil {
		return "", fmt.Errorf("create desktop directory %q: %w", opts.DesktopDir, err)
	}
	linkPath := filepath.Join(opts.DesktopDir, "subatlas.lnk")
	create := opts.WindowsShortcut
	if create == nil {
		create = createWindowsShortcut
	}
	if err := create(linkPath, opts.BaseDir); err != nil {
		return "", fmt.Errorf("create desktop shortcut %q: %w", linkPath, err)
	}
	return linkPath, nil
}

func createWindowsShortcut(linkPath, targetPath string) error {
	const script = `$ErrorActionPreference = 'Stop'
$shell = New-Object -ComObject WScript.Shell
$shortcut = $shell.CreateShortcut($env:SUBATLAS_LINK)
$shortcut.TargetPath = $env:SUBATLAS_TARGET
$shortcut.Save()
`
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "SUBATLAS_LINK="+linkPath, "SUBATLAS_TARGET="+targetPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		output := strings.TrimSpace(string(out))
		if output != "" {
			return fmt.Errorf("powershell shortcut creation failed: %w: %s", err, output)
		}
		return fmt.Errorf("powershell shortcut creation failed: %w", err)
	}
	return nil
}

func ensureSymlinkShortcut(opts ShortcutOptions) (string, error) {
	if err := os.MkdirAll(opts.DesktopDir, 0o755); err != nil {
		return "", fmt.Errorf("create desktop directory %q: %w", opts.DesktopDir, err)
	}
	linkPath := filepath.Join(opts.DesktopDir, "subatlas")
	info, err := os.Lstat(linkPath)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("inspect shortcut %q: %w", linkPath, err)
		}
		if err := os.Symlink(opts.BaseDir, linkPath); err != nil {
			return "", fmt.Errorf("create shortcut symlink %q: %w", linkPath, err)
		}
		return linkPath, nil
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return "", fmt.Errorf("shortcut path %q exists and is not a symlink; refusing to overwrite it", linkPath)
	}
	target, err := os.Readlink(linkPath)
	if err != nil {
		return "", fmt.Errorf("read shortcut symlink %q: %w", linkPath, err)
	}
	if linkTargetEquals(target, opts.DesktopDir, opts.BaseDir) {
		return linkPath, nil
	}
	if err := os.Remove(linkPath); err != nil {
		return "", fmt.Errorf("remove outdated shortcut symlink %q: %w", linkPath, err)
	}
	if err := os.Symlink(opts.BaseDir, linkPath); err != nil {
		return "", fmt.Errorf("create shortcut symlink %q: %w", linkPath, err)
	}
	return linkPath, nil
}

func linkTargetEquals(target, linkDir, baseDir string) bool {
	if target == baseDir {
		return true
	}
	resolved := target
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(linkDir, resolved)
	}
	return filepath.Clean(resolved) == filepath.Clean(baseDir)
}
