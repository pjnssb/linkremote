// LinkRemote 桌面外壳（Electron）：承载 UI + 管理本机被控端 Agent 进程。
const { app, BrowserWindow, Tray, Menu, ipcMain, dialog, shell, nativeTheme, nativeImage } = require("electron");
const path = require("node:path");
const fs = require("node:fs");
const { spawn, spawnSync } = require("node:child_process");
const dgram = require("node:dgram");

let mainWindow = null;
let tray = null;
let agentProcess = null;
let agentConfigPath = "";
let quitting = false;
const isDev = !app.isPackaged;
const startupLaunch = process.argv.includes("--startup");
const gotSingleInstance = app.requestSingleInstanceLock();
if (!gotSingleInstance) app.quit();

function webRoot() {
  if (isDev) return path.join(__dirname, "..", "web");
  return path.join(process.resourcesPath, "web");
}

function hostBinaryPath() {
  if (process.env.LINKREMOTE_HOST_BIN) return process.env.LINKREMOTE_HOST_BIN;
  const exe = process.platform === "win32" ? "linkremote-host.exe" : "linkremote-host";
  const candidates = [
    path.join(process.resourcesPath || "", "bin", exe),
    path.join(__dirname, "..", "bin", exe),
    path.join(__dirname, "bin", exe),
  ];
  for (const c of candidates) {
    try { if (fs.existsSync(c)) return c; } catch (_) {}
  }
  return "";
}

function bundledFFmpegPath() {
  const candidates = [
    path.join(process.resourcesPath || "", "bin", "ffmpeg.exe"),
    path.join(__dirname, "..", "bin", "ffmpeg.exe"),
  ];
  for (const c of candidates) {
    try { if (fs.existsSync(c)) return c; } catch (_) {}
  }
  return "";
}

let hostRestarts = 0;

function ensureHostConfig(bin, env) {
  if (fs.existsSync(agentConfigPath)) return true;
  try {
    const r = spawnSync(bin, ["-gen", "-config", agentConfigPath], { env, encoding: "utf8", timeout: 20000 });
    if (r.status === 0 && fs.existsSync(agentConfigPath)) return true;
    mainWindow?.webContents.send("agent-log", "生成被控端配置失败：" + (r.stderr || r.stdout || r.error || ""));
    return false;
  } catch (e) {
    mainWindow?.webContents.send("agent-log", "生成被控端配置异常：" + String(e));
    return false;
  }
}

function startHostAgent() {
  const bin = hostBinaryPath();
  if (!bin) {
    mainWindow?.webContents.send("agent-log", "未找到被控端 Agent 可执行文件，本机不会被远程控制。请先构建 bin/linkremote-host。");
    return;
  }
  agentConfigPath = path.join(app.getPath("userData"), "host.json");
  const env = Object.assign({}, process.env, { LINKREMOTE_HOST_CONFIG: agentConfigPath });
  if (!ensureHostConfig(bin, env)) {
    mainWindow?.webContents.send("agent-log", "被控端配置缺失，Agent 未启动。");
    return;
  }
  const args = ["-config", agentConfigPath];
  const bundledFFmpeg = bundledFFmpegPath();
  if (bundledFFmpeg) args.push("-ffmpeg", bundledFFmpeg);
  agentProcess = spawn(bin, args, { env, stdio: ["ignore", "pipe", "pipe"] });
  agentProcess.stdout.on("data", (d) => mainWindow?.webContents.send("agent-log", String(d).trim()));
  agentProcess.stderr.on("data", (d) => mainWindow?.webContents.send("agent-log", String(d).trim()));
  agentProcess.on("exit", (code) => {
    mainWindow?.webContents.send("agent-log", "被控端 Agent 退出，code=" + code);
    agentProcess = null;
    if (!quitting && hostRestarts < 5) {
      hostRestarts += 1;
      setTimeout(() => {
        if (!agentProcess && !quitting) startHostAgent();
      }, 3000);
    }
  });
}

function stopHostAgent() {
  if (!agentProcess) return;
  try { agentProcess.kill(); } catch (_) {}
  agentProcess = null;
}

function trayIconPath() {
  const candidates = [
    path.join(process.resourcesPath || "", "tray.png"),
    path.join(__dirname, "tray.png"),
  ];
  for (const c of candidates) {
    try { if (fs.existsSync(c)) return c; } catch (_) {}
  }
  return "";
}

function showMainWindow() {
  if (!mainWindow) { createWindow(); return; }
  if (mainWindow.isMinimized()) mainWindow.restore();
  mainWindow.show();
  mainWindow.focus();
}

function openHostPanelInWindow() {
  if (!mainWindow) createWindow();
  mainWindow.show();
  mainWindow.loadFile(path.join(webRoot(), "host.html"), { query: { mode: "host" } });
}

function buildTrayMenu() {
  const autoLaunch = app.getLoginItemSettings().openAtLogin;
  return Menu.buildFromTemplate([
    { label: "显示主窗口", click: showMainWindow },
    { label: "打开被控面板", click: openHostPanelInWindow },
    { type: "separator" },
    {
      label: "开机自启（后台常驻）",
      type: "checkbox",
      checked: autoLaunch,
      click: (item) => {
        app.setLoginItemSettings({ openAtLogin: item.checked, args: ["--startup"] });
        tray?.setContextMenu(buildTrayMenu());
      },
    },
    { type: "separator" },
    { label: "退出 LinkRemote（停止被控端）", click: () => { quitting = true; app.quit(); } },
  ]);
}

function createTray() {
  const icon = trayIconPath();
  try {
    tray = new Tray(icon ? nativeImage.createFromPath(icon) : nativeImage.createEmpty());
  } catch (e) {
    console.error("tray create failed", e);
    return;
  }
  tray.setToolTip("LinkRemote · 互连远程（后台运行中）");
  tray.setContextMenu(buildTrayMenu());
  tray.on("double-click", showMainWindow);
}
function createWindow() {
  nativeTheme.themeSource = "dark";
  mainWindow = new BrowserWindow({
    width: 1320, height: 860, minWidth: 980, minHeight: 640,
    title: "互连远程 · LinkRemote",
    backgroundColor: "#060a12",
    autoHideMenuBar: true,
    webPreferences: {
      preload: path.join(__dirname, "preload.js"),
      contextIsolation: true,
      sandbox: true,
      nodeIntegration: false,
    },
  });
  const indexPath = path.join(webRoot(), "index.html");
  if (!fs.existsSync(indexPath)) {
    dialog.showErrorBox("缺少 UI 资源", "找不到 web/index.html，请检查安装包或开发目录。");
    return;
  }
  mainWindow.loadFile(indexPath, { query: { mode: "desktop" } });
  if (isDev && process.env.LINKREMOTE_DEVTOOLS === "1") mainWindow.webContents.openDevTools({ mode: "detach" });
  mainWindow.on("close", (e) => {
    if (quitting) return;
    e.preventDefault();
    mainWindow.hide();
  });
  mainWindow.on("closed", () => { mainWindow = null; });
  mainWindow.webContents.setWindowOpenHandler(({ url }) => { shell.openExternal(url); return { action: "deny" }; });
}

if (gotSingleInstance) {
  app.on("second-instance", () => showMainWindow());
  app.whenReady().then(() => {
    app.setAppUserModelId("io.linkremote.desktop");
    startHostAgent();
    createWindow();
    createTray();
    if (startupLaunch) mainWindow.hide();
    app.on("activate", () => showMainWindow());
  });

  // 关闭窗口不退出：隐藏到托盘，被控端继续后台运行。
  app.on("window-all-closed", () => {});
  app.on("before-quit", () => { quitting = true; stopHostAgent(); });
}

ipcMain.handle("linkremote:open-host", () => {
  if (!mainWindow) return;
  mainWindow.loadFile(path.join(webRoot(), "host.html"), { query: { mode: "host" } });
});
ipcMain.handle("linkremote:open-controller", () => {
  if (!mainWindow) return;
  mainWindow.loadFile(path.join(webRoot(), "index.html"), { query: { mode: "desktop" } });
});
ipcMain.handle("linkremote:get-version", () => ({ app: app.getVersion(), electron: process.versions.electron }));
ipcMain.handle("linkremote:set-auto-launch", (_e, enabled) => {
  app.setLoginItemSettings({ openAtLogin: !!enabled, args: ["--startup"] });
  if (tray) tray.setContextMenu(buildTrayMenu());
  return app.getLoginItemSettings().openAtLogin;
});
ipcMain.handle("linkremote:get-auto-launch", () => app.getLoginItemSettings().openAtLogin);
ipcMain.handle("linkremote:open-external", (_e, url) => shell.openExternal(url));
ipcMain.handle("linkremote:discover-lan", async () => {
  return await new Promise((resolve) => {
    const found = [];
    let finished = false;
    const sock = dgram.createSocket({ type: "udp4", reuseAddr: true });
    const finish = () => {
      if (finished) return;
      finished = true;
      try { sock.close(); } catch (_) {}
      resolve({ ok: true, devices: found });
    };
    const timer = setTimeout(finish, 6000);
    sock.on("error", () => { clearTimeout(timer); finish(); });
    sock.on("message", (buf, rinfo) => {
      try {
        const data = JSON.parse(buf.toString());
        if (data.svc !== "linkremote") return;
        const host = rinfo.address;
        const port = data.httpPort || 64410;
        const address = host.includes(":")
          ? "http://[" + host + "]:" + port + "/"
          : "http://" + host + ":" + port + "/";
        if (found.some((d) => d.deviceId && d.deviceId === data.deviceId)) return;
        found.push({ name: data.name || "LinkRemote", deviceId: data.deviceId || "", address });
      } catch (_) {}
    });
    try {
      sock.bind(64402, () => {
        try {
          sock.setBroadcast(true);
          const payload = Buffer.from("LINKREMOTE?");
          [0, 900, 1800].forEach((delay) => setTimeout(() => {
            try { sock.send(payload, 64401, "255.255.255.255"); } catch (_) {}
          }, delay));
        } catch (_) {}
      });
    } catch (_) {
      clearTimeout(timer);
      finish();
    }
  });
});
ipcMain.handle("linkremote:check-update", async () => {
  try {
    const res = await fetch("https://api.github.com/repos/pjnssb/linkremote/releases/latest", {
      headers: { "User-Agent": "LinkRemote-Desktop", "Accept": "application/vnd.github+json" },
    });
    if (!res.ok) return { ok: false, error: "GitHub HTTP " + res.status };
    const data = await res.json();
    return {
      ok: true,
      latest: String(data.tag_name || "").replace(/^v/, ""),
      name: data.name || "",
      url: data.html_url || "",
      notes: data.body || "",
      publishedAt: data.published_at || "",
    };
  } catch (e) {
    return { ok: false, error: String(e) };
  }
});
ipcMain.handle("linkremote:host-api", async (_e, req) => {
  const path = (req && req.path) || "/api/host/info";
  const method = (req && req.method) || "GET";
  const body = req && req.body ? JSON.stringify(req.body) : undefined;
  try {
    const res = await fetch("http://127.0.0.1:64400" + path, {
      method,
      headers: { "Content-Type": "application/json" },
      body,
    });
    const json = await res.json().catch(() => null);
    return { status: res.status, json };
  } catch (e) {
    return { status: 0, error: String(e) };
  }
});
