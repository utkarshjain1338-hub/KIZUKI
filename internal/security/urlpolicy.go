package security

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
)

// PolicyDecision describes the outcome of evaluating a URL against URLPolicy.
type PolicyDecision struct {
	Allowed      bool
	Reason       string
	CanonicalURI string
	Domain       string
}

// URLPolicy enforces privacy exclusions consistently at ingestion boundaries.
type URLPolicy interface {
	Evaluate(rawURL string, isIncognito bool) PolicyDecision
}

// PolicyConfig configures allowlist/denylist rules for PolicyEngine.
type PolicyConfig struct {
	Mode            string   // "allowlist" | "denylist"
	AllowedDomains  []string // e.g., ["go.dev", "docs.python.org"]
	ExcludedDomains []string // additional user-excluded domains
	ExcludedRegexes []string // RE2 linear-time regexes (daemon-side only)
}

var defaultSensitivePathPrefixes = []string{
	"/login", "/signin", "/auth", "/oauth", "/sso",
	"/checkout", "/billing", "/payment", "/account",
	"/settings", "/admin", "/reset-password",
}

var sensitiveQueryKeys = map[string]struct{}{
	"token": {}, "access_token": {}, "refresh_token": {}, "id_token": {},
	"code": {}, "state": {}, "session": {}, "sid": {}, "auth": {},
	"key": {}, "api_key": {}, "apikey": {}, "secret": {}, "sig": {},
	"signature": {}, "password": {}, "passwd": {}, "fbclid": {}, "gclid": {},
}

// PolicyEngine implements URLPolicy with defense-in-depth exclusions and query scrubbing.
type PolicyEngine struct {
	mode            string
	allowedDomains  map[string]struct{}
	excludedDomains map[string]struct{}
	excludedRegexes []*regexp.Regexp
}

// NewPolicyEngine compiles PolicyConfig into a PolicyEngine.
func NewPolicyEngine(cfg PolicyConfig) (*PolicyEngine, error) {
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "" {
		mode = "allowlist"
	}
	if mode != "allowlist" && mode != "denylist" {
		return nil, fmt.Errorf("invalid policy mode %q", cfg.Mode)
	}

	allowed := make(map[string]struct{}, len(cfg.AllowedDomains))
	for _, d := range cfg.AllowedDomains {
		d = strings.ToLower(strings.TrimSpace(d))
		if d != "" {
			allowed[d] = struct{}{}
		}
	}

	excluded := make(map[string]struct{}, len(cfg.ExcludedDomains))
	for _, d := range cfg.ExcludedDomains {
		d = strings.ToLower(strings.TrimSpace(d))
		if d != "" {
			excluded[d] = struct{}{}
		}
	}

	var regexes []*regexp.Regexp
	for _, pat := range cfg.ExcludedRegexes {
		pat = strings.TrimSpace(pat)
		if pat == "" {
			continue
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			return nil, fmt.Errorf("compile exclusion regex %q: %w", pat, err)
		}
		regexes = append(regexes, re)
	}

	return &PolicyEngine{
		mode:            mode,
		allowedDomains:  allowed,
		excludedDomains: excluded,
		excludedRegexes: regexes,
	}, nil
}

// Evaluate checks incognito, scheme, private/loopback IP, sensitive paths, exclusions,
// allowlist, and scrubs sensitive query parameters + fragments.
func (p *PolicyEngine) Evaluate(rawURL string, isIncognito bool) PolicyDecision {
	if isIncognito {
		return PolicyDecision{Allowed: false, Reason: "incognito_dropped"}
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return PolicyDecision{Allowed: false, Reason: "invalid_url"}
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return PolicyDecision{Allowed: false, Reason: "unsupported_scheme"}
	}

	host := strings.ToLower(u.Hostname())
	if isPrivateOrLocalHost(host) {
		return PolicyDecision{Allowed: false, Reason: "private_or_loopback_host"}
	}

	pathLower := strings.ToLower(u.Path)
	for _, prefix := range defaultSensitivePathPrefixes {
		if strings.HasPrefix(pathLower, prefix) {
			return PolicyDecision{Allowed: false, Reason: "sensitive_path"}
		}
	}

	if domainMatches(host, p.excludedDomains) {
		return PolicyDecision{Allowed: false, Reason: "excluded_domain"}
	}
	for _, re := range p.excludedRegexes {
		if re.MatchString(rawURL) {
			return PolicyDecision{Allowed: false, Reason: "excluded_regex"}
		}
	}

	if p.mode == "allowlist" && !domainMatches(host, p.allowedDomains) {
		return PolicyDecision{Allowed: false, Reason: "not_in_allowlist"}
	}

	u.Scheme = scheme
	u.Host = strings.ToLower(u.Host)
	u.Fragment = ""
	if u.RawQuery != "" {
		q := u.Query()
		for k := range q {
			kl := strings.ToLower(k)
			if strings.HasPrefix(kl, "utm_") {
				q.Del(k)
				continue
			}
			if _, sensitive := sensitiveQueryKeys[kl]; sensitive {
				q.Del(k)
			}
		}
		u.RawQuery = q.Encode()
	}

	return PolicyDecision{
		Allowed:      true,
		Reason:       "permitted",
		CanonicalURI: u.String(),
		Domain:       host,
	}
}

func domainMatches(host string, set map[string]struct{}) bool {
	if _, ok := set[host]; ok {
		return true
	}
	for d := range set {
		if strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

func isPrivateOrLocalHost(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}
