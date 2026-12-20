// @ts-nocheck
// 播放器 DOM 事件绑定模块。
// 通过 initControls 注入 PLAYER/CUR/RATE 状态访问器，不反向导入 player.ts。
import { $, toast } from "../../shared/src/index";
import { closeDetail, openDetail, openFolderDetail } from "./detail";
import { bindExt, closeExt } from "./ext";
import { enterPlayerFullscreen } from "./fullscreen";
import { closePlayer } from "./playlist";
import { mountEngine, transcodeURL } from "./engine";

interface ControlsDeps {
  getPLAYER: () => any;
  getCUR: () => any;
  getRATE: () => number;
  setRATE: (n: number) => void;
  getENG?: () => string;
  getLAST_POS?: () => number;
}

let deps: ControlsDeps;

export function initControls(d: ControlsDeps): void {
  deps = d;
}

export function bindPlayer(): void {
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
    const CUR = deps.getCUR();
    if (CUR && CUR.art && CUR.art.fullscreenWeb){
      try { CUR.art.fullscreenWeb = false; } catch(_){}
      return;
    }
    closeDetail(); closePlayer(); closeExt();
  }, true);
  if ($("pdetailBtn")) $("pdetailBtn").onclick = () => {
    const PLAYER = deps.getPLAYER();
    if (!PLAYER) return;
    if (PLAYER.kind === "folder") openFolderDetail(PLAYER.lib, PLAYER.rel);
    else openDetail(PLAYER.baseId || PLAYER.id);
  };
  const an = $("pautonext");
  if (an){ an.checked = localStorage.getItem("mma_autonext") !== "0"; an.onchange = () => localStorage.setItem("mma_autonext", an.checked ? "1" : "0"); }
  if ($("aCopy")) $("aCopy").onclick = () => { const PLAYER = deps.getPLAYER(); if (PLAYER && PLAYER.src){ const u = location.origin + PLAYER.src; if (navigator.clipboard) navigator.clipboard.writeText(u).catch(()=>{}); toast("已复制播放链接"); } };
  if ($("aOpen")) $("aOpen").onclick = () => { const PLAYER = deps.getPLAYER(); if (PLAYER && PLAYER.src) window.open(location.origin + PLAYER.src, "_blank"); };
  if ($("aFull")) $("aFull").onclick = () => {
    enterPlayerFullscreen();
  };
  if ($("aRate")) $("aRate").onclick = () => {
    const RATE = deps.getRATE();
    const next = RATE === 1 ? 1.5 : (RATE === 1.5 ? 2 : (RATE === 2 ? 0.5 : 1));
    deps.setRATE(next);
    $("aRateV").textContent = next + "×";
    const CUR = deps.getCUR();
    if (CUR) CUR.rate(next);
    toast("倍速 " + next + "×");
  };
  if ($("aEmby")) $("aEmby").onclick = () => { const a = $("pdetail"); if (a && a.href) window.open(a.href, "_blank"); };
  if ($("aRetry")) $("aRetry").onclick = () => {
    const PLAYER = deps.getPLAYER();
    if (!PLAYER || !PLAYER.src) return;
    const pos = Number(deps.getLAST_POS ? deps.getLAST_POS() : 0) || 0;
    const m = Object.assign({}, PLAYER, { __transcoding: !!PLAYER.__transcoding });
    const src = m.__transcoding ? transcodeURL(m, pos) : PLAYER.src;
    toast("重新加载…");
    mountEngine(deps.getENG ? deps.getENG() : "artplayer", src, pos, m);
    if (PLAYER.offline) $("pfoot").textContent += ($("pfoot").textContent ? " · " : "") + "本地直读";
  };
}
