package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseDomainStream(t *testing.T) {
	input := "# comment\n\nexample.com   api.example.com\n  \n# another\nfoo.example.com\n"
	got, err := parseDomainStream(strings.NewReader(input))
	if err != nil {
		t.Fatalf("parseDomainStream: %v", err)
	}
	want := []string{"example.com", "api.example.com", "foo.example.com"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestParseAndValidateDeduplicatesNormalizedDomains(t *testing.T) {
	opts, domains, code, handled := parseAndValidate(
		[]string{"Example.COM.", "example.com", "bücher.de"},
		strings.NewReader(""),
		true,
		&bytes.Buffer{},
	)
	if handled || code != 0 {
		t.Fatalf("unexpected handled=%v code=%d", handled, code)
	}
	want := []string{"example.com", "xn--bcher-kva.de"}
	if !reflect.DeepEqual(domains, want) {
		t.Fatalf("domains = %v, want %v", domains, want)
	}
	if opts.concurrency != 5 || !opts.passive {
		t.Fatalf("unexpected defaults: %+v", opts)
	}
}

func TestParseAndValidateReadsListFileAndStdin(t *testing.T) {
	dir := t.TempDir()
	listPath := filepath.Join(dir, "domains.txt")
	if err := os.WriteFile(listPath, []byte("example.com\n# skip\napi.example.net\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, domains, code, handled := parseAndValidate(
		[]string{"-l", listPath},
		strings.NewReader("stdin.example.org\n"),
		false,
		&bytes.Buffer{},
	)
	if handled || code != 0 {
		t.Fatalf("unexpected handled=%v code=%d", handled, code)
	}
	want := []string{"example.com", "api.example.net", "stdin.example.org"}
	if !reflect.DeepEqual(domains, want) {
		t.Fatalf("domains = %v, want %v", domains, want)
	}
}

func TestRunRejectsInvalidDomainBeforeCreatingFolders(t *testing.T) {
	base := filepath.Join(t.TempDir(), "subatlas-out")
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"-out", base, "-passive=false", "bad..domain"}, strings.NewReader(""), true, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2; stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "invalid domain") {
		t.Fatalf("stderr = %q, want invalid domain", stderr.String())
	}
	if _, err := os.Stat(base); !os.IsNotExist(err) {
		t.Fatalf("output folder should not exist, stat err = %v", err)
	}
}

func TestRunHelpExitsZero(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--help"}, strings.NewReader(""), true, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if !strings.Contains(stderr.String(), "Usage:") || !strings.Contains(stderr.String(), "Notice:") {
		t.Fatalf("help output missing usage/notice: %s", stderr.String())
	}
}

func TestRunRejectsInvalidEngineFlags(t *testing.T) {
	for _, args := range [][]string{
		{"-concurrency", "0", "example.com"},
		{"-rate", "0", "example.com"},
		{"-timeout", "0s", "example.com"},
	} {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), args, strings.NewReader(""), true, &stdout, &stderr)
		if code != 2 {
			t.Fatalf("args %v: exit code = %d, want 2 (stderr=%s)", args, code, stderr.String())
		}
	}
}

func TestFoundMessage(t *testing.T) {
	tests := []struct {
		count int
		want  string
	}{
		{count: 0, want: "found 0 subdomains"},
		{count: 1, want: "found 1 subdomain"},
		{count: 149, want: "found 149 subdomains"},
	}
	for _, tt := range tests {
		if got := foundMessage(tt.count); got != tt.want {
			t.Errorf("foundMessage(%d) = %q, want %q", tt.count, got, tt.want)
		}
	}
}

func TestWriteSummary(t *testing.T) {
	var buf bytes.Buffer
	writeSummary(&buf, []generatedFile{
		{
			domain: "example.com",
			path:   "/home/user/subatlas/example.com/subatlas.html",
			count:  149,
		},
		{
			domain: "example.org",
			path:   "/home/user/subatlas/example.org/subatlas.html",
			count:  1,
		},
	}, "/home/user/subatlas", "/home/user/Desktop/subatlas")

	want := "Summary:\n" +
		"  example.com: 149 subdomain(s) -> /home/user/subatlas/example.com/subatlas.html\n" +
		"  example.org: 1 subdomain(s) -> /home/user/subatlas/example.org/subatlas.html\n" +
		"  Total: 2 domain(s), 150 subdomain(s)\n" +
		"  Shortcut: /home/user/Desktop/subatlas -> /home/user/subatlas\n"
	if got := buf.String(); got != want {
		t.Fatalf("writeSummary output:\n%s\nwant:\n%s", got, want)
	}
}
