// @ts-nocheck
// 播放列表 / 打开关闭模块。
// 通过 initPlaylist 注入播放器与列表状态，不反向导入 player.ts。
import { $, api, toast } from "../../shared/src/index";
import { destroyPlayer, sendProgress } from "./engine";
import { switchVersion } from "./versions";
import { exitPlayerLandscape } from "./fullscreen";
import { initPlaylistOpen, clearPending, playItem, openPlayer } from "./playlistopen";

interface PlaylistDeps {
  getPLAYER: () => any;
  setPLAYER: (v: any) => void;
  getCUR: () => any;
  getPL: () => any;
  setPL: (v: any) => void;
  getSUB_IDX: () => number;
  setSUB_IDX: (n: number) => void;
  getLAST_POS: () => number;
  setLAST_POS: (v: number) => void;
  getENG: () => string;
}

let deps: PlaylistDeps;

export function initPlaylist(d: PlaylistDeps): void {
  deps = d;
  initPlaylistOpen(d);
}

export async function playNext(): Promise<void> {
  const PLAYER = deps.getPLAYER();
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
  const PL = deps.getPL();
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
export function closePlayer(): void {
  const m = $("pmodal");
  const PLAYER = deps.getPLAYER();
  const CUR = deps.getCUR();
  const hadPlayer = !!(PLAYER || CUR);
  if (!hadPlayer && (!m || !m.classList.contains("show"))){ destroyPlayer(); return; }
  let pr = null;
  if (PLAYER && CUR) pr = sendProgress(false);
  if (document.fullscreenElement){ try { document.exitFullscreen().catch(()=>{}); } catch(_){} }
  if (CUR && CUR.art && CUR.art.fullscreenWeb){ try { CUR.art.fullscreenWeb = false; } catch(_){} }
  destroyPlayer();
  exitPlayerLandscape();
  if (m) m.classList.remove("show");
  deps.setPLAYER(null);
  deps.setPL({ items: [], idx: 0, sid: "" });
  clearPending();
  deps.setLAST_POS(0);
  const refresh = () => {
    if (window.__mmaRefreshHome) { window.__mmaRefreshHome(); return; }
    if (window.__mmaRefreshContinue) window.__mmaRefreshContinue();
  };
  if (pr && pr.finally) pr.finally(() => setTimeout(refresh, 200)); else setTimeout(refresh, 300);
}

export { playItem, openPlayer };
