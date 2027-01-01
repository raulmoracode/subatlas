// Package wordlist loads and normalizes candidate subdomain labels.
package wordlist

import (
	"bufio"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"

	"golang.org/x/net/idna"
)

//go:embed wordlist.txt
var embeddedList string

var (
	embeddedOnce sync.Once
	embedded     []string
	embeddedErr  error
)

const (
	maxLabelLen = 63
	maxNameLen  = 253
)

// Embedded returns a copy of the deduplicated built-in subdomain labels.
func Embedded() []string {
	embeddedOnce.Do(func() {
		embedded, embeddedErr = Parse(strings.NewReader(embeddedList))
	})
	if embeddedErr != nil {
		panic(fmt.Sprintf("wordlist: invalid embedded list: %v", embeddedErr))
	}
	return slices.Clone(embedded)
}

// Parse reads one relative label per line, ignoring blank lines and lines
// starting with '#'. It lowercases, strips a trailing dot, converts IDNs to
// punycode, validates LDH labels, and deduplicates while preserving order.
func Parse(r io.Reader) ([]string, error) {
	reader := bufio.NewReader(r)
	labels := make([]string, 0)
	seen := make(map[string]struct{})
	lineNo := 0
	for {
		line, err := reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("wordlist: read line %d: %w", lineNo+1, err)
		}
		if line != "" {
			lineNo++
			trimmed := strings.TrimSpace(line)
			if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
				label, normErr := normalizeLabel(trimmed)
				if normErr != nil {
					return nil, fmt.Errorf("wordlist: line %d: invalid label %q: %w", lineNo, trimmed, normErr)
				}
				if _, ok := seen[label]; !ok {
					seen[label] = struct{}{}
					labels = append(labels, label)
				}
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
	}
	return labels, nil
}

// LoadFile opens path and parses it with Parse.
func LoadFile(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("wordlist: open %s: %w", path, err)
	}
	defer f.Close()

	labels, err := Parse(f)
	if err != nil {
		return nil, fmt.Errorf("wordlist: load %s: %w", path, err)
	}
	return labels, nil
}

func normalizeLabel(raw string) (string, error) {
	label := strings.ToLower(raw)
	label = strings.TrimSuffix(label, ".")
	if label == "" {
		return "", fmt.Errorf("empty label")
	}
	ascii, err := idna.Lookup.ToASCII(label)
	if err != nil {
		return "", err
	}
	if len(ascii) > maxNameLen {
		return "", fmt.Errorf("exceeds %d characters", maxNameLen)
	}
	for _, part := range strings.Split(ascii, ".") {
		if err := validateLabel(part); err != nil {
			return "", err
		}
	}
	return ascii, nil
}

func validateLabel(label string) error {
	if len(label) == 0 {
		return fmt.Errorf("contains an empty label")
	}
	if len(label) > maxLabelLen {
		return fmt.Errorf("label %q exceeds %d characters", label, maxLabelLen)
	}
	for i := 0; i < len(label); i++ {
		c := label[i]
		if !isLowerAlphaNum(c) && c != '-' {
			return fmt.Errorf("label %q contains invalid character %q", label, c)
		}
	}
	if !isLowerAlphaNum(label[0]) || !isLowerAlphaNum(label[len(label)-1]) {
		return fmt.Errorf("label %q must start and end with a letter or digit", label)
	}
	return nil
}

func isLowerAlphaNum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}
