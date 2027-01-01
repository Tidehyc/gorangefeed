package video

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

const (
	MaxPlayURLLength      = 512
	MaxCoverURLLength     = 512
	DefaultPlayURLPrefix  = "/media/videos/"
	DefaultCoverURLPrefix = "/media/covers/"
)

// ValidateCDNPrefix ensures an optional external CDN allowlist prefix is a strict HTTPS origin+path
// prefix without userinfo, wildcards, traversal, query, or fragment components.
func ValidateCDNPrefix(prefix string) error {
	trimmed := strings.TrimSpace(prefix)
	if trimmed == "" {
		return errors.New("cdn prefix cannot be empty")
	}
	if hasUnsafeURLChars(trimmed) {
		return fmt.Errorf("cdn prefix %q contains unsafe characters", trimmed)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("invalid cdn prefix %q: %w", trimmed, err)
	}
	if u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("cdn prefix %q must use https scheme with a valid host", trimmed)
	}
	if u.User != nil {
		return fmt.Errorf("cdn prefix %q must not contain userinfo", trimmed)
	}
	if strings.Contains(u.Host, "*") {
		return fmt.Errorf("cdn prefix %q must not contain wildcard host", trimmed)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("cdn prefix %q must not contain query or fragment", trimmed)
	}
	if hasTraversal(u.EscapedPath()) {
		return fmt.Errorf("cdn prefix %q must not contain path traversal", trimmed)
	}
	if u.Path != "" && !strings.HasPrefix(u.Path, "/") {
		return fmt.Errorf("cdn prefix %q path must start with /", trimmed)
	}
	return nil
}

// ValidatePlayURL enforces the default /media/videos/ prefix whitelist plus any configured HTTPS
// CDN prefixes.
func ValidatePlayURL(raw string, allowedCDNPrefixes ...string) error {
	if strings.TrimSpace(raw) == "" {
		return ErrEmptyPlayURL
	}
	if len(raw) > MaxPlayURLLength {
		return ErrPlayURLTooLong
	}
	if !matchesMediaWhitelist(raw, DefaultPlayURLPrefix, allowedCDNPrefixes) {
		return ErrInvalidPlayURL
	}
	return nil
}

// ValidateCoverURL allows an empty cover URL or enforces /media/covers/ plus any configured HTTPS
// CDN prefixes.
func ValidateCoverURL(raw string, allowedCDNPrefixes ...string) error {
	if raw == "" {
		return nil
	}
	if strings.TrimSpace(raw) == "" {
		return ErrInvalidCoverURL
	}
	if len(raw) > MaxCoverURLLength {
		return ErrCoverURLTooLong
	}
	if !matchesMediaWhitelist(raw, DefaultCoverURLPrefix, allowedCDNPrefixes) {
		return ErrInvalidCoverURL
	}
	return nil
}

func hasUnsafeURLChars(s string) bool {
	if strings.ContainsAny(s, "\\ \t\r\n") {
		return true
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func hasTraversal(path string) bool {
	if strings.Contains(path, "..") {
		return true
	}
	lower := strings.ToLower(path)
	if strings.Contains(lower, "%2e") || strings.Contains(lower, "%5c") || strings.Contains(path, "//") {
		return true
	}
	return false
}

func matchesMediaWhitelist(raw string, localPrefix string, allowedCDNPrefixes []string) bool {
	if hasUnsafeURLChars(raw) {
		return false
	}

	// Local relative media path
	if strings.HasPrefix(raw, localPrefix) {
		if strings.ContainsAny(raw, "?#") {
			return false
		}
		tail := strings.TrimPrefix(raw, localPrefix)
		if tail == "" || hasTraversal(raw) {
			return false
		}
		return true
	}

	if len(allowedCDNPrefixes) == 0 {
		return false
	}

	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return false
	}
	escapedPath := u.EscapedPath()
	if escapedPath == "" || hasTraversal(escapedPath) {
		return false
	}
	rawHost := strings.ToLower(u.Host)

	for _, rawPrefix := range allowedCDNPrefixes {
		if err := ValidateCDNPrefix(rawPrefix); err != nil {
			continue
		}
		pu, err := url.Parse(strings.TrimSpace(rawPrefix))
		if err != nil {
			continue
		}
		if rawHost != strings.ToLower(pu.Host) {
			continue
		}
		basePath := pu.EscapedPath()
		if basePath == "" {
			basePath = "/"
		}
		if !strings.HasSuffix(basePath, "/") {
			basePath += "/"
		}
		if strings.HasPrefix(escapedPath, basePath) && len(escapedPath) > len(basePath) {
			return true
		}
	}
	return false
}
