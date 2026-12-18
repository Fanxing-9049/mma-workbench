// @ts-nocheck
import { $, esc, fmtDur, fmtBytes, fmtNum, fmtTime, api, toast } from "../../shared/src/index";
import { initGaps, renderGaps } from "./gaps";
import { T, renderTasks, renderStatusTabs, renderChips, initTasks } from "./tasks";
import { renderActresses } from "./actresses";
import { renderData, initData } from "./data";
import { renderSettings, initSettings } from "./settings";
import { renderHistory } from "./history";
import { renderLogs } from "./logs";
import { renderEmby, stopWatchPoll, loadEmby, ELIB_CACHE, initEmby } from "./emby";
import { bindPlayer, openAdminDetail, adMdcClass, initDetail } from "./detail";
import { renderMdc, MDC_ST, openMdcDetail, closeMdcDetail, bindMdcDetail, initMdc } from "./mdc";
// Migrated from the v1 inline script; split into modules incrementally.

/* ================= base helpers ================= */


/* ================= state ================= */
let STATS = {total:0, status:{}, missing:{}, today:{}};
let CFG = null;
let CAP = {mdc:true, emby:true, version:""};
let LIBS = null;

const PAGES = {
  emby:     ["工作空间", "MMA 媒体库", renderEmby],
  history:  ["工作空间", "浏览记录", renderHistory],
  gaps:     ["工作空间", "查缺补漏", renderGaps],
  mdc:      ["MDCNG", "总览", renderMdc],
  tasks:    ["MDCNG", "刮削记录", renderTasks],
  actresses:["MDCNG", "演员管理", renderActresses],
  data:     ["系统管理", "数据源", renderData],
  settings: ["系统管理", "设置", renderSettings],
  logs:     ["系统管理", "日志", renderLogs],
};

/* ================= theme ================= */
const THM_KEY = "mma_theme";
let THM = localStorage.getItem(THM_KEY) || "system";
const _mq = window.matchMedia("(prefers-color-scheme: dark)");
function applyTheme(){
  const dark = THM === "dark" || (THM === "system" && _mq.matches);
  document.documentElement.dataset.theme = dark ? "dark" : "light";
  const s = $("thm"); if (s) s.value = THM;
}
if (_mq.addEventListener) _mq.addEventListener("change", () => { if (THM === "system") applyTheme(); });
applyTheme();

/* ================= router ================= */
function currentPage(){ const h = (location.hash || "#/emby").replace(/^#\/?/, ""); return PAGES[h] ? h : "emby"; }
const MDC_PAGES = ["mdc", "tasks", "actresses", "logs"];
function applyCapabilities(){
  const on = !!(CAP && CAP.mdc);
  document.querySelectorAll(".mdcgrp").forEach(x => { x.style.display = on ? "" : "none"; });
  if ($("ver") && CAP.version) $("ver").textContent = "v" + CAP.version;
}
function route(){
  const pg = currentPage();
  if (CAP && CAP.mdc === false && MDC_PAGES.includes(pg)){ location.hash = "#/emby"; return; }
  document.querySelectorAll(".sitem").forEach(s => s.classList.toggle("active", s.dataset.page === pg));
  if (pg !== "emby") stopWatchPoll();
  const meta = PAGES[pg];
  $("crumb").innerHTML = meta[0] ? `${meta[0]} / <b>${meta[1]}</b>` : `<b>${meta[1]}</b>`;
  window.scrollTo(0, 0);
  meta[2]();
}
document.querySelectorAll(".sitem").forEach(s => s.onclick = () => { location.hash = "#/" + s.dataset.page; });
if ($("thm")) $("thm").onchange = e => { THM = e.target.value; localStorage.setItem(THM_KEY, THM); applyTheme(); };
window.addEventListener("hashchange", route);

/* ================= topbar disk ================= */
function renderTopDisk(){
  const disks = (CFG && CFG.disks) || [];
  if (!disks.length) { $("topdisk").textContent = ""; return; }
  const d = disks[0];
  const pct = d.total ? Math.round(d.used / d.total * 100) : 0;
  $("topdisk").innerHTML = `<span>存储空间管理</span><span class="pill">已用 ${pct}% · 剩余 ${fmtBytes(d.free)}</span>`;
}

/* ================= actions ================= */
function statusClass(st){ return st === 2 ? "" : st === -1 || st === -2 ? "bad" : (st === 1 || st === 4) ? "blue" : "warn"; }

async function doAction(ids, act, btn, label){
  if (!ids.length) return;
  if (act === "restart" && ids.length > 1 && !confirm(`确定对 ${ids.length} 条记录重新刮削？`)) return;
  if (act === "delete" && !confirm(`确定删除 ${ids.length} 条 MDC 记录？\n只删 MDC 数据库里的记录（不删文件、不删媒体库）。`)) return;
  const old = btn ? btn.textContent : "";
  if (btn){ btn.disabled = true; btn.textContent = "…"; }
  try {
    const d = await api("/api/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ action: act, ids }) });
    let fail = "";
    if (d.failed && d.failed.length) fail = d.failed[0].error || d.failed[0].message || d.failed[0].body || "失败";
    if (d.details && d.details.length && d.details[0].status === "failed") fail = d.details[0].reason || "失败";
    if (fail) throw new Error(fail);
    if (act === "delete") toast(`已删除 ${d.deleted != null ? d.deleted : ids.length} 条 MDC 记录`);
    else toast(`${label || act} 已提交（${ids.length} 条）`);
    STATS = await api("/api/stats");
    setTimeout(() => route(), 800);
  } catch (e) {
    if (btn){ btn.disabled = false; btn.textContent = old; }
    toast(`${label || act} 失败：${e.message}`, true);
  }
}

/* ================= 概览 ================= */
async function ensureLibs(){
  if (LIBS) return LIBS;
  try { LIBS = await api("/api/libs"); } catch(e){ LIBS = { libraries: [] }; }
  return LIBS;
}
async function saveLibraries(libs, msg){
  try {
    const r = await api("/api/libs", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ libraries: libs }) });
    LIBS = r;
    toast(msg || "媒体库已保存");
    return true;
  } catch(e){ toast("保存失败：" + e.message, true); return false; }
}
function libManagerHtml(){
  const libs = (LIBS && LIBS.libraries) || [];
  const rows = libs.map((l, i) => `<tr data-librow="${i}" data-libname="${esc(l.name)}">
    <td style="width:34px"><span class="libdrag" data-libdrag="${i}" title="拖动排序" aria-label="拖动排序">⋮⋮</span></td>
    <td><b>${esc(l.name)}</b></td>
    <td>${l.source === "emby" ? '<span class="tag">Emby</span>' : (String(l.path || "").toLowerCase().startsWith("smb://") || String(l.path || "").startsWith("\\\\") ? '<span class="tag">SMB</span>' : '<span class="tag">文件夹</span>')}</td>
    <td style="word-break:break-all">${esc(l.path)}</td>
    <td><input type="checkbox" data-libedit="home_rail" data-i="${i}" ${l.home_rail ? "checked" : ""}></td>
    <td><input type="checkbox" data-libedit="emby_page" data-i="${i}" ${l.emby_page ? "checked" : ""} ${l.source !== "emby" ? "disabled title=\"仅 Emby 库可用\"" : ""}></td>
    <td style="white-space:nowrap"><button class="btn" data-libpath="${i}">改路径</button> <button class="btn" data-libdel="${i}" style="color:var(--bad)">删除</button></td></tr>`).join("");
  return `<div class="panel" id="mediaLibPanel">
    <h3>媒体库管理 <span style="color:var(--dim2);font-weight:400">· 共 ${libs.length} 个 · 拖动左侧 ⋮⋮ 调整库顺序</span></h3>
    <div class="tblwrap"><table class="tbl"><thead><tr><th style="width:34px"></th><th>名称</th><th>类型</th><th>访问路径</th><th>首页轮播</th><th>Emby 页</th><th></th></tr></thead>
      <tbody>${rows || '<tr><td colspan="7" class="sub">还没有媒体库</td></tr>'}</tbody></table></div>
    <h3 style="margin-top:16px">添加媒体库</h3>
    <div style="display:flex;flex-wrap:wrap;gap:8px;align-items:center">
      <input id="libNewName" class="search" placeholder="名称，如 我的收藏" style="width:150px">
      <select id="libNewSrc" class="sel"><option value="local">本地库</option><option value="smb">SMB 共享</option></select>
      <input id="libNewPath" class="search" placeholder="文件夹路径，或 smb://user:pass@host/share/sub" style="width:380px">
      <button class="btn" id="libNewBrowse">浏览…</button>
      <label style="font-size:12.5px;display:inline-flex;align-items:center;gap:4px"><input type="checkbox" id="libNewHome" checked>首页轮播</label>
      <label style="font-size:12.5px;display:inline-flex;align-items:center;gap:4px"><input type="checkbox" id="libNewEmby" checked>Emby 页</label>
      <button class="btn primary" id="libNewAdd">添加</button>
    </div>
    <div class="sub" style="margin-top:8px">本地库直接输入路径，或点「浏览…」选择目录；保存后会自动同步索引库并扫描新增/改路径的库。SMB 共享填 smb://用户:pass@主机/共享名/子目录（也支持 \\主机\共享名\子目录）；账号也可写到 mma_system.json 的 smb_user / smb_pass / smb_domain。扫到 .strm/.mp4/.mkv 等视频的目录即算一部，读同目录 .nfo 的 title/plot 和 poster/folder/cover 图。</div>
  </div>`;
}
let FM = { path: "", parent: "", roots: [], onPick: null };
async function fmLoad(root){
  try {
    const d = await api("/api/fs/list?root=" + encodeURIComponent(root || "/"));
    if (d.error){ toast(d.error, true); return; }
    FM.path = d.path; FM.parent = d.parent || ""; FM.roots = d.roots || [];
    $("fmPath").textContent = d.path;
    $("fmRoots").innerHTML = FM.roots.map(r => `<button class="btn" data-froot="${esc(r.path)}" style="${r.path === d.path ? "border-color:var(--accent);color:var(--accent)" : ""}">${esc(r.name)} <span style="opacity:.6">${esc(r.path)}</span></button>`).join("");
    $("fmRoots").querySelectorAll("[data-froot]").forEach(b => b.onclick = () => fmLoad(b.dataset.froot));
    const es = d.entries || [];
    $("fmList").innerHTML = es.length ? es.map(e => `<div class="fmrow" data-fpath="${esc(e.path)}" style="display:flex;align-items:center;gap:8px;padding:7px 10px;cursor:pointer;border-bottom:1px solid var(--line2)"><span>📁</span><span style="flex:1;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">${esc(e.name)}</span><span style="color:var(--dim2);font-size:11.5px">进入 ›</span></div>`).join("") : '<div class="empty">没有子文件夹</div>';
    $("fmList").querySelectorAll(".fmrow").forEach(r => r.onclick = () => fmLoad(r.dataset.fpath));
    $("fmup").disabled = !FM.parent;
  } catch(e){ toast("读取目录失败：" + e.message, true); }
}
function openFolderPicker(opts){
  FM.onPick = opts.onPick;
  $("fmodal").classList.add("show");
  let start = opts.path || "/";
  fmLoad(start);
}
function wireFolderPicker(){
  if ($("fmclose")) $("fmclose").onclick = () => $("fmodal").classList.remove("show");
  if ($("fmcancel")) $("fmcancel").onclick = () => $("fmodal").classList.remove("show");
  if ($("fmup")) $("fmup").onclick = () => { if (FM.parent) fmLoad(FM.parent); };
  if ($("fmok")) $("fmok").onclick = () => {
    const cb = FM.onPick; $("fmodal").classList.remove("show");
    if (cb) cb(FM.path);
  };
}

function wireLibDrag(panel){
  if (!panel) return;
  const tbody = panel.querySelector("tbody");
  if (!tbody) return;
  let drag = null;
  function cleanup(){
    if (!drag) return;
    document.removeEventListener("pointermove", onMove, true);
    document.removeEventListener("pointerup", onUp, true);
    document.removeEventListener("pointercancel", onCancel, true);
    try { drag.handle.releasePointerCapture(drag.pointerId); } catch(_){}
    drag.tr.classList.remove("libdragging");
    drag = null;
  }
  async function finish(commit){
    if (!drag) return;
    const names = [...tbody.querySelectorAll("tr[data-libname]")].map(r => r.dataset.libname);
    cleanup();
    if (!commit){ renderSettings(); return; }
    const oldLibs = (LIBS && LIBS.libraries) || [];
    const oldNames = oldLibs.map(x => x.name);
    if (names.join("\u0001") === oldNames.join("\u0001")) return;
    const byName = {};
    oldLibs.forEach(l => { byName[l.name] = l; });
    const nextLibs = names.map(n => byName[n]).filter(Boolean);
    if (nextLibs.length !== oldLibs.length){ renderSettings(); return; }
    LIBS = Object.assign({}, LIBS, { libraries: nextLibs });
    try {
      const r = await api("/api/libs/reorder", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ names }) });
      LIBS = r;
      toast("已保存媒体库顺序");
      renderSettings();
    } catch(e){
      LIBS = Object.assign({}, LIBS, { libraries: oldLibs });
      toast("保存库顺序失败：" + (e.message || e), true);
      renderSettings();
    }
  }
  function onMove(e){
    if (!drag) return;
    if (drag.pointerId != null && e.pointerId != null && e.pointerId !== drag.pointerId) return;
    e.preventDefault();
    const el = document.elementFromPoint(e.clientX, e.clientY);
    const over = el && el.closest && el.closest("tr[data-libname]");
    if (!over || over === drag.tr || over.parentNode !== tbody) return;
    const rect = over.getBoundingClientRect();
    if (e.clientY < rect.top + rect.height / 2) tbody.insertBefore(drag.tr, over);
    else tbody.insertBefore(drag.tr, over.nextSibling);
  }
  function onUp(e){
    if (!drag) return;
    if (drag.pointerId != null && e.pointerId != null && e.pointerId !== drag.pointerId) return;
    finish(true);
  }
  function onCancel(e){
    if (!drag) return;
    if (drag.pointerId != null && e.pointerId != null && e.pointerId !== drag.pointerId) return;
    finish(false);
  }
  panel.querySelectorAll("[data-libdrag]").forEach(handle => {
    handle.addEventListener("pointerdown", e => {
      if (e.button !== undefined && e.button !== 0) return;
      const tr = handle.closest("tr[data-libname]");
      if (!tr) return;
      if (drag) cleanup();
      e.preventDefault();
      e.stopPropagation();
      drag = { handle, tr, pointerId: e.pointerId };
      tr.classList.add("libdragging");
      document.addEventListener("pointermove", onMove, true);
      document.addEventListener("pointerup", onUp, true);
      document.addEventListener("pointercancel", onCancel, true);
      try { handle.setPointerCapture(e.pointerId); } catch(_){}
    });
  });
}

function wireLibManager(){
  const libs = () => ((LIBS && LIBS.libraries) || []).map(x => Object.assign({}, x));
  const panel = $("mediaLibPanel");
  if (!panel) return;
  panel.querySelectorAll('[data-libedit]').forEach(cb => cb.onchange = async () => {
    const arr = libs(); const i = +cb.dataset.i;
    arr[i][cb.dataset.libedit] = cb.checked;
    await saveLibraries(arr, "已更新 " + arr[i].name);
  });
  panel.querySelectorAll('[data-libpath]').forEach(b => b.onclick = () => {
    const arr = libs(); const i = +b.dataset.libpath;
    const cur = arr[i].path || "";
    if (String(cur).toLowerCase().startsWith("smb://") || String(cur).startsWith("\\\\")) {
      const p = prompt("SMB 路径（如 smb://user:pass@192.168.1.10/share/目录）", cur);
      if (p === null) return;
      (async () => {
        const a2 = libs(); a2[i].path = p.trim();
        if (await saveLibraries(a2, "已更新路径 " + a2[i].name)) renderSettings();
      })();
      return;
    }
    openFolderPicker({ mode: arr[i].source, path: cur, onPick: async (p) => {
      const a2 = libs(); a2[i].path = p;
      if (await saveLibraries(a2, "已更新路径 " + a2[i].name)) renderSettings();
    }});
  });
  panel.querySelectorAll('[data-libdel]').forEach(b => b.onclick = async () => {
    const arr = libs(); const i = +b.dataset.libdel;
    const nm = arr[i] ? arr[i].name : "";
    if (!confirm(`删除媒体库「${nm}」？（只删配置，不动文件）`)) return;
    arr.splice(i, 1);
    if (await saveLibraries(arr, "已删除 " + nm)) renderSettings();
  });
  if ($("libNewBrowse")) $("libNewBrowse").onclick = () => {
    openFolderPicker({ mode: $("libNewSrc").value, path: $("libNewPath").value, onPick: (p) => { $("libNewPath").value = p; } });
  };

  if ($("libNewAdd")) $("libNewAdd").onclick = async () => {
    const arr = libs();
    const name = $("libNewName").value.trim();
    const src = $("libNewSrc").value;
    const path = $("libNewPath").value.trim();
    if (!name || !path){ toast("名称和路径都要填", true); return; }
    if (arr.some(x => x.name === name)){ toast("名称已存在", true); return; }
    arr.push({ name, source: src === "smb" ? "folder" : src, path, home_rail: $("libNewHome").checked, emby_page: src === "emby" && $("libNewEmby").checked });
    if (await saveLibraries(arr, "已添加 " + name)) renderSettings();
  };
  wireLibDrag(panel);
}

initMdc({
  doAction,
  statusClass,
  currentPage,
});
initDetail({
  getCap: () => CAP,
  getMdcSt: () => MDC_ST,
  openMdcDetail,
  closeMdcDetail,
});
bindPlayer();
bindMdcDetail();
initEmby({
  getCap: () => CAP,
  getLibs: () => LIBS,
  currentPage,
  ensureLibs,
  saveLibraries,
  openAdminDetail,
  adMdcClass,
  getMdcSt: () => MDC_ST,
});
initSettings({
  getCap: () => CAP,
  getStats: () => STATS,
  setStats: (s: any) => { STATS = s; },
  applyCapabilities,
  currentPage,
  isMdcPage: (p: string) => MDC_PAGES.includes(p),
  ensureLibs,
  libManagerHtml,
  wireLibManager,
});
initTasks({
  getStats: () => STATS,
  doAction,
  loadStats,
  statusClass,
  openMdcDetail,
});
initData({
  setCfg: (d: any) => { CFG = d; },
  renderTopDisk,
});
initGaps({
  currentPage,
  ensureLibs,
  getLibs: () => LIBS,
  openDetail: openAdminDetail,
});
/* ================= boot ================= */
async function loadStats(){ try { STATS = await api("/api/stats"); } catch(e){} }
(async () => {
  try {
    const cap = await api("/api/capabilities");
    CAP = Object.assign({ mdc:true, emby:true }, cap);
  } catch(e){}
  applyCapabilities();
  wireFolderPicker();
  route();
  initRealtime();
  if (CAP.mdc) loadStats().then(() => {
    if (currentPage() === "tasks"){ renderStatusTabs(); renderChips(); }
  });
  api("/api/config").then(d => { CFG = d; renderTopDisk(); }).catch(() => {});
})();
function initRealtime(){
  if (!window.EventSource) return;
  let es;
  try { es = new EventSource("/api/events"); } catch(e){ return; }
  let t = null;
  es.addEventListener("item", () => {
    clearTimeout(t);
    t = setTimeout(() => {
      const pg = currentPage();
      const sy = window.scrollY;
      ELIB_CACHE.clear();
      route();
      setTimeout(() => window.scrollTo(0, sy), 400);
      if (pg === "overview" || pg === "emby") setTimeout(() => window.scrollTo(0, sy), 1200);
    }, 800);
  });
}
