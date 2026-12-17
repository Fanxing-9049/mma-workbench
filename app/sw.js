/* MMA 媒体库 PWA Service Worker
   - 壳资源（HTML/JS/图标/manifest）：network-first，失败回退缓存
   - /api/* 与视频流：不缓存，直接走网络
*/
const VERSION = "mma-v1.01.13";
const SHELL = [
  "/",
  "/static/artplayer.js",
  "/static/dplayer.js",
  "/manifest.webmanifest",
  "/icon-192.png",
  "/icon-512.png",
  "/apple-touch-icon.png"
];
self.addEventListener("install", (e) => {
  e.waitUntil(
    caches.open(VERSION).then((c) => c.addAll(SHELL)).catch(() => {}).then(() => self.skipWaiting())
  );
});
self.addEventListener("activate", (e) => {
  e.waitUntil(
    caches.keys().then((keys) => Promise.all(keys.filter((k) => k !== VERSION).map((k) => caches.delete(k))))
      .then(() => self.clients.claim())
  );
});
self.addEventListener("fetch", (e) => {
  const req = e.request;
  if (req.method !== "GET") return;
  const url = new URL(req.url);
  if (url.origin !== location.origin) return;
  if (url.pathname.startsWith("/api/") || url.pathname.startsWith("/img") || url.pathname === "/img") return;
  if (req.headers.get("range")) return;
  const isShell = url.pathname === "/" || url.pathname === "/index.html" || url.pathname.startsWith("/static/") ||
    url.pathname === "/manifest.webmanifest" || /\.(png|ico|svg|webmanifest)$/.test(url.pathname);
  if (!isShell) return;
  e.respondWith(
    fetch(req).then((res) => {
      if (res && res.ok) {
        const copy = res.clone();
        caches.open(VERSION).then((c) => c.put(req, copy)).catch(() => {});
      }
      return res;
    }).catch(() => caches.match(req).then((hit) => hit || caches.match("/")))
  );
});
