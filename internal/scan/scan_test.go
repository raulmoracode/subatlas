package scan_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/raulmoracode/subatlas/internal/scan"
)

type fakeResolver struct {
	mu          sync.Mutex
	ips         map[string][]net.IPAddr
	errs        map[string]error
	wildcardIPs []net.IPAddr
	wildcardErr error
	blockOn     map[string]bool
	started     chan struct{}
}

func (f *fakeResolver) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	f.mu.Lock()
	block := f.blockOn[host]
	started := f.started
	f.mu.Unlock()

	if block {
		if started != nil {
			select {
			case started <- struct{}{}:
			default:
			}
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if ips, ok := f.ips[host]; ok {
		return slices.Clone(ips), nil
	}
	if err, ok := f.errs[host]; ok {
		return nil, err
	}
	if f.wildcardErr != nil {
		return nil, f.wildcardErr
	}
	if len(f.wildcardIPs) > 0 {
		return slices.Clone(f.wildcardIPs), nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

type fakePassive struct {
	mu    sync.Mutex
	names []string
	err   error
	calls int
}

func (f *fakePassive) Fetch(ctx context.Context, _ string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return slices.Clone(f.names), nil
}

func (f *fakePassive) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type logSink struct {
	mu    sync.Mutex
	lines []string
}

func (l *logSink) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func (l *logSink) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.lines)
}

func addrs(ips ...string) []net.IPAddr {
	out := make([]net.IPAddr, 0, len(ips))
	for _, ip := range ips {
		out = append(out, net.IPAddr{IP: net.ParseIP(ip)})
	}
	return out
}

func newTestScanner(t *testing.T, cfg scan.Config) *scan.Scanner {
	t.Helper()
	if cfg.Concurrency == 0 {
		cfg.Concurrency = 4
	}
	if cfg.RatePerSecond == 0 {
		cfg.RatePerSecond = 1_000_000
	}
	if cfg.QueryTimeout == 0 {
		cfg.QueryTimeout = 2 * time.Second
	}
	if cfg.WildcardProbes == 0 {
		cfg.WildcardProbes = 2
	}
	if cfg.RandomLabel == nil {
		cfg.RandomLabel = func() string { return "wildcardprobe" }
	}
	s, err := scan.NewScanner(cfg)
	if err != nil {
		t.Fatalf("NewScanner() error = %v", err)
	}
	return s
}

func TestNewScannerRequiresResolver(t *testing.T) {
	if _, err := scan.NewScanner(scan.Config{}); err == nil {
		t.Fatal("NewScanner() error = nil, want error for nil resolver")
	}
}

func TestScanDomainWildcardFiltersAllCandidates(t *testing.T) {
	resolver := &fakeResolver{wildcardIPs: addrs("203.0.113.5")}
	passive := &fakePassive{names: []string{"www.example.com", "*.api.example.com", "cdn.example.com"}}
	logs := &logSink{}
	s := newTestScanner(t, scan.Config{
		Resolver: resolver,
		Passive:  passive,
		Wordlist: []string{"www", "api", "mail", "dev"},
		Logf:     logs.logf,
	})

	got, err := s.ScanDomain(context.Background(), "example.com")
	if err != nil {
		t.Fatalf("ScanDomain() error = %v", err)
	}
	if got.Domain != "example.com" {
		t.Fatalf("Result.Domain = %q, want example.com", got.Domain)
	}
	if len(got.Subdomains) != 0 {
		t.Fatalf("Result.Subdomains = %+v, want none under wildcard DNS", got.Subdomains)
	}
	if want := []string{"203.0.113.5"}; !slices.Equal(got.WildcardIPs, want) {
		t.Fatalf("Result.WildcardIPs = %v, want %v", got.WildcardIPs, want)
	}
	if len(got.Warnings) != 0 {
		t.Fatalf("Result.Warnings = %v, want none", got.Warnings)
	}
	if passive.callCount() != 1 {
		t.Fatalf("passive Fetch calls = %d, want 1", passive.callCount())
	}
	if len(logs.snapshot()) == 0 {
		t.Fatal("Logf was never called")
	}
}

func TestScanDomainMergesSourcesSortsAndDedupes(t *testing.T) {
	resolver := &fakeResolver{ips: map[string][]net.IPAddr{
		"api.example.com":  addrs("2001:db8::2", "1.2.3.4", "1.2.3.4", "2001:0DB8::2"),
		"www.example.com":  addrs("93.184.216.34"),
		"blog.example.com": addrs("198.51.100.7"),
	}}
	passive := &fakePassive{names: []string{
		"API.Example.COM.",
		"*.blog.example.com.",
		"api.example.com",
		"evil-example.com",
		"notexample.com",
		"example.com",
		"*.example.com",
		"bad name.example.com",
		"bad/name.example.com",
		"dup..example.com",
	}}
	s := newTestScanner(t, scan.Config{
		Resolver: resolver,
		Passive:  passive,
		Wordlist: []string{"api", "www", "zeta", "", "  ", "bad/label", "star*label", "with space"},
	})

	got, err := s.ScanDomain(context.Background(), "example.com")
	if err != nil {
		t.Fatalf("ScanDomain() error = %v", err)
	}
	want := []scan.Subdomain{
		{
			Name:    "api.example.com",
			IPs:     []string{"1.2.3.4", "2001:db8::2"},
			Sources: []string{"crt.sh", "wordlist"},
		},
		{
			Name:    "blog.example.com",
			IPs:     []string{"198.51.100.7"},
			Sources: []string{"crt.sh"},
		},
		{
			Name:    "www.example.com",
			IPs:     []string{"93.184.216.34"},
			Sources: []string{"wordlist"},
		},
	}
	if !reflect.DeepEqual(got.Subdomains, want) {
		t.Fatalf("Result.Subdomains = %+v, want %+v", got.Subdomains, want)
	}
	if len(got.WildcardIPs) != 0 {
		t.Fatalf("Result.WildcardIPs = %v, want none", got.WildcardIPs)
	}
	if len(got.Warnings) != 0 {
		t.Fatalf("Result.Warnings = %v, want none", got.Warnings)
	}
}

func TestScanDomainPassiveFailureWarnsAndKeepsActive(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fetchErr error
	}{
		{name: "generic error", fetchErr: errors.New("crt.sh returned 503")},
		{name: "client timeout", fetchErr: fmt.Errorf("crt.sh: request: %w", context.DeadlineExceeded)},
		{name: "client canceled", fetchErr: fmt.Errorf("crt.sh: request: %w", context.Canceled)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resolver := &fakeResolver{ips: map[string][]net.IPAddr{
				"www.example.com": addrs("93.184.216.34"),
			}}
			passive := &fakePassive{err: tc.fetchErr}
			logs := &logSink{}
			s := newTestScanner(t, scan.Config{
				Resolver: resolver,
				Passive:  passive,
				Wordlist: []string{"www"},
				Logf:     logs.logf,
			})

			got, err := s.ScanDomain(context.Background(), "example.com")
			if err != nil {
				t.Fatalf("ScanDomain() error = %v", err)
			}
			if len(got.Warnings) != 1 {
				t.Fatalf("Result.Warnings = %v, want 1 warning", got.Warnings)
			}
			if !strings.Contains(got.Warnings[0], tc.fetchErr.Error()) {
				t.Fatalf("Result.Warnings[0] = %q, want passive error text", got.Warnings[0])
			}
			want := []scan.Subdomain{{
				Name:    "www.example.com",
				IPs:     []string{"93.184.216.34"},
				Sources: []string{"wordlist"},
			}}
			if !reflect.DeepEqual(got.Subdomains, want) {
				t.Fatalf("Result.Subdomains = %+v, want %+v", got.Subdomains, want)
			}

			foundWarningLog := false
			for _, line := range logs.snapshot() {
				if strings.Contains(line, tc.fetchErr.Error()) {
					foundWarningLog = true
					break
				}
			}
			if !foundWarningLog {
				t.Fatalf("Logf lines = %v, want warning log", logs.snapshot())
			}
		})
	}
}

func TestScanDomainUnresolvedPassiveKeptActiveDropped(t *testing.T) {
	resolver := &fakeResolver{
		ips: map[string][]net.IPAddr{
			"alive.example.com": addrs("203.0.113.7"),
		},
		errs: map[string]error{
			"dead.example.com": errors.New("lookup failed"),
		},
	}
	passive := &fakePassive{names: []string{"unresolved.example.com", "alive.example.com"}}
	s := newTestScanner(t, scan.Config{
		Resolver: resolver,
		Passive:  passive,
		Wordlist: []string{"dead", "alive"},
	})

	got, err := s.ScanDomain(context.Background(), "example.com")
	if err != nil {
		t.Fatalf("ScanDomain() error = %v", err)
	}
	want := []scan.Subdomain{
		{
			Name:    "alive.example.com",
			IPs:     []string{"203.0.113.7"},
			Sources: []string{"crt.sh", "wordlist"},
		},
		{
			Name:    "unresolved.example.com",
			IPs:     []string{},
			Sources: []string{"crt.sh"},
		},
	}
	if !reflect.DeepEqual(got.Subdomains, want) {
		t.Fatalf("Result.Subdomains = %+v, want %+v", got.Subdomains, want)
	}
}

func TestScanDomainPartialWildcardKeepsNonWildcardIPs(t *testing.T) {
	resolver := &fakeResolver{
		ips: map[string][]net.IPAddr{
			"mixed.example.com": addrs("1.1.1.1", "2.2.2.2"),
			"clean.example.com": addrs("3.3.3.3", "3.3.3.3"),
		},
		wildcardIPs: addrs("1.1.1.1"),
	}
	s := newTestScanner(t, scan.Config{
		Resolver: resolver,
		Wordlist: []string{"mixed", "onlywild", "clean"},
	})

	got, err := s.ScanDomain(context.Background(), "example.com")
	if err != nil {
		t.Fatalf("ScanDomain() error = %v", err)
	}
	if want := []string{"1.1.1.1"}; !slices.Equal(got.WildcardIPs, want) {
		t.Fatalf("Result.WildcardIPs = %v, want %v", got.WildcardIPs, want)
	}
	want := []scan.Subdomain{
		{
			Name:    "clean.example.com",
			IPs:     []string{"3.3.3.3"},
			Sources: []string{"wordlist"},
		},
		{
			Name:    "mixed.example.com",
			IPs:     []string{"2.2.2.2"},
			Sources: []string{"wordlist"},
		},
	}
	if !reflect.DeepEqual(got.Subdomains, want) {
		t.Fatalf("Result.Subdomains = %+v, want %+v", got.Subdomains, want)
	}
}

func TestScanDomainCancellationReturnsPromptly(t *testing.T) {
	t.Run("already canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		s := newTestScanner(t, scan.Config{
			Resolver: &fakeResolver{wildcardIPs: addrs("203.0.113.5")},
			Wordlist: []string{"www"},
		})
		start := time.Now()
		got, err := s.ScanDomain(ctx, "example.com")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ScanDomain() error = %v, want context.Canceled", err)
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("ScanDomain() took %v after cancellation, want prompt return", elapsed)
		}
		if got.Domain != "example.com" {
			t.Fatalf("Result.Domain = %q, want example.com", got.Domain)
		}
	})

	t.Run("canceled during resolution", func(t *testing.T) {
		resolver := &fakeResolver{
			blockOn: map[string]bool{
				"a.example.com": true,
				"b.example.com": true,
				"c.example.com": true,
			},
			started: make(chan struct{}, 1),
		}
		s := newTestScanner(t, scan.Config{
			Resolver:    resolver,
			Wordlist:    []string{"a", "b", "c"},
			Concurrency: 2,
		})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		type scanOutcome struct {
			result scan.Result
			err    error
		}
		done := make(chan scanOutcome, 1)
		go func() {
			result, err := s.ScanDomain(ctx, "example.com")
			done <- scanOutcome{result: result, err: err}
		}()

		select {
		case <-resolver.started:
		case <-time.After(time.Second):
			t.Fatal("resolver lookup never started")
		}
		cancel()

		select {
		case out := <-done:
			if !errors.Is(out.err, context.Canceled) {
				t.Fatalf("ScanDomain() error = %v, want context.Canceled", out.err)
			}
			if out.result.Domain != "example.com" {
				t.Fatalf("Result.Domain = %q, want example.com", out.result.Domain)
			}
		case <-time.After(time.Second):
			t.Fatal("ScanDomain() did not return promptly after cancellation")
		}
	})
}

func TestScanDomainLogsProgress(t *testing.T) {
	labels := make([]string, 12)
	for i := range labels {
		labels[i] = fmt.Sprintf("name%02d", i)
	}
	logs := &logSink{}
	s := newTestScanner(t, scan.Config{
		Resolver: &fakeResolver{},
		Wordlist: labels,
		Logf:     logs.logf,
	})

	if _, err := s.ScanDomain(context.Background(), "example.com"); err != nil {
		t.Fatalf("ScanDomain() error = %v", err)
	}

	var lines []string
	lines = logs.snapshot()
	hasProgress := false
	hasFinal := false
	for _, line := range lines {
		if strings.Contains(line, "progress 10/12") {
			hasProgress = true
		}
		if strings.Contains(line, "resolved 12/12") {
			hasFinal = true
		}
	}
	if !hasProgress {
		t.Fatalf("logs missing progress 10/12: %v", lines)
	}
	if !hasFinal {
		t.Fatalf("logs missing final progress 12/12: %v", lines)
	}
}
