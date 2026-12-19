// @ts-nocheck
import { $, esc, fmtBytes, api, toast } from "../../shared/src/index";
import { initDetail, closeDetail, openDetail, openFolderDetail } from "./detail";
import { initFolder, startFolderItem, openFolderPlayer } from "./folder";
import { initExt, bindExt, closeExt } from "./ext";
import { initFullscreen, enterPlayerFullscreen, exitPlayerLandscape } from "./fullscreen";
import { initEngine, destroyPlayer, absTime, sendProgress, mountEngine, renderEngines } from "./engine";
import { initVersions, renderSubs, renderVersions, switchVersion } from "./versions";

export interface PlayerDeps {}

let deps: PlayerDeps = {};

export function initPlayer(d: PlayerDeps): void {
  deps = d || {};
}

let CUR = null, PLAYER = null, PROG_T = 0, RATE = 1, SUB_IDX = 0;
let LAST_POS = 0;
let PL = { items: [], idx: 0, sid: "" };
let ENG = localStorage.getItem("mma_engine") || "artplayer";
initEngine({
  getCUR: () => CUR, setCUR: (v) => { CUR = v; },
  getPLAYER: () => PLAYER,
  getRATE: () => RATE,
  getSUB_IDX: () => SUB_IDX,
  getLAST_POS: () => LAST_POS, setLAST_POS: (v) => { LAST_POS = v; },
  getPROG_T: () => PROG_T, setPROG_T: (v) => { PROG_T = v; },
  getENG: () => ENG, setENG: (v) => { ENG = v; },
  playNext,
});
initVersions({
  getPLAYER: () => PLAYER,
  setPLAYER: (v) => { PLAYER = v; },
  getSUB_IDX: () => SUB_IDX,
  setSUB_IDX: (n) => { SUB_IDX = n; },
  mountEngine: (src, pos, meta) => mountEngine(ENG, src, pos, meta),
});
async function playNext(){
  // 剧集模式：优先切到当前作品的下一集（不依赖 PL 列表）
  if (PLAYER && PLAYER.episode_mode && Array.isArray(PLAYER.versions) && PLAYER.versions.length > 1){
    const bn = f => String(f || "").split("/").pop();
    let ci = PLAYER.versions.findIndex(v => v.current || bn(v.file) === bn(PLAYER.file));
    if (ci < 0) ci = 0;
    if (ci + 1 < PLAYER.versions.length){
      const nv = PLAYER.versions[ci + 1];
      toast("自动播放下一集：" + (nv.label || ""));
      switchVersion(nv);
      return;
    }
  }
  if (!PL.items || !PL.items.length) return;
  const nx = PL.idx + 1;
  if (nx < PL.items.length){ playItem(nx); return; }
  // 当前窗口到头了：向后取下一页窗口，再打开下一页的第一条
  const total = Number(PL.total || 0);
  if (total > 0 && Number(PL.pos || 0) + 1 < total){
    try {
      const cur = PL.items[PL.idx];
      const nextOffset = Number(PL.start || 0) + PL.items.length;
      const pl = await api("/api/emby/playlist?id=" + encodeURIComponent(cur.id) + "&offset=" + nextOffset);
      const first = (pl && pl.items && pl.items[0]) || null;
      if (first && first.id){ await openPlayer(first.id); return; }
    } catch(e){}
  }
  toast("已是最后一个");
}
async function playItem(i){
  const it = PL.items[i]; if (!it) return;
  PL.idx = i;
  if ($("pfile")) $("pfile").value = String(i);
  if (PL.folder || it.rel !== undefined) await startFolderItem(it.lib, it.rel);
  else await startItem(it.id);
}
let PENDING = null;
async function startItem(id, verFile){
  let vf = verFile || "";
  if (!vf && PENDING && PENDING.id === String(id)) vf = PENDING.file;
  if (PENDING && PENDING.id === String(id)) PENDING = null;
  $("ptitle").textContent = "加载中…";
  $("pfoot").textContent = "";
  SUB_IDX = 0;
  destroyPlayer();
  try {
    const d = await api("/api/emby/play?id=" + encodeURIComponent(id) + (vf ? "&ver=" + encodeURIComponent(vf) : ""));
    PLAYER = d; PLAYER.baseId = String(id); PLAYER.ver = vf;
    $("ptitle").textContent = d.name || id;
    const url = `http://${location.hostname}:8099/web/index.html#!/item?id=${encodeURIComponent(id)}${PL.sid ? "&serverId=" + encodeURIComponent(PL.sid) : ""}`;
    $("pdetail").href = url; $("pdetail").style.display = "";
    renderVersions();
    renderSubs();
    mountEngine(ENG, d.src, d.position_ticks / 1e7, d);
    if (d.offline) $("pfoot").textContent += ($("pfoot").textContent ? " · " : "") + "本地直读";
  } catch(e){ $("ptitle").textContent = "打开失败"; $("pfoot").textContent = e.message; }
}
export async function openPlayer(id, detailUrl, verFile){
  const m = $("pmodal"); if (!m) return;
  m.classList.add("show");
  PENDING = verFile ? { id: String(id), file: verFile } : null;
  $("ptitle").textContent = "加载中…"; $("pfoot").textContent = "";
  $("pdetail").style.display = "none";
  if ($("pver")){ $("pver").style.display = "none"; $("pver").innerHTML = ""; }
  if ($("psub")){ $("psub").style.display = "none"; $("psub").innerHTML = ""; }
  if ($("pepbadge")){ $("pepbadge").style.display = "none"; $("pepbadge").innerHTML = ""; }
  if ($("pfile")) $("pfile").innerHTML = "";
  PL = { items: [], idx: 0, sid: "", total: 0, pos: 0, start: 0 };
  renderEngines();
  try {
    const pl = await api("/api/emby/playlist?id=" + encodeURIComponent(id));
    PL = { items: pl.items || [], idx: pl.index || 0, sid: pl.sid || "", total: pl.total || 0, pos: pl.pos || 0, start: pl.start || 0 };
  } catch(e){ PL = { items: [{ id, name: "" }], idx: 0, sid: "", total: 1, pos: 0, start: 0 }; }
  if (!PL.items.length) PL.items = [{ id, name: "" }];
  // 保证当前播放索引一定指向请求的条目，避免列表索引漂移时播到别的资源
  const want = String(id);
  let hit = -1;
  for (let i = 0; i < PL.items.length; i++){ if (String(PL.items[i] && PL.items[i].id) === want){ hit = i; break; } }
  if (hit >= 0){ PL.idx = hit; }
  else { PL.items = [{ id, name: "" }]; PL.idx = 0; }
  const sel = $("pfile");
  if (sel){
    sel.innerHTML = PL.items.map((x, i) => `<option value="${i}">${esc(x.name || x.id)}</option>`).join("");
    sel.value = String(PL.idx);
    sel.onchange = () => playItem(+sel.value);
  }
  if (detailUrl && !PL.sid){ $("pdetail").href = detailUrl; }
  await startItem(PL.items[PL.idx].id || id);
}
export function closePlayer(){
  const m = $("pmodal"); if (!m || !m.classList.contains("show")) return;
  let pr = null;
  if (PLAYER && CUR) pr = sendProgress(false);
  if (document.fullscreenElement){ try { document.exitFullscreen().catch(()=>{}); } catch(_){} }
  if (CUR && CUR.art && CUR.art.fullscreenWeb){ try { CUR.art.fullscreenWeb = false; } catch(_){} }
  destroyPlayer();
  exitPlayerLandscape();
  m.classList.remove("show"); PLAYER = null; PL = { items: [], idx: 0, sid: "" }; PENDING = null; LAST_POS = 0;
  const refresh = () => { if (window.__mmaRefreshContinue) window.__mmaRefreshContinue(); };
  if (pr && pr.finally) pr.finally(() => setTimeout(refresh, 200)); else setTimeout(refresh, 300);
}

initFullscreen();

function playerStreamURL(){
  if (!PLAYER || !PLAYER.src) return "";
  return location.origin + PLAYER.src;
}
initExt({ getURL: playerStreamURL });

initFolder({
  setPlayer: (v) => { PLAYER = v; },
  setPL: (v) => { PL = v; },
  setSubIdx: (n) => { SUB_IDX = n; },
  renderEngines, playItem, renderVersions, renderSubs,
  mount: (src, pos, meta) => mountEngine(ENG, src, pos, meta),
  destroy: destroyPlayer,
});
initDetail({ openPlayer, openFolderPlayer, getSid: () => PL.sid });

export { openDetail, openFolderDetail, closeDetail, openFolderPlayer };

export function bindPlayer(){
  const m = $("pmodal");
  // 播放器不响应点击背景关闭：避免播放中误触直接退出，关闭走返回按钮或 Esc
  if ($("pclose")) $("pclose").onclick = closePlayer;
  const dm = $("dmodal");
  if (dm) dm.addEventListener("click", e => { if (e.target === dm) closeDetail(); });
  if ($("dclose")) $("dclose").onclick = closeDetail;
  bindExt();
  document.addEventListener("keydown", e => {
    if (e.key !== "Escape") return;
    // 全屏/网页全屏时 Esc 只退出全屏回到小窗口，不关闭播放器
    if (document.fullscreenElement){
      try { document.exitFullscreen().catch(()=>{}); } catch(_){}
      return;
    }
    if (CUR && CUR.art && CUR.art.fullscreenWeb){
      try { CUR.art.fullscreenWeb = false; } catch(_){}
      return;
    }
    closeDetail(); closePlayer(); closeExt();
  }, true);
  if ($("pdetailBtn")) $("pdetailBtn").onclick = () => {
    if (!PLAYER) return;
    if (PLAYER.kind === "folder") openFolderDetail(PLAYER.lib, PLAYER.rel);
    else openDetail(PLAYER.baseId || PLAYER.id);
  };
  const an = $("pautonext");
  if (an){ an.checked = localStorage.getItem("mma_autonext") !== "0"; an.onchange = () => localStorage.setItem("mma_autonext", an.checked ? "1" : "0"); }
  if ($("aCopy")) $("aCopy").onclick = () => { if (PLAYER && PLAYER.src){ const u = location.origin + PLAYER.src; if (navigator.clipboard) navigator.clipboard.writeText(u).catch(()=>{}); toast("已复制播放链接"); } };
  if ($("aOpen")) $("aOpen").onclick = () => { if (PLAYER && PLAYER.src) window.open(location.origin + PLAYER.src, "_blank"); };
  if ($("aFull")) $("aFull").onclick = () => {
    enterPlayerFullscreen();
  };
  if ($("aRate")) $("aRate").onclick = () => { RATE = RATE === 1 ? 1.5 : (RATE === 1.5 ? 2 : (RATE === 2 ? 0.5 : 1)); $("aRateV").textContent = RATE + "×"; if (CUR) CUR.rate(RATE); toast("倍速 " + RATE + "×"); };
  if ($("aEmby")) $("aEmby").onclick = () => { const a = $("pdetail"); if (a && a.href) window.open(a.href, "_blank"); };
}
