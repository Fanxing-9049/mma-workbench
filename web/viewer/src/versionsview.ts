// @ts-nocheck
import { $, esc } from "../../shared/src/index";
import { absTime } from "./engine";
import { renderEpisodeBadge, updatePlayerTitle } from "./versionsinfo";

export interface VersionsViewDeps {
  getPLAYER: () => any;
  getSUB_IDX: () => number;
  setSUB_IDX: (n: number) => void;
  mountEngine: (src: string, pos: number, meta: any) => void;
  switchVersion: (v: any) => void;
}

let deps: VersionsViewDeps;

export function initVersionsView(d: VersionsViewDeps): void {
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

export function renderVersions(): void {
  const sel = $("pver");
  const PLAYER = deps.getPLAYER();
  updatePlayerTitle(PLAYER);
  renderEpisodeBadge(PLAYER);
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
  sel.onchange = () => { const v = vs[+sel.value]; if (v) deps.switchVersion(v); };
}
