package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// isLocalhostRequest chỉ cho phép truy cập trực tiếp từ localhost/127.0.0.1,
// chặn tuyệt đối mọi request đi qua Cloudflare Tunnel hoặc proxy ngoài.
func isLocalhostRequest(r *http.Request) bool {
	if r.Header.Get("CF-Connecting-IP") != "" ||
		r.Header.Get("CF-Ray") != "" ||
		r.Header.Get("X-Forwarded-For") != "" ||
		r.Header.Get("X-Forwarded-Host") != "" {
		return false
	}

	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(strings.ToLower(host), "[]")
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return false
	}

	remoteIP := r.RemoteAddr
	if h, _, err := net.SplitHostPort(remoteIP); err == nil {
		remoteIP = h
	}
	remoteIP = strings.Trim(remoteIP, "[]")
	if remoteIP == "" {
		return false
	}
	ip := net.ParseIP(remoteIP)
	return ip != nil && ip.IsLoopback()
}

// requireLocalhost middleware bảo vệ các route quản trị Host Control Panel
func requireLocalhost(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !isLocalhostRequest(r) {
			http.Error(w, "403 Forbidden: Host Control Panel is restricted to localhost only.", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// HostStatusSnapshot là trạng thái tổng thể của Server/Tunnel trả về cho UI
type HostStatusSnapshot struct {
	Version          string    `json:"version"`
	Mode             string    `json:"mode"` // "local", "starting", "quick", "custom", "error"
	Running          bool      `json:"running"`
	LocalURL         string    `json:"local_url"`
	PublicURL        string    `json:"public_url"`
	ShortR           string    `json:"short_r"`
	ShortS           string    `json:"short_s"`
	ShortSlug        string    `json:"short_slug"`
	LastError        string    `json:"last_error"`
	CloudflaredReady bool      `json:"cloudflared_ready"`
	CloudflaredPath  string    `json:"cloudflared_path"`
	PathInstalled    bool      `json:"path_installed"`
	PathTarget       string    `json:"path_target"`
	Config           EnvConfig `json:"config"`
	ActiveRoomsCount int       `json:"active_rooms_count"`
}

// HostController điều phối Tunnel, cấu hình .env, nhật ký log và SSE cho Host Control Panel
type HostController struct {
	sync.RWMutex
	exeDir        string
	cfg           EnvConfig
	mode          string
	publicURL     string
	shortR        string
	shortS        string
	shortSlug     string
	lastError     string
	cfCmd         *exec.Cmd
	stopChan      chan struct{}
	logs          []string
	subscribers   map[chan string]bool
}

var hostCtrl = &HostController{
	mode:        "local",
	subscribers: make(map[chan string]bool),
}

func (hc *HostController) Init(exeDir string, cfg EnvConfig) {
	hc.Lock()
	hc.exeDir = exeDir
	hc.cfg = cfg
	hc.Unlock()
	if cfg.RoomTTLMinutes > 0 {
		globalRooms.SetMaxIdle(time.Duration(cfg.RoomTTLMinutes) * time.Minute)
	}
}

func (hc *HostController) AppendLog(line string) {
	ts := time.Now().Format("15:04:05")
	entry := fmt.Sprintf("[%s] %s", ts, line)

	hc.Lock()
	hc.logs = append(hc.logs, entry)
	if len(hc.logs) > 200 {
		hc.logs = hc.logs[len(hc.logs)-200:]
	}
	subs := make([]chan string, 0, len(hc.subscribers))
	for ch := range hc.subscribers {
		subs = append(subs, ch)
	}
	hc.Unlock()

	msg := fmt.Sprintf("event: log\ndata: %s\n\n", strings.ReplaceAll(entry, "\n", " "))
	for _, ch := range subs {
		select {
		case ch <- msg:
		default:
		}
	}
}

func (hc *HostController) BroadcastStatus() {
	snap := hc.Snapshot()
	b, _ := json.Marshal(snap)
	msg := fmt.Sprintf("event: status\ndata: %s\n\n", string(b))

	hc.RLock()
	subs := make([]chan string, 0, len(hc.subscribers))
	for ch := range hc.subscribers {
		subs = append(subs, ch)
	}
	hc.RUnlock()

	for _, ch := range subs {
		select {
		case ch <- msg:
		default:
		}
	}
}

func (hc *HostController) Subscribe() (chan string, []string) {
	ch := make(chan string, 64)
	hc.Lock()
	hc.subscribers[ch] = true
	logsCopy := make([]string, len(hc.logs))
	copy(logsCopy, hc.logs)
	hc.Unlock()
	return ch, logsCopy
}

func (hc *HostController) Unsubscribe(ch chan string) {
	hc.Lock()
	if _, ok := hc.subscribers[ch]; ok {
		delete(hc.subscribers, ch)
		close(ch)
	}
	hc.Unlock()
}

func (hc *HostController) Snapshot() HostStatusSnapshot {
	hc.RLock()
	exeDir := hc.exeDir
	cfg := hc.cfg
	mode := hc.mode
	pub := hc.publicURL
	sr := hc.shortR
	ss := hc.shortS
	slug := hc.shortSlug
	errStr := hc.lastError
	running := hc.cfCmd != nil
	hc.RUnlock()

	if exeDir == "" {
		if ep, err := os.Executable(); err == nil {
			exeDir = filepath.Dir(ep)
		}
	}
	if cfg.Port == "" {
		cfg.Port = "8080"
	}

	cfPath := locateExistingCloudflared(exeDir)
	installed, targetPath := checkGlobalInstalled()
	rooms := globalRooms.ListRooms()

	return HostStatusSnapshot{
		Version:          Version,
		Mode:             mode,
		Running:          running,
		LocalURL:         "http://127.0.0.1:" + cfg.Port,
		PublicURL:        pub,
		ShortR:           sr,
		ShortS:           ss,
		ShortSlug:        slug,
		LastError:        errStr,
		CloudflaredReady: cfPath != "",
		CloudflaredPath:  cfPath,
		PathInstalled:    installed,
		PathTarget:       targetPath,
		Config:           cfg,
		ActiveRoomsCount: len(rooms),
	}
}

// locateExistingCloudflared kiểm tra cloudflared đã có sẵn chưa (không tự tải)
func locateExistingCloudflared(exeDir string) string {
	binName := "cloudflared"
	if runtime.GOOS == "windows" {
		binName = "cloudflared.exe"
	}
	candidates := []string{
		filepath.Join(exeDir, "bin", binName),
		filepath.Join(exeDir, binName),
	}
	if runtime.GOOS == "windows" {
		localApp := os.Getenv("LOCALAPPDATA")
		if localApp != "" {
			candidates = append(candidates, filepath.Join(localApp, "WireDrop", "bin", binName))
		}
	} else {
		home := os.Getenv("HOME")
		if home != "" {
			candidates = append(candidates, filepath.Join(home, ".wiredrop", "bin", binName))
		}
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// StopTunnel dừng tiến trình cloudflared hiện tại và thu hồi shortlink nếu có
func (hc *HostController) StopTunnel() {
	hc.Lock()
	cmd := hc.cfCmd
	stopCh := hc.stopChan
	slug := hc.shortSlug
	gw := hc.cfg.ShortlinkGateway
	hc.cfCmd = nil
	hc.stopChan = nil
	hc.mode = "local"
	hc.publicURL = ""
	hc.shortR = ""
	hc.shortS = ""
	hc.shortSlug = ""
	hc.lastError = ""
	hc.Unlock()

	if stopCh != nil {
		close(stopCh)
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if slug != "" && gw != "" && !strings.EqualFold(gw, "none") {
		go deleteShortlinkWithGateway(gw, slug)
	}

	hc.AppendLog("Đã dừng Cloudflare Tunnel. Chế độ hiện tại: Local Only.")
	hc.BroadcastStatus()
}

// StartTunnel khởi chạy Quick Tunnel hoặc Custom Domain Tunnel ở chế độ nền
func (hc *HostController) StartTunnel(mode string, useShortlink bool) error {
	if mode == "local" {
		hc.StopTunnel()
		return nil
	}

	hc.StopTunnel()

	hc.RLock()
	exeDir := hc.exeDir
	cfg := hc.cfg
	hc.RUnlock()

	if mode == "custom" && strings.TrimSpace(cfg.CloudflareToken) == "" {
		return fmt.Errorf("chưa cấu hình CLOUDFLARE_TUNNEL_TOKEN trong .env")
	}

	hc.Lock()
	hc.mode = "starting"
	hc.lastError = ""
	stopCh := make(chan struct{})
	hc.stopChan = stopCh
	hc.Unlock()
	hc.BroadcastStatus()

	go func() {
		hc.AppendLog(fmt.Sprintf("Chuẩn bị cloudflared (%s)...", mode))
		cfBin, err := findOrDownloadCloudflared(exeDir)
		if err != nil {
			hc.Lock()
			hc.mode = "error"
			hc.lastError = err.Error()
			hc.cfCmd = nil
			hc.Unlock()
			hc.AppendLog("Lỗi chuẩn bị cloudflared: " + err.Error())
			hc.BroadcastStatus()
			return
		}

		proto := cfg.TunnelProtocol
		if proto == "" {
			proto = "http2"
		}

		var cfCmd *exec.Cmd
		isQuick := mode == "quick"
		if isQuick {
			cfCmd = exec.Command(cfBin, "tunnel", "--no-autoupdate", "--protocol", proto, "--url", "http://127.0.0.1:"+cfg.Port)
		} else {
			cfCmd = exec.Command(cfBin, "tunnel", "--no-autoupdate", "--protocol", proto, "run", "--token", cfg.CloudflareToken)
		}
		hideChildWindow(cfCmd)

		pr, pw := io.Pipe()
		cfCmd.Stdout = pw
		cfCmd.Stderr = pw

		if err := cfCmd.Start(); err != nil {
			_ = pw.Close()
			_ = pr.Close()
			hc.Lock()
			hc.mode = "error"
			hc.lastError = err.Error()
			hc.cfCmd = nil
			hc.Unlock()
			hc.AppendLog("Không thể khởi chạy cloudflared: " + err.Error())
			hc.BroadcastStatus()
			return
		}

		hc.Lock()
		hc.cfCmd = cfCmd
		hc.Unlock()

		tunnelURLChan := make(chan string, 1)
		cfExitChan := make(chan error, 1)
		var lastCfErrMu sync.Mutex
		var lastCfErr string

		go func() {
			err := cfCmd.Wait()
			_ = pw.Close()
			cfExitChan <- err
		}()

		go func() {
			defer pr.Close()
			re := regexp.MustCompile(`https://[-a-zA-Z0-9.]*\.trycloudflare\.com`)
			scanner := bufio.NewScanner(pr)
			for scanner.Scan() {
				line := scanner.Text()
				if strings.TrimSpace(line) != "" {
					hc.AppendLog("[cf] " + line)
					lower := strings.ToLower(line)
					if strings.Contains(lower, "429") || strings.Contains(lower, "failed") || strings.Contains(lower, " err ") || strings.Contains(lower, "error") {
						lastCfErrMu.Lock()
						lastCfErr = line
						lastCfErrMu.Unlock()
					}
				}
				if isQuick {
					if match := re.FindString(line); match != "" {
						select {
						case tunnelURLChan <- match:
						default:
						}
					}
				}
			}
		}()

		var activeURL string
		if isQuick {
			select {
			case u := <-tunnelURLChan:
				activeURL = u
			case err := <-cfExitChan:
				time.Sleep(50 * time.Millisecond)
				lastCfErrMu.Lock()
				detail := lastCfErr
				lastCfErrMu.Unlock()

				errMsg := fmt.Sprintf("cloudflared thoát sớm: %v", err)
				if strings.Contains(detail, "429") {
					errMsg = "Cloudflare đang giới hạn tạo Quick Tunnel (HTTP 429 - Too Many Requests). Vui lòng đợi vài phút hoặc dùng Custom Domain trong tab [🌐 MẠNG & CÀI ĐẶT]."
				} else if detail != "" {
					errMsg = fmt.Sprintf("cloudflared lỗi (%v): %s", err, detail)
				}

				hc.Lock()
				if hc.stopChan == stopCh {
					hc.mode = "error"
					hc.lastError = errMsg
					hc.cfCmd = nil
				}
				hc.Unlock()
				hc.BroadcastStatus()
				return
			case <-stopCh:
				return
			case <-time.After(35 * time.Second):
				_ = cfCmd.Process.Kill()
				hc.Lock()
				hc.mode = "error"
				hc.lastError = "Timeout 35s chờ URL trycloudflare.com"
				hc.cfCmd = nil
				hc.Unlock()
				hc.AppendLog("Timeout 35s chờ URL Quick Tunnel.")
				hc.BroadcastStatus()
				return
			}
		} else {
			if cfg.CustomDomain != "" {
				activeURL = "https://" + strings.TrimPrefix(strings.TrimPrefix(cfg.CustomDomain, "https://"), "http://")
			} else {
				activeURL = "https://<custom-domain>"
			}
		}

		randSlug := randomSlug(4)
		var shortR, shortS, shortSlug string
		if isQuick && useShortlink && cfg.ShortlinkGateway != "" && !strings.EqualFold(cfg.ShortlinkGateway, "none") {
			hc.AppendLog("Đang đăng ký shortlink trên " + cfg.ShortlinkGateway + "...")
			shortR, shortS = registerShortlinkWithGateway(cfg.ShortlinkGateway, randSlug, activeURL)
			if shortR != "" {
				shortSlug = randSlug
				hc.AppendLog("Shortlink sẵn sàng: " + shortR)
			} else {
				hc.AppendLog("Không thể đăng ký shortlink, dùng URL tunnel gốc.")
			}
		}

		hc.Lock()
		if hc.stopChan == stopCh {
			hc.mode = mode
			hc.publicURL = activeURL
			hc.shortR = shortR
			hc.shortS = shortS
			hc.shortSlug = shortSlug
			hc.lastError = ""
		}
		hc.Unlock()
		hc.AppendLog("Tunnel ONLINE: " + activeURL)
		hc.BroadcastStatus()

		var refreshTicker *time.Ticker
		var refreshC <-chan time.Time
		if shortSlug != "" {
			refreshTicker = time.NewTicker(15 * time.Minute)
			refreshC = refreshTicker.C
			defer refreshTicker.Stop()
		}

		for {
			select {
			case <-refreshC:
				_, _ = registerShortlinkWithGateway(cfg.ShortlinkGateway, shortSlug, activeURL)
			case <-stopCh:
				return
			case err := <-cfExitChan:
				hc.Lock()
				if hc.stopChan == stopCh {
					hc.mode = "local"
					hc.publicURL = ""
					hc.shortR = ""
					hc.shortS = ""
					hc.shortSlug = ""
					hc.cfCmd = nil
					if err != nil {
						hc.lastError = fmt.Sprintf("Tunnel đã ngắt: %v", err)
					}
				}
				hc.Unlock()
				hc.AppendLog("Cloudflare Tunnel đã dừng.")
				hc.BroadcastStatus()
				return
			}
		}
	}()

	return nil
}

// =========================================================================
// APP WINDOW LAUNCHER (100% GO STDLIB)
// =========================================================================

// openAppWindow ưu tiên mở bằng Edge/Chrome/Chromium --app= (cửa sổ desktop gọn), fallback trình duyệt mặc định
func openAppWindow(targetURL string) error {
	appFlag := "--app=" + targetURL
	var candidates []string

	switch runtime.GOOS {
	case "windows":
		pf := os.Getenv("ProgramFiles")
		pf86 := os.Getenv("ProgramFiles(x86)")
		localApp := os.Getenv("LOCALAPPDATA")
		candidates = []string{
			filepath.Join(pf86, "Microsoft", "Edge", "Application", "msedge.exe"),
			filepath.Join(pf, "Microsoft", "Edge", "Application", "msedge.exe"),
			filepath.Join(pf, "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(pf86, "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(localApp, "Google", "Chrome", "Application", "chrome.exe"),
		}
		for _, bin := range []string{"msedge", "chrome"} {
			if p, err := exec.LookPath(bin); err == nil {
				candidates = append(candidates, p)
			}
		}
	case "darwin":
		candidates = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		}
	default:
		for _, bin := range []string{"google-chrome", "chromium", "chromium-browser", "microsoft-edge"} {
			if p, err := exec.LookPath(bin); err == nil {
				candidates = append(candidates, p)
			}
		}
	}

	for _, exe := range candidates {
		if exe == "" {
			continue
		}
		if _, err := os.Stat(exe); err == nil {
			cmd := exec.Command(exe, appFlag, "--window-size=1120,760")
			if err := cmd.Start(); err == nil {
				return nil
			}
		}
	}
	return openBrowser(targetURL)
}

var uiShutdownChan = make(chan struct{}, 1)

// runHostUI khởi chạy HTTP Server cục bộ và mở Host Control Panel dạng App Window
func runHostUI() {
	exePath, _ := os.Executable()
	exeDir := filepath.Dir(exePath)
	cfg := loadEnvFile(exeDir)
	hostCtrl.Init(exeDir, cfg)

	uiURL := fmt.Sprintf("http://127.0.0.1:%s/host", cfg.Port)

	// Nếu server đã chạy sẵn trên cổng này -> chỉ mở lại cửa sổ UI
	checkClient := &http.Client{Timeout: 800 * time.Millisecond}
	if resp, err := checkClient.Get(fmt.Sprintf("http://127.0.0.1:%s/health", cfg.Port)); err == nil {
		_ = resp.Body.Close()
		fmt.Printf("[*] WireDrop đã chạy tại cổng %s. Đang mở Host Control Panel...\n", cfg.Port)
		_ = openAppWindow(uiURL)
		return
	}

	srv, _ := runServer(cfg.Port, false)
	hostCtrl.AppendLog(fmt.Sprintf("Khởi động WireDrop Server %s tại %s", Version, uiURL))

	errChan := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errChan <- err
		}
	}()

	select {
	case err := <-errChan:
		logFatalIfInteractive(fmt.Sprintf("[X] Không thể mở cổng %s: %v", cfg.Port, err))
		return
	case <-time.After(250 * time.Millisecond):
	}

	_ = openAppWindow(uiURL)

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	select {
	case <-sigChan:
	case <-uiShutdownChan:
	}

	hostCtrl.StopTunnel()
	_ = srv.Close()
}

func handleHostShutdown(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "shutting_down"})
	go func() {
		time.Sleep(150 * time.Millisecond)
		select {
		case uiShutdownChan <- struct{}{}:
		default:
		}
	}()
}

// =========================================================================
// HOST CONTROL PANEL HTTP HANDLERS (LOCALHOST-ONLY)
// =========================================================================

func serveHostHTML(w http.ResponseWriter, r *http.Request) {
	data, err := fs.ReadFile(publicFS, "host.html")
	if err != nil {
		http.Error(w, "host.html not found in binary", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	_, _ = w.Write(data)
}

func serveHostJS(w http.ResponseWriter, r *http.Request) {
	data, err := fs.ReadFile(publicFS, "host.js")
	if err != nil {
		http.Error(w, "host.js not found in binary", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	_, _ = w.Write(data)
}

func handleHostStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(hostCtrl.Snapshot())
}

func handleHostEvents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}

	ch, history := hostCtrl.Subscribe()
	defer hostCtrl.Unsubscribe(ch)

	// Gửi trạng thái hiện tại và lịch sử log
	snapJSON, _ := json.Marshal(hostCtrl.Snapshot())
	_, _ = fmt.Fprintf(w, "event: status\ndata: %s\n\n", string(snapJSON))
	for _, line := range history {
		_, _ = fmt.Fprintf(w, "event: log\ndata: %s\n\n", strings.ReplaceAll(line, "\n", " "))
	}
	flusher.Flush()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg, open := <-ch:
			if !open {
				return
			}
			_, _ = w.Write([]byte(msg))
			flusher.Flush()
		case <-heartbeat.C:
			_, _ = w.Write([]byte(": keepalive\n\n"))
			flusher.Flush()
		}
	}
}

func handleHostConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	var req EnvConfig
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	portNum, err := strconv.Atoi(strings.TrimSpace(req.Port))
	if err != nil || portNum < 1 || portNum > 65535 {
		http.Error(w, "Port không hợp lệ (1-65535)", http.StatusBadRequest)
		return
	}
	if req.RoomTTLMinutes <= 0 {
		req.RoomTTLMinutes = 120
	}
	if req.TunnelProtocol != "quic" {
		req.TunnelProtocol = "http2"
	}
	req.Port = strconv.Itoa(portNum)
	req.CustomDomain = strings.TrimSpace(req.CustomDomain)
	req.CloudflareToken = strings.TrimSpace(req.CloudflareToken)
	req.ShortlinkGateway = strings.TrimSpace(req.ShortlinkGateway)
	if req.ShortlinkGateway == "" {
		req.ShortlinkGateway = "https://s.wd.io.vn"
	}

	hostCtrl.Lock()
	oldPort := hostCtrl.cfg.Port
	exeDir := hostCtrl.exeDir
	if exeDir == "" {
		if ep, err := os.Executable(); err == nil {
			exeDir = filepath.Dir(ep)
		}
	}
	hostCtrl.cfg = req
	hostCtrl.Unlock()

	if err := saveEnvFile(exeDir, req); err != nil {
		http.Error(w, "Lỗi lưu .env: "+err.Error(), http.StatusInternalServerError)
		return
	}

	globalRooms.SetMaxIdle(time.Duration(req.RoomTTLMinutes) * time.Minute)
	hostCtrl.AppendLog(fmt.Sprintf("Đã lưu cấu hình .env (Port=%s, TTL=%dm, Proto=%s).", req.Port, req.RoomTTLMinutes, req.TunnelProtocol))
	hostCtrl.BroadcastStatus()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"status":       "ok",
		"port_changed": oldPort != req.Port,
	})
}

func handleHostTunnelStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Mode         string `json:"mode"`
		UseShortlink bool   `json:"use_shortlink"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.Mode == "" {
		req.Mode = "quick"
	}
	if err := hostCtrl.StartTunnel(req.Mode, req.UseShortlink); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "starting"})
}

func handleHostTunnelStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	hostCtrl.StopTunnel()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "stopped"})
}

func handleHostRooms(w http.ResponseWriter, r *http.Request) {
	rooms := globalRooms.ListRooms()
	sort.Slice(rooms, func(i, j int) bool {
		return rooms[i].IdleSeconds < rooms[j].IdleSeconds
	})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"rooms": rooms,
	})
}

func handleHostRoomDelete(w http.ResponseWriter, r *http.Request) {
	slug := strings.ToLower(strings.TrimSpace(r.PathValue("room")))
	if slug == "" {
		http.Error(w, "Missing room slug", http.StatusBadRequest)
		return
	}
	globalRooms.Delete(slug)
	hostCtrl.AppendLog(fmt.Sprintf("Đã xóa và dọn dẹp phòng /%s.", slug))
	hostCtrl.BroadcastStatus()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "deleted", "slug": slug})
}

func handleHostInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	target, err := installBinaryToPath()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	hostCtrl.AppendLog("Đã cài đặt WireDrop vào PATH toàn cục: " + target)
	hostCtrl.BroadcastStatus()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "installed", "path": target})
}

func handleHostUninstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	target, err := uninstallBinaryFromPath()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	hostCtrl.AppendLog("Đã gỡ WireDrop khỏi PATH toàn cục: " + target)
	hostCtrl.BroadcastStatus()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "uninstalled", "path": target})
}

func handleHostCloudflared(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	hostCtrl.RLock()
	exeDir := hostCtrl.exeDir
	hostCtrl.RUnlock()
	if exeDir == "" {
		if ep, err := os.Executable(); err == nil {
			exeDir = filepath.Dir(ep)
		}
	}

	go func() {
		hostCtrl.AppendLog("Đang kiểm tra / tải cloudflared portable...")
		p, err := findOrDownloadCloudflared(exeDir)
		if err != nil {
			hostCtrl.AppendLog("Lỗi tải cloudflared: " + err.Error())
		} else {
			hostCtrl.AppendLog("Cloudflared sẵn sàng tại: " + p)
		}
		hostCtrl.BroadcastStatus()
	}()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "checking"})
}
