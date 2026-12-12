/* LinkRemote 控制端 UI：设备列表 / 连接流程 / 会话工具栏 / 设置。
 * 说明：品牌、图标为原创素材；界面版式与操作流程对齐同类远控软件的常见布局。
 */
(function () {
  "use strict";
  const $ = (s, root) => (root || document).querySelector(s);
  const $$ = (s, root) => Array.from((root || document).querySelectorAll(s));
  const LS_KEY = "linkremote.settings.v1";
  const RECENT_KEY = "linkremote.recent.v1";

  const state = {
    mode: "server",          // server | direct | desktop
    sig: null,
    accessKey: "",
    serverUrl: "",
    devices: [],
    search: "",
    pendingJoin: null,
    session: null,
    hostInfo: null,
    settings: defaultSettings(),
  };

  function defaultSettings() {
    return {
      serverUrl: "", accessKey: "",
      transport: "auto", quality: "balanced", fps: 60, scale: 100, encoder: "auto", codec: "auto",
      // codec: auto（优先 H.265）/ h264 / h265
      stunAuto: true, stunList: "", turnList: "",
      confirm: true, clipboard: true, files: true, audio: false,
      clientName: "浏览器控制端",
    };
  }

  function loadSettings() {
    try {
      const raw = localStorage.getItem(LS_KEY);
      if (raw) Object.assign(state.settings, JSON.parse(raw));
    } catch (_) {}
    // Android / 集成方可通过 query 传入服务器地址与访问密钥。
    try {
      const qs = new URLSearchParams(location.search);
      if (qs.get("server")) state.settings.serverUrl = qs.get("server");
      if (qs.get("accessKey")) state.settings.accessKey = qs.get("accessKey");
    } catch (_) {}
  }
  function saveSettings() {
    try { localStorage.setItem(LS_KEY, JSON.stringify(state.settings)); } catch (_) {}
  }

  function toast(text, kind) {
    const stack = $("#toast-stack");
    if (!stack) return;
    const el = document.createElement("div");
    el.className = "lm-toast" + (kind === "err" ? " err" : kind === "ok" ? " ok" : "");
    el.textContent = text;
    stack.appendChild(el);
    setTimeout(() => { el.style.opacity = "0"; el.style.transition = "opacity .3s"; setTimeout(() => el.remove(), 320); }, 3400);
  }

  function copyText(text) {
    if (!text) return;
    if (navigator.clipboard) navigator.clipboard.writeText(text).then(() => toast("已复制", "ok")).catch(() => fallbackCopy(text));
    else fallbackCopy(text);
  }
  function fallbackCopy(text) {
    const ta = document.createElement("textarea");
    ta.value = text; ta.style.position = "fixed"; ta.style.opacity = "0";
    document.body.appendChild(ta); ta.select();
    try { document.execCommand("copy"); toast("已复制", "ok"); } catch (_) {}
    ta.remove();
  }

  /* ---------------- 模式检测 ---------------- */
  async function detectMode() {
    const q = new URLSearchParams(location.search);
    const forced = q.get("mode");
    if (forced === "direct" || forced === "server" || forced === "desktop") return forced;
    if (location.protocol === "file:") return "desktop";
    try {
      const r = await fetch("api/discovery", { cache: "no-store" });
      if (r.ok) {
        const j = await r.json();
        if (j && j.svc === "linkremote") return "direct";
      }
    } catch (_) {}
    return "server";
  }

  /* ---------------- 导航 ---------------- */
  function switchView(name) {
    $$(".lm-nav button").forEach((b) => b.classList.toggle("active", b.dataset.nav === name));
    $$(".lm-view").forEach((v) => v.classList.remove("active"));
    if (name === "settings") $("#view-settings").classList.remove("hidden");
    else if (name === "recent") { $("#view-home").classList.remove("hidden"); document.getElementById("recent-list").scrollIntoView({ behavior: "smooth", block: "center" }); }
    else { $("#view-home").classList.remove("hidden"); $("#view-settings").classList.add("hidden"); }
    if (name === "settings") { $("#view-home").classList.add("hidden"); }
    if (name === "home" || name === "recent") $("#view-settings").classList.add("hidden");
  }

  /* ---------------- 服务器信令 ---------------- */
  function serverWSURL() {
    let url = state.settings.serverUrl.trim();
    if (url) {
      if (url.startsWith("http://")) url = "ws://" + url.slice(7);
      if (url.startsWith("https://")) url = "wss://" + url.slice(8);
      return url;
    }
    if (location.protocol === "http:" || location.protocol === "https:") {
      return (location.protocol === "https:" ? "wss://" : "ws://") + location.host + "/ws";
    }
    return "ws://127.0.0.1:8080/ws";
  }

  async function connectServer() {
    if (state.sig) { try { state.sig.close(); } catch (_) {} state.sig = null; }
    setTopStatus("连接服务器中…", "warn");
    const sig = new LinkRemoteSignaling(serverWSURL());
    state.sig = sig;
    sig.on("welcome", (w) => {
      setTopStatus("已连接 " + (w.serverName || "服务器"), "ok");
      state.accessKeyRequired = !!w.accessKeyRequired;
    });
    sig.on("device.list", (d) => { state.devices = d.devices || []; renderDevices(); });
    sig.on("device.update", () => { /* 下一次 device.list 全量刷新 */ });
    sig.on("join.result", (r) => onJoinResult(r));
    sig.on("session.ended", (d) => { if (state.session) endSessionUI((d && d.reason) || "被控端结束了会话"); });
    sig.on("error", (e) => {
      if (state.pendingJoin) showConnectError(e.message || "服务器错误");
      else toast((e && e.message) || "服务器错误", "err");
    });
    sig.on("disconnected", () => setTopStatus("服务器断开，正在重连…", "warn"));
    try {
      await sig.connect();
    } catch (e) {
      setTopStatus("服务器未连接（可使用直连）", "off");
      toast("无法连接信令服务器：" + e.message + "（不影响局域网/公网 IPv6 直连）", "err");
      return;
    }
    sig.send("hello", {
      role: "controller", version: 1, accessKey: state.settings.accessKey,
      platform: "web", clientName: state.settings.clientName || "浏览器控制端", clientVersion: "1.0.0",
    });
  }

  function setTopStatus(text, kind) {
    const el = $("#topbar-status");
    if (!el) return;
    el.innerHTML = '<span class="dot ' + (kind === "ok" ? "" : kind === "warn" ? "warn" : "off") + '"></span><span></span>';
    el.querySelector("span:last-child").textContent = text;
  }

  /* ---------------- 设备列表 ---------------- */
  const osIcons = {
    windows: '<svg viewBox="0 0 24 24" fill="none"><rect x="3" y="4" width="18" height="12" rx="2" stroke="currentColor" stroke-width="1.7"/><path d="M8 20h8M12 16v4" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"/></svg>',
    macos: '<svg viewBox="0 0 24 24" fill="none"><rect x="3" y="4" width="18" height="12" rx="2" stroke="currentColor" stroke-width="1.7"/><path d="M7 20h10" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"/></svg>',
    linux: '<svg viewBox="0 0 24 24" fill="none"><rect x="3" y="5" width="18" height="11" rx="2" stroke="currentColor" stroke-width="1.7"/><path d="M8 20h8" stroke="currentColor" stroke-width="1.7" stroke-linecap="round"/></svg>',
  };

  function deviceCard(dev) {
    const online = dev.online !== false;
    const tags = [];
    if (dev.caps && dev.caps.hardwareCodec && dev.caps.hardwareCodec !== "none") tags.push("硬件编码");
    if (dev.caps && dev.caps.h265) tags.push("H.265");
    if (dev.caps && dev.caps.multiMonitor) tags.push("多屏");
    if (dev.network && dev.network.preferredStun) tags.push("STUN " + Math.round(dev.network.stunRttMs || 0) + "ms");
    const card = document.createElement("div");
    card.className = "lm-device-card";
    card.dataset.deviceId = dev.deviceId;
    card.innerHTML =
      '<div class="wall"></div>' +
      '<div class="body">' +
        '<div class="row">' +
          '<div class="lm-device-icon">' + (osIcons[(dev.os || "").toLowerCase()] || osIcons.windows) + '</div>' +
          '<div><div class="lm-device-name"></div><div class="lm-device-meta"></div></div>' +
          '<div class="lm-device-status"><span class="dot ' + (online ? "" : "off") + '"></span>' + (online ? "在线" : "离线") + '</div>' +
        '</div>' +
        '<div class="lm-device-tags">' + tags.map((t) => '<span class="lm-tag">' + t + '</span>').join("") + '</div>' +
        '<div class="lm-device-actions">' +
          '<button class="lm-btn primary" data-act="connect"' + (online ? "" : " disabled") + '>远程控制</button>' +
          '<button class="lm-btn ghost" data-act="copy-id">识别码</button>' +
        '</div>' +
      '</div>';
    card.querySelector(".lm-device-name").textContent = dev.name || "未命名设备";
    card.querySelector(".lm-device-meta").textContent = (dev.deviceId || "") + (dev.monitors && dev.monitors.length ? " · " + dev.monitors.length + " 屏" : "");
    card.querySelector('[data-act="connect"]').addEventListener("click", () => openConnectModal(dev.deviceId));
    card.querySelector('[data-act="copy-id"]').addEventListener("click", () => copyText(dev.deviceId));
    return card;
  }

  function renderDevices() {
    const grid = $("#device-grid");
    if (!grid) return;
    grid.innerHTML = "";
    const list = state.devices.filter((d) => {
      if (!state.search) return true;
      const s = state.search.toLowerCase();
      return (d.name || "").toLowerCase().includes(s) || (d.deviceId || "").includes(s);
    });
    if (state.mode === "direct") {
      const card = document.createElement("div");
      card.className = "lm-device-card";
      card.innerHTML =
        '<div class="wall"></div><div class="body">' +
        '<div class="row"><div class="lm-device-icon">' + osIcons.windows + '</div>' +
        '<div><div class="lm-device-name">当前直连设备</div><div class="lm-device-meta">纯直连模式 · 不经过任何服务器</div></div>' +
        '<div class="lm-device-status"><span class="dot"></span>就绪</div></div>' +
        '<div class="lm-device-tags"><span class="lm-tag">局域网直连</span><span class="lm-tag">公网 IPv6 直连</span><span class="lm-tag">WebRTC P2P</span></div>' +
        '<div class="lm-device-actions"><button class="lm-btn primary" data-act="connect">连接此被控端</button></div></div>';
      card.querySelector('[data-act="connect"]').addEventListener("click", () => openConnectModal("__direct__"));
      grid.appendChild(card);
      return;
    }
    if (state.mode === "desktop" && state.hostInfo) grid.appendChild(deviceCard({
      deviceId: state.hostInfo.deviceId, name: (state.hostInfo.name || "") + "（本机）", os: "windows",
      online: true, monitors: state.hostInfo.monitors, caps: state.hostInfo.caps,
      network: state.hostInfo.network,
    }));
    for (const d of list) grid.appendChild(deviceCard(d));
    if (!list.length && state.mode !== "direct" && state.mode !== "desktop") {
      const el = document.createElement("div");
      el.className = "lm-empty";
      el.innerHTML = "<h3>暂无在线设备</h3><p>被控端启动并登录同一服务器后，会自动出现在这里。<br/>没有服务器？让被控端把直连地址发给你，直接打开即可。</p>";
      grid.appendChild(el);
    }
    updateNetworkHints();
  }

  // 用被控端上报的网络信息更新“连接方式”面板，避免一直停在“检测中”。
  function updateNetworkHints() {
    const lanEl = $("#net-lan");
    const v6El = $("#net-ipv6");
    if (!lanEl || !v6El) return;
    let dev = null;
    if (state.mode === "desktop" && state.hostInfo) {
      dev = state.hostInfo;
    } else {
      const online = (state.devices || []).filter((d) => d && d.online !== false);
      dev = online.find((d) => d.network && d.network.directAddr) ||
        online.find((d) => d.network && d.network.publicIp6) ||
        online[0] || null;
    }
    if (!dev) {
      const waiting = state.mode === "direct" ? "当前直连模式" : "等待被控端上报";
      lanEl.textContent = waiting;
      v6El.textContent = waiting;
      return;
    }
    const net = dev.network || {};
    lanEl.textContent = net.directAddr ? "可用（" + net.directAddr + "）" : "无局域网地址";
    v6El.textContent = net.publicIp6 ? "支持（" + net.publicIp6 + "）" : "未检测到";
  }
  function renderLanDevices(devices) {
    const grid = $("#lan-device-grid");
    if (!grid) return;
    grid.innerHTML = "";
    if (!devices || !devices.length) {
      const el = document.createElement("div");
      el.className = "lm-empty";
      el.innerHTML = "<h3>未发现局域网设备</h3><p>确认手机/电脑与被控端在同一局域网，被控端已启动，并放行 Windows 防火墙 UDP 64401。</p>";
      grid.appendChild(el);
      return;
    }
    devices.forEach((dev) => {
      const card = document.createElement("div");
      card.className = "lm-device-card";
      card.innerHTML =
        '<div class="body"><div class="row"><div class="lm-device-icon">' + (osIcons.windows || "") + '</div>' +
        '<div><div class="lm-device-name">' + escapeHTML(dev.name || "LinkRemote") + '</div>' +
        '<div class="lm-device-meta">局域网 · ' + escapeHTML(dev.address || "") + '</div></div>' +
        '<div class="lm-device-status"><span class="dot"></span>在线</div></div>' +
        '<div class="lm-device-actions"><button class="lm-btn primary">直连此设备</button></div></div>';
      card.querySelector("button").addEventListener("click", () => {
        const url = String(dev.address || "").replace(/^http:\/\//, "").replace(/\/$/, "");
        const input = $("#input-direct-url");
        if (input) input.value = url;
        $("#direct-modal").classList.remove("hidden");
      });
      grid.appendChild(card);
    });
  }
  /* ---------------- 连接流程 ---------------- */
  function setStep(n, st) {
    $$("#connect-status .lm-step").forEach((el) => {
      const idx = Number(el.dataset.step);
      el.classList.remove("active", "done");
      if (idx < n) el.classList.add("done");
      else if (idx === n && st !== "done") el.classList.add("active");
      else if (idx === n && st === "done") el.classList.add("done");
    });
  }
  function showConnectError(msg) {
    const el = $("#connect-error");
    el.textContent = msg;
    el.classList.remove("hidden");
    setStep(0, "idle");
  }

  function openConnectModal(device) {
    state.pendingJoin = null;
    const modal = $("#connect-modal");
    const isDirect = device === "__direct__" || state.mode === "direct";
    $("#input-device-id").value = isDirect ? "" : (state.mode === "desktop" && device === state.hostInfo?.deviceId ? device : device || "");
    $("#input-device-id").closest(".lm-field").classList.toggle("hidden", isDirect);
    $("#input-password").value = "";
    $("#connect-error").classList.add("hidden");
    $("#connect-status").classList.add("hidden");
    $("#connect-title").textContent = isDirect ? "连接被控端（直连）" : "连接远程设备";
    $("#connect-desc").textContent = isDirect
      ? "输入被控端面板上显示的验证码即可连接；局域网或公网 IPv6 环境下将直接建立 P2P 连接。"
      : "输入对方的设备识别码与验证码。局域网 / 公网 IPv6 下会自动直连。";
    modal.dataset.target = device || "";
    modal.classList.remove("hidden");
    setTimeout(() => (isDirect ? $("#input-password") : $("#input-device-id")).focus(), 50);
  }
  function closeConnectModal() { $("#connect-modal").classList.add("hidden"); state.pendingJoin = null; }

  async function doConnect() {
    const modal = $("#connect-modal");
    const target = modal.dataset.target || "";
    const isDirect = target === "__direct__" || state.mode === "direct";
    const password = $("#input-password").value.trim();
    const deviceId = $("#input-device-id").value.trim().toUpperCase();
    if (!password) return showConnectError("请输入验证码");
    if (!isDirect && !deviceId) return showConnectError("请输入设备识别码");
    $("#connect-status").classList.remove("hidden");
    $("#connect-error").classList.add("hidden");
    setStep(1);
    if (state.session) { state.session.finish("重新连接"); state.session = null; }

    if (isDirect) {
      const url = state.mode === "direct" ? location.origin : ($("#input-direct-url") && $("#input-direct-url").value) || location.origin;
      const session = createSession();
      session.onStatus = (stage, text) => onSessionStage(stage, text);
      session.onEnded = (reason) => endSessionUI(reason);
      closeConnectModal();
      showSessionUI();
      try {
        await session.connectDirect({ url, password, clientName: state.settings.clientName, codecs: detectVideoCodecs() });
      } catch (e) {
        sessionLoadingError("直连失败：" + e.message);
      }
      return;
    }

    if (!state.sig || !state.sig.connected) {
      await connectServer();
    }
    if (!state.sig || !state.sig.connected) return showConnectError("无法连接信令服务器，请检查设置中的服务器地址");
    const requestId = Math.random().toString(36).slice(2, 10);
    state.pendingJoin = { requestId, deviceId, password };
    setStep(2);
    state.sig.send("join", {
      deviceId, password, requestId,
      clientName: state.settings.clientName || "浏览器控制端",
      platform: "web", mode: "control",
      codecs: detectVideoCodecs(),
    });
    // 超时提示
    clearTimeout(state.joinTimeout);
    state.joinTimeout = setTimeout(() => {
      if (state.pendingJoin) showConnectError("连接请求超时：被控端未响应（可能离线或需要确认）");
    }, 45000);
  }

  function onJoinResult(r) {
    clearTimeout(state.joinTimeout);
    if (!r) return;
    if (!r.accepted) {
      const msg = r.reason || "被控端拒绝了连接";
      if (state.pendingJoin) showConnectError(msg);
      else toast(msg, "err");
      state.pendingJoin = null;
      return;
    }
    if (!state.pendingJoin) return;
    const result = r;
    state.pendingJoin = null;
    setStep(3, "done");
    closeConnectModal();
    addRecent({ deviceId: result.host?.deviceId || "", name: result.host?.name || "远程设备" });
    showSessionUI();
    const session = createSession();
    state.session = session;
    session.onStatus = (stage, text) => onSessionStage(stage, text);
    session.onEnded = (reason) => endSessionUI(reason);
    session.onPath = (p) => updatePathBadge(p);
    session.onHostMessage = (type, d) => { if (type === "hello") populateHostInfo(d); };
    setStep(4);
    session.attachServerSession(state.sig, result).then(() => {
      setStep(5);
      populateSessionName(result.host?.name);
    }).catch((e) => sessionLoadingError("WebRTC 初始化失败：" + e.message));
  }

  /* ---------------- 会话 UI ---------------- */
  function createSession() {
    const s = new LinkRemoteSession();
    s.settings = {
      profile: state.settings.quality || "balanced",
      fps: Number(state.settings.fps) || 60,
      bitrateKbps: profileBitrate(state.settings.quality),
      scalePercent: Number(state.settings.scale) || 100,
      audio: !!state.settings.audio,
      adaptive: true,
    };
    return s;
  }

  // 探测浏览器 WebRTC 是否具备 H.265(HEVC) 解码能力，并结合用户偏好给出 offer 的 codec 顺序。
  function detectVideoCodecs() {
    const supported = new Set();
    try {
      const caps = window.RTCRtpReceiver && RTCRtpReceiver.getCapabilities ? RTCRtpReceiver.getCapabilities("video") : null;
      (caps && caps.codecs ? caps.codecs : []).forEach((c) => {
        const m = String(c.mimeType || "").toLowerCase();
        if (m === "video/h264") supported.add("h264");
        if (m === "video/h265" || m === "video/hevc") supported.add("h265");
      });
    } catch (_) {}
    if (!supported.has("h264")) supported.add("h264");
    const pref = state.settings.codec || "auto";
    if (pref === "h265") return supported.has("h265") ? ["h265", "h264"] : ["h264"];
    if (pref === "h264") return ["h264"];
    return supported.has("h265") ? ["h265", "h264"] : ["h264"];
  }

  function profileBitrate(p) {
    return ({ smooth: 1200, balanced: 3500, hd: 6000, ultra: 10000, original: 16000, game: 12000 })[p] || 3500;
  }

  function showSessionUI() {
    $("#session-root").classList.remove("hidden");
    $("#session-loading").classList.remove("hidden");
    $("#session-toolbar").classList.add("hidden");
    $("#session-loading-steps").innerHTML = "";
    $("#session-loading-error").classList.add("hidden");
    document.body.style.overflow = "hidden";
    $("#remote-video").srcObject = null;
    resetStepUI();
  }

  function resetStepUI() {
    const steps = [
      ["signaling", "建立连接"],
      ["webrtc", "协商媒体通道"],
      ["negotiation", "交换 SDP / ICE 候选"],
      ["connected", "建立 P2P / 中继路径"],
      ["ready", "会话就绪"],
    ];
    const box = $("#session-loading-steps");
    box.innerHTML = steps.map(([k, t]) => '<div class="lm-step" data-stage="' + k + '"><span class="spinner"></span>' + t + '</div>').join("");
  }

  function onSessionStage(stage, text) {
    const title = $("#session-loading-title");
    if (stage === "error") { sessionLoadingError(text); return; }
    if (title && text) title.textContent = text;
    const box = $("#session-loading-steps");
    if (box && !box.children.length) resetStepUI();
    const all = $$("#session-loading-steps .lm-step");
    const idx = all.findIndex((el) => el.dataset.stage === stage);
    all.forEach((el, i) => {
      el.classList.remove("active", "done");
      if (idx >= 0 && i < idx) el.classList.add("done");
      if (i === idx) el.classList.add("done");
    });
    if (stage === "connected" || stage === "ready") {
      setTimeout(() => {
        $("#session-loading").classList.add("hidden");
        $("#session-toolbar").classList.remove("hidden");
        updatePathBadgeFromSession();
      }, 400);
    }
  }

  function sessionLoadingError(msg) {
    $("#session-loading-error").textContent = msg;
    $("#session-loading-error").classList.remove("hidden");
    $("#session-loading-title").textContent = "连接失败";
    $("#session-loading-steps").classList.add("hidden");
    toast(msg, "err");
  }

  function populateSessionName(name) {
    $("#session-name").textContent = name || "远程会话";
  }

  function populateHostInfo(d) {
    if (!d) return;
    populateSessionName(d.name);
    if (Array.isArray(d.monitors) && d.monitors.length) state.session.monitors = d.monitors;
    else state.session.monitors = [];
  }

  function updatePathBadge(path) {
    const el = $("#session-path");
    if (!el) return;
    const map = { direct: ["直连", "direct"], p2p: ["P2P 打洞", ""], relay: ["中继转发", "relay"] };
    const m = map[path] || [path, ""];
    el.textContent = m[0];
    el.className = "lm-path-badge " + m[1];
    const p = $("#panel-path"); if (p) p.textContent = m[0];
    state.sessionPath = path;
  }
  function updatePathBadgeFromSession() {
    const s = state.session;
    if (!s) return;
    if (s.currentPath) updatePathBadge(s.currentPath);
  }

  function endSessionUI(reason) {
    const root = $("#session-root");
    root.classList.add("hidden");
    document.body.style.overflow = "";
    $("#session-toolbar").classList.add("hidden");
    $("#stats-panel").classList.add("hidden");
    $("#session-loading").classList.remove("hidden");
    $("#session-loading-steps").classList.remove("hidden");
    const video = $("#remote-video");
    if (video) { try { video.srcObject = null; } catch (_) {} }
    if (state.session) { try { state.session.finish("ui"); } catch (_) {} state.session = null; }
    if (reason) toast(reason);
    if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
  }

  /* ---------------- 会话工具栏 ---------------- */
  function openToolMenu(items) {
    const menu = $("#tool-menu");
    menu.innerHTML = items.map((it, i) =>
      '<div class="lm-menu-item' + (it.active ? " active" : "") + '" data-i="' + i + '"><span>' + it.label + '</span>' + (it.hint ? '<span class="lm-tag">' + it.hint + '</span>' : "") + '</div>').join("");
    menu.classList.remove("hidden");
    $$(".lm-menu-item", menu).forEach((el) => el.addEventListener("click", () => {
      const it = items[Number(el.dataset.i)];
      menu.classList.add("hidden");
      if (it && it.action) it.action();
    }));
  }

  function hideToolMenu() { $("#tool-menu").classList.add("hidden"); }

  function bindToolbar() {
    $$(".lm-tool-btn").forEach((btn) => {
      btn.addEventListener("click", () => {
        const tool = btn.dataset.tool;
        const s = state.session;
        if (!s) return;
        hideToolMenu();
        switch (tool) {
          case "quality": {
            const list = [
              ["smooth", "流畅", "低带宽 / 弱网"], ["balanced", "均衡", "推荐"], ["hd", "高清", "1080P"],
              ["ultra", "超清", "2K"], ["original", "原画", "原始分辨率"], ["game", "游戏高刷", "120fps"],
            ];
            openToolMenu(list.map(([id, label, hint]) => ({
              label: label, hint: hint, active: s.settings.profile === id,
              action: () => { s.updateSettings({ profile: id }); toast("画质：" + label); s.settings.profile = id; },
            })));
            break;
          }
          case "fps": {
            openToolMenu([30, 60, 90, 120, 144].map((f) => ({
              label: f + " FPS", active: s.settings.fps === f,
              action: () => { s.updateSettings({ fps: f }); s.settings.fps = f; toast("帧率上限：" + f); },
            })));
            break;
          }
          case "monitor": {
            const mons = (s.monitors && s.monitors.length) ? s.monitors : [{ index: 0, name: "显示器 1", w: 0, h: 0 }];
            openToolMenu(mons.map((m, i) => ({
              label: (m.name || ("显示器 " + (i + 1))) + " · " + (m.w || "?") + "×" + (m.h || "?"),
              active: s.selectedMonitor === i,
              action: () => { s.selectMonitor(i); toast("已切换屏幕"); },
            })));
            break;
          }
          case "fullscreen": {
            if (!document.fullscreenElement) $("#session-root").requestFullscreen().catch(() => toast("浏览器拒绝了全屏请求"));
            else document.exitFullscreen().catch(() => {});
            break;
          }
          case "clipboard": {
            openToolMenu([
              { label: "发送本机剪贴板到远程", action: () => s.sendLocalClipboard() },
              { label: "获取远程剪贴板到本机", action: () => s.requestRemoteClipboard() },
            ]);
            break;
          }
          case "file": {
            const input = document.createElement("input");
            input.type = "file"; input.multiple = true;
            input.onchange = () => s.sendFiles(input.files, fileProgressToast);
            input.click();
            break;
          }
          case "audio": {
            const next = !s.settings.audio;
            s.updateSettings({ audio: next });
            s.settings.audio = next;
            btn.classList.toggle("active", next);
            toast(next ? "已请求开启被控端声音" : "已关闭声音");
            break;
          }
          case "cad": {
            ["ControlLeft", "AltLeft", "Delete"].forEach((c) => s.sendCtrl("k", { c, d: true }));
            ["Delete", "AltLeft", "ControlLeft"].forEach((c) => s.sendCtrl("k", { c, d: false }));
            toast("已发送 Ctrl+Alt+Delete（安全桌面可能无法响应）");
            break;
          }
          case "stats": {
            const panel = $("#stats-panel");
            panel.classList.toggle("hidden");
            break;
          }
          case "disconnect": {
            s.leave();
            setTimeout(() => endSessionUI("你已断开连接"), 250);
            break;
          }
        }
      });
    });
    document.addEventListener("click", (ev) => {
      if (!ev.target.closest("#tool-menu") && !ev.target.closest(".lm-tool-btn")) hideToolMenu();
    });
  }

  function fileProgressToast(cur, total, name) {
    if (!state.fileToastAt || Date.now() - state.fileToastAt > 700) {
      state.fileToastAt = Date.now();
      const pct = total ? Math.round(cur / total * 100) : 0;
      toast("发送中 " + pct + "% · " + name);
    }
  }

  /* ---------------- 拖拽上传 ---------------- */
  function bindDropZone() {
    const root = $("#session-root");
    const overlay = $("#drop-overlay");
    let depth = 0;
    root.addEventListener("dragenter", (ev) => { ev.preventDefault(); depth++; overlay.classList.remove("hidden"); });
    root.addEventListener("dragover", (ev) => { ev.preventDefault(); });
    root.addEventListener("dragleave", (ev) => { ev.preventDefault(); depth--; if (depth <= 0) overlay.classList.add("hidden"); });
    root.addEventListener("drop", (ev) => {
      ev.preventDefault(); depth = 0; overlay.classList.add("hidden");
      if (state.session && ev.dataTransfer && ev.dataTransfer.files.length) {
        state.session.sendFiles(ev.dataTransfer.files, fileProgressToast);
      }
    });
  }

  /* ---------------- 最近连接 ---------------- */
  function getRecent() {
    try { return JSON.parse(localStorage.getItem(RECENT_KEY) || "[]"); } catch (_) { return []; }
  }
  function addRecent(item) {
    if (!item.name) return;
    const list = getRecent().filter((x) => x.deviceId !== item.deviceId || !item.deviceId);
    list.unshift(Object.assign({ at: Date.now() }, item));
    try { localStorage.setItem(RECENT_KEY, JSON.stringify(list.slice(0, 12))); } catch (_) {}
    renderRecent();
  }
  function renderRecent() {
    const list = getRecent();
    const box = $("#recent-list");
    if (!box) return;
    if (!list.length) {
      box.innerHTML = '<div class="lm-empty"><h3>暂无最近连接</h3><p>连接成功后会记录在这里，下次可以一键回连。</p></div>';
      return;
    }
    box.innerHTML = list.map((x, i) =>
      '<div class="lm-recent-item"><div class="lm-device-icon">' + osIcons.windows + '</div>' +
      '<div><div>' + escapeHTML(x.name || "远程设备") + '</div><div class="lm-device-meta">' + escapeHTML(x.deviceId || "") + '</div></div>' +
      '<div class="when">' + new Date(x.at || 0).toLocaleString() + '</div>' +
      '<button class="lm-btn small ghost" data-i="' + i + '">连接</button></div>').join("");
    $$("#recent-list button").forEach((b) => b.addEventListener("click", () => {
      const item = list[Number(b.dataset.i)];
      if (item && item.deviceId) openConnectModal(item.deviceId);
    }));
  }

  function escapeHTML(s) {
    return String(s || "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
  }

  /* ---------------- 设置页 ---------------- */
  function versionParts(v) {
    return String(v || "").replace(/^v/i, "").split(/[^0-9]/).filter((x) => x !== "").map(Number);
  }
  function isNewerVersion(latest, current) {
    const a = versionParts(latest);
    const b = versionParts(current);
    const n = Math.max(a.length, b.length);
    for (let i = 0; i < n; i++) {
      const x = a[i] || 0;
      const y = b[i] || 0;
      if (x !== y) return x > y;
    }
    return false;
  }
  async function initVersionLabel() {
    let version = "1.0.5";
    try {
      if (window.linkremoteDesktop && window.linkremoteDesktop.getVersion) {
        const info = await window.linkremoteDesktop.getVersion();
        if (info && info.app) version = info.app;
      } else {
        const res = await fetch("/api/server");
        if (res.ok) { const data = await res.json(); if (data && data.version) version = data.version; }
      }
    } catch (_) {}
    state.appVersion = version;
    const el = $("#about-version");
    if (el) el.textContent = version + "（协议 v1）";
  }
  async function checkUpdate() {
    const status = $("#update-status");
    const openBtn = $("#open-update");
    const current = state.appVersion || "1.0.5";
    if (status) status.textContent = "正在检查更新…";
    if (openBtn) openBtn.classList.add("hidden");
    let release = null;
    try {
      if (window.linkremoteDesktop && window.linkremoteDesktop.checkUpdate) {
        release = await window.linkremoteDesktop.checkUpdate();
      } else {
        const res = await fetch("https://api.github.com/repos/pjnssb/linkremote/releases/latest", {
          headers: { "Accept": "application/vnd.github+json" },
        });
        if (!res.ok) throw new Error("GitHub HTTP " + res.status);
        const data = await res.json();
        release = { ok: true, latest: String(data.tag_name || "").replace(/^v/i, ""), url: data.html_url || "", notes: data.body || "" };
      }
    } catch (e) {
      release = { ok: false, error: e && e.message ? e.message : String(e) };
    }
    if (!release || !release.ok) {
      if (status) status.textContent = "检查更新失败：" + ((release && release.error) || "未知错误");
      return;
    }
    const latest = String(release.latest || "").replace(/^v/i, "");
    if (isNewerVersion(latest, current)) {
      state.updateUrl = release.url || "https://github.com/pjnssb/linkremote/releases";
      if (status) status.textContent = "发现新版本 " + latest + "（当前 " + current + "）";
      if (openBtn) openBtn.classList.remove("hidden");
    } else {
      if (status) status.textContent = "已是最新版本（" + current + "）";
    }
  }
  function bindSettings() {
    const setValue = (id, v) => { const el = $("#" + id); if (el) el.value = v; };
    const setSwitch = (id, on) => { const el = $("#" + id); if (el) el.classList.toggle("on", !!on); };
    const isOn = (id) => $("#" + id) && $("#" + id).classList.contains("on");

    setValue("set-server-url", state.settings.serverUrl);
    setValue("set-access-key", state.settings.accessKey);
    setValue("set-fps", state.settings.fps);
    setValue("set-scale", state.settings.scale);
    setValue("set-encoder", state.settings.encoder);
    setValue("stun-list", state.settings.stunList);
    setValue("turn-list", state.settings.turnList);
    setSwitch("stun-auto", state.settings.stunAuto);
    setSwitch("set-confirm", state.settings.confirm);
    setSwitch("set-clipboard", state.settings.clipboard);
    setSwitch("set-files", state.settings.files);
    setSwitch("set-audio", state.settings.audio);
    $("#about-version").textContent = "—";
    if (window.linkremoteDesktop && window.linkremoteDesktop.discoverLan) {
      const lanBtn = $("#btn-discover-lan");
      if (lanBtn) {
        lanBtn.classList.remove("hidden");
        lanBtn.addEventListener("click", async () => {
          lanBtn.disabled = true;
          lanBtn.textContent = "扫描中…";
          try {
            const res = await window.linkremoteDesktop.discoverLan();
            renderLanDevices(res && res.devices);
          } catch (_) {
            renderLanDevices([]);
          } finally {
            lanBtn.disabled = false;
            lanBtn.textContent = "发现局域网设备";
          }
        });
      }
    }
    if (window.linkremoteDesktop && window.linkremoteDesktop.setAutoLaunch) {
      const row = $("#auto-launch-row");
      if (row) row.classList.remove("hidden");
      if (window.linkremoteDesktop.getAutoLaunch) {
        window.linkremoteDesktop.getAutoLaunch().then((v) => setSwitch("set-auto-launch", !!v)).catch(() => {});
      }
      const sw = $("#set-auto-launch");
      if (sw) sw.addEventListener("click", () => {
        const enabled = sw.classList.contains("on");
        window.linkremoteDesktop.setAutoLaunch(enabled).then((v) => setSwitch("set-auto-launch", !!v)).catch(() => setSwitch("set-auto-launch", !enabled));
      });
    }
    const checkBtn = $("#check-update");
    if (checkBtn) checkBtn.addEventListener("click", () => checkUpdate());
    const openBtn = $("#open-update");
    if (openBtn) openBtn.addEventListener("click", () => {
      const url = state.updateUrl || "https://github.com/pjnssb/linkremote/releases";
      if (window.linkremoteDesktop && window.linkremoteDesktop.openExternal) window.linkremoteDesktop.openExternal(url);
      else window.open(url, "_blank", "noopener");
    });

    $$(".lm-selector[data-setting]").forEach((box) => {
      $$(".lm-chip", box).forEach((chip) => {
        chip.classList.toggle("active", chip.dataset.value === state.settings[box.dataset.setting]);
        chip.addEventListener("click", () => {
          $$(".lm-chip", box).forEach((c) => c.classList.remove("active"));
          chip.classList.add("active");
          state.settings[box.dataset.setting] = chip.dataset.value;
        });
      });
    });
    $$(".lm-switch").forEach((sw) => {
      sw.addEventListener("click", () => sw.classList.toggle("on"));
    });

    $("#save-settings").addEventListener("click", () => {
      const prevURL = state.settings.serverUrl;
      state.settings.serverUrl = $("#set-server-url").value.trim();
      state.settings.accessKey = $("#set-access-key").value.trim();
      state.settings.fps = Number($("#set-fps").value) || 60;
      state.settings.scale = Number($("#set-scale").value) || 100;
      state.settings.encoder = $("#set-encoder").value;
      state.settings.stunAuto = isOn("stun-auto");
      state.settings.stunList = $("#stun-list").value;
      state.settings.turnList = $("#turn-list").value;
      state.settings.confirm = isOn("set-confirm");
      state.settings.clipboard = isOn("set-clipboard");
      state.settings.files = isOn("set-files");
      state.settings.audio = isOn("set-audio");
      saveSettings();
      toast("设置已保存", "ok");
      if (prevURL !== state.settings.serverUrl || (state.sig && !state.sig.connected)) connectServer();
      refreshStunTable();
    });

    $("#btn-direct-help").addEventListener("click", () => $("#direct-modal").classList.remove("hidden"));
    $("#direct-cancel").addEventListener("click", () => $("#direct-modal").classList.add("hidden"));
    $("#direct-open").addEventListener("click", () => {
      let url = $("#input-direct-url").value.trim();
      if (!url) return;
      if (!/^http/.test(url)) url = "http://" + url;
      const target = new URL(url);
      const next = target.origin + "/?mode=direct";
      location.href = next;
    });

    $("#connect-cancel").addEventListener("click", closeConnectModal);
    $("#connect-confirm").addEventListener("click", doConnect);
    $("#input-password").addEventListener("keydown", (e) => { if (e.key === "Enter") doConnect(); });
    $("#input-device-id").addEventListener("keydown", (e) => { if (e.key === "Enter") $("#input-password").focus(); });
    $("#btn-connect-id").addEventListener("click", () => openConnectModal(""));
    $("#device-search").addEventListener("input", (e) => { state.search = e.target.value.trim(); renderDevices(); });
    $$("[data-copy-target]").forEach((btn) => btn.addEventListener("click", () => {
      const el = $("#" + btn.dataset.copyTarget);
      copyText(el ? el.textContent : "");
    }));
    $$(".lm-nav button").forEach((b) => b.addEventListener("click", () => switchView(b.dataset.nav)));
  }

  async function refreshStunTable() {
    const tbody = $("#stun-table tbody");
    if (!tbody) return;
    let data = null;
    try {
      const url = serverWSURL().replace(/^ws(s?):\/\//, (m, s) => s ? "https://" : "http://").replace(/\/ws$/, "/api/stun");
      const r = await fetch(url + "?key=" + encodeURIComponent(state.settings.accessKey), { cache: "no-store" });
      if (r.ok) data = await r.json();
    } catch (_) {}
    if (!data) {
      tbody.innerHTML = '<tr><td colspan="3" style="color:#8b9bb8">未连接服务器，无法测速（可直接使用公共 STUN 列表）</td></tr>';
      return;
    }
    const rows = (data.results || []).slice(0, 20).map((s) => {
      const ok = s.reachable;
      return '<tr><td>' + escapeHTML((s.url || "").replace("stun:", "")) + '</td><td class="' + (ok ? "good" : "bad") + '">' +
        (ok ? Math.round(s.rttMs) + " ms" : "不可达") + '</td><td>' + (ok ? "可用" : "忽略") + '</td></tr>';
    }).join("");
    tbody.innerHTML = rows || '<tr><td colspan="3">暂无结果</td></tr>';
  }

  /* ---------------- 桌面模式：读取本机 Agent 信息 ---------------- */
  async function hostRequest(path, method, body) {
    if (window.linkremoteDesktop && window.linkremoteDesktop.hostApi) {
      const r = await window.linkremoteDesktop.hostApi(path, method || "GET", body);
      return r && r.json;
    }
    const r = await fetch("http://127.0.0.1:64400" + path, {
      method: method || "GET",
      headers: { "Content-Type": "application/json" },
      body: body ? JSON.stringify(body) : undefined,
      cache: "no-store",
    });
    return r.json();
  }

  function bindDesktopApproval() {
    if (!window.linkremoteDesktop) return;
    let ws;
    try { ws = new WebSocket("ws://127.0.0.1:64400/host/ws"); } catch (_) { return; }
    ws.onmessage = (ev) => {
      let msg;
      try { msg = JSON.parse(ev.data); } catch (_) { return; }
      if (msg.event !== "join.request") return;
      const d = msg.data || {};
      const ok = window.confirm((d.controllerName || "控制端") + " 请求连接本机，是否同意？");
      hostRequest("/api/host/decide", "POST", { requestId: d.requestId, accept: ok, reason: ok ? "" : "被控端拒绝" });
    };
    ws.onclose = () => setTimeout(bindDesktopApproval, 2000);
  }

  async function loadDesktopHostInfo() {
    let info = null;
    for (let i = 0; i < 12 && !info; i++) {
      try {
        const r = await hostRequest("/api/host/info");
        if (r && r.deviceId) info = r;
      } catch (_) {}
      if (!info) await new Promise((resolve) => setTimeout(resolve, 1000));
    }
    if (!info) {
      $("#own-device-id").textContent = "未启动";
      $("#own-password").textContent = "未启动";
      $("#own-direct-addr").textContent = "未启动";
      $("#own-note").textContent = "本机被控端 Agent 未启动：请查看托盘/被控面板日志，或检查 64400 端口是否被旧版本占用。";
      return;
    }
    state.hostInfo = info;
    $("#own-device-id").textContent = info.deviceId || "—";
    $("#own-password").textContent = info.password || "—";
    let direct = (info.directUrls && info.directUrls[0]) || "";
    if (!direct && info.network && info.network.directAddr) {
      direct = String(info.network.directAddr).startsWith("http") ? info.network.directAddr : "http://" + info.network.directAddr;
    }
    $("#own-direct-addr").textContent = direct || ("未获取到局域网地址（直连端口 " + (info.directPort || 64410) + "，可用被控面板查看）");
    $("#own-note").textContent = "本机已验证码为准；直连地址可直接发给对方（无需服务器）。";
    renderDevices();
    if (state.mode === "desktop") connectServer();
  }

  /* ---------------- 启动 ---------------- */
  async function boot() {
    loadSettings();
    bindSettings();
    bindToolbar();
    bindDropZone();
    renderRecent();
    state.mode = await detectMode();
    await initVersionLabel();
    const directMode = state.mode === "direct";
    if (directMode) {
      $("#own-device-id").textContent = "直连模式";
      $("#own-password").textContent = "验证码见控制端面板";
      $("#own-direct-addr").textContent = location.origin;
      $("#own-note").textContent = "当前页面由被控端直接提供，连接不经过任何服务器。";
      state.settings.serverUrl = "";
      setTopStatus("纯直连模式（无需服务器）", "ok");
    } else if (state.mode === "desktop") {
      loadDesktopHostInfo();
      bindDesktopApproval();
    } else {
      await connectServer();
      // 浏览器控制端没有“本机被控信息”，隐藏该卡片，避免显示一堆 “—”。
      const own = $("#this-device-panel");
      if (own) {
        own.classList.add("hidden");
        if (own.parentElement) own.parentElement.style.gridTemplateColumns = "1fr";
      }
    }
    renderDevices();
    setInterval(() => { if (state.mode === "server" && state.sig && !state.sig.connected) connectServer(); }, 15000);
    refreshStunTable();
  }

  document.addEventListener("DOMContentLoaded", boot);
})();
