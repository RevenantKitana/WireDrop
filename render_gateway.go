package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const defaultToolDownloadURL = "https://github.com/RevenantKitana/WireDrop/releases"

// getMaxFileSizeBytes trả về giới hạn dung lượng file (bytes).
// Trả về 0 nếu không giới hạn (mặc định khi chạy local/App).
// Trên Render (RENDER=true) mặc định giới hạn 8MB, hoặc đọc từ MAX_FILE_SIZE_MB.
func getMaxFileSizeBytes() int64 {
	if raw := strings.TrimSpace(os.Getenv("MAX_FILE_SIZE_MB")); raw != "" {
		if mb, err := strconv.ParseInt(raw, 10, 64); err == nil {
			if mb <= 0 {
				return 0
			}
			return mb * 1024 * 1024
		}
	}
	if strings.EqualFold(os.Getenv("RENDER"), "true") {
		return 8 * 1024 * 1024
	}
	return 0
}

func getToolDownloadURL() string {
	if u := strings.TrimSpace(os.Getenv("TOOL_DOWNLOAD_URL")); u != "" {
		return u
	}
	return defaultToolDownloadURL
}

func isGatewayEnabled() bool {
	if strings.EqualFold(os.Getenv("ENABLE_GATEWAY"), "true") {
		return true
	}
	return strings.EqualFold(os.Getenv("RENDER"), "true")
}

// =========================================================================
// INTEGRATED IN-MEMORY SHORTLINK REDIRECT GATEWAY
// =========================================================================

var (
	gwAllowedTargetRegex = regexp.MustCompile(`(?i)^https://[a-z0-9\-]+\.trycloudflare\.com(/.*)?$`)
	gwValidSlugRegex     = regexp.MustCompile(`(?i)^[a-z0-9\-]{2,16}$`)
)

type gwRouteEntry struct {
	Target    string
	ExpiresAt time.Time
}

type gwRateBucket struct {
	Count   int
	ResetAt time.Time
}

type IntegratedGateway struct {
	sync.RWMutex
	routes     map[string]gwRouteEntry
	rateLimits map[string]gwRateBucket
	httpClient *http.Client
}

var integratedGW = &IntegratedGateway{
	routes:     make(map[string]gwRouteEntry),
	rateLimits: make(map[string]gwRateBucket),
	httpClient: &http.Client{Timeout: 2500 * time.Millisecond},
}

func (g *IntegratedGateway) StartCleanupWorker(interval time.Duration) {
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

func (g *IntegratedGateway) allowRate(ip string) bool {
	if ip == "" {
		return true
	}
	now := time.Now()
	g.Lock()
	defer g.Unlock()

	b, ok := g.rateLimits[ip]
	if !ok || now.After(b.ResetAt) {
		g.rateLimits[ip] = gwRateBucket{Count: 1, ResetAt: now.Add(10 * time.Minute)}
		return true
	}
	if b.Count >= 30 {
		return false
	}
	b.Count++
	g.rateLimits[ip] = b
	return true
}

func gwRandomNonce() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func (g *IntegratedGateway) verifyTarget(target string) (int, string) {
	nonce := gwRandomNonce()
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

func (g *IntegratedGateway) isTargetAlive(target string) bool {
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

// LookupRedirect kiểm tra xem /{room} có phải shortlink đã đăng ký trên Gateway không
func (g *IntegratedGateway) LookupRedirect(code string) (string, bool) {
	clean := strings.TrimSpace(strings.ToLower(code))
	suffix := "-r"
	if strings.HasSuffix(clean, "-s") {
		suffix = "-s"
	}
	baseSlug := strings.TrimSuffix(strings.TrimSuffix(clean, "-r"), "-s")
	if baseSlug == "" {
		return "", false
	}

	g.RLock()
	entry, ok := g.routes[baseSlug]
	g.RUnlock()
	if !ok || time.Now().After(entry.ExpiresAt) {
		return "", false
	}
	return fmt.Sprintf("%s/%s%s", entry.Target, baseSlug, suffix), true
}

func gwWriteJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func handleGatewayRegister(w http.ResponseWriter, r *http.Request) {
	if !isGatewayEnabled() {
		http.NotFound(w, r)
		return
	}
	ip := getClientIP(r)
	if h, _, err := net.SplitHostPort(ip); err == nil {
		ip = h
	}
	if !integratedGW.allowRate(ip) {
		gwWriteJSONError(w, http.StatusTooManyRequests, "Rate limit exceeded. Please try again later.")
		return
	}

	var body struct {
		Slug   string `json:"slug"`
		Target string `json:"target"`
		TTL    int    `json:"ttl"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		gwWriteJSONError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}

	slug := strings.TrimSpace(strings.ToLower(body.Slug))
	slug = strings.TrimSuffix(strings.TrimSuffix(slug, "-r"), "-s")
	if slug == "" || !gwValidSlugRegex.MatchString(slug) {
		gwWriteJSONError(w, http.StatusBadRequest, "Invalid slug format (2-16 alphanumeric characters)")
		return
	}

	target := strings.TrimRight(strings.TrimSpace(body.Target), "/")
	if target == "" || !gwAllowedTargetRegex.MatchString(target) {
		gwWriteJSONError(w, http.StatusForbidden, "Forbidden: Target URL must strictly be a *.trycloudflare.com tunnel.")
		return
	}

	if code, errMsg := integratedGW.verifyTarget(target); code != http.StatusOK {
		gwWriteJSONError(w, code, errMsg)
		return
	}

	integratedGW.RLock()
	existing, exists := integratedGW.routes[slug]
	integratedGW.RUnlock()
	if exists && time.Now().Before(existing.ExpiresAt) && existing.Target != target {
		if integratedGW.isTargetAlive(existing.Target) {
			gwWriteJSONError(w, http.StatusConflict, "Conflict: Slug is currently held by another active WireDrop tunnel.")
			return
		}
	}

	ttl := 3600
	if body.TTL > 60 && body.TTL <= 7200 {
		ttl = body.TTL
	}

	integratedGW.Lock()
	integratedGW.routes[slug] = gwRouteEntry{
		Target:    target,
		ExpiresAt: time.Now().Add(time.Duration(ttl) * time.Second),
	}
	integratedGW.Unlock()

	scheme := "https"
	if r.TLS == nil && r.Header.Get("X-Forwarded-Proto") == "" &&
		(strings.HasPrefix(r.Host, "127.0.0.1") || strings.HasPrefix(r.Host, "localhost")) {
		scheme = "http"
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"status":      "ok",
		"slug":        slug,
		"short_r":     fmt.Sprintf("%s://%s/%s-r", scheme, r.Host, slug),
		"short_s":     fmt.Sprintf("%s://%s/%s-s", scheme, r.Host, slug),
		"target":      target,
		"ttl_seconds": ttl,
	})
}

func handleGatewayDelete(w http.ResponseWriter, r *http.Request) {
	if !isGatewayEnabled() {
		http.NotFound(w, r)
		return
	}
	slug := strings.TrimSpace(strings.ToLower(r.PathValue("slug")))
	slug = strings.TrimSuffix(strings.TrimSuffix(slug, "-r"), "-s")
	if slug != "" {
		integratedGW.Lock()
		delete(integratedGW.routes, slug)
		integratedGW.Unlock()
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"deleted"}`))
}
