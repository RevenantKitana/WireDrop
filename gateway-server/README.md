# WireDrop Go Redirect Gateway (`gateway-server`)

Backend chuyển hướng link `A → B` độc lập viết bằng **100% Go Standard Library** (0 dependency, lưu RAM, không giới hạn `1,000 KV writes/ngày` như Cloudflare KV Free).

## Tính năng
* **In-Memory RAM Store + TTL Cleaner:** Tốc độ `<1ms`, tự dọn link hết hạn (mặc định `3600s` = 60 phút).
* **Chống lạm dụng đầy đủ:**
  * Whitelist cứng `*.trycloudflare.com`.
  * Xác minh đích thực là WireDrop Server qua `GET /health?probe=<nonce>&format=json` (`X-WireDrop-Service: wiredrop` + khớp `nonce`).
  * Chống cướp slug (`409 Conflict` nếu tunnel cũ vẫn sống).
  * Rate-limit theo IP trong RAM (`30 req / 10 phút`).

## Chạy nhanh
```bash
cd gateway-server
PORT=8090 PUBLIC_HOST=s.wd.io.vn go run .
```

Hoặc build Docker (~6MB):
```bash
docker build -t wiredrop-gateway .
docker run -p 8090:8090 -e PUBLIC_HOST=s.wd.io.vn wiredrop-gateway
```
