package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestGatewayRegisterRedirectAndAntiAbuse(t *testing.T) {
	store := NewGatewayStore("s.wd.io.vn")

	// Mock HTTP transport cho *.trycloudflare.com
	fakeActive := true
	store.httpClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == "fake-phishing.trycloudflare.com" {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("<html>Fake Login</html>")),
				}, nil
			}
			if req.URL.Host == "valid-wiredrop.trycloudflare.com" && fakeActive {
				h := make(http.Header)
				h.Set("X-WireDrop-Service", "wiredrop")
				nonce := req.URL.Query().Get("probe")
				body, _ := json.Marshal(map[string]string{
					"status":  "ok",
					"service": "wiredrop",
					"nonce":   nonce,
				})
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     h,
					Body:       io.NopCloser(strings.NewReader(string(body))),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusBadGateway,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("offline")),
			}, nil
		}),
	}

	ts := httptest.NewServer(store.Handler())
	defer ts.Close()

	// 1. Chặn miền không phải *.trycloudflare.com
	resDomain, _ := http.Post(ts.URL+"/register", "application/json", strings.NewReader(`{"slug":"ab12x","target":"https://evil.com"}`))
	resDomain.Body.Close()
	if resDomain.StatusCode != http.StatusForbidden {
		t.Fatalf("Kỳ vọng 403 cho domain ngoài whitelist, nhận %d", resDomain.StatusCode)
	}

	// 2. Chặn *.trycloudflare.com giả mạo không phải WireDrop
	resFake, _ := http.Post(ts.URL+"/register", "application/json", strings.NewReader(`{"slug":"ab12x","target":"https://fake-phishing.trycloudflare.com"}`))
	resFake.Body.Close()
	if resFake.StatusCode != http.StatusForbidden {
		t.Fatalf("Kỳ vọng 403 cho tunnel giả mạo, nhận %d", resFake.StatusCode)
	}

	// 3. Đăng ký hợp lệ từ WireDrop server
	resOK, err := http.Post(ts.URL+"/register", "application/json", strings.NewReader(`{"slug":"ab12x","target":"https://valid-wiredrop.trycloudflare.com"}`))
	if err != nil || resOK.StatusCode != http.StatusOK {
		t.Fatalf("Đăng ký hợp lệ thất bại: err=%v, status=%v", err, resOK.StatusCode)
	}
	var regBody map[string]interface{}
	_ = json.NewDecoder(resOK.Body).Decode(&regBody)
	resOK.Body.Close()
	if regBody["short_r"] != "https://s.wd.io.vn/ab12x-r" || regBody["short_s"] != "https://s.wd.io.vn/ab12x-s" {
		t.Fatalf("Shortlink trả về không đúng: %+v", regBody)
	}

	// 4. Kiểm tra 302 Redirect cho cả -r và -s (không theo redirect tự động)
	noFollowClient := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	rResp, _ := noFollowClient.Get(ts.URL + "/ab12x-r")
	rResp.Body.Close()
	if rResp.StatusCode != http.StatusFound || rResp.Header.Get("Location") != "https://valid-wiredrop.trycloudflare.com/ab12x-r" {
		t.Fatalf("Redirect -r sai: status=%d, loc=%q", rResp.StatusCode, rResp.Header.Get("Location"))
	}

	sResp, _ := noFollowClient.Get(ts.URL + "/ab12x-s")
	sResp.Body.Close()
	if sResp.StatusCode != http.StatusFound || sResp.Header.Get("Location") != "https://valid-wiredrop.trycloudflare.com/ab12x-s" {
		t.Fatalf("Redirect -s sai: status=%d, loc=%q", sResp.StatusCode, sResp.Header.Get("Location"))
	}

	// 5. Xóa phòng -> trả về 404
	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/register/ab12x", nil)
	delResp, _ := http.DefaultClient.Do(delReq)
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE thất bại: %d", delResp.StatusCode)
	}

	notFoundResp, _ := noFollowClient.Get(ts.URL + "/ab12x-r")
	notFoundResp.Body.Close()
	if notFoundResp.StatusCode != http.StatusNotFound {
		t.Fatalf("Kỳ vọng 404 sau khi xóa, nhận %d", notFoundResp.StatusCode)
	}
}
