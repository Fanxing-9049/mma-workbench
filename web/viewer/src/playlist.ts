// @ts-nocheck
// 播放列表 / 打开关闭模块。
// 通过 initPlaylist 注入播放器与列表状态，不反向导入 player.ts。
import { $, esc, api, toast } from "../../shared/src/index";
import { destroyPlayer, sendProgress, mountEngine, renderEngines } from "./engine";
import { renderSubs, renderVersions, switchVersion } from "./versions";
import { startFolderItem } from "./folder";
import { exitPlayerLandscape } from "./fullscreen";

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
let PENDING: any = null;

export function initPlaylist(d: PlaylistDeps): void {
  deps = d;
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

export async function playItem(i: number): Promise<void> {
  const PL = deps.getPL();
  const it = PL.items[i]; if (!it) return;
  PL.idx = i;
  if ($("pfile")) $("pfile").value = String(i);
  if (PL.folder || it.rel !== undefined) await startFolderItem(it.lib, it.rel);
  else await startItem(it.id);
}

async function startItem(id, verFile?): Promise<void> {
  let vf = verFile || "";
  if (!vf && PENDING && PENDING.id === String(id)) vf = PENDING.file;
  if (PENDING && PENDING.id === String(id)) PENDING = null;
  $("ptitle").textContent = "加载中…";
  $("pfoot").textContent = "";
  deps.setSUB_IDX(0);
  destroyPlayer();
  try {
    const d = await api("/api/emby/play?id=" + encodeURIComponent(id) + (vf ? "&ver=" + encodeURIComponent(vf) : ""));
    d.baseId = String(id); d.ver = vf;
    deps.setPLAYER(d);
    $("ptitle").textContent = d.name || id;
    const PL = deps.getPL();
    const url = `http://${location.hostname}:8099/web/index.html#!/item?id=${encodeURIComponent(id)}${PL.sid ? "&serverId=" + encodeURIComponent(PL.sid) : ""}`;
    $("pdetail").href = url; $("pdetail").style.display = "";
    renderVersions();
    renderSubs();
    mountEngine(deps.getENG(), d.src, d.position_ticks / 1e7, d);
    if (d.offline) $("pfoot").textContent += ($("pfoot").textContent ? " · " : "") + "本地直读";
  } catch(e){ $("ptitle").textContent = "打开失败"; $("pfoot").textContent = e.message; }
}

export async function openPlayer(id, detailUrl?, verFile?): Promise<void> {
  const m = $("pmodal"); if (!m) return;
  m.classList.add("show");
  PENDING = verFile ? { id: String(id), file: verFile } : null;
  $("ptitle").textContent = "加载中…"; $("pfoot").textContent = "";
  $("pdetail").style.display = "none";
  if ($("pver")){ $("pver").style.display = "none"; $("pver").innerHTML = ""; }
  if ($("psub")){ $("psub").style.display = "none"; $("psub").innerHTML = ""; }
  if ($("pepbadge")){ $("pepbadge").style.display = "none"; $("pepbadge").innerHTML = ""; }
  if ($("pfile")) $("pfile").innerHTML = "";
  deps.setPL({ items: [], idx: 0, sid: "", total: 0, pos: 0, start: 0 });
  renderEngines();
  try {
    const pl = await api("/api/emby/playlist?id=" + encodeURIComponent(id));
    deps.setPL({ items: pl.items || [], idx: pl.index || 0, sid: pl.sid || "", total: pl.total || 0, pos: pl.pos || 0, start: pl.start || 0 });
  } catch(e){ deps.setPL({ items: [{ id, name: "" }], idx: 0, sid: "", total: 1, pos: 0, start: 0 }); }
  let PL = deps.getPL();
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

export function closePlayer(): void {
  const m = $("pmodal"); if (!m || !m.classList.contains("show")) return;
  const PLAYER = deps.getPLAYER();
  const CUR = deps.getCUR();
  let pr = null;
  if (PLAYER && CUR) pr = sendProgress(false);
  if (document.fullscreenElement){ try { document.exitFullscreen().catch(()=>{}); } catch(_){} }
  if (CUR && CUR.art && CUR.art.fullscreenWeb){ try { CUR.art.fullscreenWeb = false; } catch(_){} }
  destroyPlayer();
  exitPlayerLandscape();
  m.classList.remove("show");
  deps.setPLAYER(null);
  deps.setPL({ items: [], idx: 0, sid: "" });
  PENDING = null;
  deps.setLAST_POS(0);
  const refresh = () => { if (window.__mmaRefreshContinue) window.__mmaRefreshContinue(); };
  if (pr && pr.finally) pr.finally(() => setTimeout(refresh, 200)); else setTimeout(refresh, 300);
}
