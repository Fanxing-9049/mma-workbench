// @ts-nocheck
import { $, esc, api } from "../../shared/src/index";
import { destroyPlayer, mountEngine, renderEngines } from "./engine";
import { renderSubs, renderVersions } from "./versions";
import { startFolderItem } from "./folder";

export interface PlaylistOpenDeps {
  setPLAYER: (v: any) => void;
  getPL: () => any;
  setPL: (v: any) => void;
  getSUB_IDX: () => number;
  setSUB_IDX: (n: number) => void;
  getENG: () => string;
}

let deps: PlaylistOpenDeps;
let PENDING: any = null;

export function initPlaylistOpen(d: PlaylistOpenDeps): void {
  deps = d;
}

export function clearPending(): void {
  PENDING = null;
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
