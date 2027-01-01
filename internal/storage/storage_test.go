package storage

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type fakeFileInfo struct {
	name string
	dir  bool
}

func (f fakeFileInfo) Name() string       { return f.name }
func (f fakeFileInfo) Size() int64        { return 0 }
func (f fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f fakeFileInfo) Sys() any           { return nil }
func (f fakeFileInfo) IsDir() bool        { return f.dir }
func (f fakeFileInfo) Mode() fs.FileMode {
	if f.dir {
		return fs.ModeDir | 0o755
	}
	return 0o644
}

func requireHomeUnset(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("HOME-based UserHomeDir error simulation is unix-specific")
	}
	t.Setenv("HOME", "")
}

func TestSystemEnvironment(t *testing.T) {
	env := SystemEnvironment()
	if env.GOOS != runtime.GOOS {
		t.Errorf("GOOS = %q, want %q", env.GOOS, runtime.GOOS)
	}
	if env.Getenv == nil || env.ReadFile == nil || env.Stat == nil {
		t.Errorf("SystemEnvironment returned nil function fields: %+v", env)
	}
	if env.HomeDir != "" {
		t.Errorf("HomeDir = %q, want empty (resolved lazily)", env.HomeDir)
	}
}

func TestResolveHome(t *testing.T) {
	t.Run("explicit home wins", func(t *testing.T) {
		t.Setenv("HOME", filepath.Join(t.TempDir(), "env-home"))
		env := Environment{HomeDir: "/explicit/home"}
		got, err := env.ResolveHome()
		if err != nil || got != "/explicit/home" {
			t.Fatalf("ResolveHome() = (%q, %v), want (%q, nil)", got, err, "/explicit/home")
		}
	})

	t.Run("falls back to os.UserHomeDir", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("HOME override not portable to windows")
		}
		want := t.TempDir()
		t.Setenv("HOME", want)
		got, err := Environment{}.ResolveHome()
		if err != nil || got != want {
			t.Fatalf("ResolveHome() = (%q, %v), want (%q, nil)", got, err, want)
		}
	})

	t.Run("errors when home is empty", func(t *testing.T) {
		requireHomeUnset(t)
		got, err := Environment{}.ResolveHome()
		if err == nil {
			t.Fatalf("ResolveHome() = (%q, nil), want error", got)
		}
	})
}

func TestResolveBaseDir(t *testing.T) {
	home := t.TempDir()
	env := Environment{HomeDir: home}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd() error = %v", err)
	}

	cases := []struct {
		name string
		out  string
		want string
	}{
		{name: "default", out: "", want: filepath.Join(home, "subatlas")},
		{name: "absolute out", out: filepath.Join(home, "custom", "out"), want: filepath.Join(home, "custom", "out")},
		{name: "relative out", out: "relative-out", want: filepath.Join(wd, "relative-out")},
		{name: "tilde slash", out: "~/reports", want: filepath.Join(home, "reports")},
		{name: "tilde backslash", out: `~\reports`, want: filepath.Join(home, "reports")},
		{name: "tilde only dir", out: "~/", want: filepath.Clean(home)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := env.ResolveBaseDir(tc.out)
			if err != nil {
				t.Fatalf("ResolveBaseDir(%q) error = %v", tc.out, err)
			}
			if got != tc.want {
				t.Errorf("ResolveBaseDir(%q) = %q, want %q", tc.out, got, tc.want)
			}
			if !filepath.IsAbs(got) {
				t.Errorf("ResolveBaseDir(%q) = %q, want absolute path", tc.out, got)
			}
		})
	}

	t.Run("home error", func(t *testing.T) {
		requireHomeUnset(t)
		_, err := Environment{}.ResolveBaseDir("")
		if err == nil {
			t.Fatal("ResolveBaseDir() error = nil, want error when home cannot be resolved")
		}
	})
}

func TestResolveDesktopDirDarwinAndOthers(t *testing.T) {
	home := t.TempDir()
	for _, goos := range []string{"darwin", "freebsd"} {
		t.Run(goos, func(t *testing.T) {
			env := Environment{GOOS: goos, HomeDir: home}
			got, err := env.ResolveDesktopDir()
			if err != nil {
				t.Fatalf("ResolveDesktopDir() error = %v", err)
			}
			want := filepath.Join(home, "Desktop")
			if got != want {
				t.Errorf("ResolveDesktopDir() = %q, want %q", got, want)
			}
		})
	}
}

func writeUserDirs(t *testing.T, configDir, content string) {
	t.Helper()
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) error = %v", configDir, err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "user-dirs.dirs"), []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(user-dirs.dirs) error = %v", err)
	}
}

func TestResolveDesktopDirLinuxXDG(t *testing.T) {
	home := t.TempDir()
	desktop := filepath.Join(home, "Escritorio")
	if err := os.MkdirAll(desktop, 0o755); err != nil {
		t.Fatalf("MkdirAll(desktop) error = %v", err)
	}

	t.Run("dollar HOME expansion", func(t *testing.T) {
		configDir := t.TempDir()
		writeUserDirs(t, configDir, "# comment\n  XDG_DESKTOP_DIR=\"$HOME/Escritorio\"  \n")
		env := Environment{
			GOOS:    "linux",
			HomeDir: home,
			Getenv: func(key string) string {
				if key == "XDG_CONFIG_HOME" {
					return configDir
				}
				return ""
			},
		}
		got, err := env.ResolveDesktopDir()
		if err != nil || got != desktop {
			t.Fatalf("ResolveDesktopDir() = (%q, %v), want (%q, nil)", got, err, desktop)
		}
	})

	t.Run("braced HOME expansion", func(t *testing.T) {
		configDir := t.TempDir()
		writeUserDirs(t, configDir, "XDG_DESKTOP_DIR=\"${HOME}/Escritorio\"\n")
		env := Environment{
			GOOS:    "linux",
			HomeDir: home,
			Getenv:  func(string) string { return configDir },
		}
		got, err := env.ResolveDesktopDir()
		if err != nil || got != desktop {
			t.Fatalf("ResolveDesktopDir() = (%q, %v), want (%q, nil)", got, err, desktop)
		}
	})

	t.Run("default config location", func(t *testing.T) {
		writeUserDirs(t, filepath.Join(home, ".config"), "XDG_DESKTOP_DIR=\"$HOME/Escritorio\"\n")
		env := Environment{
			GOOS:    "linux",
			HomeDir: home,
			Getenv:  func(string) string { return "" },
		}
		got, err := env.ResolveDesktopDir()
		if err != nil || got != desktop {
			t.Fatalf("ResolveDesktopDir() = (%q, %v), want (%q, nil)", got, err, desktop)
		}
	})

	t.Run("missing config falls back", func(t *testing.T) {
		configDir := t.TempDir()
		env := Environment{
			GOOS:    "linux",
			HomeDir: home,
			Getenv: func(key string) string {
				if key == "XDG_CONFIG_HOME" {
					return configDir
				}
				return ""
			},
		}
		got, err := env.ResolveDesktopDir()
		if err != nil || got != filepath.Join(home, "Desktop") {
			t.Fatalf("ResolveDesktopDir() = (%q, %v), want fallback", got, err)
		}
	})

	t.Run("relative value ignored", func(t *testing.T) {
		configDir := t.TempDir()
		writeUserDirs(t, configDir, "XDG_DESKTOP_DIR=\"Escritorio\"\n")
		env := Environment{
			GOOS:    "linux",
			HomeDir: home,
			Getenv:  func(string) string { return configDir },
		}
		got, err := env.ResolveDesktopDir()
		if err != nil || got != filepath.Join(home, "Desktop") {
			t.Fatalf("ResolveDesktopDir() = (%q, %v), want fallback", got, err)
		}
	})

	t.Run("empty value ignored", func(t *testing.T) {
		configDir := t.TempDir()
		writeUserDirs(t, configDir, "XDG_DESKTOP_DIR=\"\"\n")
		env := Environment{
			GOOS:    "linux",
			HomeDir: home,
			Getenv:  func(string) string { return configDir },
		}
		got, err := env.ResolveDesktopDir()
		if err != nil || got != filepath.Join(home, "Desktop") {
			t.Fatalf("ResolveDesktopDir() = (%q, %v), want fallback", got, err)
		}
	})

	t.Run("missing directory falls back", func(t *testing.T) {
		configDir := t.TempDir()
		writeUserDirs(t, configDir, "XDG_DESKTOP_DIR=\"$HOME/DoesNotExist\"\n")
		env := Environment{
			GOOS:    "linux",
			HomeDir: home,
			Getenv:  func(string) string { return configDir },
		}
		got, err := env.ResolveDesktopDir()
		if err != nil || got != filepath.Join(home, "Desktop") {
			t.Fatalf("ResolveDesktopDir() = (%q, %v), want fallback", got, err)
		}
	})

	t.Run("file instead of directory falls back", func(t *testing.T) {
		configDir := t.TempDir()
		notDir := filepath.Join(home, "NotADir")
		if err := os.WriteFile(notDir, []byte("file"), 0o644); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		writeUserDirs(t, configDir, "XDG_DESKTOP_DIR=\"$HOME/NotADir\"\n")
		env := Environment{
			GOOS:    "linux",
			HomeDir: home,
			Getenv:  func(string) string { return configDir },
		}
		got, err := env.ResolveDesktopDir()
		if err != nil || got != filepath.Join(home, "Desktop") {
			t.Fatalf("ResolveDesktopDir() = (%q, %v), want fallback", got, err)
		}
	})

	t.Run("injected ReadFile and Stat", func(t *testing.T) {
		configPath := filepath.Join(t.TempDir(), "user-dirs.dirs")
		fakeDesktop := filepath.Join(home, "VirtualDesktop")
		statCalls := 0
		env := Environment{
			GOOS:    "linux",
			HomeDir: home,
			Getenv: func(key string) string {
				if key == "XDG_CONFIG_HOME" {
					return filepath.Dir(configPath)
				}
				return ""
			},
			ReadFile: func(path string) ([]byte, error) {
				if path != configPath {
					return nil, fs.ErrNotExist
				}
				return []byte("XDG_DESKTOP_DIR=\"$HOME/VirtualDesktop\"\n"), nil
			},
			Stat: func(path string) (os.FileInfo, error) {
				statCalls++
				if path == fakeDesktop {
					return fakeFileInfo{name: "VirtualDesktop", dir: true}, nil
				}
				return nil, fs.ErrNotExist
			},
		}
		got, err := env.ResolveDesktopDir()
		if err != nil || got != fakeDesktop {
			t.Fatalf("ResolveDesktopDir() = (%q, %v), want (%q, nil)", got, err, fakeDesktop)
		}
		if statCalls != 1 {
			t.Errorf("Stat calls = %d, want 1", statCalls)
		}
	})
}

func TestResolveDesktopDirLinuxMissingFunctions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")

	env := Environment{GOOS: "linux", HomeDir: home}
	got, err := env.ResolveDesktopDir()
	if err != nil || got != filepath.Join(home, "Desktop") {
		t.Fatalf("ResolveDesktopDir() with nil funcs = (%q, %v), want fallback", got, err)
	}

	// Fallback defaults must use os.Getenv/os.ReadFile/os.Stat when fields are nil.
	desktop := filepath.Join(home, "Escritorio")
	if err := os.MkdirAll(desktop, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	configDir := t.TempDir()
	writeUserDirs(t, configDir, "XDG_DESKTOP_DIR=\"$HOME/Escritorio\"\n")
	t.Setenv("XDG_CONFIG_HOME", configDir)

	got, err = env.ResolveDesktopDir()
	if err != nil || got != desktop {
		t.Fatalf("ResolveDesktopDir() with nil funcs and real config = (%q, %v), want (%q, nil)", got, err, desktop)
	}
}

func TestResolveDesktopDirWindows(t *testing.T) {
	home := t.TempDir()
	oneDrive := t.TempDir()
	if err := os.MkdirAll(filepath.Join(oneDrive, "Desktop"), 0o755); err != nil {
		t.Fatalf("MkdirAll(OneDrive Desktop) error = %v", err)
	}
	userProfile := t.TempDir()
	if err := os.MkdirAll(filepath.Join(userProfile, "Desktop"), 0o755); err != nil {
		t.Fatalf("MkdirAll(userProfile Desktop) error = %v", err)
	}

	mapEnv := func(values map[string]string) func(string) string {
		return func(key string) string { return values[key] }
	}

	t.Run("prefers existing OneDrive desktop", func(t *testing.T) {
		env := Environment{
			GOOS:    "windows",
			HomeDir: home,
			Getenv: mapEnv(map[string]string{
				"OneDrive":    oneDrive,
				"USERPROFILE": userProfile,
			}),
		}
		got, err := env.ResolveDesktopDir()
		want := filepath.Join(oneDrive, "Desktop")
		if err != nil || got != want {
			t.Fatalf("ResolveDesktopDir() = (%q, %v), want (%q, nil)", got, err, want)
		}
	})

	t.Run("skips missing OneDrive and uses USERPROFILE", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing")
		consumer := filepath.Join(t.TempDir(), "missing-consumer")
		commercial := filepath.Join(t.TempDir(), "missing-commercial")
		env := Environment{
			GOOS:    "windows",
			HomeDir: home,
			Getenv: mapEnv(map[string]string{
				"OneDrive":           missing,
				"OneDriveConsumer":   consumer,
				"OneDriveCommercial": commercial,
				"USERPROFILE":        userProfile,
			}),
		}
		got, err := env.ResolveDesktopDir()
		want := filepath.Join(userProfile, "Desktop")
		if err != nil || got != want {
			t.Fatalf("ResolveDesktopDir() = (%q, %v), want (%q, nil)", got, err, want)
		}
	})

	t.Run("all candidates missing falls back to home Desktop without stat", func(t *testing.T) {
		statCalls := 0
		env := Environment{
			GOOS:    "windows",
			HomeDir: home,
			Getenv: mapEnv(map[string]string{
				"OneDrive":           filepath.Join(home, "no-onedrive"),
				"OneDriveConsumer":   filepath.Join(home, "no-consumer"),
				"OneDriveCommercial": filepath.Join(home, "no-commercial"),
				"USERPROFILE":        filepath.Join(home, "no-profile"),
			}),
			Stat: func(string) (os.FileInfo, error) {
				statCalls++
				return nil, fs.ErrNotExist
			},
		}
		got, err := env.ResolveDesktopDir()
		want := filepath.Join(home, "Desktop")
		if err != nil || got != want {
			t.Fatalf("ResolveDesktopDir() = (%q, %v), want (%q, nil)", got, err, want)
		}
		if statCalls != 4 {
			t.Errorf("Stat calls = %d, want 4", statCalls)
		}
	})

	t.Run("injected Stat decides existing directory", func(t *testing.T) {
		virtualOneDrive := filepath.Join(home, "virtual-onedrive")
		virtualConsumer := filepath.Join(home, "virtual-consumer")
		want := filepath.Join(virtualConsumer, "Desktop")
		env := Environment{
			GOOS:    "windows",
			HomeDir: home,
			Getenv: mapEnv(map[string]string{
				"OneDrive":         virtualOneDrive,
				"OneDriveConsumer": virtualConsumer,
			}),
			Stat: func(path string) (os.FileInfo, error) {
				switch path {
				case filepath.Join(virtualOneDrive, "Desktop"):
					return nil, fs.ErrNotExist
				case want:
					return fakeFileInfo{name: "Desktop", dir: true}, nil
				default:
					return nil, fs.ErrNotExist
				}
			},
		}
		got, err := env.ResolveDesktopDir()
		if err != nil || got != want {
			t.Fatalf("ResolveDesktopDir() = (%q, %v), want (%q, nil)", got, err, want)
		}
	})

	t.Run("nil functions do not panic", func(t *testing.T) {
		for _, key := range []string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial", "USERPROFILE"} {
			t.Setenv(key, "")
		}
		env := Environment{GOOS: "windows", HomeDir: home}
		got, err := env.ResolveDesktopDir()
		want := filepath.Join(home, "Desktop")
		if err != nil || got != want {
			t.Fatalf("ResolveDesktopDir() = (%q, %v), want (%q, nil)", got, err, want)
		}
	})
}

func TestEnsureBaseDir(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "a", "b", "base")
	if err := EnsureBaseDir(base); err != nil {
		t.Fatalf("EnsureBaseDir() error = %v", err)
	}
	info, err := os.Stat(base)
	if err != nil || !info.IsDir() {
		t.Fatalf("base directory not created: info=%v err=%v", info, err)
	}
	if err := EnsureBaseDir(base); err != nil {
		t.Fatalf("EnsureBaseDir() on existing dir error = %v", err)
	}

	t.Run("empty path rejected", func(t *testing.T) {
		if err := EnsureBaseDir(""); err == nil {
			t.Fatal("EnsureBaseDir(\"\") error = nil, want error")
		}
	})

	t.Run("file at path returns wrapped error", func(t *testing.T) {
		filePath := filepath.Join(root, "file")
		if err := os.WriteFile(filePath, []byte("keep"), 0o644); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		err := EnsureBaseDir(filePath)
		if err == nil {
			t.Fatal("EnsureBaseDir(file) error = nil, want error")
		}
		if !strings.Contains(err.Error(), filePath) {
			t.Errorf("error = %v, want path context", err)
		}
		data, readErr := os.ReadFile(filePath)
		if readErr != nil || string(data) != "keep" {
			t.Errorf("existing file modified: data=%q err=%v", data, readErr)
		}
	})
}

func TestResetDomainDirRecreatesAndPreservesSibling(t *testing.T) {
	base := t.TempDir()
	domainDir := filepath.Join(base, "example.com")
	if err := os.MkdirAll(filepath.Join(domainDir, "nested"), 0o755); err != nil {
		t.Fatalf("MkdirAll(domain) error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(domainDir, "old.txt"), []byte("stale"), 0o644); err != nil {
		t.Fatalf("WriteFile(old.txt) error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(domainDir, "nested", "x.txt"), []byte("stale"), 0o644); err != nil {
		t.Fatalf("WriteFile(nested/x.txt) error = %v", err)
	}
	sibling := filepath.Join(base, "sibling.example")
	if err := os.MkdirAll(sibling, 0o755); err != nil {
		t.Fatalf("MkdirAll(sibling) error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(sibling, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatalf("WriteFile(keep.txt) error = %v", err)
	}

	got, err := ResetDomainDir(base, "example.com")
	if err != nil {
		t.Fatalf("ResetDomainDir() error = %v", err)
	}
	if got != domainDir {
		t.Errorf("ResetDomainDir() = %q, want %q", got, domainDir)
	}
	entries, err := os.ReadDir(domainDir)
	if err != nil {
		t.Fatalf("ReadDir(domain) error = %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("domain directory has %d entries after reset, want 0", len(entries))
	}
	data, err := os.ReadFile(filepath.Join(sibling, "keep.txt"))
	if err != nil || string(data) != "keep" {
		t.Errorf("sibling lost: data=%q err=%v", data, err)
	}

	t.Run("creates missing base and domain dir", func(t *testing.T) {
		newBase := filepath.Join(t.TempDir(), "newbase", "nested")
		got, err := ResetDomainDir(newBase, "fresh.example.com")
		if err != nil {
			t.Fatalf("ResetDomainDir() error = %v", err)
		}
		want := filepath.Join(newBase, "fresh.example.com")
		if got != want {
			t.Errorf("ResetDomainDir() = %q, want %q", got, want)
		}
		info, err := os.Stat(got)
		if err != nil || !info.IsDir() {
			t.Errorf("fresh domain dir missing: info=%v err=%v", info, err)
		}
	})
}

func TestResetDomainDirRejectsUnsafeFolderNames(t *testing.T) {
	base := t.TempDir()
	keep := filepath.Join(base, "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o644); err != nil {
		t.Fatalf("WriteFile(keep) error = %v", err)
	}

	unsafe := []string{
		"",
		".",
		"..",
		"../evil",
		"a/b",
		`a\b`,
		"/abs/evil",
		"..hidden",
		"foo..bar",
		"a\x00b",
		`C:\evil`,
	}
	for _, folderName := range unsafe {
		t.Run(folderName, func(t *testing.T) {
			got, err := ResetDomainDir(base, folderName)
			if err == nil {
				t.Fatalf("ResetDomainDir(%q) = (%q, nil), want error", folderName, got)
			}
		})
	}

	entries, err := os.ReadDir(base)
	if err != nil {
		t.Fatalf("ReadDir(base) error = %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "keep.txt" {
		t.Errorf("base contents changed after rejected names: %v", entries)
	}
}

func TestResetDomainDirDoesNotFollowSymlink(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	precious := filepath.Join(outside, "precious.txt")
	if err := os.WriteFile(precious, []byte("precious"), 0o644); err != nil {
		t.Fatalf("WriteFile(precious) error = %v", err)
	}
	linkPath := filepath.Join(base, "example.com")
	if err := os.Symlink(outside, linkPath); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}

	got, err := ResetDomainDir(base, "example.com")
	if err != nil {
		t.Fatalf("ResetDomainDir() error = %v", err)
	}
	if got != linkPath {
		t.Errorf("ResetDomainDir() = %q, want %q", got, linkPath)
	}
	info, err := os.Lstat(got)
	if err != nil {
		t.Fatalf("Lstat() error = %v", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Errorf("domain path is still a symlink")
	}
	if !info.IsDir() {
		t.Errorf("domain path is not a directory")
	}
	data, err := os.ReadFile(precious)
	if err != nil || string(data) != "precious" {
		t.Errorf("symlink target was modified: data=%q err=%v", data, err)
	}
	entries, err := os.ReadDir(got)
	if err != nil || len(entries) != 0 {
		t.Errorf("recreated domain dir not empty: entries=%v err=%v", entries, err)
	}
}

func TestResetDomainDirBaseIsFile(t *testing.T) {
	root := t.TempDir()
	baseFile := filepath.Join(root, "base-file")
	if err := os.WriteFile(baseFile, []byte("keep"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := ResetDomainDir(baseFile, "example.com"); err == nil {
		t.Fatal("ResetDomainDir(file base) error = nil, want error")
	}
	data, err := os.ReadFile(baseFile)
	if err != nil || string(data) != "keep" {
		t.Errorf("base file modified: data=%q err=%v", data, err)
	}
}

func TestEnsureShortcutSymlinkCreateReuseUpdate(t *testing.T) {
	base := t.TempDir()

	for _, goos := range []string{"darwin", "linux"} {
		t.Run("create "+goos, func(t *testing.T) {
			desktop := filepath.Join(t.TempDir(), "Desktop")
			envBase := t.TempDir()
			got, err := EnsureShortcut(ShortcutOptions{GOOS: goos, DesktopDir: desktop, BaseDir: envBase})
			if err != nil {
				t.Fatalf("EnsureShortcut() error = %v", err)
			}
			want := filepath.Join(desktop, "subatlas")
			if got != want {
				t.Errorf("EnsureShortcut() = %q, want %q", got, want)
			}
			info, err := os.Lstat(got)
			if err != nil {
				t.Fatalf("Lstat() error = %v", err)
			}
			if info.Mode()&os.ModeSymlink == 0 {
				t.Errorf("shortcut is not a symlink")
			}
			target, err := os.Readlink(got)
			if err != nil || target != envBase {
				t.Errorf("Readlink() = (%q, %v), want (%q, nil)", target, err, envBase)
			}
		})
	}

	t.Run("reuses matching symlink", func(t *testing.T) {
		desktop := t.TempDir()
		opts := ShortcutOptions{GOOS: "darwin", DesktopDir: desktop, BaseDir: base}
		link, err := EnsureShortcut(opts)
		if err != nil {
			t.Fatalf("first EnsureShortcut() error = %v", err)
		}
		before, err := os.Lstat(link)
		if err != nil {
			t.Fatalf("Lstat() error = %v", err)
		}
		got, err := EnsureShortcut(opts)
		if err != nil || got != link {
			t.Fatalf("second EnsureShortcut() = (%q, %v), want (%q, nil)", got, err, link)
		}
		after, err := os.Lstat(link)
		if err != nil {
			t.Fatalf("Lstat() after error = %v", err)
		}
		if !os.SameFile(before, after) {
			t.Errorf("matching symlink was recreated instead of reused")
		}
		target, err := os.Readlink(link)
		if err != nil || target != base {
			t.Errorf("Readlink() = (%q, %v), want (%q, nil)", target, err, base)
		}
	})

	t.Run("updates symlink pointing elsewhere", func(t *testing.T) {
		desktop := t.TempDir()
		other := t.TempDir()
		link := filepath.Join(desktop, "subatlas")
		if err := os.Symlink(other, link); err != nil {
			t.Fatalf("Symlink() error = %v", err)
		}
		got, err := EnsureShortcut(ShortcutOptions{GOOS: "darwin", DesktopDir: desktop, BaseDir: base})
		if err != nil || got != link {
			t.Fatalf("EnsureShortcut() = (%q, %v), want (%q, nil)", got, err, link)
		}
		target, err := os.Readlink(link)
		if err != nil || target != base {
			t.Errorf("Readlink() = (%q, %v), want (%q, nil)", target, err, base)
		}
		if _, err := os.Stat(other); err != nil {
			t.Errorf("previous symlink target was affected: %v", err)
		}
	})
}

func TestEnsureShortcutSymlinkRejectsNonSymlink(t *testing.T) {
	base := t.TempDir()

	t.Run("regular file", func(t *testing.T) {
		desktop := t.TempDir()
		link := filepath.Join(desktop, "subatlas")
		if err := os.WriteFile(link, []byte("user data"), 0o644); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		got, err := EnsureShortcut(ShortcutOptions{GOOS: "darwin", DesktopDir: desktop, BaseDir: base})
		if err == nil {
			t.Fatalf("EnsureShortcut() = (%q, nil), want error", got)
		}
		if !strings.Contains(err.Error(), "not a symlink") {
			t.Errorf("error = %v, want clear non-symlink message", err)
		}
		data, readErr := os.ReadFile(link)
		if readErr != nil || string(data) != "user data" {
			t.Errorf("existing file was modified: data=%q err=%v", data, readErr)
		}
	})

	t.Run("directory", func(t *testing.T) {
		desktop := t.TempDir()
		link := filepath.Join(desktop, "subatlas")
		if err := os.MkdirAll(link, 0o755); err != nil {
			t.Fatalf("MkdirAll() error = %v", err)
		}
		keep := filepath.Join(link, "keep.txt")
		if err := os.WriteFile(keep, []byte("keep"), 0o644); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
		got, err := EnsureShortcut(ShortcutOptions{GOOS: "linux", DesktopDir: desktop, BaseDir: base})
		if err == nil {
			t.Fatalf("EnsureShortcut() = (%q, nil), want error", got)
		}
		data, readErr := os.ReadFile(keep)
		if readErr != nil || string(data) != "keep" {
			t.Errorf("existing directory content was modified: data=%q err=%v", data, readErr)
		}
	})
}

func TestEnsureShortcutWindowsInjected(t *testing.T) {
	base := t.TempDir()
	desktop := filepath.Join(t.TempDir(), "Desktop")
	linkPath := filepath.Join(desktop, "subatlas.lnk")

	var calls [][2]string
	creator := func(link, target string) error {
		calls = append(calls, [2]string{link, target})
		return os.WriteFile(link, []byte(target), 0o644)
	}

	got, err := EnsureShortcut(ShortcutOptions{
		GOOS:            "windows",
		DesktopDir:      desktop,
		BaseDir:         base,
		WindowsShortcut: creator,
	})
	if err != nil {
		t.Fatalf("EnsureShortcut() error = %v", err)
	}
	if got != linkPath {
		t.Errorf("EnsureShortcut() = %q, want %q", got, linkPath)
	}
	if len(calls) != 1 || calls[0] != [2]string{linkPath, base} {
		t.Errorf("creator calls = %v, want single call with (%q, %q)", calls, linkPath, base)
	}
	data, err := os.ReadFile(linkPath)
	if err != nil || string(data) != base {
		t.Errorf("shortcut content = (%q, %v), want (%q, nil)", data, err, base)
	}

	t.Run("existing link is overwritten via creator", func(t *testing.T) {
		desktop2 := t.TempDir()
		link2 := filepath.Join(desktop2, "subatlas.lnk")
		if err := os.WriteFile(link2, []byte("stale shortcut"), 0o644); err != nil {
			t.Fatalf("WriteFile(stale) error = %v", err)
		}
		var overwriteCalls [][2]string
		overwriteCreator := func(link, target string) error {
			overwriteCalls = append(overwriteCalls, [2]string{link, target})
			return os.WriteFile(link, []byte("fresh:"+target), 0o644)
		}
		got, err := EnsureShortcut(ShortcutOptions{
			GOOS:            "windows",
			DesktopDir:      desktop2,
			BaseDir:         base,
			WindowsShortcut: overwriteCreator,
		})
		if err != nil {
			t.Fatalf("EnsureShortcut() error = %v", err)
		}
		if got != link2 {
			t.Errorf("EnsureShortcut() = %q, want %q", got, link2)
		}
		if len(overwriteCalls) != 1 || overwriteCalls[0] != [2]string{link2, base} {
			t.Errorf("creator calls = %v, want single call with (%q, %q)", overwriteCalls, link2, base)
		}
		data, err := os.ReadFile(link2)
		if err != nil || string(data) != "fresh:"+base {
			t.Errorf("shortcut content = (%q, %v), want overwritten content", data, err)
		}
	})

	t.Run("creator error is wrapped", func(t *testing.T) {
		boom := errors.New("creator boom")
		got, err := EnsureShortcut(ShortcutOptions{
			GOOS:       "windows",
			DesktopDir: t.TempDir(),
			BaseDir:    base,
			WindowsShortcut: func(string, string) error {
				return boom
			},
		})
		if err == nil {
			t.Fatalf("EnsureShortcut() = (%q, nil), want error", got)
		}
		if !errors.Is(err, boom) {
			t.Errorf("error = %v, want wrapped %v", err, boom)
		}
	})
}
