/* LinkRemote 被控端本地面板：显示识别码/验证码、连接确认、直连地址、运行状态与设置。 */
(function () {
  "use strict";
  var $ = function (s, root) { return (root || document).querySelector(s); };
  var $$ = function (s, root) { return Array.from((root || document).querySelectorAll(s)); };

  var state = { info: null, ws: null, pending: [], sessions: [] };

  function toast(text, kind) {
    var stack = $("#toast-stack");
    var el = document.createElement("div");
    el.className = "lm-toast" + (kind === "err" ? " err" : kind === "ok" ? " ok" : "");
    el.textContent = text;
    stack.appendChild(el);
    setTimeout(function () { el.style.opacity = "0"; el.style.transition = "opacity .3s"; setTimeout(function () { el.remove(); }, 320); }, 3000);
  }

  function api(path, opts) {
    return fetch(path, Object.assign({ cache: "no-store" }, opts || {})).then(function (r) {
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    });
  }

  function copy(text) {
    if (!text) return;
    navigator.clipboard.writeText(text).then(function () { toast("已复制", "ok"); }).catch(function () {
      var ta = document.createElement("textarea");
      ta.value = text; document.body.appendChild(ta); ta.select(); document.execCommand("copy"); ta.remove();
      toast("已复制", "ok");
    });
  }

  function setSwitch(id, on) { var el = $("#" + id); if (el) el.classList.toggle("on", !!on); }
  function isSwitch(id) { var el = $("#" + id); return !!(el && el.classList.contains("on")); }

  function render(info) {
    state.info = info;
    state.pending = info.pending || [];
    state.sessions = info.sessions || [];
    $("#host-device-id").textContent = info.deviceId || "—";
    $("#host-password").textContent = info.password || "—";
    $("#host-discovery-port").textContent = (info.discoveryPort || 64401) + "/UDP";
    $("#host-server-url").textContent = info.serverUrl || "纯直连模式（未配置服务器）";
    var cfg = info.config || {};
    $("#host-confirm-mode").textContent = ({ ask: "需要本机确认", auto: "自动同意", deny: "拒绝所有" })[cfg.device && cfg.device.confirmMode] || "—";
    $("#host-version").textContent = info.version || "1.0.0";
    $("#host-monitors").textContent = (info.monitors || []).map(function (m, i) { return (m.name || ("显示器" + (i + 1))) + " " + m.w + "×" + m.h; }).join("；") || "—";
    $("#host-network").textContent = [info.network && info.network.publicIp4, info.network && info.network.publicIp6].filter(Boolean).join(" / ") || "内网";
    $("#host-stun").textContent = info.preferredStun ? String(info.preferredStun).replace("stun:", "") : "未探测";
    $("#host-encoders").textContent = (info.encoders || []).map(function (e) { return e.display + (e.hardware ? "（硬件）" : ""); }).join(" / ") || "未探测";
    $("#host-session-count").textContent = String((info.sessions || []).length);
    var stream = (info.sessions || [])[0];
    $("#host-stream-stats").textContent = stream ? Math.round(stream.fps || 0) + "fps · " + Math.round(stream.bitrateKbps || 0) + "Kbps" : "—";
    $("#host-status-text").textContent = info.status === "online" ? (info.serverUrl ? "服务器在线" : "直连就绪") : "启动中";
    $("#host-status-pill .dot").className = "dot " + (info.status === "online" ? "" : "warn");

    var direct = $("#host-direct-list");
    var urls = info.directUrls || [];
    direct.innerHTML = urls.length
      ? urls.map(function (u) { return '<div class="lm-direct-item"><span>' + u + '</span><button class="lm-copy-btn" data-url="' + u + '">复制</button></div>'; }).join("")
      : '<div class="lm-note">直连服务未启用（可在配置中开启 direct.enabled）。</div>';
    $$("#host-direct-list [data-url]").forEach(function (b) { b.addEventListener("click", function () { copy(b.dataset.url); }); });
    renderPending();
    renderSessions();
    fillSettings(info);
  }

  function renderPending() {
    var box = $("#pending-list");
    var empty = $("#pending-empty");
    var count = $("#pending-count");
    if (!state.pending.length) {
      box.innerHTML = "";
      empty.classList.remove("hidden");
      count.textContent = "暂无待确认请求";
      return;
    }
    empty.classList.add("hidden");
    count.textContent = state.pending.length + " 个待确认";
    box.innerHTML = state.pending.map(function (p) {
      return '<div class="lm-request-card" data-id="' + p.requestId + '">' +
        '<div class="who">' + escapeHTML(p.controllerName || "未知控制端") + ' 请求连接本机</div>' +
        '<div class="meta">平台：' + escapeHTML(p.platform || "unknown") + ' · 模式：' + escapeHTML(p.mode || "control") + '</div>' +
        '<div class="actions"><button class="lm-btn primary small" data-act="accept">同意连接</button>' +
        '<button class="lm-btn ghost small" data-act="reject">拒绝</button></div></div>';
    }).join("");
    $$("#pending-list [data-act]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var id = btn.closest(".lm-request-card").dataset.id;
        decide(id, btn.dataset.act === "accept");
      });
    });
  }

  function renderSessions() {
    var box = $("#host-session-list");
    if (!box) return;
    if (!state.sessions.length) {
      box.innerHTML = '<div class="lm-empty"><h3>当前没有远程会话</h3><p>有人连接并同意后会显示在这里，可随时在本机断开。</p></div>';
      return;
    }
    box.innerHTML = state.sessions.map(function (s) {
      return '<div class="lm-recent-item"><div class="lm-device-icon"><svg viewBox="0 0 24 24" fill="none"><rect x="3" y="4" width="18" height="12" rx="2" stroke="currentColor" stroke-width="1.7"/><path d="M8 20h8" stroke="currentColor" stroke-width="1.7"/></svg></div>' +
        '<div><div>' + escapeHTML(s.controller || "控制端") + '</div><div class="lm-device-meta">' +
        escapeHTML(({ direct: "直连", p2p: "P2P", relay: "中继" })[s.path] || s.path || "连接中") + ' · ' +
        Math.round(s.fps || 0) + 'fps · ' + Math.round(s.bitrateKbps || 0) + 'Kbps · ' + (s.width || "?") + '×' + (s.height || "?") +
        '</div></div><div class="when">' + new Date(s.startedAt || 0).toLocaleTimeString() + '</div>' +
        '<button class="lm-btn small danger" data-id="' + s.sessionId + '">断开</button></div>';
    }).join("");
    $$("#host-session-list [data-id]").forEach(function (b) {
      b.addEventListener("click", function () {
        api("/api/sessions?sessionId=" + encodeURIComponent(b.dataset.id), { method: "DELETE" }).then(function () { toast("已断开会话"); }).catch(function () { toast("断开失败", "err"); });
      });
    });
  }

  function fillSettings(info) {
    var cfg = info.config || {};
    $("#host-set-confirm").value = (cfg.device && cfg.device.confirmMode) || "ask";
    setSwitch("host-set-lan", !cfg.device || cfg.device.allowLan !== false);
    setSwitch("host-set-ipv6", !cfg.device || cfg.device.allowIpv6 !== false);
    setSwitch("host-set-clipboard", !cfg.device || cfg.device.allowClipboard !== false);
    setSwitch("host-set-files", !cfg.device || cfg.device.allowFileTransfer !== false);
    $("#host-set-server").value = cfg.serverUrl || "";
    if ($("#host-set-codec")) $("#host-set-codec").value = (cfg.capture && cfg.capture.codec) || "auto";
    $("#host-set-stun").value = ((cfg.ice && cfg.ice.stunServers) || []).join("\n");
  }

  function escapeHTML(s) {
    return String(s || "").replace(/[&<>"']/g, function (c) { return ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]; });
  }

  function decide(requestId, accept) {
    api("/api/host/decide", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ requestId: requestId, accept: accept, reason: accept ? "" : "本机用户拒绝" })
    }).then(function () { toast(accept ? "已同意连接" : "已拒绝连接", accept ? "ok" : ""); }).catch(function (e) { toast("操作失败：" + e.message, "err"); });
  }

  function rotate() {
    api("/api/host/password", { method: "POST" }).then(function (r) {
      $("#host-password").textContent = r.password;
      toast("验证码已更换", "ok");
    }).catch(function (e) { toast("更换失败：" + e.message, "err"); });
  }

  function saveBasic() {
    var info = state.info || {};
    var cfg = info.config || {};
    var patch = {
      capture: Object.assign({}, cfg.capture || {}, { codec: $("#host-set-codec") ? $("#host-set-codec").value : "auto" }),
      confirmMode: $("#host-set-confirm").value,
      allowLan: isSwitch("host-set-lan"),
      allowIpv6: isSwitch("host-set-ipv6"),
      allowClipboard: isSwitch("host-set-clipboard"),
      allowFileTransfer: isSwitch("host-set-files")
    };
    api("/api/host/config", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(patch) })
      .then(function (r) { toast(r.restartRequired ? "已保存，部分设置需重启 Agent 生效" : "已保存", "ok"); refresh(); })
      .catch(function (e) { toast("保存失败：" + e.message, "err"); });
  }

  function saveNetwork() {
    var info = state.info || {};
    var cfg = info.config || {};
    var stun = $("#host-set-stun").value.split("\n").map(function (s) { return s.trim(); }).filter(Boolean);
    var ice = Object.assign({}, cfg.ice || {}, { stunServers: stun });
    api("/api/host/config", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ serverUrl: $("#host-set-server").value.trim(), ice: ice })
    }).then(function (r) { toast(r.restartRequired ? "已保存：服务器地址变更需重启 Agent" : "网络设置已保存", "ok"); refresh(); })
      .catch(function (e) { toast("保存失败：" + e.message, "err"); });
  }

  function refresh() { return api("/api/host/info").then(render).catch(function () {}); }

  function connectWS() {
    var proto = location.protocol === "https:" ? "wss" : "ws";
    var ws = new WebSocket(proto + "://" + location.host + "/host/ws");
    state.ws = ws;
    ws.onmessage = function (ev) {
      var msg; try { msg = JSON.parse(ev.data); } catch (_) { return; }
      if (msg.event === "snapshot") render(msg.data);
      else refresh();
    };
    ws.onclose = function () { setTimeout(connectWS, 1500); };
  }

  function switchView(name) {
    $$(".lm-nav button").forEach(function (b) { b.classList.toggle("active", b.dataset.nav === name); });
    ["home", "sessions", "settings"].forEach(function (v) {
      var el = $("#view-" + v);
      if (el) el.classList.toggle("hidden", v !== name);
    });
  }

  function boot() {
    $$(".lm-nav button").forEach(function (b) { b.addEventListener("click", function () { switchView(b.dataset.nav); }); });
    $$("[data-copy-target]").forEach(function (b) { b.addEventListener("click", function () { copy($("#" + b.dataset.copyTarget) ? $("#" + b.dataset.copyTarget).textContent : ""); }); });
    $("#host-rotate-password").addEventListener("click", rotate);
    $("#host-save-settings").addEventListener("click", saveBasic);
    $("#host-save-network").addEventListener("click", saveNetwork);
    $$(".lm-switch").forEach(function (sw) { sw.addEventListener("click", function () { sw.classList.toggle("on"); }); });
    refresh().then(connectWS);
    setInterval(function () { if (!state.ws || state.ws.readyState > 1) refresh(); }, 5000);
  }

  document.addEventListener("DOMContentLoaded", boot);
})();
