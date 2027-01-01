// Package dns provides DNS lookup helpers and wildcard DNS detection.
package dns

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// Resolver looks up IP addresses for a host.
type Resolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// NetResolver adapts a *net.Resolver to the Resolver interface.
type NetResolver struct {
	Resolver *net.Resolver
}

// LookupIPAddr resolves host using r.Resolver, or net.DefaultResolver if nil.
func (r NetResolver) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	resolver := r.Resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	return resolver.LookupIPAddr(ctx, host)
}

// IPsFromAddrs converts addrs to canonical string IPs, deduplicated and sorted.
func IPsFromAddrs(addrs []net.IPAddr) []string {
	seen := make(map[string]struct{}, len(addrs))
	for _, addr := range addrs {
		ip, ok := netip.AddrFromSlice(addr.IP)
		if !ok {
			continue
		}
		seen[ip.Unmap().String()] = struct{}{}
	}
	return sortedStrings(seen)
}

// Wildcard describes the IPs returned by wildcard DNS probes.
type Wildcard struct {
	IPs []string
}

// Active reports whether any wildcard IP was observed.
func (w Wildcard) Active() bool {
	return len(w.IPs) > 0
}

// Matches reports whether ips is non-empty and every IP is in w.IPs.
func (w Wildcard) Matches(ips []string) bool {
	if len(ips) == 0 || len(w.IPs) == 0 {
		return false
	}
	allowed := ipSet(w.IPs)
	for _, ip := range ips {
		canonical, ok := canonicalIP(ip)
		if !ok {
			return false
		}
		if _, exists := allowed[canonical]; !exists {
			return false
		}
	}
	return true
}

// FilterIPs returns the sorted unique subset of ips not present in w.IPs.
func (w Wildcard) FilterIPs(ips []string) []string {
	blocked := ipSet(w.IPs)
	remaining := make(map[string]struct{}, len(ips))
	for _, ip := range ips {
		canonical, ok := canonicalIP(ip)
		if !ok {
			continue
		}
		if _, exists := blocked[canonical]; exists {
			continue
		}
		remaining[canonical] = struct{}{}
	}
	return sortedStrings(remaining)
}

// DetectWildcard probes <random label>.<baseDomain> probes times and returns
// the union of successful probe IPs. Timeouts and lookup errors on individual
// probes are ignored; only context cancellation is returned as an error.
func DetectWildcard(ctx context.Context, resolver Resolver, baseDomain string, probes int, randomLabel func() string) (Wildcard, error) {
	if resolver == nil {
		return Wildcard{}, errors.New("dns: nil resolver")
	}
	if probes <= 0 {
		probes = 3
	}
	if randomLabel == nil {
		randomLabel = RandomLabel
	}

	seen := make(map[string]struct{})
	for range probes {
		if err := ctx.Err(); err != nil {
			return Wildcard{IPs: sortedStrings(seen)}, err
		}
		label := randomLabel()
		addrs, err := resolver.LookupIPAddr(ctx, label+"."+baseDomain)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return Wildcard{IPs: sortedStrings(seen)}, ctxErr
			}
			if errors.Is(err, context.Canceled) {
				return Wildcard{IPs: sortedStrings(seen)}, err
			}
			continue
		}
		for _, ip := range IPsFromAddrs(addrs) {
			seen[ip] = struct{}{}
		}
	}
	return Wildcard{IPs: sortedStrings(seen)}, nil
}

var labelCounter atomic.Uint64

// RandomLabel returns a cryptographically random valid DNS label.
func RandomLabel() string {
	const (
		labelLen = 16
		letters  = "abcdefghijklmnopqrstuvwxyz"
		alnum    = "abcdefghijklmnopqrstuvwxyz0123456789"
	)
	label := make([]byte, 0, labelLen)
	var buf [32]byte
	for len(label) < labelLen {
		if _, err := rand.Read(buf[:]); err != nil {
			return fmt.Sprintf("probe%x%x", time.Now().UnixNano(), labelCounter.Add(1))
		}
		for _, b := range buf {
			if len(label) == labelLen {
				break
			}
			alphabet := alnum
			if len(label) == 0 {
				alphabet = letters
			}
			// Rejection sampling avoids modulo bias.
			limit := byte(256 - (256 % len(alphabet)))
			if b >= limit {
				continue
			}
			label = append(label, alphabet[int(b)%len(alphabet)])
		}
	}
	return string(label)
}

func canonicalIP(s string) (string, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil {
		return "", false
	}
	return addr.Unmap().String(), true
}

func ipSet(ips []string) map[string]struct{} {
	set := make(map[string]struct{}, len(ips))
	for _, ip := range ips {
		canonical, ok := canonicalIP(ip)
		if !ok {
			continue
		}
		set[canonical] = struct{}{}
	}
	return set
}

func sortedStrings(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}
