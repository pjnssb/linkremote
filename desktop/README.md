# LinkRemote 桌面外壳（Electron）

开发运行：先构建 `../bin/linkremote-host.exe`（或设置环境变量 `LINKREMOTE_HOST_BIN`），然后在本目录执行 `npm install && npm start`。

桌面外壳启动时会自动拉起被控端 Agent，配置文件位于 Electron userData 目录；本机被控信息来自 `http://127.0.0.1:64400/api/host/info`。

打包：`npm run dist`（打包前把 `linkremote-host.exe` 放入 `../bin/`）。
