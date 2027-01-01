package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/raulmoracode/subatlas/internal/dns"
	"github.com/raulmoracode/subatlas/internal/domain"
	"github.com/raulmoracode/subatlas/internal/report"
	"github.com/raulmoracode/subatlas/internal/scan"
	"github.com/raulmoracode/subatlas/internal/sources"
	"github.com/raulmoracode/subatlas/internal/storage"
	"github.com/raulmoracode/subatlas/internal/wordlist"
)

const authorizationNotice = "Notice: only scan domains you own or have explicit permission to scan."

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	stdinIsTerminal := true
	if info, err := os.Stdin.Stat(); err == nil {
		stdinIsTerminal = info.Mode()&os.ModeCharDevice != 0
	}

	os.Exit(run(ctx, os.Args[1:], os.Stdin, stdinIsTerminal, os.Stdout, os.Stderr))
}

type options struct {
	listFile    string
	wordlist    string
	outDir      string
	passive     bool
	concurrency int
	rate        float64
	timeout     time.Duration
}

func run(ctx context.Context, args []string, stdin io.Reader, stdinIsTerminal bool, stdout, stderr io.Writer) int {
	opts, domains, code, handled := parseAndValidate(args, stdin, stdinIsTerminal, stderr)
	if handled {
		return code
	}

	folderNames := make(map[string]string, len(domains))
	for _, d := range domains {
		folder, err := domain.FolderName(d)
		if err != nil {
			fmt.Fprintf(stderr, "error: invalid domain %q: %v\n", d, err)
			return 2
		}
		folderNames[d] = folder
	}

	var labels []string
	if opts.wordlist != "" {
		loaded, err := wordlist.LoadFile(opts.wordlist)
		if err != nil {
			fmt.Fprintf(stderr, "error: could not read wordlist: %v\n", err)
			return 2
		}
		labels = loaded
	} else {
		labels = wordlist.Embedded()
	}

	env := storage.SystemEnvironment()
	baseDir, err := env.ResolveBaseDir(opts.outDir)
	if err != nil {
		fmt.Fprintf(stderr, "error: could not resolve output folder: %v\n", err)
		return 2
	}
	desktopDir, err := env.ResolveDesktopDir()
	if err != nil {
		fmt.Fprintf(stderr, "error: could not resolve Desktop folder: %v\n", err)
		return 2
	}
	if err := storage.EnsureBaseDir(baseDir); err != nil {
		fmt.Fprintf(stderr, "error: could not create base folder: %v\n", err)
		return 1
	}

	var passiveSource scan.PassiveSource
	if opts.passive {
		passiveSource = sources.NewCRTClient(nil)
	}
	scanner, err := scan.NewScanner(scan.Config{
		Resolver:      dns.NetResolver{},
		Passive:       passiveSource,
		Wordlist:      labels,
		Concurrency:   opts.concurrency,
		RatePerSecond: opts.rate,
		QueryTimeout:  opts.timeout,
	})
	if err != nil {
		fmt.Fprintf(stderr, "error: invalid configuration: %v\n", err)
		return 2
	}

	var generated []generatedFile
	for _, d := range domains {
		fmt.Fprintf(stdout, "domain introduced: %s\n", d)
		result, scanErr := scanner.ScanDomain(ctx, d)
		for _, warning := range result.Warnings {
			fmt.Fprintf(stderr, "warning [%s]: %s\n", d, warning)
		}
		if scanErr != nil {
			if ctx.Err() != nil || errors.Is(scanErr, context.Canceled) {
				fmt.Fprintln(stderr, "\nScan canceled by user.")
				return 130
			}
			fmt.Fprintf(stderr, "error [%s]: %v\n", d, scanErr)
			return 1
		}

		domainDir, resetErr := storage.ResetDomainDir(baseDir, folderNames[d])
		if resetErr != nil {
			fmt.Fprintf(stderr, "error: could not prepare folder for %s: %v\n", d, resetErr)
			return 1
		}
		htmlPath := filepath.Join(domainDir, "subatlas.html")
		page := report.Page{Domain: d, Subdomains: toReportSubdomains(result.Subdomains)}
		if err := report.WriteFile(htmlPath, page); err != nil {
			fmt.Fprintf(stderr, "error: could not write %s: %v\n", htmlPath, err)
			return 1
		}

		count := len(result.Subdomains)
		generated = append(generated, generatedFile{domain: d, path: htmlPath, count: count})
		fmt.Fprintln(stdout, foundMessage(count))
	}

	shortcutPath, err := storage.EnsureShortcut(storage.ShortcutOptions{
		GOOS:       env.GOOS,
		DesktopDir: desktopDir,
		BaseDir:    baseDir,
	})
	if err != nil {
		fmt.Fprintf(stderr, "error: could not create or update desktop shortcut: %v\n", err)
		return 1
	}

	writeSummary(stdout, generated, baseDir, shortcutPath)
	return 0
}

type generatedFile struct {
	domain string
	path   string
	count  int
}

func foundMessage(count int) string {
	if count == 1 {
		return "found 1 subdomain"
	}
	return fmt.Sprintf("found %d subdomains", count)
}

func writeSummary(w io.Writer, generated []generatedFile, baseDir, shortcutPath string) {
	total := 0
	for _, item := range generated {
		total += item.count
	}
	fmt.Fprintln(w, "Summary:")
	for _, item := range generated {
		fmt.Fprintf(w, "  %s: %d subdomain(s) -> %s\n", item.domain, item.count, item.path)
	}
	fmt.Fprintf(w, "  Total: %d domain(s), %d subdomain(s)\n", len(generated), total)
	fmt.Fprintf(w, "  Shortcut: %s -> %s\n", shortcutPath, baseDir)
}

func parseAndValidate(args []string, stdin io.Reader, stdinIsTerminal bool, stderr io.Writer) (options, []string, int, bool) {
	var opts options
	fs := flag.NewFlagSet("subatlas", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opts.listFile, "l", "", "read domains from a file (one or more per line)")
	fs.StringVar(&opts.wordlist, "w", "", "path to a custom wordlist (replaces the embedded wordlist)")
	fs.StringVar(&opts.outDir, "out", "", "base output folder (default <home>/subatlas)")
	fs.BoolVar(&opts.passive, "passive", true, "query Certificate Transparency via crt.sh")
	fs.IntVar(&opts.concurrency, "concurrency", 5, "number of concurrent DNS workers")
	fs.Float64Var(&opts.rate, "rate", 5, "global DNS queries per second limit")
	fs.DurationVar(&opts.timeout, "timeout", 4*time.Second, "timeout per DNS query")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Subatlas discovers subdomains and generates an HTML report per domain.\n\n")
		fmt.Fprintf(stderr, "Usage:\n  subatlas [flags] domain [domain...]\n  subatlas [flags] -l domains.txt\n  cat domains.txt | subatlas [flags]\n\n")
		fmt.Fprintf(stderr, "Example:\n  subatlas example.com example.org\n\n")
		fmt.Fprintf(stderr, "Flags:\n")
		fs.PrintDefaults()
		fmt.Fprintf(stderr, "\n%s\n", authorizationNotice)
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return opts, nil, 0, true
		}
		return opts, nil, 2, true
	}
	if opts.concurrency <= 0 {
		fmt.Fprintln(stderr, "error: -concurrency must be greater than 0")
		return opts, nil, 2, true
	}
	if opts.rate <= 0 {
		fmt.Fprintln(stderr, "error: -rate must be greater than 0")
		return opts, nil, 2, true
	}
	if opts.timeout <= 0 {
		fmt.Fprintln(stderr, "error: -timeout must be greater than 0")
		return opts, nil, 2, true
	}

	var rawDomains []string
	rawDomains = append(rawDomains, fs.Args()...)

	stdinConsumed := false
	if opts.listFile != "" {
		if opts.listFile == "-" {
			if stdin == nil {
				fmt.Fprintln(stderr, "error: standard input is not available for -l -")
				return opts, nil, 2, true
			}
			found, err := parseDomainStream(stdin)
			if err != nil {
				fmt.Fprintf(stderr, "error: could not read stdin: %v\n", err)
				return opts, nil, 2, true
			}
			rawDomains = append(rawDomains, found...)
			stdinConsumed = true
		} else {
			found, err := parseDomainFile(opts.listFile)
			if err != nil {
				fmt.Fprintf(stderr, "error: could not read -l %q: %v\n", opts.listFile, err)
				return opts, nil, 2, true
			}
			rawDomains = append(rawDomains, found...)
		}
	}
	if !stdinIsTerminal && stdin != nil && !stdinConsumed {
		found, err := parseDomainStream(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "error: could not read stdin: %v\n", err)
			return opts, nil, 2, true
		}
		rawDomains = append(rawDomains, found...)
	}

	if len(rawDomains) == 0 {
		fmt.Fprintln(stderr, "error: provide at least one domain as an argument, with -l <file>, or via stdin")
		return opts, nil, 2, true
	}

	seen := make(map[string]struct{}, len(rawDomains))
	domains := make([]string, 0, len(rawDomains))
	invalid := false
	for _, raw := range rawDomains {
		normalized, err := domain.Normalize(raw)
		if err != nil {
			fmt.Fprintf(stderr, "error: invalid domain %q: %v\n", raw, err)
			invalid = true
			continue
		}
		if _, ok := seen[normalized]; ok {
			continue
		}
		seen[normalized] = struct{}{}
		domains = append(domains, normalized)
	}
	if invalid {
		return opts, nil, 2, true
	}
	return opts, domains, 0, false
}

func parseDomainFile(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseDomainStream(f)
}

func parseDomainStream(r io.Reader) ([]string, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var domains []string
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		domains = append(domains, strings.Fields(line)...)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return domains, nil
}

func toReportSubdomains(items []scan.Subdomain) []report.Subdomain {
	out := make([]report.Subdomain, 0, len(items))
	for _, item := range items {
		out = append(out, report.Subdomain{
			Name:    item.Name,
			IPs:     item.IPs,
			Sources: item.Sources,
		})
	}
	return out
}
