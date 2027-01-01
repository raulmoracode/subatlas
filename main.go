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

const authorizationNotice = "Aviso: escanea únicamente dominios propios o para los que tengas autorización."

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
			fmt.Fprintf(stderr, "error: dominio inválido %q: %v\n", d, err)
			return 2
		}
		folderNames[d] = folder
	}

	var labels []string
	if opts.wordlist != "" {
		loaded, err := wordlist.LoadFile(opts.wordlist)
		if err != nil {
			fmt.Fprintf(stderr, "error: no se pudo leer la wordlist: %v\n", err)
			return 2
		}
		labels = loaded
	} else {
		labels = wordlist.Embedded()
	}

	env := storage.SystemEnvironment()
	baseDir, err := env.ResolveBaseDir(opts.outDir)
	if err != nil {
		fmt.Fprintf(stderr, "error: no se pudo resolver la carpeta de salida: %v\n", err)
		return 2
	}
	desktopDir, err := env.ResolveDesktopDir()
	if err != nil {
		fmt.Fprintf(stderr, "error: no se pudo resolver el Escritorio: %v\n", err)
		return 2
	}
	if err := storage.EnsureBaseDir(baseDir); err != nil {
		fmt.Fprintf(stderr, "error: no se pudo crear la carpeta base: %v\n", err)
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
		Logf: func(format string, args ...any) {
			fmt.Fprintf(stdout, format+"\n", args...)
		},
	})
	if err != nil {
		fmt.Fprintf(stderr, "error: configuración inválida: %v\n", err)
		return 2
	}

	fmt.Fprintln(stderr, authorizationNotice)
	fmt.Fprintf(stdout, "Carpeta base: %s\n", baseDir)

	type generatedFile struct {
		domain string
		path   string
		count  int
	}
	var generated []generatedFile
	totalSubdomains := 0

	for _, d := range domains {
		fmt.Fprintf(stdout, "\n== %s ==\n", d)
		result, scanErr := scanner.ScanDomain(ctx, d)
		for _, warning := range result.Warnings {
			fmt.Fprintf(stderr, "aviso [%s]: %s\n", d, warning)
		}
		if scanErr != nil {
			if ctx.Err() != nil || errors.Is(scanErr, context.Canceled) {
				fmt.Fprintln(stderr, "\nEscaneo cancelado por el usuario.")
				return 130
			}
			fmt.Fprintf(stderr, "error [%s]: %v\n", d, scanErr)
			return 1
		}

		domainDir, resetErr := storage.ResetDomainDir(baseDir, folderNames[d])
		if resetErr != nil {
			fmt.Fprintf(stderr, "error: no se pudo preparar la carpeta de %s: %v\n", d, resetErr)
			return 1
		}
		htmlPath := filepath.Join(domainDir, "subatlas.html")
		page := report.Page{Domain: d, Subdomains: toReportSubdomains(result.Subdomains)}
		if err := report.WriteFile(htmlPath, page); err != nil {
			fmt.Fprintf(stderr, "error: no se pudo escribir %s: %v\n", htmlPath, err)
			return 1
		}

		generated = append(generated, generatedFile{domain: d, path: htmlPath, count: len(result.Subdomains)})
		totalSubdomains += len(result.Subdomains)
		fmt.Fprintf(stdout, "HTML: %s\n", htmlPath)
	}

	shortcutPath, err := storage.EnsureShortcut(storage.ShortcutOptions{
		GOOS:       env.GOOS,
		DesktopDir: desktopDir,
		BaseDir:    baseDir,
	})
	if err != nil {
		fmt.Fprintf(stderr, "error: no se pudo crear o actualizar el acceso directo: %v\n", err)
		return 1
	}

	fmt.Fprintln(stdout, "\nResumen:")
	for _, item := range generated {
		fmt.Fprintf(stdout, "  %s: %d subdominio(s) -> %s\n", item.domain, item.count, item.path)
	}
	fmt.Fprintf(stdout, "  Total: %d dominio(s), %d subdominio(s)\n", len(generated), totalSubdomains)
	fmt.Fprintf(stdout, "  Acceso directo: %s -> %s\n", shortcutPath, baseDir)
	return 0
}

func parseAndValidate(args []string, stdin io.Reader, stdinIsTerminal bool, stderr io.Writer) (options, []string, int, bool) {
	var opts options
	fs := flag.NewFlagSet("subatlas", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opts.listFile, "l", "", "leer dominios desde un archivo (uno o varios por línea)")
	fs.StringVar(&opts.wordlist, "w", "", "ruta a una wordlist personalizada (sustituye la embebida)")
	fs.StringVar(&opts.outDir, "out", "", "carpeta base de salida (por defecto <home>/subatlas)")
	fs.BoolVar(&opts.passive, "passive", true, "consultar Certificate Transparency en crt.sh")
	fs.IntVar(&opts.concurrency, "concurrency", 5, "número de workers DNS concurrentes")
	fs.Float64Var(&opts.rate, "rate", 5, "límite global de consultas DNS por segundo")
	fs.DurationVar(&opts.timeout, "timeout", 4*time.Second, "timeout por consulta DNS")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Subatlas descubre subdominios y genera un informe HTML por dominio.\n\n")
		fmt.Fprintf(stderr, "Uso:\n  subatlas [flags] dominio [dominio...]\n  subatlas [flags] -l dominios.txt\n  cat dominios.txt | subatlas [flags]\n\n")
		fmt.Fprintf(stderr, "Ejemplo:\n  subatlas example.com example.org\n\n")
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
		fmt.Fprintln(stderr, "error: -concurrency debe ser mayor que 0")
		return opts, nil, 2, true
	}
	if opts.rate <= 0 {
		fmt.Fprintln(stderr, "error: -rate debe ser mayor que 0")
		return opts, nil, 2, true
	}
	if opts.timeout <= 0 {
		fmt.Fprintln(stderr, "error: -timeout debe ser mayor que 0")
		return opts, nil, 2, true
	}

	var rawDomains []string
	rawDomains = append(rawDomains, fs.Args()...)

	stdinConsumed := false
	if opts.listFile != "" {
		if opts.listFile == "-" {
			if stdin == nil {
				fmt.Fprintln(stderr, "error: no hay entrada estándar disponible para -l -")
				return opts, nil, 2, true
			}
			found, err := parseDomainStream(stdin)
			if err != nil {
				fmt.Fprintf(stderr, "error: no se pudo leer stdin: %v\n", err)
				return opts, nil, 2, true
			}
			rawDomains = append(rawDomains, found...)
			stdinConsumed = true
		} else {
			found, err := parseDomainFile(opts.listFile)
			if err != nil {
				fmt.Fprintf(stderr, "error: no se pudo leer -l %q: %v\n", opts.listFile, err)
				return opts, nil, 2, true
			}
			rawDomains = append(rawDomains, found...)
		}
	}
	if !stdinIsTerminal && stdin != nil && !stdinConsumed {
		found, err := parseDomainStream(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "error: no se pudo leer stdin: %v\n", err)
			return opts, nil, 2, true
		}
		rawDomains = append(rawDomains, found...)
	}

	if len(rawDomains) == 0 {
		fmt.Fprintln(stderr, "error: indica al menos un dominio como argumento, con -l <archivo> o por stdin")
		return opts, nil, 2, true
	}

	seen := make(map[string]struct{}, len(rawDomains))
	domains := make([]string, 0, len(rawDomains))
	invalid := false
	for _, raw := range rawDomains {
		normalized, err := domain.Normalize(raw)
		if err != nil {
			fmt.Fprintf(stderr, "error: dominio inválido %q: %v\n", raw, err)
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
