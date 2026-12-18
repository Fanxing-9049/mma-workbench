// MMA 媒体库工作台 PC 客户端 — Electron 主进程
const { app, BrowserWindow, Menu, ipcMain, shell, dialog } = require("electron");
const path = require("path");
const fs = require("fs");
const http = require("http");
const https = require("https");

if (process.getuid && process.getuid() === 0) app.commandLine.appendSwitch("no-sandbox");
const SMOKE = process.env.MMA_SMOKE === "1" || process.argv.includes("--smoke");
let win = null;
const DEMO_SERVER = "http://192.168.1.2:9216";

function settingsPath() {
  return path.join(app.getPath("userData"), "settings.json");
}
function loadSettings() {
  try {
    return JSON.parse(fs.readFileSync(settingsPath(), "utf8")) || {};
  } catch (e) {
    return {};
  }
}
function saveSettings(s) {
  try {
    fs.mkdirSync(path.dirname(settingsPath()), { recursive: true });
    fs.writeFileSync(settingsPath(), JSON.stringify(s, null, 2));
  } catch (e) {}
}
function normalizeUrl(u) {
  u = String(u || "").trim();
  if (!u) return "";
  if (!/^https?:\/\//i.test(u)) u = "http://" + u;
  return u.replace(/\/+$/, "");
}

// 在主进程里探测服务器（避开 file:// 页面的 CORS 限制）
function probeServer(url, timeout = 4000) {
  return new Promise((resolve) => {
    let u;
    try {
      u = new URL(normalizeUrl(url) + "/api/capabilities");
    } catch (e) {
      return resolve({ ok: false, error: "地址格式不正确" });
    }
    const mod = u.protocol === "https:" ? https : http;
    const req = mod.get(u, { timeout }, (res) => {
      let body = "";
      res.on("data", (c) => (body += c));
      res.on("end", () => {
        if (res.statusCode === 401) {
          return resolve({ ok: true, auth_required: true, version: "", libraries: 0, first_run: false, emby_db: false, mdc: false });
        }
        if (res.statusCode !== 200) return resolve({ ok: false, error: "HTTP " + res.statusCode });
        try {
          const d = JSON.parse(body);
          resolve({
            ok: true,
            version: d.version || "",
            libraries: d.libraries || 0,
            first_run: !!d.first_run,
            emby_db: !!d.emby_db,
            mdc: !!d.mdc,
          });
        } catch (e) {
          resolve({ ok: false, error: "返回不是有效的 MMA 接口" });
        }
      });
    });
    req.on("timeout", () => {
      req.destroy();
      resolve({ ok: false, error: "连接超时" });
    });
    req.on("error", (e) => resolve({ ok: false, error: e.message }));
  });
}

function openExternal(url) {
  if (/^https?:\/\//i.test(url)) shell.openExternal(url);
}

function buildMenu() {
  const s = loadSettings();
  const tpl = [
    {
      label: "文件",
      submenu: [
        {
          label: "切换服务器…",
          accelerator: "CmdOrCtrl+Shift+S",
          click: () => showSetup(),
        },
        { type: "separator" },
        { label: "退出", role: "quit" },
      ],
    },
    {
      label: "导航",
      submenu: [
        { label: "后退", accelerator: "Alt+Left", click: () => win && win.webContents.goBack() },
        { label: "前进", accelerator: "Alt+Right", click: () => win && win.webContents.goForward() },
        { label: "刷新", accelerator: "CmdOrCtrl+R", click: () => win && win.webContents.reload() },
        { label: "回到首页", accelerator: "CmdOrCtrl+H", click: () => loadServer(s.server || "") },
        { type: "separator" },
        {
          label: "全屏播放（F11）",
          accelerator: "F11",
          click: () => win && win.setFullScreen(!win.isFullScreen()),
        },
      ],
    },
    {
      label: "视图",
      submenu: [
        { label: "放大", accelerator: "CmdOrCtrl+=", click: () => zoom(0.1) },
        { label: "缩小", accelerator: "CmdOrCtrl+-", click: () => zoom(-0.1) },
        { label: "重置缩放", accelerator: "CmdOrCtrl+0", click: () => win && win.webContents.setZoomFactor(1) },
        { type: "separator" },
        { label: "开发者工具", accelerator: "F12", click: () => win && win.webContents.toggleDevTools() },
      ],
    },
    {
      label: "帮助",
      submenu: [
        { label: "关于", click: showAbout },
      ],
    },
  ];
  Menu.setApplicationMenu(Menu.buildFromTemplate(tpl));
}
function zoom(delta) {
  if (!win) return;
  const f = Math.min(2.5, Math.max(0.6, win.webContents.getZoomFactor() + delta));
  win.webContents.setZoomFactor(f);
}
function showAbout() {
  const s = loadSettings();
  dialog.showMessageBox(win, {
    type: "info",
    title: "关于 MMA 媒体库",
    message: "MMA 媒体库工作台 · PC 客户端",
    detail: "版本 1.0.0\n当前服务器：" + (s.server || "未配置"),
  });
}

function createWindow() {
  const s = loadSettings();
  win = new BrowserWindow({
    width: (s.bounds && s.bounds.width) || 1440,
    height: (s.bounds && s.bounds.height) || 900,
    x: s.bounds ? s.bounds.x : undefined,
    y: s.bounds ? s.bounds.y : undefined,
    minWidth: 960,
    minHeight: 600,
    backgroundColor: "#0f1115",
    title: "MMA 媒体库",
    autoHideMenuBar: false,
    webPreferences: {
      preload: path.join(__dirname, "preload.js"),
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: false,
    },
  });
  if (s.maximized) win.maximize();
  if (s.fullscreen) win.setFullScreen(true);

  // 站外链接用系统浏览器打开
  win.webContents.setWindowOpenHandler(({ url }) => {
    if (/^https?:\/\//i.test(url) && s.server && !url.startsWith(normalizeUrl(s.server))) {
      openExternal(url);
      return { action: "deny" };
    }
    if (/^https?:\/\//i.test(url)) return { action: "allow" };
    return { action: "deny" };
  });
  win.webContents.on("will-navigate", (e, url) => {
    if (url.startsWith("file://") || url.startsWith("about:")) return;
    if (s.server && !url.startsWith(normalizeUrl(s.server))) {
      e.preventDefault();
      openExternal(url);
    }
  });

  win.on("close", () => {
    try {
      const cur = loadSettings();
      cur.bounds = win.getBounds();
      cur.maximized = win.isMaximized();
      cur.fullscreen = win.isFullScreen();
      saveSettings(cur);
    } catch (e) {}
  });
  win.on("closed", () => (win = null));

  const server = process.env.MMA_SERVER ? normalizeUrl(process.env.MMA_SERVER) : (s.server || DEMO_SERVER);
  if (server) loadServer(server);
  else showSetup();
}

function showSetup() {
  if (!win) return;
  win.loadFile(path.join(__dirname, "setup.html"));
}
function loadServer(url) {
  if (!win) return;
  const u = normalizeUrl(url);
  if (!u) return showSetup();
  win.loadURL(u + "/#/overview");
}

ipcMain.handle("settings:get", () => loadSettings());
ipcMain.handle("settings:save", (e, patch) => {
  const cur = Object.assign(loadSettings(), patch || {});
  cur.server = normalizeUrl(cur.server);
  saveSettings(cur);
  return cur;
});
ipcMain.handle("server:test", (e, url) => probeServer(url));
ipcMain.handle("server:connect", async (e, url) => {
  const r = await probeServer(url);
  if (!r.ok) return r;
  const cur = loadSettings();
  cur.server = normalizeUrl(url);
  saveSettings(cur);
  buildMenu();
  loadServer(cur.server);
  return r;
});
ipcMain.handle("app:quit", () => app.quit());

app.whenReady().then(async () => {
  if (process.env.MMA_PROBE) {
    const r = await probeServer(process.env.MMA_PROBE);
    console.log("PROBE_RESULT " + JSON.stringify(r));
    app.quit();
    return;
  }
  buildMenu();
  createWindow();

  if (SMOKE) {
    const target = normalizeUrl(process.env.MMA_SERVER || loadSettings().server || DEMO_SERVER);
    const done = (info) => {
      console.log("SMOKE_RESULT " + JSON.stringify(info));
      setTimeout(() => app.quit(), 200);
    };
    if (!target) {
      win.webContents.once("did-finish-load", async () => {
        try {
          const t = await win.webContents.executeJavaScript("document.title");
          done({ ok: true, setup: true, title: t });
        } catch (e) { done({ ok: false, error: String(e) }); }
      });
    } else {
      win.webContents.once("did-finish-load", () => {
        setTimeout(async () => {
          try {
            const info = await win.webContents.executeJavaScript(
              "({title:document.title, ver:(document.querySelector('#ver')||{}).textContent||'', firstRun:!!document.querySelector('#firstRun'), rails:document.querySelectorAll('.heroRail').length})"
            );
            info.ok = true;
            info.url = win.webContents.getURL();
            done(info);
          } catch (e) {
            done({ ok: false, error: String(e) });
          }
        }, 3500);
      });
    }
  }

  app.on("activate", () => {
    if (BrowserWindow.getAllWindows().length === 0) createWindow();
  });
});

app.on("window-all-closed", () => {
  if (process.platform !== "darwin") app.quit();
});
