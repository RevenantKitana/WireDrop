(() => {
    const $ = (id) => document.getElementById(id);

    function showToast(msg) {
        const t = $("toast");
        t.textContent = msg;
        t.style.display = "block";
        clearTimeout(window._hostToastTimer);
        window._hostToastTimer = setTimeout(() => { t.style.display = "none"; }, 2600);
    }

    function formatBytes(bytes) {
        if (!bytes) return "0 B";
        const units = ["B", "KB", "MB", "GB"];
        let i = 0, val = bytes;
        while (val >= 1024 && i < units.length - 1) { val /= 1024; i++; }
        return `${val.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
    }

    function formatIdle(sec) {
        if (sec < 60) return `${sec}s`;
        const m = Math.floor(sec / 60);
        if (m < 60) return `${m}m`;
        return `${Math.floor(m / 60)}h ${m % 60}m`;
    }

    function appendLog(line) {
        const box = $("hostLogBox");
        box.textContent += line + "\n";
        box.scrollTop = box.scrollHeight;
    }

    function switchTab(targetId) {
        document.querySelectorAll(".host-tab").forEach((b) => {
            b.classList.toggle("active", b.dataset.tab === targetId);
        });
        document.querySelectorAll(".host-tab-pane").forEach((p) => {
            p.style.display = p.id === targetId ? "flex" : "none";
        });
    }

    document.querySelectorAll(".host-tab").forEach((btn) => {
        btn.addEventListener("click", () => switchTab(btn.dataset.tab));
    });

    let currentSnap = null;
    let configLoadedOnce = false;
    let activeRole = "s";

    function loadInWorkspace(slug, role) {
        slug = (slug || "").trim().toLowerCase().replace(/[^a-z0-9\-]/g, "");
        if (!slug) slug = "88";
        activeRole = role;
        $("simpleRoomInput").value = slug;
        $("btnSimpleSend").className = role === "s" ? "btn-black" : "btn-white";
        $("btnSimpleRecv").className = role === "r" ? "btn-black" : "btn-white";
        $("aioFrame").src = `/${slug}-${role}`;
        switchTab("tabHome");
        updateSharePreview();
    }

    function updateSharePreview() {
        const slug = ($("simpleRoomInput").value || "88").trim().toLowerCase().replace(/[^a-z0-9\-]/g, "") || "88";
        if (currentSnap && currentSnap.public_url) {
            const base = currentSnap.short_r ? currentSnap.short_r.replace(/\/[^/]+$/, "") : currentSnap.public_url;
            const suffix = activeRole === "s" ? "r" : "s";
            $("simpleShareUrl").textContent = `${base}/${slug}-${suffix}`;
            $("simpleShareBox").style.display = "flex";
        } else {
            $("simpleShareBox").style.display = "none";
        }
    }

    function applyStatus(snap) {
        currentSnap = snap;
        const cnt = snap.active_rooms_count ?? 0;
        $("roomsCount").textContent = cnt;
        $("roomsCountTab").textContent = cnt;

        const modeMap = {
            local: "NỘI BỘ",
            starting: "ĐANG BẬT...",
            quick: "INTERNET ON",
            custom: "DOMAIN RIÊNG",
            error: "LỖI"
        };
        $("hostModeBadge").textContent = modeMap[snap.mode] || snap.mode.toUpperCase();

        const btnSimpleNet = $("btnSimpleInternet");
        if (snap.mode === "starting") {
            btnSimpleNet.textContent = "⏳ ĐANG BẬT...";
            btnSimpleNet.disabled = true;
            btnSimpleNet.className = "btn-white";
        } else if (snap.running) {
            btnSimpleNet.textContent = "■ TẮT INTERNET";
            btnSimpleNet.disabled = false;
            btnSimpleNet.className = "btn-white";
        } else {
            btnSimpleNet.textContent = "🌐 BẬT INTERNET";
            btnSimpleNet.disabled = false;
            btnSimpleNet.className = "btn-black";
        }

        updateSharePreview();

        if (snap.last_error) {
            $("simpleErrorBox").textContent = "[!] " + snap.last_error;
            $("simpleErrorBox").style.display = "block";
            $("tunnelErrorBox").textContent = "[!] " + snap.last_error;
            $("tunnelErrorBox").style.display = "block";
        } else {
            $("simpleErrorBox").style.display = "none";
            $("tunnelErrorBox").style.display = "none";
        }

        $("tunnelStateText").textContent = snap.running ? "Tunnel đang hoạt động" : (snap.mode === "starting" ? "Đang khởi tạo..." : "Đang chạy nội bộ");
        $("btnStartTunnel").disabled = snap.mode === "starting";
        $("btnStopTunnel").disabled = !snap.running && snap.mode !== "starting";

        $("valLocalUrl").textContent = snap.local_url || "http://127.0.0.1:8080";
        if (snap.public_url) {
            $("valPublicUrl").textContent = snap.public_url;
            $("rowPublicUrl").style.display = "flex";
        } else {
            $("rowPublicUrl").style.display = "none";
        }
        if (snap.short_r) {
            $("valShortR").textContent = snap.short_r;
            $("rowShortR").style.display = "flex";
        } else {
            $("rowShortR").style.display = "none";
        }
        if (snap.short_s) {
            $("valShortS").textContent = snap.short_s;
            $("rowShortS").style.display = "flex";
        } else {
            $("rowShortS").style.display = "none";
        }

        $("valPathStatus").textContent = snap.path_installed
            ? `Đã cài: ${snap.path_target}`
            : `Chưa cài (Sẽ cài vào: ${snap.path_target})`;
        $("btnInstallPath").disabled = !!snap.path_installed;
        $("btnUninstallPath").disabled = !snap.path_installed;

        $("valCfStatus").textContent = snap.cloudflared_ready
            ? `Sẵn sàng: ${snap.cloudflared_path}`
            : "Chưa tải (Tự động tải khi bật Tunnel)";

        if (!configLoadedOnce && snap.config) {
            configLoadedOnce = true;
            $("cfgPort").value = snap.config.port || "8080";
            $("cfgTTL").value = snap.config.room_ttl_minutes || 120;
            $("cfgProto").value = snap.config.tunnel_protocol || "http2";
            $("cfgGateway").value = snap.config.shortlink_gateway || "https://s.wd.io.vn";
            $("cfgDomain").value = snap.config.custom_domain || "";
            $("cfgToken").value = snap.config.cloudflare_token || "";
        }
    }

    async function refreshRooms() {
        try {
            const res = await fetch("/api/host/rooms");
            if (!res.ok) return;
            const data = await res.json();
            const rooms = data.rooms || [];
            $("roomsCount").textContent = rooms.length;
            $("roomsCountTab").textContent = rooms.length;

            const tbody = $("roomsTableBody");
            if (rooms.length === 0) {
                tbody.innerHTML = `<tr><td colspan="5" class="host-muted" style="text-align:center;">Chưa có phòng nào đang hoạt động.</td></tr>`;
                return;
            }
            tbody.innerHTML = rooms.map((r) => {
                let payloadDesc = "Rỗng";
                if (r.payload_type === "text") payloadDesc = `Văn bản (${r.text_length} B)`;
                if (r.payload_type === "file" || r.payload_type === "chunk") {
                    payloadDesc = `${r.file_name || "file"} (${formatBytes(r.file_size)})`;
                }
                const txDot = r.sender_active ? "●" : "○";
                const rxDot = r.receiver_active ? "●" : "○";
                return `<tr>
                    <td><strong>/${r.slug}</strong></td>
                    <td>${payloadDesc}</td>
                    <td>TX ${txDot} / RX ${rxDot}</td>
                    <td>${formatIdle(r.idle_seconds)}</td>
                    <td class="host-btn-group">
                        <button class="btn-tiny" onclick="window._openInApp('${r.slug}','s')">GỬI</button>
                        <button class="btn-tiny" onclick="window._openInApp('${r.slug}','r')">NHẬN</button>
                        <button class="btn-tiny" onclick="window._resetRx('${r.slug}')">NGẮT RX</button>
                        <button class="btn-tiny" onclick="window._delRoom('${r.slug}')">XÓA</button>
                    </td>
                </tr>`;
            }).join("");
        } catch (_) {}
    }

    window._openInApp = (slug, role) => loadInWorkspace(slug, role);

    window._resetRx = async (slug) => {
        await fetch(`/${encodeURIComponent(slug)}/reset-receiver`, { method: "POST" });
        showToast(`[ĐÃ NGẮT RX PHÒNG /${slug}]`);
        refreshRooms();
    };

    window._delRoom = async (slug) => {
        await fetch(`/api/host/rooms/${encodeURIComponent(slug)}`, { method: "DELETE" });
        showToast(`[ĐÃ XÓA PHÒNG /${slug}]`);
        refreshRooms();
    };

    const es = new EventSource("/api/host/events");
    es.addEventListener("status", (e) => {
        try { applyStatus(JSON.parse(e.data)); } catch (_) {}
    });
    es.addEventListener("log", (e) => {
        appendLog(e.data);
    });

    document.querySelectorAll(".copy-btn").forEach((btn) => {
        btn.addEventListener("click", async () => {
            const val = $(btn.dataset.target).textContent.trim();
            if (!val || val === "-") return;
            try {
                await navigator.clipboard.writeText(val);
                showToast("[ĐÃ SAO CHÉP]");
            } catch (_) {
                showToast("[KHÔNG THỂ SAO CHÉP]");
            }
        });
    });

    $("btnSimpleInternet").addEventListener("click", async () => {
        if (currentSnap && currentSnap.running) {
            await fetch("/api/host/tunnel/stop", { method: "POST" });
            showToast("[ĐÃ TẮT INTERNET]");
            return;
        }
        const res = await fetch("/api/host/tunnel/start", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ mode: "quick", use_shortlink: true })
        });
        if (!res.ok) {
            showToast("[LỖI] " + await res.text());
            return;
        }
        showToast("[ĐANG BẬT INTERNET...]");
    });

    $("btnSimpleSend").addEventListener("click", () => loadInWorkspace($("simpleRoomInput").value, "s"));
    $("btnSimpleRecv").addEventListener("click", () => loadInWorkspace($("simpleRoomInput").value, "r"));
    $("simpleRoomInput").addEventListener("keydown", (e) => {
        if (e.key === "Enter") loadInWorkspace($("simpleRoomInput").value, activeRole);
    });

    $("btnStartTunnel").addEventListener("click", async () => {
        const mode = document.querySelector('input[name="tunnelMode"]:checked').value;
        const useShortlink = $("chkShortlink").checked;
        const res = await fetch("/api/host/tunnel/start", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ mode, use_shortlink: useShortlink })
        });
        if (!res.ok) {
            showToast("[LỖI] " + await res.text());
            return;
        }
        showToast(`[ĐANG KHỞI CHẠY ${mode.toUpperCase()}]`);
    });

    $("btnStopTunnel").addEventListener("click", async () => {
        await fetch("/api/host/tunnel/stop", { method: "POST" });
        showToast("[ĐÃ DỪNG TUNNEL]");
    });

    $("btnRefreshRooms").addEventListener("click", refreshRooms);

    $("btnToggleToken").addEventListener("click", () => {
        const inp = $("cfgToken");
        if (inp.type === "password") {
            inp.type = "text";
            $("btnToggleToken").textContent = "ẨN";
        } else {
            inp.type = "password";
            $("btnToggleToken").textContent = "HIỆN";
        }
    });

    $("configForm").addEventListener("submit", async (e) => {
        e.preventDefault();
        const payload = {
            port: $("cfgPort").value.trim(),
            room_ttl_minutes: parseInt($("cfgTTL").value, 10) || 120,
            tunnel_protocol: $("cfgProto").value,
            shortlink_gateway: $("cfgGateway").value.trim(),
            custom_domain: $("cfgDomain").value.trim(),
            cloudflare_token: $("cfgToken").value.trim()
        };
        const res = await fetch("/api/host/config", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(payload)
        });
        if (!res.ok) {
            showToast("[LỖI LƯU] " + await res.text());
            return;
        }
        const data = await res.json();
        $("cfgNotice").textContent = data.port_changed ? "Đã lưu! Mở lại app để áp dụng PORT mới." : "Đã lưu .env thành công.";
        showToast("[ĐÃ LƯU CẤU HÌNH .ENV]");
    });

    $("btnInstallPath").addEventListener("click", async () => {
        const res = await fetch("/api/host/install", { method: "POST" });
        if (!res.ok) { showToast("[LỖI] " + await res.text()); return; }
        showToast("[ĐÃ CÀI VÀO PATH TOÀN CỤC]");
    });

    $("btnUninstallPath").addEventListener("click", async () => {
        const res = await fetch("/api/host/uninstall", { method: "POST" });
        if (!res.ok) { showToast("[LỖI] " + await res.text()); return; }
        showToast("[ĐÃ GỠ KHỎI PATH]");
    });

    $("btnCheckCf").addEventListener("click", async () => {
        await fetch("/api/host/cloudflared", { method: "POST" });
        showToast("[ĐANG KIỂM TRA / TẢI CLOUDFLARED...]");
    });

    $("btnClearLog").addEventListener("click", () => {
        $("hostLogBox").textContent = "";
    });

    $("btnShutdownApp").addEventListener("click", async () => {
        $("btnShutdownApp").disabled = true;
        try {
            await fetch("/api/host/shutdown", { method: "POST" });
            showToast("[ĐANG TẮT ỨNG DỤNG...]");
            setTimeout(() => { window.close(); }, 350);
        } catch (_) {
            showToast("[ĐÃ NGẮT KẾT NỐI]");
        }
    });

    refreshRooms();
    setInterval(refreshRooms, 3000);
})();
