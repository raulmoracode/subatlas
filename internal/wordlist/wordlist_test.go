package wordlist

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestEmbedded(t *testing.T) {
	labels := Embedded()
	if len(labels) < 45 || len(labels) > 60 {
		t.Fatalf("Embedded() returned %d labels, want between 45 and 60", len(labels))
	}
	seen := make(map[string]struct{}, len(labels))
	for _, label := range labels {
		if _, ok := seen[label]; ok {
			t.Errorf("Embedded() contains duplicate %q", label)
		}
		seen[label] = struct{}{}
		if strings.ContainsAny(label, "*") {
			t.Errorf("Embedded() contains wildcard label %q", label)
		}
		normalized, err := normalizeLabel(label)
		if err != nil {
			t.Errorf("Embedded() label %q invalid: %v", label, err)
		}
		if normalized != label {
			t.Errorf("Embedded() label %q is not normalized (got %q)", label, normalized)
		}
	}

	reparsed, err := Parse(strings.NewReader(strings.Join(labels, "\n")))
	if err != nil {
		t.Fatalf("Parse(Embedded()) error = %v", err)
	}
	if !reflect.DeepEqual(reparsed, labels) {
		t.Fatalf("Embedded() labels do not round-trip through Parse: got %v, want %v", reparsed, labels)
	}
}

func TestParse(t *testing.T) {
	input := strings.Join([]string{
		"# comment line",
		"",
		"   ",
		"  # indented comment",
		"WWW",
		"api.dev.",
		"www",
		"bücher",
		"münchen.example",
		"  API.DEV  ",
		"www.",
	}, "\n")

	got, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	want := []string{"www", "api.dev", "xn--bcher-kva", "xn--mnchen-3ya.example"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse() = %v, want %v", got, want)
	}
}

func TestParseEmpty(t *testing.T) {
	got, err := Parse(strings.NewReader("# only comments\n\n"))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("Parse() = %#v, want non-nil empty slice", got)
	}
}

func TestParseInvalid(t *testing.T) {
	longLabel := strings.Repeat("a", 64)
	longName := strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 63)
	tests := []struct {
		name     string
		input    string
		wantLine string
	}{
		{"leading hyphen on line 2", "www\n-bad\n", "line 2"},
		{"trailing hyphen on line 1", "bad-\n", "line 1"},
		{"empty label on line 2", "# header\nbad..com\n", "line 2"},
		{"wildcard", "*.example\n", "line 1"},
		{"scheme", "http://example.com\n", "line 1"},
		{"underscore", "bad_label\n", "line 1"},
		{"label too long on line 3", "www\n\n" + longLabel + "\n", "line 3"},
		{"name too long", longName + "\n", "line 1"},
		{"double trailing dot", "api.dev..\n", "line 1"},
		{"leading dot", ".api\n", "line 1"},
		{"space inside", "api dev\n", "line 1"},
		{"nul", "api\x00dev\n", "line 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(strings.NewReader(tt.input))
			if err == nil {
				t.Fatalf("Parse() error = nil, got %v", got)
			}
			if !strings.Contains(err.Error(), tt.wantLine) {
				t.Fatalf("Parse() error = %q, want it to mention %q", err, tt.wantLine)
			}
			if got != nil {
				t.Errorf("Parse() returned labels %v alongside error", got)
			}
		})
	}
}

func TestLoadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "list.txt")
	content := "# sample\nWWW\napi.dev.\nwww\nbücher\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp file: %v", err)
	}

	got, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile() error = %v", err)
	}
	want := []string{"www", "api.dev", "xn--bcher-kva"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("LoadFile() = %v, want %v", got, want)
	}
}

func TestLoadFileMissing(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.txt")

	got, err := LoadFile(missing)
	if err == nil {
		t.Fatalf("LoadFile(%q) = %v, want error", missing, got)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("LoadFile() error = %v, want it to wrap os.ErrNotExist", err)
	}
	if !strings.Contains(err.Error(), missing) {
		t.Errorf("LoadFile() error = %q, want it to include path %q", err, missing)
	}
	if got != nil {
		t.Errorf("LoadFile() returned labels %v alongside error", got)
	}
}

func TestLoadFileInvalidIncludesPathAndLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.txt")
	if err := os.WriteFile(path, []byte("www\n-bad\n"), 0o600); err != nil {
		t.Fatalf("write temp file: %v", err)
	}

	got, err := LoadFile(path)
	if err == nil {
		t.Fatalf("LoadFile(%q) = %v, want error", path, got)
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("LoadFile() error = %q, want it to include path %q", err, path)
	}
	if !strings.Contains(err.Error(), "line 2") {
		t.Errorf("LoadFile() error = %q, want it to mention line 2", err)
	}
}
