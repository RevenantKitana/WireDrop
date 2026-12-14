package main

import (
	"crypto/rand"
	"embed"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const Version = "v0.9.1"
const defaultSlugChars = "abcdefghijklmnopqrstuvwxyz0123456789"

func randomSlug(n int) string {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "wire"
	}
	for i := range b {
		b[i] = defaultSlugChars[int(b[i])%len(defaultSlugChars)]
	}
	return string(b)
}

// Nhúng toàn bộ thư mục public/ vào trong file binary khi biên dịch
//
//go:embed public/*
var embeddedWebFS embed.FS

var publicFS fs.FS

func init() {
	var err error
	publicFS, err = fs.Sub(embeddedWebFS, "public")
	if err != nil {
		log.Fatalf("Lỗi khởi tạo embedded static files: %v", err)
	}
}

// serveIndexHTML phục vụ file index.html cho Web UI với no-cache header
func serveIndexHTML(w http.ResponseWriter, r *http.Request) {
	data, err := fs.ReadFile(publicFS, "index.html")
	if err != nil {
		http.Error(w, "index.html not found in binary", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	_, _ = w.Write(data)
}

// serveStyleCSS phục vụ style.css với Content-Type chuẩn text/css và no-cache header (chống lỗi Render MIME/cache)
func serveStyleCSS(w http.ResponseWriter, r *http.Request) {
	data, err := fs.ReadFile(publicFS, "style.css")
	if err != nil {
		http.Error(w, "style.css not found in binary", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	_, _ = w.Write(data)
}

// serveAppJS phục vụ app.js với Content-Type chuẩn javascript và no-cache header
func serveAppJS(w http.ResponseWriter, r *http.Request) {
	data, err := fs.ReadFile(publicFS, "app.js")
	if err != nil {
		http.Error(w, "app.js not found in binary", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	_, _ = w.Write(data)
}

// getClientIP bóc tách địa chỉ IP phục vụ ghi log truy cập
func getClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[0])
	}
	if xrip := r.Header.Get("X-Real-IP"); xrip != "" {
		return strings.TrimSpace(xrip)
	}
	addr := r.RemoteAddr
	if colon := strings.LastIndex(addr, ":"); colon != -1 {
		return addr[:colon]
	}
	return addr
}

// loggingMiddleware ghi log request
func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		if !strings.HasSuffix(r.URL.Path, "/events") && !strings.HasSuffix(r.URL.Path, "/chunk") && r.URL.Path != "/health" {
			log.Printf("[%s] %s %s - %v", r.Method, r.URL.Path, getClientIP(r), time.Since(start))
		}
	})
}

// corsMiddleware hỗ trợ gọi chéo domain
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Filename, X-Live, X-Session-ID, X-File-Name, X-File-Size, X-Chunk-Index, X-Total-Chunks, X-Chunk-Size, X-Byte-Offset, X-Chunk-Checksum")
		w.Header().Set("Access-Control-Expose-Headers", "Content-Length, Content-Disposition, X-File-Size, X-Total-Chunks, X-Chunk-Index, X-Chunk-Size")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// roomDispatcher điều phối linh hoạt các request /{room} dựa vào hậu tố -s hoặc -r
func roomDispatcher(w http.ResponseWriter, r *http.Request) {
	room := strings.ToLower(r.PathValue("room"))

	// Phục vụ file tĩnh nếu bị lọt
	if room == "index.html" {
		serveIndexHTML(w, r)
		return
	}
	if room == "style.css" {
		serveStyleCSS(w, r)
		return
	}
	if room == "app.js" {
		serveAppJS(w, r)
		return
	}
	if room == "favicon.ico" {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// Nếu server đang bật chế độ Gateway (ví dụ Render) và room khớp server_id đã đăng ký -> 302 Redirect sang trang chủ server đó
	if isGatewayEnabled() && r.Method == http.MethodGet {
		if room == "0" {
			http.Redirect(w, r, "/#", http.StatusFound)
			return
		}
		if targetURL, ok := integratedGW.LookupServer(room); ok {
			http.Redirect(w, r, targetURL+"/#", http.StatusFound)
			return
		}
	}

	if strings.HasSuffix(room, "-s") {
		handleSender(w, r)
		return
	}
	if strings.HasSuffix(room, "-r") {
		handleReceiver(w, r)
		return
	}

	// Nếu gõ link không có hậu tố (ví dụ /1)
	if isCLI(r) {
		http.Redirect(w, r, fmt.Sprintf("/%s-r", room), http.StatusFound)
	} else {
		http.Redirect(w, r, fmt.Sprintf("/%s-s", room), http.StatusFound)
	}
}

// serverPrefixDispatcher điều phối đường dẫn 2 tầng /{serverId}/{rest...}
// - serverId == "0": chính Backend Public (Render)
// - serverId != "0": Redirect sang side-user-server đã đăng ký (302 cho GET, 307 cho POST để giữ nguyên method & body)
func serverPrefixDispatcher(w http.ResponseWriter, r *http.Request) {
	sid := strings.ToLower(strings.TrimSpace(r.PathValue("serverId")))
	rest := strings.TrimPrefix(r.PathValue("rest"), "/")

	if sid == "0" {
		if rest == "" {
			serveIndexHTML(w, r)
			return
		}
		r.SetPathValue("room", rest)
		roomDispatcher(w, r)
		return
	}

	if isGatewayEnabled() {
		if targetURL, ok := integratedGW.LookupServer(sid); ok {
			dest := targetURL + "/" + rest
			if r.URL.RawQuery != "" {
				dest += "?" + r.URL.RawQuery
			}
			status := http.StatusFound
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				status = http.StatusTemporaryRedirect
			}
			http.Redirect(w, r, dest, status)
			return
		}
	}

	if isCLI(r) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, "# WireDrop: server /%s khong ton tai hoac da het han\n", sid)
		return
	}
	http.NotFound(w, r)
}

// createHandler khởi tạo ServeMux và middleware của WireDrop
func createHandler() http.Handler {
	mux := http.NewServeMux()

	// 1. Phục vụ tĩnh với Content-Type chuẩn và No-Cache Header
	mux.HandleFunc("GET /style.css", serveStyleCSS)
	mux.HandleFunc("GET /app.js", serveAppJS)
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	// 2. Health & API
	mux.HandleFunc("GET /health", handleHealth)
	mux.HandleFunc("POST /api/shorten", handleAPIShorten)
	mux.HandleFunc("POST /register", handleGatewayRegister)
	mux.HandleFunc("POST /api/register", handleGatewayRegister)
	mux.HandleFunc("DELETE /register/{slug}", handleGatewayDelete)
	mux.HandleFunc("POST /{room}/ack", handleRoomAck)

	// 2b. Host Control Panel UI & APIs (Chặn tuyệt đối ngoài localhost)
	mux.HandleFunc("GET /host", requireLocalhost(serveHostHTML))
	mux.HandleFunc("GET /host.js", requireLocalhost(serveHostJS))
	mux.HandleFunc("GET /api/host/status", requireLocalhost(handleHostStatus))
	mux.HandleFunc("GET /api/host/events", requireLocalhost(handleHostEvents))
	mux.HandleFunc("POST /api/host/config", requireLocalhost(handleHostConfig))
	mux.HandleFunc("POST /api/host/tunnel/start", requireLocalhost(handleHostTunnelStart))
	mux.HandleFunc("POST /api/host/tunnel/stop", requireLocalhost(handleHostTunnelStop))
	mux.HandleFunc("GET /api/host/rooms", requireLocalhost(handleHostRooms))
	mux.HandleFunc("DELETE /api/host/rooms/{room}", requireLocalhost(handleHostRoomDelete))
	mux.HandleFunc("POST /api/host/install", requireLocalhost(handleHostInstall))
	mux.HandleFunc("POST /api/host/uninstall", requireLocalhost(handleHostUninstall))
	mux.HandleFunc("POST /api/host/cloudflared", requireLocalhost(handleHostCloudflared))
	mux.HandleFunc("POST /api/host/shutdown", requireLocalhost(handleHostShutdown))

	// 3. Quản lý trạng thái và SSE
	mux.HandleFunc("GET /{room}/events", handleRoomEvents)
	mux.HandleFunc("POST /{room}/reset-receiver", handleResetReceiver)
	mux.HandleFunc("POST /{room}/chunk", handleChunkUpload)
	mux.HandleFunc("POST /{room}/abort", handleChunkAbort)

	// 4. Điều hướng thống nhất cho /{room} (bao gồm cả *-s và *-r) và /{serverId}/{rest...}
	mux.HandleFunc("GET /{serverId}/{rest...}", serverPrefixDispatcher)
	mux.HandleFunc("POST /{serverId}/{rest...}", serverPrefixDispatcher)
	mux.HandleFunc("GET /{room}", roomDispatcher)
	mux.HandleFunc("POST /{room}", roomDispatcher)

	// 5. Điều hướng mặc định cho trang chủ root /
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if isCLI(r) {
			http.Redirect(w, r, "/"+randomSlug(4)+"-r", http.StatusFound)
		} else {
			serveIndexHTML(w, r)
		}
	})

	return corsMiddleware(loggingMiddleware(mux))
}

// runServer khởi tạo HTTP Server và in banner nếu cần
func runServer(port string, printBanner bool) (*http.Server, error) {
	globalRooms.StartTTLWorker(5*time.Minute, 2*time.Hour)
	if isGatewayEnabled() {
		integratedGW.StartCleanupWorker(5 * time.Minute)
	}

	if port == "" {
		port = "8080"
	}
	addr := ":" + port
	handler := createHandler()
	server := &http.Server{
		Addr:    addr,
		Handler: handler,
	}

	if printBanner {
		sampleSlug := randomSlug(4)
		fmt.Println("================================================================")
		fmt.Printf("  ⚡ WireDrop %s (Pure Physical Connection Lock) is running!\n", Version)
		fmt.Printf("  • Web Hub (Trang chu #):    http://localhost:%s/#\n", port)
		fmt.Println("    (Mo link tren de xem Cheatsheet hoac tu tao phong tuy y)")
		fmt.Println("  ----------------------------------------------------------------")
		fmt.Printf("  • Vi du truyen nhanh (Phong mau ngau nhien: %s):\n", sampleSlug)
		fmt.Printf("    - Web phat (TX):          http://localhost:%s/%s-s\n", port, sampleSlug)
		fmt.Printf("    - Lenh nhan (RX Linux):   curl -sL http://localhost:%s/%s-r | sh\n", port, sampleSlug)
		fmt.Printf("    - Lenh nhan (RX Windows): irm http://localhost:%s/%s-r | iex\n", port, sampleSlug)
		fmt.Printf("    - Tai File (RX):          curl -sLJO http://localhost:%s/%s-r\n", port, sampleSlug)
		fmt.Println("  • 100% Go Standard Library • Zero-Dependency")
		fmt.Println("================================================================")
	}

	return server, nil
}

func main() {
	args := os.Args[1:]

	if len(args) > 0 {
		first := strings.ToLower(args[0])
		switch first {
		case "ui", "--ui":
			runHostUI()
			return
		case "host", "--host":
			runPortableHost()
			return
		case "server", "--server":
			// Chạy server thông thường với flag
			runDedicatedServer(args[1:])
			return
		case "install", "--install":
			runInstallCommand()
			return
		case "uninstall", "--uninstall":
			runUninstallCommand()
			return
		case "-h", "--help", "-help":
			printTerminalPipeHelp()
			return
		default:
			// Nếu không phải cờ '--port' của server thì coi là lệnh Terminal Pipe
			// Ví dụ: 'wiredrop 88', 'wiredrop 88 -r', 'wiredrop 88 -s', 'wiredrop -r 88'
			if !strings.HasPrefix(first, "-port") && !strings.HasPrefix(first, "--port") {
				runTerminalPipeCommand(args)
				return
			}
		}
	}

	// Khi nhấp đúp chuột hoặc chạy không truyền tham số: Mở Host Control Panel App UI
	if len(args) == 0 {
		runHostUI()
		return
	}

	runDedicatedServer(args)
}

// runDedicatedServer chạy HTTP Server nền tảng
func runDedicatedServer(args []string) {
	fs := flag.NewFlagSet("server", flag.ExitOnError)
	portFlag := fs.String("port", "", "Cong lang nghe HTTP (vi du: 8080)")
	_ = fs.Parse(args)

	port := *portFlag
	if port == "" {
		port = os.Getenv("PORT")
	}
	if port == "" {
		port = "8080"
	}

	srv, _ := runServer(port, true)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("Server sập: %v", err)
	}
}

// resolveGlobalTargetPath xác định đường dẫn cài đặt PATH toàn cục theo hệ điều hành
func resolveGlobalTargetPath() (targetDir string, targetExe string, isWindows bool) {
	exePath, _ := os.Executable()
	isWindows = os.Getenv("OS") == "Windows_NT" ||
		strings.Contains(strings.ToLower(os.Getenv("OS")), "windows") ||
		filepath.Ext(exePath) == ".exe"

	if isWindows {
		localApp := os.Getenv("LOCALAPPDATA")
		if localApp == "" {
			localApp = filepath.Join(os.Getenv("USERPROFILE"), "AppData", "Local")
		}
		targetDir = filepath.Join(localApp, "Microsoft", "WindowsApps")
		targetExe = filepath.Join(targetDir, "wiredrop.exe")
		return targetDir, targetExe, true
	}

	targetDir = "/usr/local/bin"
	targetExe = filepath.Join(targetDir, "wiredrop")
	return targetDir, targetExe, false
}

// checkGlobalInstalled kiểm tra xem wiredrop đã được cài vào PATH toàn cục chưa
func checkGlobalInstalled() (bool, string) {
	_, targetExe, isWindows := resolveGlobalTargetPath()
	if _, err := os.Stat(targetExe); err == nil {
		return true, targetExe
	}
	if !isWindows {
		if home := os.Getenv("HOME"); home != "" {
			userExe := filepath.Join(home, ".local", "bin", "wiredrop")
			if _, err := os.Stat(userExe); err == nil {
				return true, userExe
			}
		}
	}
	return false, targetExe
}

// installBinaryToPath sao chép file thực thi hiện tại vào PATH toàn cục
func installBinaryToPath() (string, error) {
	exePath, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("không thể xác định đường dẫn file thực thi: %w", err)
	}
	exePath, _ = filepath.EvalSymlinks(exePath)

	targetDir, targetExe, isWindows := resolveGlobalTargetPath()
	if !isWindows {
		if err := os.MkdirAll(targetDir, 0755); err != nil || os.WriteFile(filepath.Join(targetDir, ".wd_perm_test"), []byte("1"), 0755) != nil {
			if home := os.Getenv("HOME"); home != "" {
				targetDir = filepath.Join(home, ".local", "bin")
				targetExe = filepath.Join(targetDir, "wiredrop")
			}
		} else {
			_ = os.Remove(filepath.Join(targetDir, ".wd_perm_test"))
		}
	}

	_ = os.MkdirAll(targetDir, 0755)

	srcData, err := os.ReadFile(exePath)
	if err != nil {
		return "", fmt.Errorf("không thể đọc file nguồn (%s): %w", exePath, err)
	}

	if err := os.WriteFile(targetExe, srcData, 0755); err != nil {
		return "", fmt.Errorf("lỗi cài đặt vào %s: %w", targetExe, err)
	}
	return targetExe, nil
}

// uninstallBinaryFromPath gỡ bỏ wiredrop khỏi PATH toàn cục
func uninstallBinaryFromPath() (string, error) {
	_, targetExe, isWindows := resolveGlobalTargetPath()
	if !isWindows {
		if _, err := os.Stat(targetExe); os.IsNotExist(err) {
			if home := os.Getenv("HOME"); home != "" {
				userExe := filepath.Join(home, ".local", "bin", "wiredrop")
				if _, err2 := os.Stat(userExe); err2 == nil {
					targetExe = userExe
				}
			}
		}
	}

	if err := os.Remove(targetExe); err != nil {
		return targetExe, err
	}
	return targetExe, nil
}

// runInstallCommand cài đặt wiredrop vào thư mục User PATH toàn cục
func runInstallCommand() {
	targetExe, err := installBinaryToPath()
	if err != nil {
		log.Fatalf("[X] %v\n(Gợi ý: Kiểm tra xem có tiến trình wiredrop nào đang chạy chiếm file không)", err)
	}

	fmt.Println("================================================================")
	fmt.Printf("  ✓ ĐÃ CÀI ĐẶT WIREDROP TOÀN CỤC THÀNH CÔNG (%s)\n", Version)
	fmt.Println("================================================================")
	fmt.Printf("  • File thực thi: %s\n", targetExe)
	fmt.Println("  • Giờ đây bạn có thể mở bất kỳ cửa sổ CMD hoặc PowerShell nào")
	fmt.Println("    ở bất kỳ thư mục nào và gõ trực tiếp:")
	fmt.Println("      wiredrop <room_id>         (Mở đầu phát TX)")
	fmt.Println("      wiredrop <room_id> -r      (Mở đầu nhận RX)")
	fmt.Println("================================================================")
}

// runUninstallCommand gỡ bỏ wiredrop khỏi thư mục toàn cục
func runUninstallCommand() {
	targetExe, err := uninstallBinaryFromPath()
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Printf("[i] Không tìm thấy bản cài đặt tại: %s\n", targetExe)
			return
		}
		log.Fatalf("[X] Lỗi gỡ cài đặt: %v", err)
	}

	fmt.Printf("✓ Đã gỡ bỏ WireDrop thành công khỏi: %s\n", targetExe)
}
