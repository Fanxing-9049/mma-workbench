// @ts-nocheck
import { $, esc, fmtBytes, api } from "../../shared/src/index";

/* ---------- 详情页（Emby 风格，多版本） ---------- */
let DETAIL = null;
let deps = { openPlayer: null, openFolderPlayer: null, getSid: () => "" };
export function initDetail(d){
  deps = Object.assign(deps, d || {});
}
export function closeDetail(){
  const m = $("dmodal"); if (!m || !m.classList.contains("show")) return;
  m.classList.remove("show"); DETAIL = null;
}
function playDetailVersion(v){
  if (!DETAIL) return;
  const d = DETAIL; closeDetail();
  if (d.kind === "folder"){
    deps.openFolderPlayer(d.lib, d.rel, (v && !v.current) ? v.file : "");
    return;
  }
  if (v && String(v.id) !== String(d.id)) deps.openPlayer(v.id);
  else if (v && !v.current) deps.openPlayer(d.id, "", v.file);
  else deps.openPlayer(d.id);
}
export async function openDetail(id){
  const m = $("dmodal"); if (!m) return;
  m.classList.add("show");
  DETAIL = null;
  $("dtitle").textContent = "加载中…"; $("dsub").textContent = "";
  $("dmeta").innerHTML = ""; $("dtags").innerHTML = ""; $("dplot").textContent = "";
  $("dvers").innerHTML = ""; $("dpath").textContent = "";
  $("dposter").removeAttribute("src"); $("dback").style.display = "none"; $("dback").removeAttribute("src");
  $("dplay").disabled = true;
  $("demby").style.display = "";
  try {
    const d = await api("/api/emby/detail?id=" + encodeURIComponent(id));
    if (!m.classList.contains("show")) return;
    DETAIL = d;
    $("dtitle").textContent = d.name || id;
    $("dsub").textContent = [d.lib, d.year, d.premiere].filter(Boolean).join(" · ");
    if (d.backdrop){ $("dback").src = d.backdrop; $("dback").style.display = ""; }
    $("dposter").src = d.poster;
    const meta = [];
    if (d.num) meta.push(["番号", d.num]);
    if (d.studio) meta.push(["片商", d.studio]);
    if (d.year) meta.push(["年份", d.year]);
    if (d.premiere) meta.push(["发行", d.premiere]);
    if (d.runtime) meta.push(["时长", d.runtime + " 分钟"]);
    if (d.width) meta.push(["分辨率", d.width + "×" + d.height]);
    if (d.size) meta.push(["大小", fmtBytes(d.size)]);
    if (d.actors && d.actors.length) meta.push(["演员", d.actors.join(" / ")]);
    $("dmeta").innerHTML = meta.map(([k, v]) => `<div class="drow"><span class="dk">${esc(k)}</span><span class="dv">${esc(String(v))}</span></div>`).join("");
    const tags = [...(d.genres || []), ...(d.tags || [])].filter((x, i, a) => x && a.indexOf(x) === i).slice(0, 14);
    $("dtags").innerHTML = tags.map(t => `<span class="tag">${esc(t)}</span>`).join("");
    $("dplot").textContent = d.plot || "（无简介）";
    const vs = d.versions || [];
    $("dvers").innerHTML = vs.length ? vs.map((v, i) => `<div class="dver ${v.current ? "cur" : ""}">
        <span class="dvlab">${esc(v.label)}</span>
        <span class="dvfile" title="${esc(v.file)}">${esc(v.file)}</span>${v.extZh ? '<span class="kb-ext">外挂字幕</span>' : ''}
        <span class="dvsize">${v.size ? fmtBytes(v.size) : (v.kind === "strm" ? "strm" : "")}${v.width ? " · " + esc(v.width) + "×" + esc(v.height) : ""}</span>
        <button class="btn" data-v="${i}">播放</button></div>`).join("") : '<div class="empty">没有找到文件</div>';
    $("dvers").querySelectorAll("button[data-v]").forEach(b => b.onclick = () => playDetailVersion(vs[+b.dataset.v]));
    $("dpath").textContent = d.folder || d.path || "";
    $("demby").href = `http://${location.hostname}:8099/web/index.html#!/item?id=${encodeURIComponent(d.id)}${deps.getSid() ? "&serverId=" + encodeURIComponent(deps.getSid()) : ""}`;
    $("dplay").disabled = false;
    $("dplay").onclick = () => { const dd = d; closeDetail(); deps.openPlayer(dd.id); };
  } catch(e){
    $("dtitle").textContent = "加载失败"; $("dplot").textContent = e.message;
  }
}

/* ---------- 文件夹库：详情 + 播放（不依赖 Emby） ---------- */
function fillDetailCommon(d){
  $("dtitle").textContent = d.name || "";
  $("dsub").textContent = [d.lib, d.year, d.premiere].filter(Boolean).join(" · ");
  if (d.backdrop){ $("dback").src = d.backdrop; $("dback").style.display = ""; }
  if (d.poster) $("dposter").src = d.poster; else $("dposter").removeAttribute("src");
  const meta = [];
  if (d.num) meta.push(["番号", d.num]);
  if (d.studio) meta.push(["片商", d.studio]);
  if (d.year) meta.push(["年份", d.year]);
  if (d.premiere) meta.push(["发行", d.premiere]);
  if (d.runtime) meta.push(["时长", d.runtime + " 分钟"]);
  if (d.width) meta.push(["分辨率", d.width + "×" + d.height]);
  if (d.size) meta.push(["大小", fmtBytes(d.size)]);
  if (d.actors && d.actors.length) meta.push(["演员", d.actors.join(" / ")]);
  $("dmeta").innerHTML = meta.map(([k, v]) => `<div class="drow"><span class="dk">${esc(k)}</span><span class="dv">${esc(String(v))}</span></div>`).join("");
  const tags = [...(d.genres || []), ...(d.tags || [])].filter((x, i, a) => x && a.indexOf(x) === i).slice(0, 14);
  $("dtags").innerHTML = tags.map(t => `<span class="tag">${esc(t)}</span>`).join("");
  $("dplot").textContent = d.plot || "（无简介）";
  const vs = d.versions || [];
  $("dvers").innerHTML = vs.length ? vs.map((v, i) => `<div class="dver ${v.current ? "cur" : ""}">
      <span class="dvlab">${esc(v.label)}</span>
      <span class="dvfile" title="${esc(v.file)}">${esc(v.file)}</span>
      <span class="dvsize">${v.size ? fmtBytes(v.size) : (v.kind === "strm" ? "strm" : "")}${v.width ? " · " + esc(v.width) + "×" + esc(v.height) : ""}</span>
      <button class="btn" data-v="${i}">播放</button></div>`).join("") : '<div class="empty">没有找到文件</div>';
  $("dvers").querySelectorAll("button[data-v]").forEach(b => b.onclick = () => playDetailVersion(vs[+b.dataset.v]));
  $("dpath").textContent = d.folder || d.path || "";
}
export async function openFolderDetail(lib, rel){
  const m = $("dmodal"); if (!m) return;
  m.classList.add("show");
  DETAIL = null;
  $("dtitle").textContent = "加载中…"; $("dsub").textContent = "";
  $("dmeta").innerHTML = ""; $("dtags").innerHTML = ""; $("dplot").textContent = "";
  $("dvers").innerHTML = ""; $("dpath").textContent = "";
  $("dposter").removeAttribute("src"); $("dback").style.display = "none"; $("dback").removeAttribute("src");
  $("dplay").disabled = true;
  $("demby").style.display = "none";
  try {
    const d = await api(`/api/lib/detail?lib=${encodeURIComponent(lib)}&rel=${encodeURIComponent(rel)}`);
    if (!m.classList.contains("show")) return;
    DETAIL = d;
    fillDetailCommon(d);
    $("dplay").disabled = false;
    $("dplay").onclick = () => { const dd = d; closeDetail(); deps.openFolderPlayer(dd.lib, dd.rel, ""); };
  } catch(e){
    $("dtitle").textContent = "加载失败"; $("dplot").textContent = e.message;
  }
}
