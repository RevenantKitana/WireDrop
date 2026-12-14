# KHO TÀI LIỆU ĐẶC TẢ KIẾN TRÚC (ARCHITECTURAL SPECIFICATIONS)

Thư mục `spec/` lưu trữ toàn bộ các tài liệu **Chuẩn bị Đặc tả (`SPEC-PREPARE` / RFC)** và **Đặc tả Kiến trúc Chính thức (`APPROVED SPEC`)** của dự án **WireDrop**.

Mọi tài liệu được đặt tên theo quy chuẩn sắp xếp tự nhiên (Sort-Safe Naming): `NN-<slug-kien-truc>.md`.

---

## 📌 Vòng Đời Của Một Tài Liệu Đặc Tả (Spec Lifecycle)

1. **`📝 SPEC-PREPARE` (Chuẩn bị & Thẩm định thiết kế):**
   * Phân tích bài toán, giải phẫu điểm nghẽn, so sánh các phương án kiến trúc, rà soát các ca biên (edge cases) và lập bảng câu hỏi quyết định (*Decision Matrix*).
   * Chưa viết code tính năng cho đến khi các câu hỏi quyết định trong `SPEC-PREPARE` được chốt.
2. **`✅ APPROVED` (Đã phê duyệt thiết kế):**
   * Các thông số kỹ thuật, giao thức, cấu trúc dữ liệu đã được khóa để tiến hành lập trình và viết Unit/Integration Test.
3. **`🚀 IMPLEMENTED` (Đã triển khai thực tế):**
   * Đã hoàn thiện mã nguồn, vượt qua kiểm thử tự động và phát hành vào nhánh chính (`main`).

---

## 📚 Danh Mục Tài Liệu Đặc Tả Hiện Có

| Mã số | Tài liệu Đặc tả | Giai đoạn / Phiên bản | Trạng thái | Tóm tắt Nội dung |
| :-: | :--- | :---: | :---: | :--- |
| **01** | [01-core-two-ended-wire-and-physical-lock.md](01-core-two-ended-wire-and-physical-lock.md) | `v0.1.0` $\rightarrow$ `v0.5.x` | 🚀 **IMPLEMENTED** | Kiến trúc nền tảng: Mô hình "Sợi dây 2 đầu thuần 1 chiều" (`*-s` / `*-r`), Khóa kết nối vật lý 1-1 (`HTTP 409`), Single Atomic Slot và Burn-After-Read. |
| **02** | [02-chunked-16mb-ping-pong-pipe.md](02-chunked-16mb-ping-pong-pipe.md) | `v0.6.0` $\rightarrow$ `v0.6.2` | 🚀 **IMPLEMENTED** | Truyền file lớn Zero-Disk qua bộ đệm đôi `16MB` Ping-Pong có điều tiết áp lực ngược (Backpressure), vượt giới hạn 100MB Cloudflare, kèm Multi-Batch Dashboard TX/RX. |
| **03** | [03-specprepare-turbo-transfer-optimization.md](03-specprepare-turbo-transfer-optimization.md) | `v0.7.0` | 🚀 **IMPL (Pha 1)**<br>⏳ **PENDING (Pha 2-3)** | Kế hoạch tăng tốc truyền file thế hệ mới: Pha 1 (`256KB` Sub-Chunk Streaming + Tunnel `HTTP/2` + Bậc mảnh) đã triển khai; Pha 2 (LAN Direct Bypass) & Pha 3 (WebRTC P2P) tạm hoãn/đóng băng theo Spec 05. |
| **04** | [04-specprepare-terminal-pipe-and-selective-shortlink.md](04-specprepare-terminal-pipe-and-selective-shortlink.md) | `v0.8.0` | 🚀 **IMPLEMENTED** | Đặc tả Terminal-Native Pipe (`wiredrop <room>` như SSH/netcat pipe trực tiếp) & Cơ chế Rút gọn Link Tuyển chọn (Opt-In Shortlink `s.wd.io.vn` trên CLI và Web). |
| **05** | [05-specprepare-codebase-pruning-and-minimalist-hardening.md](05-specprepare-codebase-pruning-and-minimalist-hardening.md) | `v0.8.1` | 🚀 **IMPLEMENTED** | Rà soát tối giản hóa cực hạn, gọt tỉa râu ria (Fluff Pruning), khóa chặt kim chỉ nam gốc ("A giao dịch B ít bước nhất") và tuyên bố đóng băng phạm vi (Scope Freeze). |
| **06** | [06-manual-acceptance-test-checklist.md](06-manual-acceptance-test-checklist.md) | `v0.8.1` | 📋 **CHECKLIST** | Bảng checklist kiểm thử thực tế và nghiệm thu toàn diện (17 handtest cases) phủ kín 6 phân hệ cốt lõi của WireDrop. |
| **07** | [07-realworld-vm-hardening-and-delivery-ack.md](07-realworld-vm-hardening-and-delivery-ack.md) | `v0.8.2` | 🚀 **IMPLEMENTED** | Tối ưu thực chiến máy ảo VMware/Alpine: Nhận diện Windows CLI toàn cục (`wiredrop install`), Phản hồi nhận tin TX (Delivered ACK), Ngăn xếp 3 gói text gần nhất (0 byte server) & Cú pháp `wget -qO-` cho Alpine Linux. |
| **08** | [08-reverse-flow-uplink-and-guest-tx-shortlink.md](08-reverse-flow-uplink-and-guest-tx-shortlink.md) | `v0.8.3` | 🚀 **IMPLEMENTED** | Hỗ trợ luồng nghịch (Guest TX $\rightarrow$ Host RX): Cheatsheet Uplink trong `wiredrop <room> -r [-s]` cho máy khách/máy ảo, nút sao chép link mời gửi TX & shortlink trên Web RX. |
| **09** | [09-host-control-panel-app-ui.md](09-host-control-panel-app-ui.md) | `v0.9.0` | 🚀 **IMPLEMENTED** | Host Control Panel & App Window UI (100% Go Stdlib): Mở `/host` dạng App Window, bảo vệ Localhost-Only (`403` qua Tunnel), điều khiển Tunnel/Shortlink, quản lý phòng, `.env`, PATH, `cloudflared` và live log SSE. |

---

*Ghi chú: Quy tắc quản lý thư mục `spec/` được quy định đồng bộ tại [CLAUDE.md](../CLAUDE.md).*
