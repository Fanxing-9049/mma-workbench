// @ts-nocheck
import { $, toast } from "../../shared/src/index";

let deps = { getURL: () => "" };
export function initExt(d){ deps = Object.assign(deps, d || {}); }

function extScheme(kind, url){
  const enc = encodeURIComponent(url);
  const ios = /iPhone|iPad|iPod/i.test(navigator.userAgent);
  if (kind === "vlc") return ios ? "vlc-x-callback://x-callback-url/stream?url=" + enc : "vlc://" + url;
  if (kind === "potplayer") return "potplayer://" + url;
  if (kind === "iina") return "iina://weblink?url=" + enc;
  if (kind === "infuse") return "infuse://x-callback-url/play?url=" + enc;
  return url;
}
export function closeExt(){ const m = $("extModal"); if (m) m.classList.remove("show"); }
function openExt(){
  const url = deps.getURL();
  if (!url){ toast("当前没有可播放的链接", true); return; }
  const u = $("extUrl"); if (u) u.textContent = url;
  const m = $("extModal"); if (m) m.classList.add("show");
}
export function bindExt(){
  if ($("aExt")) $("aExt").onclick = openExt;
  if ($("extClose")) $("extClose").onclick = closeExt;
  const em = $("extModal");
  if (em) em.addEventListener("click", e => { if (e.target === em) closeExt(); });
  document.querySelectorAll("#extModal [data-ext]").forEach(b => b.onclick = () => {
    const url = deps.getURL(); if (!url) return;
    const kind = b.dataset.ext;
    if (kind === "copy"){
      if (navigator.clipboard) navigator.clipboard.writeText(url).catch(()=>{});
      toast("已复制播放链接"); closeExt(); return;
    }
    if (kind === "open"){ window.open(url, "_blank"); closeExt(); return; }
    toast("正在唤起外部播放器…");
    try { location.href = extScheme(kind, url); } catch(_){}
    setTimeout(closeExt, 600);
  });
}
