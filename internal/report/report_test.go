package report

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func renderForTest(t *testing.T, page Page) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, page); err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	return buf.String()
}

func TestRenderCardsContentAndOrder(t *testing.T) {
	page := Page{
		Domain: "example.com",
		Subdomains: []Subdomain{
			{
				Name:    "a.example.com",
				IPs:     []string{"192.0.2.10", "2001:db8::1"},
				Sources: []string{"crt.sh", "wordlist"},
			},
			{
				Name:    "b.example.com",
				Sources: []string{"crt.sh"},
			},
			{
				Name: "c.example.com",
				IPs:  []string{"198.51.100.7"},
			},
		},
	}

	out := renderForTest(t, page)

	if got := strings.Count(out, `class="card"`); got != len(page.Subdomains) {
		t.Fatalf("card count = %d, want %d", got, len(page.Subdomains))
	}
	if got := strings.Count(out, "<a "); got != len(page.Subdomains) {
		t.Fatalf("anchor count = %d, want %d", got, len(page.Subdomains))
	}
	if got := strings.Count(out, "</a>"); got != len(page.Subdomains) {
		t.Fatalf("closing anchor count = %d, want %d", got, len(page.Subdomains))
	}

	wantAnchor := `<a class="card" href="https://a.example.com" target="_blank" rel="noopener noreferrer">`
	if !strings.Contains(out, wantAnchor) {
		t.Errorf("output missing exact anchor %q", wantAnchor)
	}

	for _, want := range []string{
		"<h1>example.com</h1>",
		"3 subdominios",
		"192.0.2.10",
		"2001:db8::1",
		"198.51.100.7",
		"crt.sh",
		"wordlist",
		"Sin resolución DNS",
		"—",
		"repeat(auto-fill",
		"minmax(",
		":focus-visible",
		"<style>",
		"</style>",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q", want)
		}
	}

	if got := strings.Count(out, "Sin resolución DNS"); got != 1 {
		t.Errorf("empty-IP fallback count = %d, want 1", got)
	}
	if got := strings.Count(out, "—"); got != 1 {
		t.Errorf("empty-source fallback count = %d, want 1", got)
	}

	// Cards must preserve the caller's order.
	idxA := strings.Index(out, "a.example.com")
	idxB := strings.Index(out, "b.example.com")
	idxC := strings.Index(out, "c.example.com")
	if idxA < 0 || idxB < 0 || idxC < 0 || !(idxA < idxB && idxB < idxC) {
		t.Errorf("subdomain order not preserved: indexes a=%d b=%d c=%d", idxA, idxB, idxC)
	}

	// A card must not contain nested anchors or interactive elements.
	cardStart := strings.Index(out, wantAnchor)
	if cardStart < 0 {
		t.Fatalf("card anchor not found")
	}
	innerStart := cardStart + len(wantAnchor)
	cardEnd := strings.Index(out[innerStart:], "</a>")
	if cardEnd < 0 {
		t.Fatalf("card anchor not closed")
	}
	card := out[innerStart : innerStart+cardEnd]
	for _, forbidden := range []string{"<a ", "<button", "<input", "<form", "<select", "<textarea"} {
		if strings.Contains(card, forbidden) {
			t.Errorf("card contains nested interactive element %q", forbidden)
		}
	}
}

func TestRenderExactNormalHref(t *testing.T) {
	out := renderForTest(t, Page{
		Domain: "example.com",
		Subdomains: []Subdomain{{
			Name: "sub.example.com",
			IPs:  []string{"203.0.113.5"},
		}},
	})
	if !strings.Contains(out, `href="https://sub.example.com" target="_blank" rel="noopener noreferrer"`) {
		t.Fatalf("normal card href/target/rel not exact:\n%s", out)
	}
}

func TestRenderSelfContained(t *testing.T) {
	out := renderForTest(t, Page{
		Domain: "example.com",
		Subdomains: []Subdomain{{
			Name:    "sub.example.com",
			IPs:     []string{"203.0.113.5"},
			Sources: []string{"crt.sh"},
		}},
	})

	for _, forbidden := range []string{"<script", "<link", "src=", "javascript:", "@import", "url(", "<iframe", "<img", "<object", "<embed"} {
		if strings.Contains(strings.ToLower(out), forbidden) {
			t.Errorf("self-contained output contains forbidden %q", forbidden)
		}
	}
	if !strings.HasPrefix(out, "<!DOCTYPE html>") {
		t.Errorf("output is not an HTML document")
	}
}

func TestRenderEscapesMaliciousFields(t *testing.T) {
	page := Page{
		Domain: `<script>alert("domain")</script>`,
		Subdomains: []Subdomain{
			{
				Name:    `<script>alert(1)</script>`,
				IPs:     []string{`"><img src=x onerror=alert(1)>`, `<svg onload=alert(2)>`},
				Sources: []string{`<link rel="stylesheet" href="https://evil.example/x.css">`, `x" onmouseover="alert(3)`},
			},
			{
				Name: "normal.example.com",
				IPs:  []string{"203.0.113.9"},
			},
		},
	}

	out := renderForTest(t, page)

	for _, raw := range []string{"<script", "<img", "<link", "<svg", `href="https://evil.example`, "<b>"} {
		if strings.Contains(strings.ToLower(out), strings.ToLower(raw)) {
			t.Errorf("output contains raw injected markup %q", raw)
		}
	}
	// The malicious name must not create an injected attribute or extra anchor.
	if got := strings.Count(out, "<a "); got != 2 {
		t.Errorf("anchor count = %d, want 2", got)
	}
	if !strings.Contains(out, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("expected escaped name text in output")
	}
	if !strings.Contains(out, "&lt;img") {
		t.Errorf("expected escaped IP text in output")
	}
	// Normal card remains intact.
	if !strings.Contains(out, `href="https://normal.example.com" target="_blank" rel="noopener noreferrer"`) {
		t.Errorf("normal card altered by malicious sibling")
	}
}

type failingWriter struct {
	err error
}

func (f failingWriter) Write(p []byte) (int, error) {
	return 0, f.err
}

func TestRenderWriterError(t *testing.T) {
	boom := errors.New("write boom")
	err := Render(failingWriter{err: boom}, Page{Domain: "example.com"})
	if err == nil {
		t.Fatal("Render() error = nil, want error")
	}
	if !errors.Is(err, boom) {
		t.Errorf("Render() error = %v, want wrapped %v", err, boom)
	}
}

func TestWriteFileOverwritesAndTruncates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report.html")

	first := Page{
		Domain: "first.example",
		Subdomains: []Subdomain{{
			Name:    "alpha.first.example",
			IPs:     []string{"192.0.2.1"},
			Sources: []string{"stale-source-marker-9f3a"},
		}},
	}
	if err := WriteFile(path, first); err != nil {
		t.Fatalf("WriteFile(first) error = %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(first) error = %v", err)
	}
	firstOut := string(data)
	if !strings.Contains(firstOut, "first.example") || !strings.Contains(firstOut, "stale-source-marker-9f3a") {
		t.Fatalf("first report missing expected content")
	}

	second := Page{
		Domain: "second.example",
		Subdomains: []Subdomain{{
			Name: "beta.second.example",
			IPs:  []string{"203.0.113.2"},
		}},
	}
	if err := WriteFile(path, second); err != nil {
		t.Fatalf("WriteFile(second) error = %v", err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(second) error = %v", err)
	}
	secondOut := string(data)
	if !strings.Contains(secondOut, "second.example") || !strings.Contains(secondOut, "beta.second.example") {
		t.Errorf("overwritten report missing new content")
	}
	for _, stale := range []string{"first.example", "alpha.first.example", "stale-source-marker-9f3a"} {
		if strings.Contains(secondOut, stale) {
			t.Errorf("overwritten report still contains stale content %q", stale)
		}
	}
}

func TestWriteFileError(t *testing.T) {
	dir := t.TempDir()
	err := WriteFile(dir, Page{Domain: "example.com"})
	if err == nil {
		t.Fatal("WriteFile(directory) error = nil, want error")
	}
	if !strings.Contains(err.Error(), dir) {
		t.Errorf("WriteFile error = %v, want path context %q", err, dir)
	}
}
