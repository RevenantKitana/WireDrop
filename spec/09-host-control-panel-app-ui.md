# ĐẶC TẢ KIẾN TRÚC: HOST CONTROL PANEL & APP WINDOW UI
# (EXECUTABLE UI & SERVER CONTROL PANEL SPECIFICATION)
# HỆ THỐNG: WireDrop v0.9.0

**Loại tài liệu:** `🚀 APPROVED ARCHITECTURAL SPECIFICATION`  
**Ngày khởi tạo:** 2026-12-14  
**Trạng thái:** Đang triển khai (`v0.9.0`)  
**Ràng buộc bất biến:** **100% Go Standard Library (Zero-Dependency)** • **Nhúng tĩnh `//go:embed`** • **Retro Monochrome UI**

---

## 1. BỐI CẢNH & MỤC TIÊU

Khi người dùng nhấp đúp `wiredrop.exe` (hoặc chạy `wiredrop ui`), trải nghiệm hiện tại chỉ là menu chữ trên console (`[1/2/3/0]`). Để trực quan hóa toàn bộ thao tác phía User/Server mà vẫn giữ nguyên file thực thi đơn nhất (~8MB, 0 dependency ngoài), WireDrop v0.9.0 bổ sung **Host Control Panel**:

1. **Cửa sổ App Window (100% Go Stdlib):** Tự khởi động HTTP Server cục bộ và mở `/host` bằng chế độ `--app=` của Edge/Chrome/Chromium (không thanh địa chỉ), tự fallback về trình duyệt mặc định nếu không có.
2. **Bảo vệ tuyệt đối Localhost-Only:** Chặn `403 Forbidden` mọi request đi qua Cloudflare Tunnel hoặc từ ngoài máy chủ.
3. **Đầy đủ chức năng User / Server:** Điều khiển Tunnel & Shortlink, giám sát/ngắt/xóa phòng đang mở, cấu hình `.env` & Room TTL, cài đặt PATH toàn cục, kiểm tra/tải `cloudflared` và xem log realtime qua SSE.

---

## 2. CƠ CHẾ BẢO MẬT LOCALHOST-ONLY

Khi chạy `cloudflared`, mọi request từ Internet đi qua Tunnel tới `127.0.0.1:<port>` đều có `RemoteAddr` là loopback. Do đó `isLocalhostRequest(r *http.Request)` bắt buộc kiểm tra đồng thời 3 lớp:

1. `r.RemoteAddr` phải là địa chỉ loopback (`127.0.0.1` hoặc `::1`).
2. `r.Host` (sau khi tách port) phải là `localhost`, `127.0.0.1`, hoặc `::1`.
3. Tuyệt đối không chứa header proxy/tunnel: `CF-Connecting-IP`, `CF-Ray`, `X-Forwarded-For`, `X-Forwarded-Host`.

Mọi truy cập `/host` hoặc `/api/host/*` vi phạm 1 trong 3 điều kiện trên sẽ bị từ chối ngay với `HTTP 403 Forbidden`.

---

## 3. DANH MỤC API & GIAO DIỆN

### Endpoints (Chỉ Localhost)
* `GET /host`: Phục vụ `public/host.html` (nhúng trong `//go:embed public/*`).
* `GET /api/host/status`: Trả về trạng thái Server, `EnvConfig`, trạng thái Tunnel (`local` / `quick` / `custom` / `starting` / `error`), URL công khai, Shortlink, trạng thái `cloudflared` và trạng thái cài đặt PATH.
* `GET /api/host/events`: Luồng SSE phát realtime log (`event: log`) và cập nhật trạng thái (`event: status`).
* `POST /api/host/tunnel/start`: Khởi chạy `local`, `quick` (kèm `use_shortlink`), hoặc `custom`.
* `POST /api/host/tunnel/stop`: Dừng `cloudflared` và thu hồi shortlink (`DELETE /register/<slug>`) nếu có.
* `GET /api/host/rooms`: Liệt kê các phòng đang active trong `globalRooms` (slug, payload type, file size, trạng thái TX/RX, idle time).
* `POST /api/host/rooms/{slug}/reset-receiver`: Ngắt kết nối RX của phòng.
* `DELETE /api/host/rooms/{slug}`: Xóa và dọn dẹp phòng.
* `POST /api/host/config`: Lưu `PORT`, `ROOM_TTL_MINUTES`, `TUNNEL_PROTOCOL`, `SHORTLINK_GATEWAY`, `CLOUDFLARE_TUNNEL_TOKEN`, `CUSTOM_DOMAIN` vào `.env` và áp dụng TTL mới.
* `POST /api/host/install` / `POST /api/host/uninstall`: Cài/gỡ `wiredrop` khỏi PATH toàn cục.
* `POST /api/host/cloudflared`: Kiểm tra hoặc tải `cloudflared` portable.
