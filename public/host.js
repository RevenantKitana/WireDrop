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

    function genRandomSlug(len = 5) {
        const chars = "abcdefghijklmnopqrstuvwxyz0123456789";
        let out = "";
        for (let i = 0; i < len; i++) out += chars.charAt(Math.floor(Math.random() * chars.length));
        return out;
    }

    let currentSnap = null;
    let configLoadedOnce = false;
    let activeScreen = "launcher"; // "launcher", "workspace", "settings"
    let workspaceMode = "local";   // "local" or "internet"
    let activeRole = "s";
    let pendingAutoEnterInternet = false;
    let prevScreenBeforeSettings = "launcher";
    let defaultRoomSlug = genRandomSlug(5);
    const shortlinksBySlug = {};   // Cache { [slug]: { short_r, short_s } } đã đăng ký thật trên Gateway

    function showScreen(name) {
        activeScreen = name;
        $("launcherScreen").style.display = name === "launcher" ? "flex" : "none";
        $("workspaceScreen").style.display = name === "workspace" ? "flex" : "none";
        $("settingsScreen").style.display = name === "settings" ? "flex" : "none";
        $("btnBackLauncher").style.display = name === "workspace" ? "inline-block" : "none";
    }

    function loadInWorkspace(slug, role) {
        slug = (slug || "").trim().toLowerCase().replace(/[^a-z0-9\-]/g, "");
        if (!slug) slug = defaultRoomSlug;
        activeRole = role;
        $("simpleRoomInput").value = slug;
        $("btnSimpleSend").className = role === "s" ? "btn-black" : "btn-white";
        $("btnSimpleRecv").className = role === "r" ? "btn-black" : "btn-white";
        $("aioFrame").src = `/${slug}-${role}?embed=1`;
        updateShareBar();
    }

    function updateShareBar() {
        const slug = ($("simpleRoomInput").value || defaultRoomSlug).trim().toLowerCase().replace(/[^a-z0-9\-]/g, "") || defaultRoomSlug;
        const suffix = activeRole === "s" ? "r" : "s";
        const btnShorten = $("btnWorkspaceShorten");
        if (workspaceMode === "internet" && currentSnap && currentSnap.public_url) {
            const cached = shortlinksBySlug[slug];
            const url = cached
                ? (suffix === "r" ? cached.short_r : cached.short_s)
                : `${currentSnap.public_url}/${slug}-${suffix}`;
            $("workspaceShareLabel").textContent = activeRole === "s" ? "LINK CHO BÊN NHẬN:" : "LINK CHO BÊN GỬI:";
            $("workspaceShareUrl").textContent = url;
            $("workspaceShareBox").style.display = "flex";
            if (btnShorten) {
                btnShorten.style.display = "inline-block";
                btnShorten.textContent = cached ? "✓ ĐÃ RÚT GỌN" : "⚡ RÚT GỌN";
                btnShorten.disabled = !!cached;
            }
        } else if (workspaceMode === "local" && currentSnap) {
            const base = currentSnap.lan_url || currentSnap.local_url || "http://127.0.0.1:8080";
            $("workspaceShareLabel").textContent = activeRole === "s" ? "NỘI BỘ (NHẬN):" : "NỘI BỘ (GỬI):";
            $("workspaceShareUrl").textContent = `${base}/${slug}-${suffix}`;
            $("workspaceShareBox").style.display = "flex";
            if (btnShorten) btnShorten.style.display = "none";
        } else {
            $("workspaceShareBox").style.display = "none";
            if (btnShorten) btnShorten.style.display = "none";
        }
    }

    function enterWorkspace(mode) {
        workspaceMode = mode;
        showScreen("workspace");
        const curSrc = $("aioFrame").getAttribute("src");
        if (!curSrc || curSrc === "about:blank") {
            const initialSlug = (mode === "internet" && currentSnap && currentSnap.short_slug)
                ? currentSnap.short_slug
                : ($("simpleRoomInput").value || defaultRoomSlug);
            loadInWorkspace(initialSlug, activeRole);
        } else {
            updateShareBar();
        }
    }

    function applyStatus(snap) {
        currentSnap = snap;
        if (snap.short_slug && snap.short_r && snap.short_s) {
            shortlinksBySlug[snap.short_slug] = { short_r: snap.short_r, short_s: snap.short_s };
        }
        if (!snap.running) {
            Object.keys(shortlinksBySlug).forEach((k) => delete shortlinksBySlug[k]);
        }
        $("roomsCount").textContent = snap.active_rooms_count ?? 0;

        if (snap.cloudflared_ready) {
            $("cfStatusChip").textContent = "✓ Đã có Cloudflare Tunnel sẵn sàng";
            $("btnChooseInternet").textContent = "▶ VÀO CHẾ ĐỘ INTERNET";
        } else {
            $("cfStatusChip").textContent = "⬇ Chưa có Cloudflare Tunnel (sẽ tự tải)";
            $("btnChooseInternet").textContent = "⬇ TẢI CLOUDFLARE & VÀO INTERNET";
        }
        if (snap.lan_url) {
            $("lanStatusChip").textContent = `Địa chỉ LAN: ${snap.lan_url}`;
        }

        if (activeScreen === "launcher") {
            $("hostModeBadge").textContent = snap.mode === "starting" ? "ĐANG CHUẨN BỊ..." : "CHỌN CHẾ ĐỘ";
        } else if (workspaceMode === "internet") {
            $("hostModeBadge").textContent = snap.running ? "🌐 INTERNET" : "🌐 ĐANG KẾT NỐI...";
        } else {
            $("hostModeBadge").textContent = "🏠 NỘI BỘ";
        }

        // Nếu người dùng vừa bấm "Truyền ra Internet" và Tunnel vừa lên xong -> tự vào cửa sổ tương ứng
        if (pendingAutoEnterInternet) {
            if (snap.running && snap.public_url) {
                pendingAutoEnterInternet = false;
                $("launcherProgressBox").style.display = "none";
                $("btnChooseInternet").disabled = false;
                enterWorkspace("internet");
            } else if (snap.mode === "error") {
                pendingAutoEnterInternet = false;
                $("btnChooseInternet").disabled = false;
                $("launcherProgressText").textContent = "Không thể kết nối Internet:";
                $("launcherErrorText").textContent = "[!] " + (snap.last_error || "Lỗi không xác định");
                $("launcherErrorText").style.display = "block";
            }
        }

        if (snap.last_error && activeScreen === "workspace" && workspaceMode === "internet") {
            $("workspaceErrorBox").textContent = "[!] " + snap.last_error;
            $("workspaceErrorBox").style.display = "block";
        } else {
            $("workspaceErrorBox").style.display = "none";
        }

        updateShareBar();

        $("valPathStatus").textContent = snap.path_installed
            ? `Đã cài: ${snap.path_target}`
            : `Chưa cài (Sẽ cài vào: ${snap.path_target})`;
        $("btnInstallPath").disabled = !!snap.path_installed;
        $("btnUninstallPath").disabled = !snap.path_installed;

        if (!configLoadedOnce && snap.config) {
            configLoadedOnce = true;
            $("cfgPort").value = snap.config.port || "8080";
            $("cfgTTL").value = snap.config.room_ttl_minutes || 120;
            $("cfgProto").value = snap.config.tunnel_protocol || "http2";
            $("cfgGateway").value = snap.config.shortlink_gateway || "https://s.wd.io.vn";
        }
    }

    async function refreshRooms() {
        try {
            const res = await fetch("/api/host/rooms");
            if (!res.ok) return;
            const data = await res.json();
            const rooms = data.rooms || [];
            $("roomsCount").textContent = rooms.length;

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

    window._openInApp = (slug, role) => {
        showScreen("workspace");
        loadInWorkspace(slug, role);
    };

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

    // OPTION 1: TRUYỀN RA INTERNET
    $("btnChooseInternet").addEventListener("click", async () => {
        if (currentSnap && currentSnap.running && currentSnap.public_url) {
            enterWorkspace("internet");
            return;
        }
        $("btnChooseInternet").disabled = true;
        pendingAutoEnterInternet = true;
        $("launcherErrorText").style.display = "none";
        $("launcherProgressBox").style.display = "flex";
        $("launcherProgressText").textContent = (currentSnap && currentSnap.cloudflared_ready)
            ? "⏳ Đang mở kết nối Cloudflare Quick Tunnel & rút gọn link..."
            : "⏳ Đang tải Cloudflare Tunnel (lần đầu) và kết nối ra Internet...";

        const res = await fetch("/api/host/tunnel/start", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ mode: "quick", use_shortlink: true })
        });
        if (!res.ok) {
            pendingAutoEnterInternet = false;
            $("btnChooseInternet").disabled = false;
            $("launcherErrorText").textContent = "[!] " + await res.text();
            $("launcherErrorText").style.display = "block";
        }
    });

    // OPTION 2: TRUYỀN NỘI BỘ (LAN)
    $("btnChooseLocal").addEventListener("click", async () => {
        pendingAutoEnterInternet = false;
        $("launcherProgressBox").style.display = "none";
        if (currentSnap && currentSnap.running) {
            await fetch("/api/host/tunnel/stop", { method: "POST" });
        }
        enterWorkspace("local");
    });

    // ĐỔI CHẾ ĐỘ (QUAY VỀ LAUNCHER)
    $("btnBackLauncher").addEventListener("click", async () => {
        pendingAutoEnterInternet = false;
        if (currentSnap && currentSnap.running) {
            await fetch("/api/host/tunnel/stop", { method: "POST" });
        }
        showScreen("launcher");
        $("hostModeBadge").textContent = "CHỌN CHẾ ĐỘ";
    });

    // CÀI ĐẶT
    $("btnOpenSettings").addEventListener("click", () => {
        if (activeScreen === "settings") {
            showScreen(prevScreenBeforeSettings);
            return;
        }
        prevScreenBeforeSettings = activeScreen;
        refreshRooms();
        showScreen("settings");
    });
    $("btnCloseSettings").addEventListener("click", () => {
        showScreen(prevScreenBeforeSettings);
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

    $("btnSimpleSend").addEventListener("click", () => loadInWorkspace($("simpleRoomInput").value, "s"));
    $("btnSimpleRecv").addEventListener("click", () => loadInWorkspace($("simpleRoomInput").value, "r"));
    $("simpleRoomInput").addEventListener("keydown", (e) => {
        if (e.key === "Enter") loadInWorkspace($("simpleRoomInput").value, activeRole);
    });
    $("simpleRoomInput").addEventListener("input", updateShareBar);

    $("btnWorkspaceShorten").addEventListener("click", async () => {
        const slug = ($("simpleRoomInput").value || defaultRoomSlug).trim().toLowerCase().replace(/[^a-z0-9\-]/g, "") || defaultRoomSlug;
        const btn = $("btnWorkspaceShorten");
        btn.textContent = "ĐANG TẠO...";
        btn.disabled = true;
        try {
            const res = await fetch("/api/shorten", {
                method: "POST",
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify({ slug })
            });
            const data = await res.json();
            if (data && !data.fallback && (data.short_r || data.short_s)) {
                shortlinksBySlug[slug] = { short_r: data.short_r, short_s: data.short_s };
                updateShareBar();
                showToast(`[✓ ĐÃ TẠO SHORTLINK CHO /${slug} (-s & -r)]`);
            } else {
                btn.textContent = "⚡ RÚT GỌN";
                btn.disabled = false;
                showToast("[KHÔNG THỂ TẠO SHORTLINK]");
            }
        } catch (_) {
            btn.textContent = "⚡ RÚT GỌN";
            btn.disabled = false;
            showToast("[LỖI KẾT NỐI SHORTLINK GATEWAY]");
        }
    });

    $("btnRefreshRooms").addEventListener("click", refreshRooms);

    $("configForm").addEventListener("submit", async (e) => {
        e.preventDefault();
        const payload = {
            port: $("cfgPort").value.trim(),
            room_ttl_minutes: parseInt($("cfgTTL").value, 10) || 120,
            tunnel_protocol: $("cfgProto").value,
            shortlink_gateway: $("cfgGateway").value.trim()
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
