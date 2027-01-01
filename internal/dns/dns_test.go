package dns_test

import (
	"context"
	"errors"
	"net"
	"slices"
	"testing"

	"github.com/raulmoracode/subatlas/internal/dns"
)

type funcResolver func(ctx context.Context, host string) ([]net.IPAddr, error)

func (f funcResolver) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return f(ctx, host)
}

func TestIPsFromAddrsCanonicalDedupeSort(t *testing.T) {
	addrs := []net.IPAddr{
		{IP: net.ParseIP("2001:db8::2")},
		{IP: net.ParseIP("1.2.3.4")},
		{IP: net.IPv4(1, 2, 3, 4)},
		{IP: net.ParseIP("::ffff:192.0.2.1")},
		{IP: net.ParseIP("2001:0DB8:0:0:0:0:0:2")},
		{IP: net.IP{}},
		{IP: net.ParseIP("203.0.113.9")},
		{IP: net.ParseIP("2001:db8::2")},
	}
	want := []string{"1.2.3.4", "192.0.2.1", "2001:db8::2", "203.0.113.9"}

	got := dns.IPsFromAddrs(addrs)
	if !slices.Equal(got, want) {
		t.Fatalf("IPsFromAddrs() = %v, want %v", got, want)
	}
}

func TestWildcardMatchesAndFilter(t *testing.T) {
	wildcard := dns.Wildcard{IPs: []string{"1.2.3.4", "203.0.113.5"}}
	if !wildcard.Active() {
		t.Fatal("Wildcard.Active() = false, want true")
	}
	if (dns.Wildcard{}).Active() {
		t.Fatal("empty Wildcard.Active() = true, want false")
	}

	matchCases := []struct {
		name string
		ips  []string
		want bool
	}{
		{name: "empty", ips: []string{}, want: false},
		{name: "single wildcard ip", ips: []string{"1.2.3.4"}, want: true},
		{name: "all wildcard ips", ips: []string{"1.2.3.4", "203.0.113.5"}, want: true},
		{name: "duplicate wildcard ip", ips: []string{"203.0.113.5", "203.0.113.5"}, want: true},
		{name: "partial wildcard match", ips: []string{"1.2.3.4", "198.51.100.1"}, want: false},
		{name: "no wildcard match", ips: []string{"198.51.100.1"}, want: false},
		{name: "invalid ip", ips: []string{"not-an-ip"}, want: false},
	}
	for _, tc := range matchCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := wildcard.Matches(tc.ips); got != tc.want {
				t.Fatalf("Wildcard.Matches(%v) = %v, want %v", tc.ips, got, tc.want)
			}
		})
	}

	if (dns.Wildcard{}).Matches([]string{"1.2.3.4"}) {
		t.Fatal("inactive Wildcard.Matches(non-empty) = true, want false")
	}

	ipv6Wildcard := dns.Wildcard{IPs: []string{"2001:db8::1"}}
	if !ipv6Wildcard.Matches([]string{"2001:0db8::1"}) {
		t.Fatal("Wildcard.Matches did not canonicalize IPv6")
	}

	got := wildcard.FilterIPs([]string{
		"203.0.113.5", "198.51.100.1", "1.2.3.4", "198.51.100.1", "2001:db8::1",
	})
	want := []string{"198.51.100.1", "2001:db8::1"}
	if !slices.Equal(got, want) {
		t.Fatalf("FilterIPs(partial) = %v, want %v", got, want)
	}

	if got := wildcard.FilterIPs([]string{"1.2.3.4", "203.0.113.5"}); len(got) != 0 {
		t.Fatalf("FilterIPs(full) = %v, want empty", got)
	}

	got = (dns.Wildcard{}).FilterIPs([]string{"203.0.113.5", "1.2.3.4", "203.0.113.5"})
	want = []string{"1.2.3.4", "203.0.113.5"}
	if !slices.Equal(got, want) {
		t.Fatalf("FilterIPs(inactive) = %v, want %v", got, want)
	}
}

func TestDetectWildcardSameIPForAnyLabel(t *testing.T) {
	calls := 0
	resolver := funcResolver(func(_ context.Context, host string) ([]net.IPAddr, error) {
		calls++
		if host == "example.com" {
			t.Errorf("probe host %q is the base domain", host)
		}
		return []net.IPAddr{{IP: net.ParseIP("203.0.113.5")}, {IP: net.ParseIP("203.0.113.5")}}, nil
	})

	labelCalls := 0
	labelFn := func() string {
		labelCalls++
		return "probe"
	}
	got, err := dns.DetectWildcard(context.Background(), resolver, "example.com", 0, labelFn)
	if err != nil {
		t.Fatalf("DetectWildcard() error = %v", err)
	}
	if calls != 3 || labelCalls != 3 {
		t.Fatalf("probe calls = %d, label calls = %d, want 3 each", calls, labelCalls)
	}
	if !got.Active() {
		t.Fatal("DetectWildcard().Active() = false, want true")
	}
	if want := []string{"203.0.113.5"}; !slices.Equal(got.IPs, want) {
		t.Fatalf("DetectWildcard().IPs = %v, want %v", got.IPs, want)
	}
}

func TestDetectWildcardIgnoresLookupErrors(t *testing.T) {
	t.Run("nxdomain", func(t *testing.T) {
		calls := 0
		resolver := funcResolver(func(_ context.Context, _ string) ([]net.IPAddr, error) {
			calls++
			return nil, &net.DNSError{Err: "no such host", Name: "probe.example.com", IsNotFound: true}
		})
		got, err := dns.DetectWildcard(context.Background(), resolver, "example.com", 2, func() string { return "probe" })
		if err != nil {
			t.Fatalf("DetectWildcard() error = %v", err)
		}
		if calls != 2 {
			t.Fatalf("calls = %d, want 2", calls)
		}
		if got.Active() {
			t.Fatalf("DetectWildcard().Active() = true, IPs = %v, want inactive", got.IPs)
		}
	})

	t.Run("timeout ignored and success unioned", func(t *testing.T) {
		calls := 0
		resolver := funcResolver(func(_ context.Context, _ string) ([]net.IPAddr, error) {
			calls++
			switch calls {
			case 1:
				return nil, context.DeadlineExceeded
			case 2:
				return []net.IPAddr{{IP: net.ParseIP("198.51.100.7")}}, nil
			default:
				return []net.IPAddr{{IP: net.ParseIP("203.0.113.5")}}, nil
			}
		})
		got, err := dns.DetectWildcard(context.Background(), resolver, "example.com", 3, func() string { return "probe" })
		if err != nil {
			t.Fatalf("DetectWildcard() error = %v", err)
		}
		want := []string{"198.51.100.7", "203.0.113.5"}
		if !slices.Equal(got.IPs, want) {
			t.Fatalf("DetectWildcard().IPs = %v, want %v", got.IPs, want)
		}
	})
}

func TestDetectWildcardContextCancellation(t *testing.T) {
	t.Run("canceled before probe", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		called := false
		resolver := funcResolver(func(_ context.Context, _ string) ([]net.IPAddr, error) {
			called = true
			return []net.IPAddr{{IP: net.ParseIP("203.0.113.5")}}, nil
		})
		got, err := dns.DetectWildcard(ctx, resolver, "example.com", 3, func() string { return "probe" })
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("DetectWildcard() error = %v, want context.Canceled", err)
		}
		if called {
			t.Fatal("resolver was called with a canceled context")
		}
		if got.Active() {
			t.Fatalf("DetectWildcard().IPs = %v, want none", got.IPs)
		}
	})

	t.Run("canceled during probe keeps partial result", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		calls := 0
		resolver := funcResolver(func(ctx context.Context, _ string) ([]net.IPAddr, error) {
			calls++
			if calls == 1 {
				return []net.IPAddr{{IP: net.ParseIP("203.0.113.5")}}, nil
			}
			cancel()
			return nil, ctx.Err()
		})
		got, err := dns.DetectWildcard(ctx, resolver, "example.com", 3, func() string { return "probe" })
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("DetectWildcard() error = %v, want context.Canceled", err)
		}
		want := []string{"203.0.113.5"}
		if !slices.Equal(got.IPs, want) {
			t.Fatalf("DetectWildcard().IPs = %v, want %v", got.IPs, want)
		}
	})

	t.Run("resolver context canceled error is returned", func(t *testing.T) {
		resolver := funcResolver(func(_ context.Context, _ string) ([]net.IPAddr, error) {
			return nil, context.Canceled
		})
		_, err := dns.DetectWildcard(context.Background(), resolver, "example.com", 2, func() string { return "probe" })
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("DetectWildcard() error = %v, want context.Canceled", err)
		}
	})
}

func TestRandomLabelIsValidDNSLabel(t *testing.T) {
	seen := make(map[string]struct{})
	for range 50 {
		label := dns.RandomLabel()
		if len(label) == 0 || len(label) > 63 {
			t.Fatalf("RandomLabel() = %q, length %d out of range", label, len(label))
		}
		if label[0] < 'a' || label[0] > 'z' {
			t.Fatalf("RandomLabel() = %q, must start with a lowercase letter", label)
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
				continue
			}
			t.Fatalf("RandomLabel() = %q contains invalid character %q", label, c)
		}
		seen[label] = struct{}{}
	}
	if len(seen) < 2 {
		t.Fatalf("RandomLabel() returned only %d unique labels across 50 calls", len(seen))
	}
}
