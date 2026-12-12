// Electron 预加载脚本：只暴露必要的桌面能力，保持 contextIsolation。
const { contextBridge, ipcRenderer } = require("electron");

contextBridge.exposeInMainWorld("linkremoteDesktop", {
  isDesktop: true,
  platform: process.platform,
  openHostPanel: () => ipcRenderer.invoke("linkremote:open-host"),
  openController: () => ipcRenderer.invoke("linkremote:open-controller"),
  getVersion: () => ipcRenderer.invoke("linkremote:get-version"),
  setAutoLaunch: (enabled) => ipcRenderer.invoke("linkremote:set-auto-launch", enabled),
  getAutoLaunch: () => ipcRenderer.invoke("linkremote:get-auto-launch"),
  openExternal: (url) => ipcRenderer.invoke("linkremote:open-external", url),
  checkUpdate: () => ipcRenderer.invoke("linkremote:check-update"),
  discoverLan: () => ipcRenderer.invoke("linkremote:discover-lan"),
  hostApi: (path, method, body) => ipcRenderer.invoke("linkremote:host-api", { path, method, body }),
  onAgentLog: (cb) => ipcRenderer.on("agent-log", (_e, text) => cb(text)),
});
