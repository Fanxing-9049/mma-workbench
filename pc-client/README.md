# MMA 媒体库 PC 客户端（Electron）

类似 Emby Theater 的桌面壳：启动后直接进入 MMA 服务端的网页界面，带原生窗口、全屏、快捷键、菜单、记住窗口大小和服务器地址。

## 目录

```
pc-client/
├── package.json    # 依赖与 electron-builder 打包配置
├── main.js         # 主进程：窗口/菜单/服务器地址/探测/设置持久化
├── preload.js      # 预加载：安全暴露 IPC 给设置页
├── setup.html      # 首次启动的连接服务器页面
└── icon.png        # 应用图标
```

## 运行

```bash
cd pc-client
npm install
npm start
```

首次启动会显示「连接 MMA 媒体库」页面：输入 `http://NAS的IP:9212`，点「测试连接」（会显示服务端版本/媒体库数量/是否首次配置），再点「连接并进入」。

服务器地址和窗口状态保存在 Electron 的 `userData/settings.json`（Windows：`%APPDATA%\mma-desktop\settings.json`）。

## 打包

```bash
npm run dist:win     # Windows：NSIS 安装包 + 便携 exe（需在 Windows 上执行）
npm run dist:linux   # Linux：AppImage
npm run dist:mac     # macOS：dmg
```

产物在 `pc-client/dist/`。
`dist:win` 在 Windows 上执行最稳（需要 wine 的情况只出现在 Linux 交叉打 Windows 包）。

## 功能

- 原生窗口 + 菜单：文件（切换服务器 Ctrl+Shift+S / 退出）、导航（后退 Alt+← / 前进 Alt+→ / 刷新 Ctrl+R / 首页 Ctrl+H / 全屏 F11）、视图（缩放 / F12 开发者工具）、帮助（关于）
- 记住服务器地址、窗口大小位置、最大化/全屏状态
- 「测试连接」在主进程探测 `/api/capabilities`，显示服务端版本、媒体库数量、是否首次运行、Emby 是否已配置
- 站外链接用系统浏览器打开
- 首次启动引导 + 空媒体库提示（服务端返回 `first_run` 时页面提示去设置里添加文件夹库）

## 验证记录

- `MMA_SERVER=http://127.0.0.1:9230 electron . --smoke` → `{"title":"MMA · 媒体库工作台","ver":"v1.0.0","rails":1,"ok":true}`
- `electron-builder --linux dir` 打包成功，`dist/linux-unpacked/mma-desktop` 同样 smoke 通过
- `MMA_PROBE=http://127.0.0.1:9230` → `{"ok":true,"version":"1.0.0","libraries":1,...}`；不可达地址返回 `{"ok":false,"error":"connect ECONNREFUSED ..."}`

## 说明

- 客户端只是壳，所有媒体库配置、播放、进度都在服务端（`/data`）。
- 无内置转码：浏览器能播的编码才能播（H.264/AAC mp4 等）。
- 以 root 运行时主进程会自动加 `--no-sandbox`（普通桌面用户不需要）。
