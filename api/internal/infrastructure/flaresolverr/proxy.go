package flaresolverr

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"retrorb/api/internal/infrastructure/netsec"
	"retrorb/api/internal/ports"
)

// browserProxy pins public DNS addresses for every CONNECT, including redirects.
// Only the current site and Turnstile may be contacted. This also prevents ad
// frames from keeping Selenium's navigation pending indefinitely.
type browserProxy struct {
	resolver ports.IPResolver
	mu       sync.Mutex
	host     string
	conns    map[net.Conn]struct{}
	server   *http.Server
	listener net.Listener
}

func newBrowserProxy(resolver ports.IPResolver) (*browserProxy, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &browserProxy{resolver: resolver, listener: l, conns: make(map[net.Conn]struct{})}
	p.server = &http.Server{Handler: p, ReadHeaderTimeout: 5 * time.Second}
	go p.server.Serve(l)
	return p, nil
}

func (p *browserProxy) setHost(host string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	// Drop tunnels from the previous job so Chrome cannot reuse a connection
	// authorized for a different job (or a stale DNS address).
	for c := range p.conns {
		_ = c.Close()
	}
	p.host = host
}
func (p *browserProxy) close()          { p.setHost(""); _ = p.server.Close() }
func (p *browserProxy) address() string { return "http://" + p.listener.Addr().String() }

func (p *browserProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host, port, err := net.SplitHostPort(r.Host)
	host = strings.ToLower(host)
	p.mu.Lock()
	allowed := p.host != "" && (host == p.host || host == "challenges.cloudflare.com")
	p.mu.Unlock()
	if r.Method != http.MethodConnect || err != nil || port != "443" || !allowed {
		http.Error(w, "destination not allowed", http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	_, ips, err := netsec.EnsurePublicHTTPSURL(ctx, p.resolver, "https://"+net.JoinHostPort(host, port)+"/")
	if err != nil {
		http.Error(w, "destination unavailable", http.StatusBadGateway)
		return
	}
	var upstream net.Conn
	for _, ip := range ips {
		upstream, err = (&net.Dialer{Timeout: 8 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(ip, port))
		if err == nil {
			break
		}
	}
	if upstream == nil {
		http.Error(w, "connection failed", http.StatusBadGateway)
		return
	}
	client, buffer, err := w.(http.Hijacker).Hijack()
	if err != nil {
		upstream.Close()
		return
	}
	p.mu.Lock()
	// Authorization may have changed while dialing.
	if p.host == "" || (host != p.host && host != "challenges.cloudflare.com") {
		p.mu.Unlock()
		client.Close()
		upstream.Close()
		return
	}
	p.conns[client] = struct{}{}
	p.conns[upstream] = struct{}{}
	p.mu.Unlock()
	defer func() {
		client.Close()
		upstream.Close()
		p.mu.Lock()
		delete(p.conns, client)
		delete(p.conns, upstream)
		p.mu.Unlock()
	}()
	if _, err = fmt.Fprint(buffer, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	if err = buffer.Flush(); err != nil {
		return
	}
	done := make(chan struct{})
	go func() { _, _ = io.Copy(upstream, buffer); upstream.Close(); close(done) }()
	_, _ = io.Copy(client, upstream)
	client.Close()
	<-done
}
