// Package domain provides strict normalization and validation of DNS names.
package domain

import (
	"fmt"
	"strings"

	"golang.org/x/net/idna"
)

const (
	maxDomainLen = 253
	maxLabelLen  = 63
)

// Normalize trims surrounding whitespace, lowercases, removes a single trailing
// dot, converts IDNs to punycode, and validates the resulting ASCII domain.
func Normalize(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	name = strings.ToLower(name)
	name = strings.TrimSuffix(name, ".")

	ascii, err := idna.Lookup.ToASCII(name)
	if err != nil {
		return "", fmt.Errorf("domain: invalid domain %q: %w", raw, err)
	}
	if err := validateASCII(ascii); err != nil {
		return "", fmt.Errorf("domain: invalid domain %q: %w", raw, err)
	}
	return ascii, nil
}

// FolderName validates domain and returns it as a single safe path element.
// Windows-reserved device names are prefixed with "_" so the folder can be
// created on every supported platform.
func FolderName(domain string) (string, error) {
	name, err := Normalize(domain)
	if err != nil {
		return "", err
	}
	if name == "." || name == ".." ||
		strings.ContainsAny(name, `/\`) ||
		strings.ContainsRune(name, '\x00') ||
		strings.Contains(name, "..") {
		return "", fmt.Errorf("domain: unsafe folder name %q", domain)
	}
	firstLabel, _, _ := strings.Cut(name, ".")
	if isWindowsReservedName(firstLabel) {
		return "_" + name, nil
	}
	return name, nil
}

func isWindowsReservedName(label string) bool {
	switch label {
	case "con", "prn", "aux", "nul":
		return true
	}
	if len(label) == 4 {
		prefix := label[:3]
		digit := label[3]
		if (prefix == "com" || prefix == "lpt") && digit >= '1' && digit <= '9' {
			return true
		}
	}
	return false
}

func validateASCII(name string) error {
	if len(name) > maxDomainLen {
		return fmt.Errorf("exceeds %d characters", maxDomainLen)
	}
	labels := strings.Split(name, ".")
	if len(labels) < 2 {
		return fmt.Errorf("must have at least 2 labels")
	}
	for _, label := range labels {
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
	}
	tld := labels[len(labels)-1]
	allDigits := true
	for i := 0; i < len(tld); i++ {
		if tld[i] < '0' || tld[i] > '9' {
			allDigits = false
			break
		}
	}
	if allDigits {
		return fmt.Errorf("top-level domain %q must not be all digits", tld)
	}
	return nil
}

func isLowerAlphaNum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}
