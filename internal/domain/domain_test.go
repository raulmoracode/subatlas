package domain

import (
	"strings"
	"testing"
)

func TestNormalizeValid(t *testing.T) {
	longLabel := strings.Repeat("a", 63)
	maxDomain := longLabel + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 62) + "." + strings.Repeat("d", 62)
	if len(maxDomain) != 253 {
		t.Fatalf("test setup: maxDomain length = %d, want 253", len(maxDomain))
	}

	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"plain", "example.com", "example.com"},
		{"uppercase and whitespace", "  Example.COM \n", "example.com"},
		{"trailing dot", "example.com.", "example.com"},
		{"uppercase trailing dot", "Example.COM.", "example.com"},
		{"idn", "bücher.de", "xn--bcher-kva.de"},
		{"uppercase idn with trailing dot", "  BÜCHER.DE. ", "xn--bcher-kva.de"},
		{"multi label", "api.dev.example.co.uk", "api.dev.example.co.uk"},
		{"hyphenated label", "a-b.example.com", "a-b.example.com"},
		{"numeric label", "123.example.com", "123.example.com"},
		{"one char labels", "a.co", "a.co"},
		{"max label length", longLabel + ".com", longLabel + ".com"},
		{"max total length", maxDomain, maxDomain},
		{"repeated labels preserved", "www.www.example.com", "www.www.example.com"},
		{"punycode preserved", "xn--bcher-kva.de", "xn--bcher-kva.de"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Normalize(tt.raw)
			if err != nil {
				t.Fatalf("Normalize(%q) error = %v", tt.raw, err)
			}
			if got != tt.want {
				t.Fatalf("Normalize(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestNormalizeInvalid(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"whitespace only", "   "},
		{"single label", "localhost"},
		{"single idn label", "bücher"},
		{"leading hyphen", "-bad.com"},
		{"trailing hyphen", "bad-.com"},
		{"empty label", "bad..com"},
		{"scheme", "http://example.com"},
		{"path", "example.com/path"},
		{"ipv4", "1.2.3.4"},
		{"numeric tld", "example.123"},
		{"double trailing dot", "example.com.."},
		{"just dot", "."},
		{"leading dot", ".example.com"},
		{"label too long", strings.Repeat("a", 64) + ".com"},
		{"total too long", strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 62) + "." + strings.Repeat("d", 63)},
		{"underscore", "bad_name.example.com"},
		{"space inside", "bad name.example.com"},
		{"at sign", "user@example.com"},
		{"wildcard", "*.example.com"},
		{"nul", "example.com\x00"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Normalize(tt.raw)
			if err == nil {
				t.Fatalf("Normalize(%q) = %q, want error", tt.raw, got)
			}
			if got != "" {
				t.Errorf("Normalize(%q) returned %q alongside error", tt.raw, got)
			}
		})
	}
}

func TestFolderNameValid(t *testing.T) {
	tests := []struct {
		raw  string
		want string
	}{
		{"example.com", "example.com"},
		{" EXAMPLE.COM. ", "example.com"},
		{"bücher.de", "xn--bcher-kva.de"},
		{"api.example.com", "api.example.com"},
		{"con.com", "_con.com"},
		{"NUL.example.org.", "_nul.example.org"},
		{"com1.net", "_com1.net"},
		{"lpt9.io", "_lpt9.io"},
		{"console.com", "console.com"},
		{"com10.net", "com10.net"},
	}
	for _, tt := range tests {
		got, err := FolderName(tt.raw)
		if err != nil {
			t.Fatalf("FolderName(%q) error = %v", tt.raw, err)
		}
		if got != tt.want {
			t.Fatalf("FolderName(%q) = %q, want %q", tt.raw, got, tt.want)
		}
	}
}

func TestFolderNameUnsafe(t *testing.T) {
	tests := []string{
		"",
		"localhost",
		"../etc/passwd",
		"../../etc/passwd",
		"example.com/../../etc/passwd",
		"a/b.com",
		`a\b.com`,
		"example.com\x00",
		"example.com\x00.evil",
		"/etc/passwd",
		"..",
		".",
		"-bad.com",
		"example.com..",
		"1.2.3.4",
		"foo..bar.com",
	}
	for _, raw := range tests {
		t.Run(raw, func(t *testing.T) {
			got, err := FolderName(raw)
			if err == nil {
				t.Fatalf("FolderName(%q) = %q, want error", raw, got)
			}
			if got != "" {
				t.Errorf("FolderName(%q) returned %q alongside error", raw, got)
			}
		})
	}
}
