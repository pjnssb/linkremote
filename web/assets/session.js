/* LinkRemote 控制端 WebRTC 会话实现。
 * 仅使用浏览器原生 WebRTC（H.264 硬解 + SCTP DataChannel），不依赖任何第三方库。
 */
(function () {
  "use strict";

  const VERSION = 1;
  const enc = new TextEncoder();
  const dec = new TextDecoder();

  function nowMs() { return Date.now(); }
  function clamp(v, a, b) { return v < a ? a : (v > b ? b : v); }
  function randomId() { return Math.random().toString(36).slice(2, 10) + nowMs().toString(36); }

  /* ---------------- 信令客户端 ---------------- */
  class SignalingClient {
    constructor(url) {
      this.url = url;
      this.ws = null;
      this.handlers = new Map();
      this.connected = false;
      this.queue = [];
      this.closed = false;
    }
    on(type, fn) {
      if (!this.handlers.has(type)) this.handlers.set(type, []);
      this.handlers.get(type).push(fn);
      return this;
    }
    off(type, fn) {
      const list = this.handlers.get(type);
      if (!list) return;
      const i = list.indexOf(fn);
      if (i >= 0) list.splice(i, 1);
    }
    emit(type, data) {
      const list = this.handlers.get(type) || [];
      for (const fn of list) {
        try { fn(data); } catch (e) { console.warn("[linkremote] handler", type, e); }
      }
    }
    connect() {
      return new Promise((resolve, reject) => {
        let ws;
        try { ws = new WebSocket(this.url); } catch (e) { reject(e); return; }
        this.ws = ws;
        const timer = setTimeout(() => { reject(new Error("信令连接超时")); try { ws.close(); } catch (_) {} }, 12000);
        ws.onopen = () => { clearTimeout(timer); this.connected = true; resolve(); for (const raw of this.queue) ws.send(raw); this.queue = []; };
        ws.onerror = () => { clearTimeout(timer); if (!this.connected) reject(new Error("无法连接信令服务器")); };
        ws.onclose = () => {
          this.connected = false;
          this.emit("closed", {});
          if (!this.closed) this.emit("disconnected", {});
        };
        ws.onmessage = (ev) => {
          let env;
          try { env = JSON.parse(ev.data); } catch (_) { return; }
          if (!env || !env.type) return;
          this.emit(env.type, env.data || {});
        };
      });
    }
    send(type, data) {
      const raw = JSON.stringify({ v: VERSION, type, data: data || {}, ts: nowMs() });
      if (this.connected && this.ws && this.ws.readyState === 1) this.ws.send(raw);
      else this.queue.push(raw);
    }
    close() {
      this.closed = true;
      try { if (this.ws) this.ws.close(); } catch (_) {}
    }
  }

  /* ---------------- 会话 ---------------- */
  class RemoteSession {
    constructor() {
      this.pc = null;
      this.sig = null;
      this.sessionId = null;
      this.mode = null;
      this.monitors = [];
      this.selectedMonitor = 0;
      this.settings = { profile: "balanced", fps: 60, bitrateKbps: 3500, scalePercent: 100, audio: false, adaptive: true };
      this.ctrl = null;
      this.inputDC = null;
      this.fileDC = null;
      this.fileSinks = new Map();
      this.remoteDescSet = false;
      this.pendingRemoteCandidates = [];
      this.pendingSignals = [];
      this.localCandidatesSent = 0;
      this.statsTimer = null;
      this.latencyTimer = null;
      this.lastStats = {};
      this.lastHostStats = {};
      this.hostInfo = null;
      this.onStatus = null;
      this.onEnded = null;
      this.onPath = null;
      this.startedAt = 0;
      this.keyboardBound = false;
      this.mouseRafPending = false;
      this.lastMouse = null;
      this.toastTimer = null;
      this.active = false;
      this._bindGlobalKeys = this._bindGlobalKeys.bind(this);
    }

    /* ---- 直连模式：完全不用服务器，直接连被控端 64410 端口 ---- */
    async connectDirect(opts) {
      this.mode = "direct";
      this.setStatus("signaling", "连接被控端直连服务…");
      const url = opts.url.replace(/^http(s?):\/\//, (m, s) => s ? "wss://" : "ws://").replace(/\/?$/, "/direct/ws");
      this.sig = new SignalingClient(url);
      this.sig.on("direct.auth.result", (res) => this._onDirectAuth(res));
      this.sig.on("signal", (sig) => this.handleSignal(sig));
      await this.sig.connect();
      this.sig.send("direct.auth", {
        password: opts.password,
        clientName: opts.clientName || "浏览器控制端",
        platform: "web",
        requestId: randomId(),
        mode: "control",
        codecs: Array.isArray(opts.codecs) ? opts.codecs : ["h264"],
      });
      // 等待 direct.auth.result（由 _onDirectAuth 继续）
      this.setStatus("auth", "验证身份中…");
    }

    _onDirectAuth(res) {
      if (!res.ok) {
        this.setStatus("error", res.reason || "验证失败");
        this.finish("auth failed");
        return;
      }
      this.sessionId = res.sessionId;
      this.hostInfo = res.host;
      this.iceServers = res.iceServers || [];
      this.setStatus("webrtc", "建立 WebRTC 会话…");
      this.setupPeer(this.iceServers).catch((e) => this.setStatus("error", "WebRTC 初始化失败：" + e.message));
    }

    /* ---- 服务器模式：app.js 完成 join 后把已连接的 signaling 交给会话 ---- */
    attachServerSession(sig, result) {
      this.mode = "server";
      this.sig = sig;
      this.sessionId = result.sessionId;
      this.hostInfo = result.host;
      this.iceServers = result.iceServers || [];
      sig.on("signal", (s) => this.handleSignal(s));
      sig.on("session.ended", (d) => this.finish((d && d.reason) || "会话已结束"));
      this.setStatus("webrtc", "设置远程会话…");
      return this.setupPeer(this.iceServers);
    }

    async setupPeer(iceServers) {
      const cfg = {
        iceServers: (iceServers || []).map((s) => ({
          urls: s.urls, username: s.username || undefined, credential: s.credential || undefined,
        })),
        // 优先 P2P；TURN 只在直连失败时被 ICE 使用。
        iceTransportPolicy: "all",
        bundlePolicy: "max-bundle",
      };
      const pc = new RTCPeerConnection(cfg);
      this.pc = pc;
      pc.ontrack = (ev) => {
        const stream = ev.streams && ev.streams[0];
        const video = document.getElementById("remote-video");
        if (stream) video.srcObject = stream;
        // 低延迟：尽量减小播放缓冲（Chromium 支持 jitterBufferTarget）。
        try {
          if (ev.receiver && "jitterBufferTarget" in ev.receiver) ev.receiver.jitterBufferTarget = 0;
          if (ev.receiver && "playoutDelayHint" in ev.receiver) ev.receiver.playoutDelayHint = 0;
        } catch (_) {}
        video.play().catch(() => {});
      };
      pc.onicecandidate = (ev) => {
        if (!ev.candidate) return;
        this.sendSignal({ kind: "candidate", candidate: ev.candidate.toJSON() });
      };
      pc.oniceconnectionstatechange = () => {
        const st = pc.iceConnectionState;
        if (st === "connected" || st === "completed") this.onTransportReady();
        if (st === "failed") this.setStatus("error", "P2P / 中继连接失败（可能需要对端配置 TURN 中继）");
      };
      pc.onconnectionstatechange = () => {
        if (pc.connectionState === "failed") this.setStatus("error", "WebRTC 连接失败");
        if (pc.connectionState === "connected") this.onTransportReady();
      };
      pc.ondatachannel = (ev) => this.bindDataChannel(ev.channel);
      this.setStatus("negotiation", "等待被控端画面…");
      const queued = this.pendingSignals;
      this.pendingSignals = [];
      for (const s of queued) this.handleSignal(s);
    }

    bindDataChannel(ch) {
      if (ch.label === "ctrl") {
        this.ctrl = ch;
        ch.onopen = () => this.sendCtrl("hello", {});
        ch.onmessage = (ev) => this.onCtrlMessage(ev.data);
      } else if (ch.label === "input") {
        this.inputDC = ch;
      } else if (ch.label === "file") {
        this.fileDC = ch;
        ch.onmessage = (ev) => this.onFileFrame(ev.data);
      }
    }

    sendSignal(obj) {
      if (!this.sig || !this.sessionId) return;
      this.sig.send("signal", Object.assign({ sessionId: this.sessionId }, obj));
    }

    async handleSignal(sig) {
      if (!sig || !sig.sessionId || sig.sessionId !== this.sessionId) return;
      if (!this.pc) { this.pendingSignals.push(sig); return; }
      if (sig.kind === "restart") {
        await this.restartPeer();
        return;
      }
      if (sig.kind === "offer") {
        try {
          await this.pc.setRemoteDescription({ type: "offer", sdp: sig.sdp });
          this.remoteDescSet = true;
          for (const c of this.pendingRemoteCandidates) {
            try { await this.pc.addIceCandidate(c); } catch (_) {}
          }
          this.pendingRemoteCandidates = [];
          const answer = await this.pc.createAnswer();
          await this.pc.setLocalDescription(answer);
          this.sendSignal({ kind: "answer", sdp: answer.sdp });
        } catch (e) {
          if (!this.codecFallbackRequested) {
            this.codecFallbackRequested = true;
            this.setStatus("negotiation", "H.265 协商失败，正在回退 H.264…");
            this.sendSignal({ kind: "restart", reason: "codec_unsupported" });
            this.restartPeer();
          } else {
            this.setStatus("error", "处理被控端 Offer 失败：" + e.message);
          }
        }
      } else if (sig.kind === "candidate" && sig.candidate) {
        if (this.remoteDescSet) {
          try { await this.pc.addIceCandidate(sig.candidate); } catch (_) {}
        } else {
          this.pendingRemoteCandidates.push(sig.candidate);
        }
      } else if (sig.kind === "bye") {
        this.finish("被控端已断开");
      }
    }

    // 被控端从 H.265 回退到 H.264 时会先发 restart，控制端需要重建 PeerConnection。
    async restartPeer() {
      this.setStatus("negotiation", "编码回退，重新协商…");
      if (this.pc) {
        try { this.pc.close(); } catch (_) {}
        this.pc = null;
      }
      this.remoteDescSet = false;
      this.pendingRemoteCandidates = [];
      this.pendingSignals = [];
      this.transportReadyDone = false;
      this.ctrl = null;
      this.inputDC = null;
      this.fileDC = null;
      await this.setupPeer(this.iceServers || []);
    }

    onTransportReady() {
      if (this.transportReadyDone) return;
      this.transportReadyDone = true;
      this.setStatus("connected", "连接成功");
      this.startStats();
      this.bindInput();
      this.bindGlobalKeys();
      setTimeout(() => this.afterConnected(), 600);
    }

    afterConnected() {
      this.sendCtrl("hello", {});
      this.sendCtrl("settings", this.settingsPayload());
      this.sendCtrl("clipboard.req", {});
      this.setStatus("ready", "已连接");
    }

    /* ---------------- 状态 / 结束 ---------------- */
    setStatus(stage, text) {
      this.stage = stage;
      if (typeof this.onStatus === "function") this.onStatus(stage, text || "");
    }

    finish(reason) {
      if (!this.active && this.stage === "ended") return;
      this.active = false;
      this.stage = "ended";
      this.stopStats();
      if (this.pc) { try { this.pc.close(); } catch (_) {} this.pc = null; }
      if (this.sig) { try { this.sig.close(); } catch (_) {} this.sig = null; }
      this.unbindGlobalKeys();
      this.unbindInput();
      if (typeof this.onEnded === "function") this.onEnded(reason || "");
    }

    leave() {
      try { this.sendSignal({ kind: "bye", reason: "controller closed" }); } catch (_) {}
      this.finish("你已断开连接");
    }

    /* ---------------- 输入 ---------------- */
    videoRect() {
      const video = document.getElementById("remote-video");
      if (!video || !video.videoWidth) return null;
      const r = video.getBoundingClientRect();
      const scale = Math.min(r.width / video.videoWidth, r.height / video.videoHeight);
      const dw = video.videoWidth * scale;
      const dh = video.videoHeight * scale;
      return { left: r.left + (r.width - dw) / 2, top: r.top + (r.height - dh) / 2, width: dw, height: dh };
    }

    normPoint(ev) {
      const rect = this.videoRect();
      if (!rect) return { x: 0.5, y: 0.5 };
      return {
        x: clamp((ev.clientX - rect.left) / rect.width, 0, 1),
        y: clamp((ev.clientY - rect.top) / rect.height, 0, 1),
      };
    }

    bindInput() {
      if (this._inputBound) return;
      this._inputBound = true;
      const root = document.getElementById("session-root");
      const video = document.getElementById("remote-video");
      const onMove = (ev) => {
        if (!this.inputDC || this.inputDC.readyState !== "open") return;
        this.lastMouse = this.normPoint(ev);
        if (this.mouseRafPending) return;
        this.mouseRafPending = true;
        requestAnimationFrame(() => {
          this.mouseRafPending = false;
          if (this.lastMouse) this.sendInput({ t: "m", x: this.lastMouse.x, y: this.lastMouse.y });
        });
      };
      const onDown = (ev) => {
        ev.preventDefault();
        const btn = ev.button === 0 ? 0 : ev.button === 1 ? 1 : ev.button === 2 ? 2 : 2;
        this.sendCtrl("b", { b: btn, d: true });
        video.focus();
      };
      const onUp = (ev) => {
        const btn = ev.button === 0 ? 0 : ev.button === 1 ? 1 : 2;
        this.sendCtrl("b", { b: btn, d: false });
      };
      const onWheel = (ev) => {
        ev.preventDefault();
        this.sendInput({ t: "w", x2: ev.deltaX || 0, y2: ev.deltaY || 0 });
      };
      const onContext = (ev) => ev.preventDefault();
      video.addEventListener("mousemove", onMove);
      video.addEventListener("mousedown", onDown);
      video.addEventListener("mouseup", onUp);
      video.addEventListener("wheel", onWheel, { passive: false });
      video.addEventListener("contextmenu", onContext);
      root.addEventListener("mouseleave", () => { this.lastMouse = null; });
      this._inputHandlers = { onMove, onDown, onUp, onWheel, onContext };
    }

    unbindInput() {
      if (!this._inputBound) return;
      const video = document.getElementById("remote-video");
      const h = this._inputHandlers || {};
      video.removeEventListener("mousemove", h.onMove);
      video.removeEventListener("mousedown", h.onDown);
      video.removeEventListener("mouseup", h.onUp);
      video.removeEventListener("wheel", h.onWheel);
      video.removeEventListener("contextmenu", h.onContext);
      this._inputBound = false;
    }

    sendInput(obj) {
      if (this.inputDC && this.inputDC.readyState === "open") {
        try { this.inputDC.send(JSON.stringify(obj)); } catch (_) {}
      }
    }

    sendCtrl(type, data) {
      if (this.ctrl && this.ctrl.readyState === "open") {
        try { this.ctrl.send(JSON.stringify({ t: type, d: data || {} })); return true; } catch (_) {}
      }
      return false;
    }

    bindGlobalKeys() {
      if (this.keyboardBound) return;
      this.keyboardBound = true;
      this._keydown = (ev) => {
        if (this.stage !== "connected" && this.stage !== "ready") return;
        const target = ev.target;
        if (target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA")) return;
        if (ev.key === "F11") return; // 浏览器全屏快捷键
        ev.preventDefault();
        if (ev.ctrlKey && ev.altKey && (ev.key === "Delete" || ev.key === "Backspace")) {
          this.sendCtrl("k", { c: "ControlLeft", d: true });
          this.sendCtrl("k", { c: "AltLeft", d: true });
          this.sendCtrl("k", { c: "Delete", d: true });
          this.sendCtrl("k", { c: "Delete", d: false });
          this.sendCtrl("k", { c: "AltLeft", d: false });
          this.sendCtrl("k", { c: "ControlLeft", d: false });
          return;
        }
        this.sendCtrl("k", { c: ev.code, d: true });
      };
      this._keyup = (ev) => {
        const target = ev.target;
        if (target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA")) return;
        ev.preventDefault();
        this.sendCtrl("k", { c: ev.code, d: false });
      };
      this._composition = (ev) => {
        if (ev.data) this.sendCtrl("t", { v: ev.data });
      };
      document.addEventListener("keydown", this._keydown);
      document.addEventListener("keyup", this._keyup);
      document.addEventListener("compositionend", this._composition);
    }

    unbindGlobalKeys() {
      if (!this.keyboardBound) return;
      document.removeEventListener("keydown", this._keydown);
      document.removeEventListener("keyup", this._keyup);
      document.removeEventListener("compositionend", this._composition);
      this.keyboardBound = false;
    }

    /* ---------------- 控制消息 ---------------- */
    onCtrlMessage(raw) {
      let msg;
      try { msg = JSON.parse(raw); } catch (_) { return; }
      const type = msg.t, d = msg.d || {};
      switch (type) {
        case "hello":
          this.hostInfo = d;
          this.monitors = d.monitors || [];
          if (d.codec) this.setEncoder((d.encoder || "") + (d.encoder ? " · " : "") + String(d.codec).toUpperCase());
          this.emitHost("hello", d);
          break;
        case "stats":
          this.lastHostStats = d;
          if (d.encoder) this.setEncoder(d.encoder);
          if (d.path && this.onPath) this.onPath(d.path);
          break;
        case "settings.ack":
          this.settings.fps = d.fps || this.settings.fps;
          this.settings.bitrateKbps = d.bitrateKbps || this.settings.bitrateKbps;
          if (d.encoder) this.setEncoder(d.encoder);
          break;
        case "clipboard":
          this.onRemoteClipboard(d.text || "");
          break;
        case "notify":
          this.toast(d.message || "被控端提示");
          break;
        case "monitors":
          this.monitors = Array.isArray(d) ? d : (d.monitors || []);
          break;
        case "latency.pong":
          if (d.ts) this.lastAppRtt = nowMs() - d.ts;
          break;
        case "file.offer":
        case "file.accept":
        case "file.reject":
        case "file.progress":
        case "file.done":
          this.onFileMeta(type, d);
          break;
        case "session.end":
          this.finish("被控端已结束会话");
          break;
        default:
          break;
      }
    }

    emitHost(type, data) { if (typeof this.onHostMessage === "function") this.onHostMessage(type, data); }

    setEncoder(name) {
      const el = document.getElementById("stat-encoder");
      if (el) el.textContent = name || "--";
      const p = document.getElementById("panel-encoder");
      if (p) p.textContent = name || "--";
    }

    /* ---------------- 设置下发 ---------------- */
    settingsPayload(extra) {
      const base = {
        profile: this.settings.profile,
        fps: this.settings.fps,
        bitrateKbps: this.settings.bitrateKbps,
        scalePercent: this.settings.scalePercent,
        monitorIndex: this.selectedMonitor,
        preferHardware: true,
        audio: !!this.settings.audio,
        cursor: true,
        adaptive: this.settings.adaptive !== false,
      };
      return Object.assign(base, extra || {});
    }

    updateSettings(patch) {
      Object.assign(this.settings, patch || {});
      this.sendCtrl("settings", this.settingsPayload());
    }

    selectMonitor(index) {
      this.selectedMonitor = index;
      this.sendCtrl("monitor.select", { index });
      this.sendCtrl("settings", this.settingsPayload());
    }

    /* ---------------- 统计 ---------------- */
    startStats() {
      this.stopStats();
      this.startedAt = nowMs();
      this.statsTimer = setInterval(() => this.collectStats(), 1000);
      this.latencyTimer = setInterval(() => {
        this.sendCtrl("latency.probe", { ts: nowMs() });
      }, 2000);
    }
    stopStats() {
      if (this.statsTimer) clearInterval(this.statsTimer);
      if (this.latencyTimer) clearInterval(this.latencyTimer);
      this.statsTimer = this.latencyTimer = null;
    }

    async collectStats() {
      if (!this.pc) return;
      let inbound = null, pair = null, jitter = 0, lossPct = 0, bytes = 0, fps = 0, w = 0, h = 0;
      try {
        const stats = await this.pc.getStats();
        stats.forEach((s) => {
          if (s.type === "inbound-rtp" && (s.kind === "video" || s.mediaType === "video")) {
            inbound = s;
            jitter = s.jitter || 0;
            bytes = s.bytesReceived || 0;
            fps = s.framesPerSecond || 0;
            w = s.frameWidth || 0; h = s.frameHeight || 0;
            const lost = s.packetsLost || 0, recv = s.packetsReceived || 0;
            if (lost + recv > 0) lossPct = (lost / (lost + recv)) * 100;
          } else if (s.type === "candidate-pair" && (s.nominated || s.selected)) {
            pair = s;
          }
        });
      } catch (_) {}
      const rtt = (pair && pair.currentRoundTripTime) ? pair.currentRoundTripTime * 1000 : 0;
      const prev = this.lastStats;
      const kbps = prev.bytes && nowMs() > prev.at ? ((bytes - prev.bytes) * 8) / ((nowMs() - prev.at) / 1000) / 1000 : 0;
      const appRtt = this.lastAppRtt || rtt;
      this.lastStats = { bytes, at: nowMs() };

      const ui = {
        rtt: Math.round(appRtt || rtt || 0),
        fps: Math.round(fps || 0),
        bitrate: Math.round(kbps || 0),
        loss: lossPct.toFixed(1),
        width: w, height: h,
      };
      this.updateStatsUI(ui);
      const feedback = {
        rttMs: rtt, jitterMs: jitter * 1000, lossPct: lossPct,
        fps: fps, recvKbps: kbps, droppedFrames: (inbound && inbound.framesDropped) || 0,
        width: w, height: h, path: this.currentPath || "",
      };
      this.sendCtrl("client.stats", feedback);
    }

    updateStatsUI(s) {
      const set = (id, v) => { const el = document.getElementById(id); if (el) el.textContent = v; };
      set("stat-rtt", s.rtt || "--");
      set("stat-fps", s.fps || "--");
      set("stat-bitrate", s.bitrate || "--");
      set("stat-loss", s.loss ?? "--");
      set("panel-rtt", s.rtt + " ms");
      set("panel-fps", s.fps + " fps");
      set("panel-bitrate", s.bitrate + " Kbps");
      set("panel-loss", s.loss + " %");
      set("panel-size", (s.width || "?") + "×" + (s.height || "?"));
      set("panel-jitter", (this.lastStats.jitter || 0) + " ms");
    }

    /* ---------------- 剪贴板 ---------------- */
    async sendLocalClipboard() {
      try {
        const text = await navigator.clipboard.readText();
        if (!text) return this.toast("本机剪贴板为空");
        this.sendCtrl("clipboard", { text });
        this.toast("已发送剪贴板文本（" + text.length + " 字符）");
      } catch (e) {
        this.toast("浏览器未授权读取剪贴板，请用 Ctrl+V 在远程窗口内粘贴", true);
      }
    }
    requestRemoteClipboard() { this.sendCtrl("clipboard.req", {}); }
    async onRemoteClipboard(text) {
      this.lastRemoteClipboard = text;
      try { await navigator.clipboard.writeText(text); this.toast("已同步被控端剪贴板到本机"); }
      catch (_) { this.toast("远程剪贴板：" + (text || "").slice(0, 60)); }
    }

    /* ---------------- 文件 ---------------- */
    onFileMeta(type, d) {
      if (type === "file.accept") {
        const sink = this.fileSinks.get(d.id);
        if (sink) sink.accepted = true;
      } else if (type === "file.reject") {
        const sink = this.fileSinks.get(d.id);
        if (sink) sink.reject(d.reason || "被控端拒绝");
      } else if (type === "file.progress") {
        const sink = this.fileSinks.get(d.id);
        if (sink && sink.onProgress) sink.onProgress(d.received, d.total);
      } else if (type === "file.done") {
        const sink = this.fileSinks.get(d.id);
        if (sink) sink.done(d);
        this.fileSinks.delete(d.id);
      } else if (type === "file.offer") {
        this.toast("被控端请求发送文件（当前版本请让被控端在文件传输面板中选择）");
      }
    }

    sendFiles(fileList, onProgress) {
      const files = Array.from(fileList || []);
      for (const file of files) this.sendOneFile(file, onProgress);
    }

    sendOneFile(file, onProgress) {
      if (!this.ctrl || !this.fileDC) return this.toast("文件通道尚未就绪", true);
      if (file.size > 16 * 1024 * 1024 * 1024) return this.toast("文件超过 16GiB 限制", true);
      const id = randomId();
      const sink = { accepted: false, rejected: false, reason: "", onProgress, file };
      this.fileSinks.set(id, sink);
      this.sendCtrl("file.offer", {
        id, name: file.name, size: file.size, dir: "up", mimeType: file.type || "application/octet-stream",
      });
      this.toast("等待被控端接受：" + file.name);
      const wait = (ms) => new Promise((r) => setTimeout(r, ms));
      (async () => {
        const start = nowMs();
        while (!sink.accepted) {
          if (sink.rejected) { this.toast("传输被拒绝：" + sink.reason, true); return; }
          if (nowMs() - start > 8000) { this.toast("等待被控端接受超时", true); return; }
          await wait(120);
        }
        this.sendCtrl("file.begin", { id, chunkSize: 64 * 1024 });
        const CHUNK = 64 * 1024;
        let offset = 0, seq = 0;
        const total = file.size;
        while (offset < total) {
          while (this.fileDC.bufferedAmount > 1024 * 1024) await wait(15);
          const blob = file.slice(offset, Math.min(offset + CHUNK, total));
          const buf = await blob.arrayBuffer();
          const frame = new Uint8Array(buf.byteLength + 4);
          frame[0] = seq & 0xff; frame[1] = (seq >> 8) & 0xff; frame[2] = (seq >> 16) & 0xff; frame[3] = (seq >> 24) & 0xff;
          new Uint8Array(frame.buffer, 4).set(new Uint8Array(buf));
          try { this.fileDC.send(frame.buffer); } catch (e) { this.toast("发送失败：" + e.message, true); return; }
          offset += buf.byteLength;
          seq++;
          if (onProgress) onProgress(offset, total, file.name);
        }
        this.sendCtrl("file.end", { id });
        this.toast("已发送：" + file.name);
      })().catch((e) => this.toast("文件发送失败：" + e.message, true));
    }

    onFileFrame(data) {
      // 当前版本只实现 控制端 -> 被控端，被控端 -> 控制端的下载在文件面板中完成。
      void data;
    }

    /* ---------------- 提示 ---------------- */
    toast(text, isErr) {
      const el = document.getElementById("session-toast");
      if (!el) return;
      el.textContent = text;
      el.classList.add("show");
      clearTimeout(this.toastTimer);
      this.toastTimer = setTimeout(() => el.classList.remove("show"), 2600);
      if (isErr) console.warn("[linkremote]", text);
    }
  }

  window.LinkRemoteSignaling = SignalingClient;
  window.LinkRemoteSession = RemoteSession;
})();
