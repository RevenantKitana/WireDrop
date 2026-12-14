package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	allowedTargetRegex = regexp.MustCompile(`(?i)^https://[a-z0-9\-]+\.trycloudflare\.com(/.*)?$`)
	validSlugRegex     = regexp.MustCompile(`(?i)^[a-z0-9\-]{2,16}$`)
	cliUARegex         = regexp.MustCompile(`(?i)curl|powershell|wget`)
)

const (
	defaultTTLSeconds = 3600
	rateLimitWindow   = 10 * time.Minute
	rateLimitMax      = 30
)

type routeEntry struct {
	Target    string
	ExpiresAt time.Time
}

type rateBucket struct {
	Count   int
	ResetAt time.Time
}

type GatewayStore struct {
	sync.RWMutex
	routes     map[string]routeEntry
	rateLimits map[string]rateBucket
	httpClient *http.Client
	publicHost string
}

func NewGatewayStore(publicHost string) *GatewayStore {
	return &GatewayStore{
		routes:     make(map[string]routeEntry),
		rateLimits: make(map[string]rateBucket),
		httpClient: &http.Client{Timeout: 2500 * time.Millisecond},
		publicHost: strings.TrimSpace(publicHost),
	}
}

func (g *GatewayStore) StartCleanupWorker(interval time.Duration) {
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for range ticker.C {
			now := time.Now()
			g.Lock()
			for k, v := range g.routes {
				if now.After(v.ExpiresAt) {
					delete(g.routes, k)
				}
			}
			for ip, b := range g.rateLimits {
				if now.After(b.ResetAt) {
					delete(g.rateLimits, ip)
				}
			}
			g.Unlock()
		}
	}()
}

func (g *GatewayStore) AllowRate(ip string) bool {
	if ip == "" {
		return true
	}
	now := time.Now()
	g.Lock()
	defer g.Unlock()

	b, ok := g.rateLimits[ip]
	if !ok || now.After(b.ResetAt) {
		g.rateLimits[ip] = rateBucket{Count: 1, ResetAt: now.Add(rateLimitWindow)}
		return true
	}
	if b.Count >= rateLimitMax {
		return false
	}
	b.Count++
	g.rateLimits[ip] = b
	return true
}

func randomNonce() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func clientIP(r *http.Request) string {
	if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" {
		return cf
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		return strings.TrimSpace(strings.Split(xff, ",")[0])
	}
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return h
	}
	return r.RemoteAddr
}

func (g *GatewayStore) verifyWireDropTarget(target string) (int, string) {
	nonce := randomNonce()
	probeURL := fmt.Sprintf("%s/health?probe=%s&format=json", target, nonce)
	req, err := http.NewRequest(http.MethodGet, probeURL, nil)
	if err != nil {
		return http.StatusBadRequest, "Invalid target URL"
	}

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return http.StatusBadRequest, fmt.Sprintf("Probe verification failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return http.StatusBadGateway, fmt.Sprintf("Target tunnel returned HTTP %d", resp.StatusCode)
	}

	if !strings.EqualFold(resp.Header.Get("X-WireDrop-Service"), "wiredrop") {
		return http.StatusForbidden, "Forbidden: Target is not a verified WireDrop instance."
	}

	var body struct {
		Service string `json:"service"`
		Nonce   string `json:"nonce"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || body.Service != "wiredrop" || body.Nonce != nonce {
		return http.StatusForbidden, "Forbidden: Target failed WireDrop nonce verification."
	}

	return http.StatusOK, ""
}

func (g *GatewayStore) isTargetAlive(target string) bool {
	req, err := http.NewRequest(http.MethodHead, target+"/health", nil)
	if err != nil {
		return false
	}
	c := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := c.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (g *GatewayStore) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /{$}", g.handleLanding)
	mux.HandleFunc("GET /health", g.handleLanding)
	mux.HandleFunc("POST /register", g.handleRegister)
	mux.HandleFunc("POST /api/register", g.handleRegister)
	mux.HandleFunc("DELETE /register/{slug}", g.handleDelete)
	mux.HandleFunc("GET /{code}", g.handleRedirect)

	return mux
}

func (g *GatewayStore) handleLanding(w http.ResponseWriter, r *http.Request) {
	if cliUARegex.MatchString(r.Header.Get("User-Agent")) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("# WireDrop Shortlink Gateway is active.\n"))
		return
	}
	host := g.effectiveHost(r)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<!DOCTYPE html><html lang="vi"><head><meta charset="UTF-8"><title>WireDrop Gateway - %s</title>
<style>body{font-family:monospace;background:#fff;color:#111;display:flex;align-items:center;justify-content:center;height:100vh;margin:0}
.box{border:2px solid #111;padding:24px;max-width:480px;box-shadow:4px 4px 0 #111}</style></head>
<body><div class="box"><strong>[ WIREDROP SHORTLINK GATEWAY ]</strong><h1>%s</h1>
<p>Cổng chuyển hướng ngắn dành riêng cho WireDrop (vd: <code>%s/88-r</code>).</p></div></body></html>`, host, host, host)
}

func (g *GatewayStore) effectiveHost(r *http.Request) string {
	if g.publicHost != "" {
		return g.publicHost
	}
	return r.Host
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func (g *GatewayStore) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !g.AllowRate(clientIP(r)) {
		writeJSONError(w, http.StatusTooManyRequests, "Rate limit exceeded. Please try again later.")
		return
	}

	var body struct {
		Slug   string `json:"slug"`
		Target string `json:"target"`
		TTL    int    `json:"ttl"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}

	slug := strings.TrimSpace(strings.ToLower(body.Slug))
	slug = strings.TrimSuffix(strings.TrimSuffix(slug, "-r"), "-s")
	if slug == "" || !validSlugRegex.MatchString(slug) {
		writeJSONError(w, http.StatusBadRequest, "Invalid slug format (2-16 alphanumeric characters)")
		return
	}

	target := strings.TrimRight(strings.TrimSpace(body.Target), "/")
	if target == "" || !allowedTargetRegex.MatchString(target) {
		writeJSONError(w, http.StatusForbidden, "Forbidden: Target URL must strictly be a *.trycloudflare.com tunnel.")
		return
	}

	if code, errMsg := g.verifyWireDropTarget(target); code != http.StatusOK {
		writeJSONError(w, code, errMsg)
		return
	}

	g.RLock()
	existing, exists := g.routes[slug]
	g.RUnlock()
	if exists && time.Now().Before(existing.ExpiresAt) && existing.Target != target {
		if g.isTargetAlive(existing.Target) {
			writeJSONError(w, http.StatusConflict, "Conflict: Slug is currently held by another active WireDrop tunnel.")
			return
		}
	}

	ttl := defaultTTLSeconds
	if body.TTL > 60 && body.TTL <= 7200 {
		ttl = body.TTL
	}

	g.Lock()
	g.routes[slug] = routeEntry{
		Target:    target,
		ExpiresAt: time.Now().Add(time.Duration(ttl) * time.Second),
	}
	g.Unlock()

	scheme := "https"
	if g.publicHost == "" && r.TLS == nil && r.Header.Get("X-Forwarded-Proto") == "" &&
		(strings.HasPrefix(r.Host, "127.0.0.1") || strings.HasPrefix(r.Host, "localhost")) {
		scheme = "http"
	}
	host := g.effectiveHost(r)

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"status":      "ok",
		"slug":        slug,
		"short_r":     fmt.Sprintf("%s://%s/%s-r", scheme, host, slug),
		"short_s":     fmt.Sprintf("%s://%s/%s-s", scheme, host, slug),
		"target":      target,
		"ttl_seconds": ttl,
	})
}

func (g *GatewayStore) handleDelete(w http.ResponseWriter, r *http.Request) {
	slug := strings.TrimSpace(strings.ToLower(r.PathValue("slug")))
	slug = strings.TrimSuffix(strings.TrimSuffix(slug, "-r"), "-s")
	if slug != "" {
		g.Lock()
		delete(g.routes, slug)
		g.Unlock()
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"deleted"}`))
}

func (g *GatewayStore) handleRedirect(w http.ResponseWriter, r *http.Request) {
	code := strings.TrimSpace(strings.ToLower(r.PathValue("code")))
	suffix := "-r"
	if strings.HasSuffix(code, "-s") {
		suffix = "-s"
	}
	baseSlug := strings.TrimSuffix(strings.TrimSuffix(code, "-r"), "-s")

	g.RLock()
	entry, ok := g.routes[baseSlug]
	g.RUnlock()

	if ok && time.Now().Before(entry.ExpiresAt) {
		http.Redirect(w, r, fmt.Sprintf("%s/%s%s", entry.Target, baseSlug, suffix), http.StatusFound)
		return
	}

	if cliUARegex.MatchString(r.Header.Get("User-Agent")) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "# WireDrop: phong /%s khong ton tai hoac da het han\n", code)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = fmt.Fprintf(w, "<h3>[404] Phòng /%s không tồn tại hoặc đã hết hạn.</h3>", code)
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8090"
	}
	store := NewGatewayStore(os.Getenv("PUBLIC_HOST"))
	store.StartCleanupWorker(5 * time.Minute)

	log.Printf("WireDrop Go Redirect Gateway listening on :%s", port)
	if err := http.ListenAndServe(":"+port, store.Handler()); err != nil {
		log.Fatal(err)
	}
}
