// @ts-nocheck
import { $, esc } from "../../shared/src/index";

export function playerVersionInfo(PLAYER): any {
  const vs = (PLAYER && PLAYER.versions) || [];
  if (!PLAYER || !vs.length) return null;
  const bn = f => String(f || "").split("/").pop();
  let idx = vs.findIndex(v => v.current && (PLAYER.kind === "folder" || String(v.id) === String(PLAYER.id)));
  if (idx < 0) idx = vs.findIndex(v => bn(v.file) === bn(PLAYER.file));
  if (idx < 0 && PLAYER.ver) idx = vs.findIndex(v => bn(v.file) === bn(PLAYER.ver));
  if (idx < 0) idx = 0;
  return { vs, idx, v: vs[idx] };
}

export function playerEpisodeInfo(PLAYER): any {
  if (!PLAYER || !PLAYER.episode_mode) return null;
  return playerVersionInfo(PLAYER);
}

export function renderEpisodeBadge(PLAYER): void {
  const b = $("pepbadge"); if (!b) return;
  const info = playerVersionInfo(PLAYER);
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

export function updatePlayerTitle(PLAYER): void {
  if (!PLAYER) return;
  const info = playerEpisodeInfo(PLAYER);
  const base = PLAYER.name || PLAYER.id || "";
  $("ptitle").textContent = info ? base + " · " + ((info.v && info.v.label) || ("第" + (info.idx + 1) + "集")) : base;
}

