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
	if got := strings.Count(out, "<a "); got != len(page.Subdomains)+1 {
		t.Fatalf("anchor count = %d, want %d", got, len(page.Subdomains)+1)
	}
	if got := strings.Count(out, "</a>"); got != len(page.Subdomains)+1 {
		t.Fatalf("closing anchor count = %d, want %d", got, len(page.Subdomains)+1)
	}

	wantAnchor := `<a class="card" href="https://a.example.com" target="_blank" rel="noopener noreferrer">`
	if !strings.Contains(out, wantAnchor) {
		t.Errorf("output missing exact anchor %q", wantAnchor)
	}

	for _, want := range []string{
		`<html lang="en">`,
		"<h1>example.com</h1>",
		"3 subdomains",
		"192.0.2.10",
		"2001:db8::1",
		"198.51.100.7",
		"crt.sh",
		"wordlist",
		"No DNS resolution",
		"Sources",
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

	if got := strings.Count(out, "No DNS resolution"); got != 1 {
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

func TestRenderCreditButtonAndEnglishLabels(t *testing.T) {
	out := renderForTest(t, Page{
		Domain: "example.com",
		Subdomains: []Subdomain{{
			Name: "sub.example.com",
		}},
	})

	wantButton := `<a class="credit-button" href="https://github.com/raulmoracode/subatlas" target="_blank" rel="noopener noreferrer">subatlas by raulmoracode</a>`
	if !strings.Contains(out, wantButton) {
		t.Fatalf("credit button not exact:\n%s", out)
	}
	if got := strings.Count(out, "subatlas by raulmoracode"); got != 1 {
		t.Errorf("credit text count = %d, want 1", got)
	}
	creditIdx := strings.Index(out, wantButton)
	h1Idx := strings.Index(out, "<h1>example.com</h1>")
	if creditIdx < 0 || h1Idx < 0 || creditIdx > h1Idx {
		t.Errorf("credit link must appear before the domain heading: credit=%d h1=%d", creditIdx, h1Idx)
	}
	headerStart := strings.Index(out, "<header>")
	headerEnd := strings.Index(out, "</header>")
	if headerStart < 0 || headerEnd < 0 || creditIdx < headerStart || creditIdx > headerEnd {
		t.Errorf("credit link must be inside the header")
	}
	if strings.Contains(out, "<footer") {
		t.Errorf("report should not have a footer")
	}
	if !strings.Contains(out, `<html lang="en">`) {
		t.Errorf("report lang is not en")
	}
	if !strings.Contains(out, `<p class="count">1 subdomain</p>`) {
		t.Errorf("singular subdomain count missing")
	}
	for _, want := range []string{"Sources", "No DNS resolution"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q", want)
		}
	}
	for _, forbidden := range []string{"Sin resolución DNS", "Fuentes", "subdominios", `lang="es"`} {
		if strings.Contains(out, forbidden) {
			t.Errorf("output still contains Spanish text %q", forbidden)
		}
	}
}

func TestRenderSubdomainCountPluralization(t *testing.T) {
	tests := []struct {
		count int
		want  string
	}{
		{count: 0, want: `<p class="count">0 subdomains</p>`},
		{count: 1, want: `<p class="count">1 subdomain</p>`},
		{count: 2, want: `<p class="count">2 subdomains</p>`},
	}
	for _, tt := range tests {
		subs := make([]Subdomain, tt.count)
		for i := range subs {
			subs[i] = Subdomain{Name: "s.example.com"}
		}
		out := renderForTest(t, Page{Domain: "example.com", Subdomains: subs})
		if !strings.Contains(out, tt.want) {
			t.Errorf("count %d: output missing %q", tt.count, tt.want)
		}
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

	for _, forbidden := range []string{"<link", "src=", "javascript:", "@import", "url(", "<iframe", "<img", "<object", "<embed", "<script src"} {
		if strings.Contains(strings.ToLower(out), forbidden) {
			t.Errorf("self-contained output contains forbidden %q", forbidden)
		}
	}
	if got := strings.Count(out, "<script>"); got != 1 {
		t.Errorf("inline script count = %d, want 1", got)
	}
	if !strings.Contains(out, "navigator.clipboard") || !strings.Contains(out, `execCommand("copy")`) {
		t.Errorf("clipboard script missing browser APIs")
	}
	if !strings.HasPrefix(out, "<!DOCTYPE html>") {
		t.Errorf("output is not an HTML document")
	}
}

func TestRenderCopyButtons(t *testing.T) {
	out := renderForTest(t, Page{
		Domain: "example.com",
		Subdomains: []Subdomain{
			{
				Name:    "sub.example.com",
				IPs:     []string{"192.0.2.10", "2001:db8::1"},
				Sources: []string{"crt.sh"},
			},
			{
				Name:    "no-ip.example.com",
				Sources: []string{"wordlist"},
			},
		},
	})

	if got := strings.Count(out, `class="copy-button"`); got != 4 {
		t.Fatalf("copy button count = %d, want 4", got)
	}
	if got := strings.Count(out, `class="copy-actions"`); got != 2 {
		t.Fatalf("copy action group count = %d, want 2", got)
	}
	for _, want := range []string{
		`<button type="button" class="copy-button" data-copy="sub.example.com" aria-label="Copy subdomain sub.example.com">Copy subdomain</button>`,
		`<button type="button" class="copy-button" data-copy="192.0.2.10" aria-label="Copy IP 192.0.2.10">Copy 192.0.2.10</button>`,
		`<button type="button" class="copy-button" data-copy="2001:db8::1" aria-label="Copy IP 2001:db8::1">Copy 2001:db8::1</button>`,
		`<button type="button" class="copy-button" data-copy="no-ip.example.com" aria-label="Copy subdomain no-ip.example.com">Copy subdomain</button>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing copy button %q", want)
		}
	}
	if got := strings.Count(out, `aria-label="Copy subdomain `); got != 2 {
		t.Errorf("subdomain copy buttons = %d, want 2", got)
	}
	if got := strings.Count(out, `aria-label="Copy IP `); got != 2 {
		t.Errorf("IP copy buttons = %d, want 2", got)
	}
	for _, forbidden := range []string{
		"Sin resolución DNS",
		"Fuentes",
		"subdominios",
	} {
		if strings.Contains(out, forbidden) {
			t.Errorf("output contains Spanish text %q", forbidden)
		}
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

	for _, raw := range []string{"<img", "<link", "<svg", `href="https://evil.example`, "<b>"} {
		if strings.Contains(strings.ToLower(out), strings.ToLower(raw)) {
			t.Errorf("output contains raw injected markup %q", raw)
		}
	}
	if got := strings.Count(strings.ToLower(out), "<script"); got != 1 {
		t.Errorf("script tag count = %d, want only the embedded clipboard script", got)
	}
	if strings.Contains(out, `<script>alert`) {
		t.Errorf("output contains raw injected script")
	}
	// The malicious name must not create an injected attribute or extra anchor.
	if got := strings.Count(out, "<a "); got != 3 {
		t.Errorf("anchor count = %d, want 3", got)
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
