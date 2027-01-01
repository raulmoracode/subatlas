// Package scan discovers subdomains using passive sources and active DNS lookups.
package scan

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/raulmoracode/subatlas/internal/dns"
	"golang.org/x/time/rate"
)

// Subdomain is a discovered subdomain with its resolved IPs and sources.
type Subdomain struct {
	Name    string
	IPs     []string
	Sources []string
}

// Result is the outcome of scanning one base domain.
type Result struct {
	Domain      string
	Subdomains  []Subdomain
	WildcardIPs []string
	Warnings    []string
}

// PassiveSource provides subdomain names from an external passive source.
type PassiveSource interface {
	Fetch(ctx context.Context, domain string) ([]string, error)
}

// Config configures a Scanner.
type Config struct {
	Resolver       dns.Resolver
	Passive        PassiveSource
	Wordlist       []string
	Concurrency    int
	RatePerSecond  float64
	QueryTimeout   time.Duration
	WildcardProbes int
	Logf           func(format string, args ...any)
	RandomLabel    func() string
}

// Scanner discovers subdomains for base domains.
type Scanner struct {
	resolver       dns.Resolver
	passive        PassiveSource
	wordlist       []string
	concurrency    int
	wildcardProbes int
	logfFn         func(format string, args ...any)
	logMu          sync.Mutex
	randomLabel    func() string
}

// NewScanner validates cfg, applies defaults, and returns a Scanner.
func NewScanner(cfg Config) (*Scanner, error) {
	if cfg.Resolver == nil {
		return nil, errors.New("scan: resolver is required")
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 5
	}
	if cfg.RatePerSecond <= 0 {
		cfg.RatePerSecond = 5
	}
	if cfg.QueryTimeout <= 0 {
		cfg.QueryTimeout = 4 * time.Second
	}
	if cfg.WildcardProbes <= 0 {
		cfg.WildcardProbes = 3
	}
	logf := cfg.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	randomLabel := cfg.RandomLabel
	if randomLabel == nil {
		randomLabel = dns.RandomLabel
	}

	limiter := rate.NewLimiter(rate.Limit(cfg.RatePerSecond), 1)
	return &Scanner{
		resolver: &limitedResolver{
			resolver: cfg.Resolver,
			limiter:  limiter,
			timeout:  cfg.QueryTimeout,
		},
		passive:        cfg.Passive,
		wordlist:       slices.Clone(cfg.Wordlist),
		concurrency:    cfg.Concurrency,
		wildcardProbes: cfg.WildcardProbes,
		logfFn:         logf,
		randomLabel:    randomLabel,
	}, nil
}

// limitedResolver applies the global rate limit before starting a per-query timeout.
type limitedResolver struct {
	resolver dns.Resolver
	limiter  *rate.Limiter
	timeout  time.Duration
}

func (r *limitedResolver) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	if err := r.limiter.Wait(ctx); err != nil {
		return nil, err
	}
	queryCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	return r.resolver.LookupIPAddr(queryCtx, host)
}

type candidate struct {
	name    string
	sources map[string]struct{}
}

const (
	passiveSourceName = "crt.sh"
	wordlistSource    = "wordlist"
)

// ScanDomain discovers subdomains for one already-normalized base domain.
func (s *Scanner) ScanDomain(ctx context.Context, domain string) (Result, error) {
	result := Result{
		Domain:      domain,
		Subdomains:  make([]Subdomain, 0),
		WildcardIPs: make([]string, 0),
		Warnings:    make([]string, 0),
	}

	s.logf("scan: %s: detecting wildcard DNS", domain)
	wildcard, err := dns.DetectWildcard(ctx, s.resolver, domain, s.wildcardProbes, s.randomLabel)
	if len(wildcard.IPs) > 0 {
		result.WildcardIPs = sortedUnique(wildcard.IPs)
	}
	if err != nil {
		s.logf("scan: %s: wildcard detection stopped: %v", domain, err)
		return result, fmt.Errorf("scan: detect wildcard for %s: %w", domain, err)
	}
	if wildcard.Active() {
		s.logf("scan: %s: wildcard DNS active: %s", domain, strings.Join(wildcard.IPs, ", "))
	} else {
		s.logf("scan: %s: no wildcard DNS detected", domain)
	}

	candidates := make(map[string]*candidate)
	addCandidate := func(name, source string) {
		c, ok := candidates[name]
		if !ok {
			c = &candidate{name: name, sources: make(map[string]struct{})}
			candidates[name] = c
		}
		c.sources[source] = struct{}{}
	}

	if s.passive != nil {
		s.logf("scan: %s: fetching passive source", domain)
		names, fetchErr := s.passive.Fetch(ctx, domain)
		if fetchErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				s.logf("scan: %s: passive fetch canceled: %v", domain, ctxErr)
				return result, fmt.Errorf("scan: fetch passive source for %s: %w", domain, ctxErr)
			}
			// A timeout or cancellation inside the passive source is a partial
			// source failure, not cancellation of the whole scan.
			warning := fmt.Sprintf("passive source failed: %v", fetchErr)
			result.Warnings = append(result.Warnings, warning)
			s.logf("scan: %s: warning: %s", domain, warning)
		} else {
			for _, raw := range names {
				name, ok := normalizePassiveName(raw, domain)
				if !ok {
					continue
				}
				addCandidate(name, passiveSourceName)
			}
			s.logf("scan: %s: passive source returned %d names", domain, len(names))
		}
	}

	for _, raw := range s.wordlist {
		label, ok := normalizeLabel(raw)
		if !ok {
			continue
		}
		addCandidate(label+"."+domain, wordlistSource)
	}

	if err := ctx.Err(); err != nil {
		s.logf("scan: %s: canceled before resolving candidates", domain)
		return result, fmt.Errorf("scan: scan %s: %w", domain, err)
	}

	list := make([]*candidate, 0, len(candidates))
	for _, c := range candidates {
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].name < list[j].name })

	if len(list) == 0 {
		s.logf("scan: %s: no candidates to resolve", domain)
		return result, nil
	}

	total := len(list)
	workers := min(s.concurrency, total)
	s.logf("scan: %s: resolving %d candidates with %d workers", domain, total, workers)

	outcomes := make([]*Subdomain, total)
	jobs := make(chan int, total)
	for i := range list {
		jobs <- i
	}
	close(jobs)

	var (
		wg         sync.WaitGroup
		progressMu sync.Mutex
		completed  int
	)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if ctx.Err() != nil {
					return
				}
				sub := s.resolveCandidate(ctx, wildcard, list[idx])
				if ctx.Err() != nil {
					if sub != nil {
						outcomes[idx] = sub
					}
					return
				}
				outcomes[idx] = sub

				progressMu.Lock()
				completed++
				if completed%10 == 0 {
					s.logf("scan: %s: progress %d/%d candidates", domain, completed, total)
				}
				progressMu.Unlock()
			}
		}()
	}
	wg.Wait()

	result.Subdomains = collectSubdomains(outcomes)
	if err := ctx.Err(); err != nil {
		s.logf("scan: %s: canceled after resolving %d/%d candidates", domain, completed, total)
		return result, fmt.Errorf("scan: scan %s: %w", domain, err)
	}
	s.logf("scan: %s: resolved %d/%d candidates, found %d subdomains", domain, completed, total, len(result.Subdomains))
	return result, nil
}

func (s *Scanner) resolveCandidate(ctx context.Context, wildcard dns.Wildcard, c *candidate) *Subdomain {
	addrs, err := s.resolver.LookupIPAddr(ctx, c.name)
	if ctx.Err() != nil {
		return nil
	}

	sources := sortedKeys(c.sources)
	_, passive := c.sources[passiveSourceName]
	if err != nil {
		if passive {
			return &Subdomain{Name: c.name, IPs: []string{}, Sources: sources}
		}
		return nil
	}

	ips := dns.IPsFromAddrs(addrs)
	if wildcard.Active() {
		if wildcard.Matches(ips) {
			return nil
		}
		ips = wildcard.FilterIPs(ips)
	}
	return &Subdomain{Name: c.name, IPs: ips, Sources: sources}
}

func collectSubdomains(outcomes []*Subdomain) []Subdomain {
	subs := make([]Subdomain, 0, len(outcomes))
	for _, sub := range outcomes {
		if sub == nil {
			continue
		}
		subs = append(subs, *sub)
	}
	sort.Slice(subs, func(i, j int) bool { return subs[i].Name < subs[j].Name })
	return subs
}

func (s *Scanner) logf(format string, args ...any) {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	s.logfFn(format, args...)
}

func normalizePassiveName(raw, domain string) (string, bool) {
	name := strings.ToLower(strings.TrimSpace(raw))
	name = strings.TrimSuffix(name, ".")
	name = strings.TrimPrefix(name, "*.")
	if name == "" || name == domain || !strings.HasSuffix(name, "."+domain) {
		return "", false
	}
	if !validDNSName(name) {
		return "", false
	}
	return name, true
}

func validDNSName(name string) bool {
	if len(name) == 0 || len(name) > 253 {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
				continue
			}
			return false
		}
	}
	return true
}

func normalizeLabel(raw string) (string, bool) {
	label := strings.ToLower(strings.TrimSpace(raw))
	if label == "" {
		return "", false
	}
	for _, r := range label {
		if unicode.IsSpace(r) || r == '/' || r == '*' {
			return "", false
		}
	}
	return label, true
}

func sortedKeys(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for key := range set {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func sortedUnique(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		seen[value] = struct{}{}
	}
	return sortedKeys(seen)
}
