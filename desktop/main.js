// LinkRemote 桌面外壳（Electron）：承载 UI + 管理本机被控端 Agent 进程。
const { app, BrowserWindow, ipcMain, dialog, shell, nativeTheme } = require("electron");
const path = require("node:path");
const fs = require("node:fs");
const { spawn } = require("node:child_process");

let mainWindow = null;
let agentProcess = null;
let agentConfigPath = "";
const isDev = !app.isPackaged;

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

function startHostAgent() {
  const bin = hostBinaryPath();
  if (!bin) {
    mainWindow?.webContents.send("agent-log", "未找到被控端 Agent 可执行文件，本机不会被远程控制。请先构建 bin/linkremote-host。");
    return;
  }
  agentConfigPath = path.join(app.getPath("userData"), "host.json");
  const env = Object.assign({}, process.env, { LINKREMOTE_HOST_CONFIG: agentConfigPath });
  const args = ["-config", agentConfigPath];
  const bundledFFmpeg = bundledFFmpegPath();
  if (bundledFFmpeg) args.push("-ffmpeg", bundledFFmpeg);
  agentProcess = spawn(bin, args, { env, stdio: ["ignore", "pipe", "pipe"] });
  agentProcess.stdout.on("data", (d) => mainWindow?.webContents.send("agent-log", String(d).trim()));
  agentProcess.stderr.on("data", (d) => mainWindow?.webContents.send("agent-log", String(d).trim()));
  agentProcess.on("exit", (code) => { mainWindow?.webContents.send("agent-log", "被控端 Agent 退出，code=" + code); agentProcess = null; });
}

function stopHostAgent() {
  if (!agentProcess) return;
  try { agentProcess.kill(); } catch (_) {}
  agentProcess = null;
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
  mainWindow.on("closed", () => { mainWindow = null; });
  mainWindow.webContents.setWindowOpenHandler(({ url }) => { shell.openExternal(url); return { action: "deny" }; });
}

app.whenReady().then(() => {
  startHostAgent();
  createWindow();
  app.on("activate", () => { if (!mainWindow) createWindow(); });
});

app.on("window-all-closed", () => { stopHostAgent(); app.quit(); });
app.on("before-quit", stopHostAgent);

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
  app.setLoginItemSettings({ openAtLogin: !!enabled, args: [] });
  return app.getLoginItemSettings().openAtLogin;
});
ipcMain.handle("linkremote:get-auto-launch", () => app.getLoginItemSettings().openAtLogin);
ipcMain.handle("linkremote:open-external", (_e, url) => shell.openExternal(url));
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
