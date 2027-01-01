// Package proxy resolves the proxy Dipper's outbound HTTP requests use.
// A desktop app launched from the Start menu has no *_PROXY in its
// environment, so without this every request to the source goes direct
// even when the user's system proxy is the only way to reach it.
package proxy

import (
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	ModeAuto   = "auto"
	ModeDirect = "direct"
	ModeCustom = "custom"
)

// NewHTTPClient returns an HTTP client whose transport routes outbound
// requests through Func with shared connection-pooling defaults.
func NewHTTPClient(timeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = Func
	transport.ForceAttemptHTTP2 = true
	transport.MaxIdleConns = 16
	transport.MaxIdleConnsPerHost = 4
	transport.IdleConnTimeout = 90 * time.Second
	return &http.Client{Timeout: timeout, Transport: transport}
}

// System is one proxy address plus the hosts that bypass it.
type System struct {
	URL    string
	Bypass []string
}

type proxyConfig struct {
	mode     string
	address  string
	parsed   *url.URL
	parseErr error
}

type compiledBypass struct {
	local    bool
	exact    []string
	suffixes []string
}

type cachedSystem struct {
	raw      System
	parsed   *url.URL
	parseErr error
	bypass   compiledBypass
}

var (
	configPtr    atomic.Pointer[proxyConfig]
	sysMu        sync.RWMutex
	sysRefreshMu sync.Mutex
	sysAt        time.Time
	sysVal       System
	sysParsed    cachedSystem
	readSys      = readSystem
	envProxy     = http.ProxyFromEnvironment
)

func init() {
	configPtr.Store(&proxyConfig{mode: ModeAuto})
}

func makeConfig(modeName, customURL string) *proxyConfig {
	modeName = strings.TrimSpace(modeName)
	switch modeName {
	case ModeDirect:
		return &proxyConfig{mode: ModeDirect}
	case ModeCustom:
		customURL = strings.TrimSpace(customURL)
		u, err := parse(customURL)
		return &proxyConfig{mode: ModeCustom, address: customURL, parsed: u, parseErr: err}
	default:
		return &proxyConfig{mode: ModeAuto}
	}
}

// Configure stores the user's choice. Mode and address are published atomically
// so a request cannot mix the old choice with a new address.
func Configure(modeName, customURL string) {
	configPtr.Store(makeConfig(modeName, customURL))
}

// Validate checks a mode and address as they are persisted. An unknown mode
// is not an error: it is stored as read, and an app too old to know it
// falls back to auto.
func Validate(modeName, address string) error {
	if modeName != ModeCustom {
		return nil
	}
	address = strings.TrimSpace(address)
	if address == "" {
		return errors.New("custom proxy requires an address")
	}
	u, err := parse(address)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5") || u.Hostname() == "" {
		return errors.New("invalid proxy address: want http, https or socks5")
	}
	return nil
}

// Func is an http.Transport Proxy function. Loopback never goes through a
// proxy: tests and local tooling must be able to observe requests.
func Func(req *http.Request) (*url.URL, error) {
	return resolveConfig(req, configPtr.Load())
}

func ForSettings(modeName, address string) func(*http.Request) (*url.URL, error) {
	cfg := makeConfig(modeName, address)
	return func(req *http.Request) (*url.URL, error) {
		return resolveConfig(req, cfg)
	}
}

func cloneURL(u *url.URL) *url.URL {
	if u == nil {
		return nil
	}
	cp := *u
	return &cp
}

func resolveConfig(req *http.Request, cfg *proxyConfig) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	host := req.URL.Hostname()
	if loopback(host) {
		return nil, nil
	}
	switch cfg.mode {
	case ModeDirect:
		return nil, nil
	case ModeCustom:
		if cfg.parseErr != nil {
			return nil, cfg.parseErr
		}
		return cloneURL(cfg.parsed), nil
	}
	if p, err := envProxy(req); p != nil || err != nil {
		return p, err
	}
	sys := systemCached()
	if sys.raw.URL == "" || sys.bypass.matches(host) {
		return nil, nil
	}
	if sys.parseErr != nil {
		return nil, sys.parseErr
	}
	return cloneURL(sys.parsed), nil
}

func SplitAddress(address string) (host, username, password string) {
	parsed, err := parse(address)
	if err != nil || parsed == nil || parsed.User == nil {
		return address, "", ""
	}
	username = parsed.User.Username()
	password, _ = parsed.User.Password()
	parsed.User = nil
	return parsed.String(), username, password
}

func AddressWithCredentials(address, username, password string) (string, error) {
	address = strings.TrimSpace(address)
	parsed, err := parse(address)
	if err != nil || parsed == nil || parsed.User != nil {
		return "", errors.New("invalid proxy address")
	}
	if err := Validate(ModeCustom, address); err != nil {
		return "", err
	}
	if username == "" && password == "" {
		return address, nil
	}
	parsed.User = url.UserPassword(username, password)
	return parsed.String(), nil
}

// parse reads a proxy address; a bare host:port is an HTTP proxy.
func parse(s string) (*url.URL, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	return url.Parse(s)
}

func loopback(host string) bool {
	if host == "" {
		return false
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	first := host[0]
	if (first < '0' || first > '9') && strings.IndexByte(host, ':') < 0 {
		return false
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.IsLoopback()
}

func compileBypass(list []string) compiledBypass {
	var out compiledBypass
	for _, b := range list {
		b = strings.ToLower(strings.TrimSpace(b))
		switch {
		case b == "":
		case b == "<local>":
			out.local = true
		case strings.HasPrefix(b, "*."), strings.HasPrefix(b, "."):
			out.suffixes = append(out.suffixes, strings.TrimPrefix(b, "*"))
		default:
			out.exact = append(out.exact, b)
		}
	}
	return out
}

func (c compiledBypass) matches(host string) bool {
	if !c.local && len(c.exact) == 0 && len(c.suffixes) == 0 {
		return false
	}
	for i := 0; i < len(host); i++ {
		if host[i] >= 'A' && host[i] <= 'Z' {
			host = strings.ToLower(host)
			break
		}
	}
	if c.local && strings.IndexByte(host, '.') < 0 {
		return true
	}
	for _, exact := range c.exact {
		if host == exact {
			return true
		}
	}
	for _, suffix := range c.suffixes {
		if strings.HasSuffix(host, suffix) || host == suffix[1:] {
			return true
		}
	}
	return false
}

// bypassed matches the system exception list: exact hosts, "*.example.com"
// or ".example.com" suffixes, and "<local>" for dotless names.
func bypassed(host string, list []string) bool {
	return compileBypass(list).matches(host)
}

func systemTTL(raw System) time.Duration {
	if raw.URL == "" {
		return 2 * time.Second
	}
	return 15 * time.Second
}

// System reads the system proxy, at most every 15 seconds while one is set
// and every 2 while none is. An app started at login comes up before the
// proxy client does, and a long cache would leave its requests direct for
// minutes after the user turned the proxy on.
func system() System {
	return systemCached().raw
}

func systemCached() cachedSystem {
	sysMu.RLock()
	if !sysAt.IsZero() && time.Since(sysAt) <= systemTTL(sysVal) {
		cached := sysParsed
		sysMu.RUnlock()
		return cached
	}
	sysMu.RUnlock()

	sysRefreshMu.Lock()
	defer sysRefreshMu.Unlock()

	sysMu.RLock()
	if !sysAt.IsZero() && time.Since(sysAt) <= systemTTL(sysVal) {
		cached := sysParsed
		sysMu.RUnlock()
		return cached
	}
	sysMu.RUnlock()

	raw := readSys()
	var parsed *url.URL
	var parseErr error
	if raw.URL != "" {
		parsed, parseErr = parse(raw.URL)
	}
	next := cachedSystem{
		raw:      raw,
		parsed:   parsed,
		parseErr: parseErr,
		bypass:   compileBypass(raw.Bypass),
	}
	now := time.Now()
	sysMu.Lock()
	sysVal = raw
	sysParsed = next
	sysAt = now
	sysMu.Unlock()
	return next
}

// Describe says what auto mode uses right now: the proxy address, where it
// came from ("environment" or "system"), or "" with "none" when it goes
// direct. A userinfo part is left out of the address shown.
func Describe() (address, source string) {
	req := &http.Request{URL: &url.URL{Scheme: "https", Host: "mikanime.tv"}}
	if p, err := envProxy(req); err == nil && p != nil {
		return redact(p.String()), "environment"
	}
	if sys := system(); sys.URL != "" {
		return redact(sys.URL), "system"
	}
	return "", "none"
}

func redact(raw string) string {
	u, err := parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	u.User = nil
	return u.String()
}
