package netsec

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"retrorb/api/internal/domain"
	"retrorb/api/internal/ports"
)

const (
	// BrowserUserAgent mimics a desktop browser when fetching upstream ROM portals.
	BrowserUserAgent  = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0 Safari/537.36"
	maxRedirects      = 5
	dnsCacheTTL       = 2 * time.Minute
	dnsCacheMaxSize   = 256
	transportPoolSize = 64
)

var knownDownloadExtensions = map[string]struct{}{
	".zip": {}, ".7z": {}, ".rar": {}, ".gz": {}, ".tar": {}, ".iso": {}, ".chd": {}, ".rvz": {},
	".cso": {}, ".wbfs": {}, ".pbp": {}, ".cia": {}, ".3ds": {}, ".nds": {}, ".nsp": {}, ".xci": {},
	".gba": {}, ".gb": {}, ".gbc": {}, ".nes": {}, ".sfc": {}, ".smc": {}, ".n64": {}, ".z64": {},
	".v64": {}, ".gcm": {}, ".md": {}, ".gen": {}, ".sms": {}, ".gg": {}, ".rom": {}, ".bin": {},
}

var (
	invalidFilenameCharsRe = regexp.MustCompile(`[<>:"/\\|?*]`)
	rangeHeaderRe          = regexp.MustCompile(`(?i)^bytes=(\d+)-$`)
	extraReservedCIDRs     []*net.IPNet
)

func init() {
	for _, cidr := range []string{
		"100.64.0.0/10",
		"192.0.0.0/24",
		"192.0.2.0/24",
		"198.18.0.0/15",
		"198.51.100.0/24",
		"203.0.113.0/24",
		"240.0.0.0/4",
		"2001:db8::/32",
		"100::/64",
	} {
		_, network, err := net.ParseCIDR(cidr)
		if err == nil && network != nil {
			extraReservedCIDRs = append(extraReservedCIDRs, network)
		}
	}
}

// SystemResolver resolves hostnames using the OS DNS resolver.
type SystemResolver struct{}

// LookupIPAddr implements ports.IPResolver via net.DefaultResolver.
func (SystemResolver) LookupIPAddr(ctx context.Context, host string) ([]string, error) {
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(addrs))
	out := make([]string, 0, len(addrs))
	for _, addr := range addrs {
		ipStr := addr.IP.String()
		if _, exists := seen[ipStr]; !exists {
			seen[ipStr] = struct{}{}
			out = append(out, ipStr)
		}
	}
	return out, nil
}

// SanitizeFilename returns a portable basename safe for Content-Disposition and disk.
func SanitizeFilename(value *string, fallback string) string {
	if value == nil {
		return fallback
	}
	normalized := strings.ReplaceAll(*value, "\\", "/")
	parts := strings.Split(normalized, "/")
	basename := parts[len(parts)-1]

	var clean strings.Builder
	clean.Grow(len(basename))
	for i := 0; i < len(basename); i++ {
		if basename[i] >= 32 && basename[i] != 127 {
			clean.WriteByte(basename[i])
		}
	}
	res := invalidFilenameCharsRe.ReplaceAllString(clean.String(), "_")
	res = strings.Trim(res, " .")
	if res == "" || res == "." || res == ".." {
		return fallback
	}
	if len(res) > 180 {
		dot := strings.LastIndexByte(res, '.')
		if dot > 0 && dot < len(res)-1 {
			stem := res[:dot]
			suffix := res[dot+1:]
			if len(stem) > 150 {
				stem = stem[:150]
			}
			if len(suffix) > 20 {
				suffix = suffix[:20]
			}
			res = stem + "." + suffix
		} else {
			res = res[:180]
		}
	}
	return res
}

// ParseRangeStart parses an open-ended HTTP byte Range header (`bytes=<start>-`).
func ParseRangeStart(value string) (*int64, error) {
	stripped := strings.TrimSpace(value)
	if stripped == "" {
		return nil, nil
	}
	matches := rangeHeaderRe.FindStringSubmatch(stripped)
	if len(matches) != 2 {
		return nil, domain.BadRequest("Invalid download byte range.")
	}
	start, err := strconv.ParseInt(matches[1], 10, 64)
	if err != nil || start < 0 {
		return nil, domain.BadRequest("Invalid download byte range.")
	}
	if start == 0 {
		return nil, nil
	}
	return &start, nil
}

// NormalizeHostname returns a trimmed, lowercased hostname for exact-match policy checks.
func NormalizeHostname(host string) string {
	return strings.ToLower(strings.TrimSpace(host))
}

// BuildAllowedHostSet normalizes an allowlist of exact hostnames into a lookup set.
func BuildAllowedHostSet(hosts []string) map[string]struct{} {
	set := make(map[string]struct{}, len(hosts))
	for _, h := range hosts {
		norm := NormalizeHostname(h)
		if norm != "" {
			set[norm] = struct{}{}
		}
	}
	return set
}

// IsAllowedHost reports whether host exactly matches an entry in allowed (case-insensitive).
func IsAllowedHost(host string, allowed map[string]struct{}) bool {
	norm := NormalizeHostname(host)
	if norm == "" {
		return false
	}
	_, ok := allowed[norm]
	return ok
}

// ValidateHTTPSURL validates that value is a safe HTTPS URL on port 443 without userinfo, fragment, backslash, or control characters.
func ValidateHTTPSURL(value string) (*url.URL, error) {
	if value == "" || value != strings.TrimSpace(value) || len(value) > 4096 ||
		strings.Contains(value, "\\") || strings.Contains(value, "#") {
		return nil, domain.BadRequest("Invalid download URL.")
	}
	for i := 0; i < len(value); i++ {
		if value[i] < 32 || value[i] == 127 {
			return nil, domain.BadRequest("Invalid download URL.")
		}
	}

	schemeEnd := strings.Index(value, "://")
	if schemeEnd <= 0 {
		return nil, domain.BadRequest("Invalid download URL.")
	}
	rawScheme := value[:schemeEnd]
	if strings.ContainsRune(rawScheme, ' ') {
		return nil, domain.BadRequest("Invalid download URL.")
	}
	rest := value[schemeEnd+3:]
	netlocEnd := strings.IndexAny(rest, "/?#")
	rawNetloc := rest
	if netlocEnd >= 0 {
		rawNetloc = rest[:netlocEnd]
	}
	if strings.ContainsRune(rawNetloc, ' ') {
		return nil, domain.BadRequest("Invalid download URL.")
	}

	parsed, err := url.Parse(value)
	if err != nil {
		return nil, domain.BadRequest("Invalid download URL.")
	}
	host := NormalizeHostname(parsed.Hostname())
	port := parsed.Port()
	if strings.ToLower(parsed.Scheme) != "https" ||
		host == "" ||
		(port != "" && port != "443") ||
		parsed.User != nil {
		return nil, domain.BadRequest("Invalid download URL.")
	}
	return parsed, nil
}

// NormalizeDownloadURL validates syntax and percent-encodes spaces/non-ASCII in path and query.
func NormalizeDownloadURL(value string) (string, error) {
	parsed, err := ValidateHTTPSURL(value)
	if err != nil {
		return "", err
	}
	host := NormalizeHostname(parsed.Hostname())
	if (host == "romsfun.com" || host == "www.romsfun.com") && strings.HasPrefix(parsed.Path, "/download/") {
		return "", domain.BadRequest("Invalid download URL.")
	}

	rawPath := parsed.Path
	if parsed.RawPath != "" {
		rawPath = parsed.RawPath
	}
	encodedPath := percentEncodePreserve(rawPath, "/:@!$&'()*+,;=-._~%")
	encodedQuery := percentEncodePreserve(parsed.RawQuery, "=&+/:@!$'()*,;=-._~%")

	var out strings.Builder
	out.WriteString("https://")
	out.WriteString(parsed.Host)
	out.WriteString(encodedPath)
	if encodedQuery != "" {
		out.WriteByte('?')
		out.WriteString(encodedQuery)
	}
	return out.String(), nil
}

func percentEncodePreserve(input, safeChars string) string {
	var b strings.Builder
	b.Grow(len(input))
	const hex = "0123456789ABCDEF"
	for i := 0; i < len(input); i++ {
		c := input[i]
		if (c >= 'A' && c <= 'Z') ||
			(c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') ||
			strings.IndexByte(safeChars, c) >= 0 {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0x0F])
		}
	}
	return b.String()
}

// ResolveDownloadFilename appends a known archive/ROM extension from downloadURL when missing.
func ResolveDownloadFilename(filename *string, downloadURL *string) string {
	sanitized := SanitizeFilename(filename, "download.zip")
	if downloadURL == nil || *downloadURL == "" {
		return sanitized
	}
	if _, known := knownDownloadExtensions[strings.ToLower(filepath.Ext(sanitized))]; known {
		return sanitized
	}
	parsed, err := url.Parse(*downloadURL)
	if err != nil {
		return sanitized
	}
	decodedPath, err := url.PathUnescape(parsed.Path)
	if err != nil {
		decodedPath = parsed.Path
	}
	urlExt := strings.ToLower(filepath.Ext(decodedPath))
	if _, known := knownDownloadExtensions[urlExt]; known && urlExt != ".bin" {
		combined := sanitized + urlExt
		return SanitizeFilename(&combined, "download.zip")
	}
	return sanitized
}

// NormalizeGameDownloads validates download URLs and resolves filenames on game details.
func NormalizeGameDownloads(details domain.GameDetails) domain.GameDetails {
	if len(details.Downloads) == 0 {
		return details
	}
	normalized := make([]domain.DownloadDetails, len(details.Downloads))
	for i, entry := range details.Downloads {
		copyEntry := entry
		if copyEntry.DownloadURL != nil {
			trimmed := strings.TrimSpace(*copyEntry.DownloadURL)
			if trimmed == "" {
				copyEntry.DownloadURL = nil
			} else if cleanURL, err := NormalizeDownloadURL(trimmed); err != nil {
				copyEntry.DownloadURL = nil
			} else {
				copyEntry.DownloadURL = &cleanURL
			}
		}
		if copyEntry.Filename != nil && strings.TrimSpace(*copyEntry.Filename) != "" {
			resolved := ResolveDownloadFilename(copyEntry.Filename, copyEntry.DownloadURL)
			copyEntry.Filename = &resolved
		}
		normalized[i] = copyEntry
	}
	details.Downloads = normalized
	return details
}

// IsPublicIP reports whether rawIP is globally routable (blocking loopback, RFC1918, CGNAT, link-local, ULA, docs).
func IsPublicIP(rawIP string) (bool, error) {
	ip := net.ParseIP(rawIP)
	if ip == nil {
		return false, domain.BadRequest("Invalid download URL.")
	}
	if !ip.IsGlobalUnicast() ||
		ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified() {
		return false, nil
	}
	for _, cidr := range extraReservedCIDRs {
		if cidr.Contains(ip) {
			return false, nil
		}
	}
	return true, nil
}

// PublicAddresses resolves hostname and ensures every address returned is public.
func PublicAddresses(ctx context.Context, resolver ports.IPResolver, hostname string) ([]string, error) {
	addrs, err := resolver.LookupIPAddr(ctx, hostname)
	if err != nil || len(addrs) == 0 {
		return nil, domain.BadGateway("Could not resolve the download server.", err)
	}
	for _, addr := range addrs {
		ok, parseErr := IsPublicIP(addr)
		if parseErr != nil {
			return nil, parseErr
		}
		if !ok {
			return nil, domain.BadRequest("Download URL destination is not allowed.")
		}
	}
	return PreferIPv4(addrs), nil
}

// EnsurePublicHTTPSURL validates syntax and DNS results for targetURL.
func EnsurePublicHTTPSURL(ctx context.Context, resolver ports.IPResolver, targetURL string) (string, []string, error) {
	normalized, err := NormalizeDownloadURL(targetURL)
	if err != nil {
		return "", nil, err
	}
	parsed, err := url.Parse(normalized)
	if err != nil || parsed.Hostname() == "" {
		return "", nil, domain.BadRequest("Invalid download URL.")
	}
	addrs, err := PublicAddresses(ctx, resolver, parsed.Hostname())
	if err != nil {
		return "", nil, err
	}
	return normalized, addrs, nil
}

// TransportFactory constructs a per-hop HTTP RoundTripper pinned to resolvedIP while keeping TLS SNI as serverName.
type TransportFactory func(pinnedIP, serverName string) http.RoundTripper

type cachedDNS struct {
	addrs     []string
	expiresAt time.Time
}

// PinnedDownloader opens HTTPS download streams bound to DNS-validated public IPs across every redirect.
type PinnedDownloader struct {
	resolver         ports.IPResolver
	transportFactory TransportFactory
	usePool          bool
	mu               sync.RWMutex
	dnsCache         map[string]cachedDNS
	transports       map[string]http.RoundTripper
}

// NewPinnedDownloader builds a PinnedDownloader with HTTP/2 connection pooling and short-TTL DNS caching.
func NewPinnedDownloader(resolver ports.IPResolver) *PinnedDownloader {
	if resolver == nil {
		resolver = SystemResolver{}
	}
	return &PinnedDownloader{
		resolver:         resolver,
		transportFactory: newPooledPinnedTransport,
		usePool:          true,
		dnsCache:         make(map[string]cachedDNS),
		transports:       make(map[string]http.RoundTripper),
	}
}

// NewPinnedDownloaderWithTransport allows tests to supply custom pinned RoundTrippers.
func NewPinnedDownloaderWithTransport(resolver ports.IPResolver, factory TransportFactory) *PinnedDownloader {
	if resolver == nil {
		resolver = SystemResolver{}
	}
	usePool := factory == nil
	if factory == nil {
		factory = newPooledPinnedTransport
	}
	return &PinnedDownloader{
		resolver:         resolver,
		transportFactory: factory,
		usePool:          usePool,
		dnsCache:         make(map[string]cachedDNS),
		transports:       make(map[string]http.RoundTripper),
	}
}

// NewPinnedTransport builds an *http.Transport that always dials pinnedIP:443 while
// validating TLS certificates and SNI against serverName.
func NewPinnedTransport(pinnedIP, serverName string, responseHeaderTimeout time.Duration, disableCompression bool) http.RoundTripper {
	if responseHeaderTimeout <= 0 {
		responseHeaderTimeout = 60 * time.Second
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	return &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, net.JoinHostPort(pinnedIP, "443"))
		},
		TLSClientConfig: &tls.Config{
			ServerName: serverName,
			MinVersion: tls.VersionTLS12,
		},
		ResponseHeaderTimeout: responseHeaderTimeout,
		DisableCompression:    disableCompression,
		MaxIdleConns:          1,
	}
}

func newPooledPinnedTransport(pinnedIP, serverName string) http.RoundTripper {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 15 * time.Second}
	return &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, net.JoinHostPort(pinnedIP, "443"))
		},
		TLSClientConfig: &tls.Config{
			ServerName: serverName,
			MinVersion: tls.VersionTLS12,
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   16,
		MaxConnsPerHost:       16,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
		DisableCompression:    true,
	}
}

// ResetConnections closes idle pooled transports and clears DNS/transport caches so
// subsequent requests dial fresh sockets on the active network interface.
func (d *PinnedDownloader) ResetConnections() {
	d.mu.Lock()
	for k, tr := range d.transports {
		closeTransport(tr)
		delete(d.transports, k)
	}
	if d.dnsCache != nil {
		clear(d.dnsCache)
	}
	d.mu.Unlock()
}

func (d *PinnedDownloader) resolvePublicAddresses(ctx context.Context, hostname string) ([]string, error) {
	if !d.usePool {
		return PublicAddresses(ctx, d.resolver, hostname)
	}
	key := NormalizeHostname(hostname)
	now := time.Now()
	d.mu.RLock()
	entry, ok := d.dnsCache[key]
	d.mu.RUnlock()
	if ok && now.Before(entry.expiresAt) && len(entry.addrs) > 0 {
		return entry.addrs, nil
	}

	addrs, err := PublicAddresses(ctx, d.resolver, hostname)
	if err != nil {
		return nil, err
	}
	copied := append([]string(nil), addrs...)
	d.mu.Lock()
	if d.dnsCache == nil {
		d.dnsCache = make(map[string]cachedDNS)
	}
	if len(d.dnsCache) >= dnsCacheMaxSize {
		for k, v := range d.dnsCache {
			if !now.Before(v.expiresAt) {
				delete(d.dnsCache, k)
			}
		}
		if len(d.dnsCache) >= dnsCacheMaxSize {
			clear(d.dnsCache)
		}
	}
	d.dnsCache[key] = cachedDNS{addrs: copied, expiresAt: now.Add(dnsCacheTTL)}
	d.mu.Unlock()
	return copied, nil
}

func (d *PinnedDownloader) getTransport(pinnedIP, serverName string) http.RoundTripper {
	if !d.usePool {
		return d.transportFactory(pinnedIP, serverName)
	}
	key := pinnedIP + "\x00" + NormalizeHostname(serverName)
	d.mu.RLock()
	tr, ok := d.transports[key]
	d.mu.RUnlock()
	if ok {
		return tr
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	if tr, exists := d.transports[key]; exists {
		return tr
	}
	if d.transports == nil {
		d.transports = make(map[string]http.RoundTripper)
	}
	if len(d.transports) >= transportPoolSize {
		for k, old := range d.transports {
			closeTransport(old)
			delete(d.transports, k)
			break
		}
	}
	tr = d.transportFactory(pinnedIP, serverName)
	d.transports[key] = tr
	return tr
}

type pinnedBody struct {
	io.ReadCloser
	cleanup func()
}

func (p *pinnedBody) Close() error {
	err := p.ReadCloser.Close()
	if p.cleanup != nil {
		p.cleanup()
	}
	return err
}

// RemoteHTTPStatusError exposes non-2xx upstream status codes, optional Retry-After delays,
// and parsed upstream error text to adaptive download callers while preserving user-safe boundaries.
type RemoteHTTPStatusError struct {
	StatusCode          int
	RetryAfter          time.Duration
	CloudflareChallenge bool
	UpstreamMessage     string
}

func (e *RemoteHTTPStatusError) Error() string {
	return fmt.Sprintf("upstream HTTP %d", e.StatusCode)
}

func parseRetryAfter(raw string) time.Duration {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0
	}
	if secs, err := strconv.Atoi(trimmed); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if when, err := http.ParseTime(trimmed); err == nil {
		d := time.Until(when)
		if d > 0 {
			return d
		}
	}
	return 0
}

// OpenPinned opens targetURL via DNS-pinned hops, forwarding cookies/Referer/Range and blocking HTML/SSRF.
func (d *PinnedDownloader) OpenPinned(
	ctx context.Context,
	targetURL string,
	opts ports.OpenPinnedOptions,
) (io.ReadCloser, int, http.Header, error) {
	stream, err := d.OpenPinnedDetailed(ctx, targetURL, opts)
	if err != nil {
		return nil, 0, nil, err
	}
	return stream.Body, stream.Status, stream.Headers, nil
}

// OpenPinnedDetailed opens targetURL via DNS-pinned hops and returns the final URL and accumulated cookies.
func (d *PinnedDownloader) OpenPinnedDetailed(
	ctx context.Context,
	targetURL string,
	opts ports.OpenPinnedOptions,
) (domain.PinnedStream, error) {
	userAgent := strings.TrimSpace(opts.UserAgent)
	if userAgent == "" {
		userAgent = BrowserUserAgent
	}
	currentURL := targetURL
	currentMethod := strings.ToUpper(strings.TrimSpace(opts.Method))
	if currentMethod == "" {
		currentMethod = http.MethodGet
	}

	var currentBody string
	if currentMethod == http.MethodPost && len(opts.FormData) > 0 {
		form := url.Values{}
		for k, v := range opts.FormData {
			form.Set(k, v)
		}
		currentBody = form.Encode()
	}

	jar, _ := cookiejar.New(nil)
	var collectedCookies []*http.Cookie
	if len(opts.Cookies) > 0 {
		if initParsed, parseErr := url.Parse(targetURL); parseErr == nil && initParsed.Hostname() != "" {
			jar.SetCookies(initParsed, opts.Cookies)
			collectedCookies = append(collectedCookies, opts.Cookies...)
		}
	}

	enforceAllowedHosts := len(opts.AllowedHosts) > 0
	var allowedHostSet map[string]struct{}
	if enforceAllowedHosts {
		allowedHostSet = BuildAllowedHostSet(opts.AllowedHosts)
	}

	for redirectCount := 0; redirectCount <= maxRedirects; redirectCount++ {
		normalizedURL, err := NormalizeDownloadURL(currentURL)
		if err != nil {
			return domain.PinnedStream{}, err
		}
		parsed, err := url.Parse(normalizedURL)
		if err != nil || parsed.Hostname() == "" {
			return domain.PinnedStream{}, domain.BadRequest("Invalid download URL.")
		}
		hostname := parsed.Hostname()
		if enforceAllowedHosts && !IsAllowedHost(hostname, allowedHostSet) {
			return domain.PinnedStream{}, domain.BadRequest("Download URL destination is not allowed.")
		}
		addrs, err := d.resolvePublicAddresses(ctx, hostname)
		if err != nil {
			return domain.PinnedStream{}, err
		}
		validatedURL := normalizedURL
		pinnedIP := addrs[0]

		var bodyReader io.Reader
		if currentBody != "" {
			bodyReader = strings.NewReader(currentBody)
		}
		req, err := http.NewRequestWithContext(ctx, currentMethod, validatedURL, bodyReader)
		if err != nil {
			return domain.PinnedStream{}, domain.BadGateway("Could not start the remote download.", err)
		}
		req.Host = hostname
		req.Header.Set("Accept", "application/octet-stream,application/zip,application/x-7z-compressed,*/*")
		req.Header.Set("Accept-Encoding", "identity")
		req.Header.Set("User-Agent", userAgent)
		if opts.Referer != "" {
			req.Header.Set("Referer", opts.Referer)
		}
		if currentMethod == http.MethodPost && currentBody != "" {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if refParsed, refErr := url.Parse(opts.Referer); refErr == nil && refParsed.Scheme != "" && refParsed.Host != "" {
				req.Header.Set("Origin", refParsed.Scheme+"://"+refParsed.Host)
			}
		}

		rangeHeader := ""
		if opts.RangeStart != nil && opts.RangeEnd != nil && *opts.RangeStart >= 0 && *opts.RangeEnd >= *opts.RangeStart {
			rangeHeader = fmt.Sprintf("bytes=%d-%d", *opts.RangeStart, *opts.RangeEnd)
		} else if opts.RangeStart != nil && *opts.RangeStart > 0 {
			rangeHeader = fmt.Sprintf("bytes=%d-", *opts.RangeStart)
		}
		if rangeHeader != "" {
			req.Header.Set("Range", rangeHeader)
			if ifRange := strings.TrimSpace(opts.IfRange); ifRange != "" {
				req.Header.Set("If-Range", ifRange)
			}
		}

		for _, cookie := range jar.Cookies(req.URL) {
			req.AddCookie(cookie)
		}

		transport := d.getTransport(pinnedIP, hostname)
		client := &http.Client{
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}

		resp, err := client.Do(req)
		if err != nil {
			if !d.usePool {
				closeTransport(transport)
			}
			return domain.PinnedStream{}, domain.BadGateway("Could not start the remote download.", err)
		}
		if cookies := resp.Cookies(); len(cookies) > 0 {
			jar.SetCookies(req.URL, cookies)
			collectedCookies = append(collectedCookies, cookies...)
		}

		if isRedirectStatus(resp.StatusCode) {
			location := resp.Header.Get("Location")
			_ = resp.Body.Close()
			if !d.usePool {
				closeTransport(transport)
			}
			if location == "" || redirectCount >= maxRedirects {
				return domain.PinnedStream{}, domain.BadGateway("The download server exceeded the redirect limit.", nil)
			}
			nextRef, parseErr := url.Parse(location)
			if parseErr != nil {
				return domain.PinnedStream{}, domain.BadRequest("Invalid download URL.")
			}
			currentURL = parsed.ResolveReference(nextRef).String()
			if (resp.StatusCode == http.StatusMovedPermanently ||
				resp.StatusCode == http.StatusFound ||
				resp.StatusCode == http.StatusSeeOther) && currentMethod == http.MethodPost {
				currentMethod = http.MethodGet
				currentBody = ""
			}
			continue
		}

		if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
			_ = resp.Body.Close()
			if !d.usePool {
				closeTransport(transport)
			}
			return domain.PinnedStream{}, domain.NewAppError(http.StatusRequestedRangeNotSatisfiable, "The requested byte range is no longer valid on the remote server.", nil)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"))
			var upstreamMsg string
			contentType := strings.ToLower(resp.Header.Get("Content-Type"))
			if strings.TrimSpace(opts.ErrorJSONPath) != "" && strings.Contains(contentType, "json") {
				if bodySnippet, readErr := io.ReadAll(io.LimitReader(resp.Body, 4096)); readErr == nil && len(bodySnippet) > 0 {
					upstreamMsg = extractJSONErrorMessage(bodySnippet, opts.ErrorJSONPath)
				}
			}
			_ = resp.Body.Close()
			if !d.usePool {
				closeTransport(transport)
			}
			statusErr := &RemoteHTTPStatusError{
				StatusCode:          resp.StatusCode,
				RetryAfter:          retryAfter,
				CloudflareChallenge: strings.EqualFold(strings.TrimSpace(resp.Header.Get("cf-mitigated")), "challenge"),
				UpstreamMessage:     upstreamMsg,
			}
			failFastThreshold := time.Duration(opts.FailFastRetryAfterSeconds) * time.Second
			if failFastThreshold <= 0 {
				failFastThreshold = 60 * time.Second
			}
			msg := formatUpstreamHTTPError(resp.StatusCode, retryAfter, failFastThreshold, opts.BusyMessage, upstreamMsg)
			return domain.PinnedStream{}, domain.BadGateway(msg, statusErr)
		}

		contentType := strings.ToLower(strings.TrimSpace(strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0]))
		if contentType == "text/html" || contentType == "application/xhtml+xml" {
			_ = resp.Body.Close()
			if !d.usePool {
				closeTransport(transport)
			}
			return domain.PinnedStream{}, domain.BadGateway("The remote download returned an HTML page instead of the file.", nil)
		}

		var cleanup func()
		if !d.usePool {
			cleanup = func() { closeTransport(transport) }
		}
		wrapped := &pinnedBody{
			ReadCloser: resp.Body,
			cleanup:    cleanup,
		}
		return domain.PinnedStream{
			Status:  resp.StatusCode,
			Headers: resp.Header.Clone(),
			Body:    wrapped,
			URL:     validatedURL,
			Cookies: collectedCookies,
		}, nil
	}

	return domain.PinnedStream{}, domain.BadGateway("The download server exceeded the redirect limit.", nil)
}

func isRedirectStatus(status int) bool {
	return status == http.StatusMovedPermanently ||
		status == http.StatusFound ||
		status == http.StatusSeeOther ||
		status == http.StatusTemporaryRedirect ||
		status == http.StatusPermanentRedirect
}

func closeTransport(rt http.RoundTripper) {
	if tr, ok := rt.(interface{ CloseIdleConnections() }); ok {
		tr.CloseIdleConnections()
	}
}

func extractJSONErrorMessage(body []byte, path string) string {
	trimmedPath := strings.TrimSpace(path)
	if trimmedPath == "" || len(body) == 0 {
		return ""
	}
	var current any
	if err := json.Unmarshal(body, &current); err != nil {
		return ""
	}
	for _, seg := range strings.Split(trimmedPath, ".") {
		obj, ok := current.(map[string]any)
		if !ok {
			return ""
		}
		next, exists := obj[seg]
		if !exists {
			return ""
		}
		current = next
	}
	str, ok := current.(string)
	if !ok {
		return ""
	}
	var b strings.Builder
	b.Grow(len(str))
	lastSpace := false
	runeCount := 0
	for _, r := range strings.TrimSpace(str) {
		if r < 32 || r == 127 {
			r = ' '
		}
		if r == ' ' || r == '\t' {
			if lastSpace {
				continue
			}
			lastSpace = true
		} else {
			lastSpace = false
		}
		if runeCount >= 200 {
			b.WriteRune('…')
			break
		}
		b.WriteRune(r)
		runeCount++
	}
	return strings.TrimSpace(b.String())
}

func formatUpstreamHTTPError(statusCode int, retryAfter, failFastThreshold time.Duration, busyMessage, upstreamMsg string) string {
	isBusyStatus := statusCode == http.StatusServiceUnavailable || statusCode == http.StatusTooManyRequests
	isLongCooldown := isBusyStatus && retryAfter >= failFastThreshold

	prefix := fmt.Sprintf("The remote server rejected the download (HTTP %d).", statusCode)
	if trimmedBusy := strings.TrimSpace(busyMessage); trimmedBusy != "" && isBusyStatus {
		prefix = strings.TrimRight(trimmedBusy, ". ") + fmt.Sprintf(" (HTTP %d).", statusCode)
	} else if isLongCooldown {
		prefix = fmt.Sprintf("The origin server is currently overloaded (HTTP %d).", statusCode)
	}

	var details []string
	if upstreamMsg != "" {
		details = append(details, upstreamMsg)
	}
	if isLongCooldown {
		mins := int((retryAfter + 30*time.Second) / time.Minute)
		if mins < 1 {
			mins = 1
		}
		details = append(details, fmt.Sprintf("Try again in about %d min.", mins))
	}
	if len(details) == 0 {
		return prefix
	}
	return prefix + " " + strings.Join(details, " ")
}

// VerifyPinnedError wraps err as BadGateway if it is not already an AppError.
func VerifyPinnedError(err error) error {
	var appErr *domain.AppError
	if errors.As(err, &appErr) {
		return err
	}
	return domain.BadGateway("Could not start the remote download.", err)
}
