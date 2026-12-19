// @ts-nocheck
// 播放器版本 / 剧集 / 字幕控制模块。
// 通过 initVersions 注入播放器状态与引擎挂载函数，避免反向依赖 player.ts。
import { $, esc, api, toast } from "../../shared/src/index";
import { absTime } from "./engine";

interface VersionsDeps {
  getPLAYER: () => any;
  setPLAYER: (v: any) => void;
  getSUB_IDX: () => number;
  setSUB_IDX: (n: number) => void;
  mountEngine: (src: string, pos: number, meta: any) => void;
}

let deps: VersionsDeps;

export function initVersions(d: VersionsDeps): void {
  deps = d;
}

export function renderSubs(): void {
  const sel = $("psub"); if (!sel) return;
  const PLAYER = deps.getPLAYER();
  const subs = (PLAYER && PLAYER.subtitles) || [];
  const subIdx = deps.getSUB_IDX();
  if (!subs.length){ sel.style.display = "none"; sel.innerHTML = ""; return; }
  sel.style.display = "inline-block";
  sel.innerHTML = `<option value="-1" ${subIdx < 0 ? "selected" : ""}>字幕：关闭</option>` + subs.map((s, i) => `<option value="${i}" ${i === subIdx ? "selected" : ""}>字幕：${esc(s.label || s.file || "外挂字幕")}</option>`).join("");
  sel.onchange = () => {
    deps.setSUB_IDX(+sel.value);
    const p = deps.getPLAYER();
    if (p) deps.mountEngine(p.src, absTime(), p);
  };
}

function playerVersionInfo(): any {
  const PLAYER = deps.getPLAYER();
  const vs = (PLAYER && PLAYER.versions) || [];
  if (!PLAYER || !vs.length) return null;
  const bn = f => String(f || "").split("/").pop();
  let idx = vs.findIndex(v => v.current && (PLAYER.kind === "folder" || String(v.id) === String(PLAYER.id)));
  if (idx < 0) idx = vs.findIndex(v => bn(v.file) === bn(PLAYER.file));
  if (idx < 0 && PLAYER.ver) idx = vs.findIndex(v => bn(v.file) === bn(PLAYER.ver));
  if (idx < 0) idx = 0;
  return { vs, idx, v: vs[idx] };
}

function playerEpisodeInfo(): any {
  const PLAYER = deps.getPLAYER();
  if (!PLAYER || !PLAYER.episode_mode) return null;
  return playerVersionInfo();
}

function renderEpisodeBadge(): void {
  const b = $("pepbadge"); if (!b) return;
  const PLAYER = deps.getPLAYER();
  const info = playerVersionInfo();
  if (!info){ b.style.display = "none"; b.innerHTML = ""; return; }
  const ep = !!PLAYER.episode_mode;
  const v = info.v || {};
  const num = v.num || "";
  const tag = v.version_tag || "";
  if (!ep && !num && (!tag || tag === "默认") && info.vs.length < 2){ b.style.display = "none"; b.innerHTML = ""; return; }
  b.style.display = "flex";
  if (ep){
    const label = v.label || ("第" + (info.idx + 1) + "集");
    const code = v.episode_code ? " · " + v.episode_code : "";
    const extra = [num, tag && tag !== "默认" ? tag : ""].filter(Boolean).join(" · ");
    b.innerHTML = `<span class="epmain">${esc(label)}</span><span class="epsub">${esc((extra ? extra + " · " : "") + "共 " + info.vs.length + " 集" + code)}</span>`;
  } else {
    const main = "版本 · " + (tag || "默认");
    const sub = [num, "共 " + info.vs.length + " 个版本"].filter(Boolean).join(" · ");
    b.innerHTML = `<span class="epmain">${esc(main)}</span><span class="epsub">${esc(sub)}</span>`;
  }
}

function updatePlayerTitle(): void {
  const PLAYER = deps.getPLAYER();
  if (!PLAYER) return;
  const info = playerEpisodeInfo();
  const base = PLAYER.name || PLAYER.id || "";
  $("ptitle").textContent = info ? base + " · " + ((info.v && info.v.label) || ("第" + (info.idx + 1) + "集")) : base;
}

export function renderVersions(): void {
  const sel = $("pver");
  const PLAYER = deps.getPLAYER();
  updatePlayerTitle();
  renderEpisodeBadge();
  if (!sel) return;
  const vs = (PLAYER && PLAYER.versions) || [];
  if (!vs.length || (vs.length < 2 && !PLAYER.episode_mode)){ sel.style.display = "none"; sel.innerHTML = ""; return; }
  sel.style.display = "inline-block";
  const bn = f => String(f || "").split("/").pop();
  let curIdx = vs.findIndex(v => v.current && (PLAYER.kind === "folder" || String(v.id) === String(PLAYER.id)));
  if (curIdx < 0) curIdx = vs.findIndex(v => bn(v.file) === bn(PLAYER.file));
  if (curIdx < 0 && PLAYER.ver) curIdx = vs.findIndex(v => bn(v.file) === bn(PLAYER.ver));
  if (curIdx < 0) curIdx = 0;
  const vprefix = PLAYER.episode_mode ? "剧集" : "版本";
  sel.innerHTML = vs.map((v, i) => {
    const lab = (v.label && v.label !== "默认") ? v.label : (v.version_tag && v.version_tag !== "默认" ? v.version_tag : (v.label === "默认" ? "默认" : bn(v.file)));
    const extra = v.version_tag && v.version_tag !== "默认" && v.version_tag !== lab ? " · " + v.version_tag : "";
    return `<option value="${i}" ${i === curIdx ? "selected" : ""}>${vprefix}：${esc(lab + extra)}</option>`;
  }).join("");
  sel.onchange = () => { const v = vs[+sel.value]; if (v) switchVersion(v); };
}

export async function switchVersion(v: any): Promise<void> {
  const PLAYER = deps.getPLAYER();
  if (!PLAYER) return;
  const t = absTime();
  const wasEpisode = !!PLAYER.episode_mode;
  const startAt = wasEpisode ? 0 : t;
  if (PLAYER.kind === "folder"){
    try {
      const d = await api(`/api/lib/play?lib=${encodeURIComponent(PLAYER.lib)}&rel=${encodeURIComponent(PLAYER.rel)}&ver=${encodeURIComponent(v.file || "")}`);
      d.baseId = d.id; d.ver = v.file || "";
      deps.setPLAYER(d);
      deps.setSUB_IDX(0); renderVersions(); renderSubs();
      deps.mountEngine(d.src, startAt > 1 ? startAt : d.position_ticks / 1e7, d);
      toast((d.episode_mode ? "已切换剧集：" : "已切换版本：") + v.label);
    } catch(e){ toast("切换版本失败：" + e.message, true); }
    return;
  }
  const baseId = PLAYER.baseId || PLAYER.id;
  const useBase = String(v.id) === String(baseId);
  const id = useBase ? baseId : v.id;
  const vf = (useBase && !v.current) ? v.file : "";
  try {
    const d = await api("/api/emby/play?id=" + encodeURIComponent(id) + (vf ? "&ver=" + encodeURIComponent(vf) : ""));
    d.baseId = baseId; d.ver = vf;
    deps.setPLAYER(d);
    deps.setSUB_IDX(0); renderVersions(); renderSubs();
    deps.mountEngine(d.src, startAt > 1 ? startAt : d.position_ticks / 1e7, d);
    if (d.offline) $("pfoot").textContent += ($("pfoot").textContent ? " · " : "") + "本地直读";
    toast((d.episode_mode ? "已切换剧集：" : "已切换版本：") + v.label);
  } catch(e){ toast("切换版本失败：" + e.message, true); }
}
