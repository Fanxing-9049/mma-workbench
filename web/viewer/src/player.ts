// @ts-nocheck
import { $, toast } from "../../shared/src/index";
import { initDetail, closeDetail, openDetail, openFolderDetail } from "./detail";
import { initFolder, openFolderPlayer } from "./folder";
import { initExt, bindExt, closeExt } from "./ext";
import { initFullscreen, enterPlayerFullscreen } from "./fullscreen";
import { initEngine, destroyPlayer, mountEngine, renderEngines } from "./engine";
import { initVersions, renderSubs, renderVersions } from "./versions";
import { initPlaylist, playNext, playItem, openPlayer, closePlayer } from "./playlist";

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
initPlaylist({
  getPLAYER: () => PLAYER,
  setPLAYER: (v) => { PLAYER = v; },
  getCUR: () => CUR,
  getPL: () => PL,
  setPL: (v) => { PL = v; },
  getSUB_IDX: () => SUB_IDX,
  setSUB_IDX: (n) => { SUB_IDX = n; },
  getLAST_POS: () => LAST_POS,
  setLAST_POS: (v) => { LAST_POS = v; },
  getENG: () => ENG,
});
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

export { openDetail, openFolderDetail, closeDetail, openFolderPlayer, openPlayer };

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
