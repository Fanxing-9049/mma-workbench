// @ts-nocheck
/* ================= base helpers ================= */
const $ = id => document.getElementById(id);
const esc = s => String(s == null ? "" : s).replace(/[&<>"]/g, c => ({"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;"}[c]));
const fmtDur = d => d == null ? "" : (d >= 60 ? (d/60).toFixed(1) + "m" : d.toFixed(1) + "s");
const fmtBytes = b => { if (b == null) return "—"; const u = ["B","KB","MB","GB","TB"]; let i = 0, v = b; while (v >= 1024 && i < u.length - 1){ v /= 1024; i++; } return (i === 0 ? v : v.toFixed(1)) + " " + u[i]; };
const fmtNum = n => n == null ? "—" : Number(n).toLocaleString("en-US");
const fmtTime = s => s ? String(s).replace("T", " ").slice(5, 19) : "";
/* ---------- 服务端登录 ---------- */
(function(){
  const gate = $("loginGate"), form = $("loginForm"), err = $("lgErr");
  if (!gate || !form) return;
  form.addEventListener("submit", async e => {
    e.preventDefault();
    const u = $("lgUser").value.trim(), p = $("lgPass").value;
    const btn = form.querySelector("button[type=submit]");
    if (err) err.classList.remove("show");
    if (btn) btn.disabled = true;
    try {
      const r = await fetch("/api/login", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({user: u, pass: p})
      });
      const d = await r.json().catch(() => ({}));
      if (!r.ok || !d.ok) throw new Error(d.error || "用户名或密码错误");
      location.reload();
    } catch (ex) {
      if (err){ err.textContent = ex.message || "用户名或密码错误"; err.classList.add("show"); }
      if (btn) btn.disabled = false;
      $("lgPass").focus(); $("lgPass").select();
    }
  });
})();
async function api(url, opt){ const r = await fetch(url, opt); const d = await r.json().catch(() => ({})); if (!r.ok) throw new Error(d.message || d.error || ("HTTP " + r.status)); return d; }

let toastTimer;
function toast(msg, bad){
  const t = $("toast"); t.textContent = msg; t.className = "toast show" + (bad ? " bad" : "");
  clearTimeout(toastTimer); toastTimer = setTimeout(() => t.className = "toast", 3000);
}

/* ================= state ================= */
let STATS = {total:0, status:{}, missing:{}, today:{}};
let CFG = null;
let CAP = {mdc:true, emby:true, version:""};
let LIBS = null;
const T = { status:"all", filter:"all", q:"", page:1, size:30, view:"card", selected:new Set(), items:[], total:0 };
const A = { q:"", page:1, size:48 };
const L = { level:"all", tid:"", page:1, size:50 };

const PAGES = {
  overview: ["", "首页", renderOverview],
  favorites:["", "收藏", renderFavorites],
  continue: ["", "继续播放", renderContinue],
  emby:     ["工作空间", "Emby 媒体库", renderEmby],
  mdc:      ["MDCNG", "总览", renderMdc],
  tasks:    ["MDCNG", "刮削记录", renderTasks],
  actresses:["MDCNG", "演员管理", renderActresses],
  data:     ["系统管理", "数据源", renderData],
  settings: ["系统管理", "设置", renderSettings],
  logs:     ["系统管理", "日志", renderLogs],
  lib:      ["首页", "媒体库", renderLib],
  movie:    ["", "详情", renderMovie],
  search:   ["", "搜索", renderSearch],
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
function currentPage(){ const h = (location.hash || "#/overview").replace(/^#\/?/, ""); if (h.startsWith("lib/")) return "lib"; if (h.startsWith("movie/")) return "movie"; if (h.startsWith("search/")) return "search"; return PAGES[h] ? h : "overview"; }
function currentMovieRoute(){
  const h = (location.hash || "").replace(/^#\/?/, "");
  if (!h.startsWith("movie/")) return { id:"", view:"home", season:null, episode:null };
  const parts = h.slice(6).split("/");
  let id = parts[0] || "";
  try { id = decodeURIComponent(id); } catch(e){}
  if (parts[1] === "season" && parts[2] !== undefined && parts[2] !== ""){
    const s = parseInt(parts[2], 10);
    if (!isNaN(s)) return { id, view:"season", season:s, episode:null };
  }
  if (parts[1] === "episode" && parts[2] !== undefined && parts[3] !== undefined){
    const s = parseInt(parts[2], 10), e = parseInt(parts[3], 10);
    if (!isNaN(s) && !isNaN(e)) return { id, view:"episode", season:s, episode:e };
  }
  return { id, view:"home", season:null, episode:null };
}
function currentMovieId(){ return currentMovieRoute().id; }
function currentLib(){ const h = (location.hash || "").replace(/^#\/?/, ""); if (!h.startsWith("lib/")) return ""; try { return decodeURIComponent(h.slice(4)); } catch(e){ return ""; } }
function currentSearchTerm(){ const h = (location.hash || "").replace(/^#\/?/, ""); if (!h.startsWith("search/")) return ""; try { return decodeURIComponent(h.slice(7)); } catch(e){ return ""; } }
const MDC_PAGES = ["mdc", "tasks", "actresses", "logs"];
function applyCapabilities(){
  const on = !!(CAP && CAP.mdc);
  document.querySelectorAll(".mdcgrp").forEach(x => { x.style.display = on ? "" : "none"; });
  if ($("ver") && CAP.version) $("ver").textContent = "v" + CAP.version;
}
function route(){
  const pg = currentPage();
  document.body.classList.toggle("pg-overview", pg === "overview");
  document.body.classList.toggle("pg-movie", pg === "movie");
  if (CAP && CAP.mdc === false && MDC_PAGES.includes(pg)){ location.hash = "#/overview"; return; }
  document.querySelectorAll(".sitem").forEach(s => s.classList.toggle("active", s.dataset.page === pg));
  const meta = PAGES[pg];
  const mlabel = pg === "lib" ? (currentLib() || "媒体库") : meta[1];
  $("crumb").innerHTML = meta[0] ? `${meta[0]} / <b>${esc(mlabel)}</b>` : `<b>${esc(mlabel)}</b>`;
  window.scrollTo(0, 0);
  meta[2]();
}
document.querySelectorAll(".sitem").forEach(s => s.onclick = () => { location.hash = "#/" + s.dataset.page; });
if ($("thm")) $("thm").onchange = e => { THM = e.target.value; localStorage.setItem(THM_KEY, THM); applyTheme(); };
window.addEventListener("hashchange", route);
const _nsb = $("navSearchBtn"), _nsp = $("searchPop"), _nsi = $("navSearchInput");
function closeSearchPop(){ if(_nsp) _nsp.classList.remove("open"); if(_nsb) _nsb.classList.remove("open"); }
if (_nsb && _nsp && _nsi){
  _nsb.addEventListener("click", () => {
    const open = !_nsp.classList.contains("open");
    _nsp.classList.toggle("open", open);
    _nsb.classList.toggle("open", open);
    if (open){ _nsi.value = currentSearchTerm() || ""; setTimeout(() => _nsi.focus(), 30); }
  });
  _nsi.addEventListener("keydown", e => {
    if (e.key === "Enter"){
      e.preventDefault();
      const q = _nsi.value.trim();
      if (!q) return;
      closeSearchPop();
      location.hash = "#/search/" + encodeURIComponent(q);
    } else if (e.key === "Escape"){ closeSearchPop(); _nsb.focus(); }
  });
  document.addEventListener("mousedown", e => {
    if (!_nsp.contains(e.target) && !_nsb.contains(e.target)) closeSearchPop();
  });
}

/* ================= custom page scrollbar ================= */
const _ps = $("pageScroll"), _pst = $("pageScrollThumb");
let _psDrag = false, _psStartY = 0, _psStartTop = 0, _psThumbH = 0;
function psUpdate(){
  if (!_ps || !_pst) return;
  const doc = document.documentElement;
  const sh = doc.scrollHeight, ch = window.innerHeight;
  if (sh <= ch + 2){ _ps.classList.remove("show"); return; }
  _ps.classList.add("show");
  _psThumbH = Math.max(32, Math.round(ch * ch / sh));
  _pst.style.height = _psThumbH + "px";
  const maxScroll = sh - ch, maxTop = ch - _psThumbH;
  const top = maxScroll > 0 ? (window.scrollY / maxScroll) * maxTop : 0;
  _pst.style.top = Math.round(Math.max(0, Math.min(maxTop, top))) + "px";
}
if (_ps && _pst){
  window.addEventListener("scroll", psUpdate, {passive:true});
  window.addEventListener("resize", psUpdate);
  window.addEventListener("load", psUpdate);
  document.addEventListener("load", psUpdate, true);
  _pst.addEventListener("mousedown", e => {
    e.preventDefault(); e.stopPropagation();
    _psDrag = true; _psStartY = e.clientY;
    _psStartTop = parseFloat(_pst.style.top) || 0;
    _ps.classList.add("drag");
    document.body.style.userSelect = "none";
  });
  window.addEventListener("mousemove", e => {
    if (!_psDrag) return;
    const doc = document.documentElement, sh = doc.scrollHeight, ch = window.innerHeight;
    const maxTop = ch - _psThumbH;
    if (maxTop <= 0) return;
    const top = Math.max(0, Math.min(maxTop, _psStartTop + (e.clientY - _psStartY)));
    window.scrollTo(0, (top / maxTop) * (sh - ch));
  });
  window.addEventListener("mouseup", () => {
    if (!_psDrag) return;
    _psDrag = false; _ps.classList.remove("drag");
    document.body.style.userSelect = "";
  });
  _ps.addEventListener("mousedown", e => {
    if (e.target !== _ps) return;
    const r = _ps.getBoundingClientRect();
    const y = e.clientY - r.top;
    const doc = document.documentElement, sh = doc.scrollHeight, ch = window.innerHeight;
    const maxTop = ch - _psThumbH;
    if (maxTop <= 0) return;
    const ratio = Math.max(0, Math.min(1, (y - _psThumbH / 2) / maxTop));
    window.scrollTo(0, ratio * (sh - ch));
  });
  if (window.MutationObserver){
    const _mc = $("content");
    if (_mc) new MutationObserver(() => setTimeout(psUpdate, 80)).observe(_mc, {childList:true, subtree:true});
  }
  setTimeout(psUpdate, 300);
}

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
    <td><span class="libdrag" data-libdrag="${i}" title="拖动排序" aria-label="拖动排序">⋮⋮</span></td>
    <td><b>${esc(l.name)}</b></td>
    <td>${l.source === "emby" ? '<span class="tag">Emby</span>' : (l.source === "local" ? '<span class="tag">本地库</span>' : '<span class="tag">文件夹</span>')}</td>
    <td style="word-break:break-all">${esc(l.path)}</td>
    <td><input type="checkbox" data-libedit="home_rail" data-i="${i}" ${l.home_rail ? "checked" : ""}></td>
    <td><input type="checkbox" data-libedit="emby_page" data-i="${i}" ${l.emby_page ? "checked" : ""} ${l.source !== "emby" ? "disabled title=\"仅 Emby 库可用\"" : ""}></td>
    <td style="white-space:nowrap"><button class="btn" data-libpath="${i}">改路径</button> <button class="btn" data-libdel="${i}" style="color:var(--bad)">删除</button></td></tr>`).join("");
  return `<div class="panel" id="mediaLibPanel">
    <h3>媒体库管理 <span style="color:var(--dim2);font-weight:400">· 共 ${libs.length} 个 · 拖动左侧 ⋮⋮ 调整库顺序</span></h3>
    <div class="tblwrap"><table class="tbl"><thead><tr><th style="width:28px"></th><th>名称</th><th>类型</th><th>访问路径</th><th>首页轮播</th><th>Emby 页</th><th></th></tr></thead>
      <tbody>${rows || '<tr><td colspan="7" class="sub">还没有媒体库：在下方「添加媒体库」选「本地库」并点「浏览…」选到视频根目录即可，不需要 Emby。</td></tr>'}</tbody></table></div>
    <h3 style="margin-top:16px">添加媒体库</h3>
    <div style="display:flex;flex-wrap:wrap;gap:8px;align-items:center">
      <input id="libNewName" class="search" placeholder="名称，如 我的收藏" style="width:150px">
      <select id="libNewSrc" class="sel"><option value="local">本地库</option><option value="emby">Emby 库</option><option value="folder">文件夹</option></select>
      <input id="libNewPath" class="search" placeholder="点「浏览…」选择文件夹" readonly style="width:300px;cursor:pointer">
      <button class="btn" id="libNewBrowse">浏览…</button>
      <label style="font-size:12.5px;display:inline-flex;align-items:center;gap:4px"><input type="checkbox" id="libNewHome" checked>首页轮播</label>
      <label style="font-size:12.5px;display:inline-flex;align-items:center;gap:4px"><input type="checkbox" id="libNewEmby" checked>Emby 页</label>
      <button class="btn primary" id="libNewAdd">添加</button>
    </div>
    <div class="sub" style="margin-top:8px">点「浏览…」按目录树选文件夹（和 MDCNG 一样从 /av1、/av、/av2 挂载点进入）。Emby 库选 /av1 里的目录会自动转成 Emby 路径 /Media/115/...；文件夹库扫到 .strm/.mp4/.mkv 等视频的目录即算一部，读同目录 .nfo 的 title/plot 和 poster/folder/cover 图。</div>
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
  let start = opts.path || "";
  if (opts.mode === "emby"){
    if (start.startsWith("/Media/115/")) start = "/av1" + start.slice("/Media/115".length);
    else if (!start.startsWith("/av1")) start = "/av1";
  }
  if (!start) start = "/av1";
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
  wireLibDrag(panel);
  panel.querySelectorAll('[data-libedit]').forEach(cb => cb.onchange = async () => {
    const arr = libs(); const i = +cb.dataset.i;
    arr[i][cb.dataset.libedit] = cb.checked;
    await saveLibraries(arr, "已更新 " + arr[i].name);
  });
  panel.querySelectorAll('[data-libpath]').forEach(b => b.onclick = () => {
    const arr = libs(); const i = +b.dataset.libpath;
    openFolderPicker({ mode: arr[i].source, path: arr[i].path, onPick: async (p) => {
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
  if ($("libNewPath")) $("libNewPath").onclick = () => { if ($("libNewBrowse")) $("libNewBrowse").click(); };
  if ($("libNewAdd")) $("libNewAdd").onclick = async () => {
    const arr = libs();
    const name = $("libNewName").value.trim();
    const src = $("libNewSrc").value;
    const path = $("libNewPath").value.trim();
    if (!name || !path){ toast("名称和路径都要填", true); return; }
    if (arr.some(x => x.name === name)){ toast("名称已存在", true); return; }
    arr.push({ name, source: src, path, home_rail: $("libNewHome").checked, emby_page: src === "emby" && $("libNewEmby").checked });
    if (await saveLibraries(arr, "已添加 " + name)) renderSettings();
  };
}

let LIBSTATE = null;
const LIBCACHE = new Map();
let LIBCARD_STYLE = "emby";
function libCardTitle(it){
  const raw = String(it.name || "(无名称)");
  const num = String(it.num || "");
  if (num && raw.toUpperCase().startsWith(num.toUpperCase())){
    const rest = raw.slice(num.length).replace(/^[\s\-_:：·]+/, "");
    if (rest) return rest;
  }
  return raw;
}
function libCardAttrs(it, st){
  if (!it.id && it.rel !== undefined){
    return `href="#" data-rel="${esc(it.rel)}" data-lib="${esc(st.lib)}"`;
  }
  if (it.id){
    return `href="#/movie/${encodeURIComponent(it.id)}" data-id="${esc(it.id)}"`;
  }
  return `href="${esc(it.poster || "#")}" target="_blank" rel="noopener"`;
}
function libCardFields(){
  const raw = CAP && CAP.lib_card_fields != null ? String(CAP.lib_card_fields) : "num,title,date";
  return new Set(raw.split(",").map(x => x.trim()).filter(Boolean));
}
function libCardDate(it){
  const p = String(it.premiere || "").trim();
  if (p && p !== "0000-00-00") return p;
  const y = Number(it.year || 0);
  return y > 0 ? String(y) : "";
}
function libCardHome(it, st){
  const p = it.poster || "";
  const img = p ? `<img src="${esc(p)}" loading="lazy" alt="" draggable="false">` : '<div class="libnoimg">无海报</div>';
  const num = String(it.num || "");
  const title = libCardTitle(it);
  return `<a class="lcard lcard-home" ${libCardAttrs(it, st)} title="${esc(it.name || "(无名称)")}"><div class="rimg">${img}<span class="rcap">${num ? `<span class="rnum">${esc(num)}</span>` : ""}<span class="rtitle">${esc(title)}</span></span></div></a>`;
}
function libCardEmby(it, st){
  const p = it.poster || "";
  const img = p ? `<img src="${esc(p)}" loading="lazy" alt="" draggable="false">` : '<div class="libnoimg">无海报</div>';
  const f = libCardFields();
  const num = String(it.num || "").trim();
  const title = libCardTitle(it);
  const parts = [];
  if (f.has("num") && num) parts.push(`<span class="rnum">${esc(num)}</span>`);
  if (f.has("title")) parts.push(`<span class="rtitle">${esc(title)}</span>`);
  const line1 = parts.length ? `<div class="rline1">${parts.join("")}</div>` : "";
  const line2 = f.has("date") ? `<div class="rdate">${esc(libCardDate(it) || "—")}</div>` : "";
  return `<a class="lcard lcard-emby" ${libCardAttrs(it, st)} title="${esc(it.name || "(无名称)")}"><div class="rimg">${img}</div><div class="rbody">${line1}${line2}</div></a>`;
}
function libCardForLib(it, st){
  return libCardEmby(it, st);
}
function libStyleSync(){
  const bar = $("libStyleBar"); if (!bar) return;
  bar.querySelectorAll("[data-cardstyle]").forEach(b => {
    const on = b.dataset.cardstyle === LIBCARD_STYLE;
    b.classList.toggle("on", on);
    b.setAttribute("aria-pressed", on ? "true" : "false");
  });
  const grid = $("libGrid");
  if (grid){
    grid.classList.toggle("style-home", LIBCARD_STYLE === "home");
    grid.classList.toggle("style-emby", LIBCARD_STYLE === "emby");
  }
}
function libStyleSet(style){
  LIBCARD_STYLE = style === "emby" ? "emby" : "home";
  try { localStorage.setItem("mma_libcard_style", LIBCARD_STYLE); } catch(e){}
  libStyleSync();
  const grid = $("libGrid");
  if (grid && LIBSTATE && LIBSTATE.items){
    grid.innerHTML = LIBSTATE.items.map(it => libCardForLib(it, LIBSTATE)).join("");
  }
}
function libCard(it, st){
  if (!it.id && it.rel !== undefined){
    const p = it.poster || "";
    return `<a class="lcard" href="#" data-rel="${esc(it.rel)}" data-lib="${esc(st.lib)}" title="${esc(it.name)}"><div class="rimg">${p ? `<img src="${esc(p)}" loading="lazy" alt="" draggable="false">` : ""}${it.num ? `<span class="rnumtag">${esc(it.num)}</span>` : `<span class="rlib">${esc(it.lib || st.lib)}</span>`}</div><div class="rtitle">${esc(it.name || "(无名称)")}</div></a>`;
  }
  const url = it.id ? `http://${location.hostname}:8099/web/index.html#!/item?id=${encodeURIComponent(it.id)}${st.sid ? "&serverId=" + encodeURIComponent(st.sid) : ""}` : (it.poster || "#");
  const pa = it.id ? `data-id="${esc(it.id)}" data-url="${esc(url)}"` : `target="_blank" rel="noopener"`;
  return `<a class="lcard" href="${esc(url)}" ${pa} title="${esc(it.name)}"><div class="rimg">${it.poster ? `<img src="${esc(it.poster)}" loading="lazy" alt="" draggable="false">` : ""}${it.num ? `<span class="rnumtag">${esc(it.num)}</span>` : `<span class="rlib">${esc(it.lib || st.lib)}</span>`}</div><div class="rtitle">${esc(it.name || "(无名称)")}</div></a>`;
}
function libRenderChrome(st){
  const sub = $("libSub");
  if (sub) sub.textContent = `${fmtNum(st.total)} 部 · 已加载 ${fmtNum(st.loaded)} 部` + (st.folder ? " · 文件夹库" : " · Emby 库");
  const more = $("libMore");
  if (more){
    more.innerHTML = st.done ? (st.total ? '<span style="color:var(--dim2);font-size:12px">已全部加载</span>' : "")
      : `<button class="btn" id="libMoreBtn">加载更多（剩余 ${fmtNum(Math.max(0, st.total - st.loaded))}）</button>`;
    const mb = $("libMoreBtn"); if (mb) mb.onclick = () => libLoadNext(false);
  }
}
async function libLoadNext(reset){
  const st = LIBSTATE; if (!st || st.loading || (!reset && st.done)) return;
  st.loading = true;
  const page = reset ? 1 : st.page + 1;
  const more = $("libMore");
  if (more) more.innerHTML = '<span style="color:var(--dim2);font-size:12px">加载中…</span>';
  try {
    const d = st.folder
      ? await api(`/api/lib/items?lib=${encodeURIComponent(st.lib)}&page=${page}&size=${st.size}`)
      : await api(`/api/emby/items?lib=${encodeURIComponent(st.lib)}&filter=all&q=&page=${page}&size=${st.size}`);
    if (!LIBSTATE || LIBSTATE !== st) return;
    const items = d.items || [];
    if (reset){ st.sid = d.sid || ""; st.items = []; }
    const wrap = $("libGrid"); if (!wrap) return;
    if (reset) wrap.innerHTML = "";
    if (!items.length && reset) wrap.innerHTML = '<div class="empty" style="grid-column:1/-1">这个库没有内容</div>';
    else if (items.length) wrap.insertAdjacentHTML("beforeend", items.map(it => libCardForLib(it, st)).join(""));
    st.items = (st.items || []).concat(items);
    st.page = page;
    st.total = d.total || 0;
    st.loaded = st.items.length;
    st.done = st.loaded >= st.total || items.length < st.size;
    LIBCACHE.set(st.lib, { t: Date.now(), items: st.items, total: st.total, sid: st.sid, folder: st.folder, page: st.page, done: st.done });
    libRenderChrome(st);
  } catch(e){
    if (more) more.innerHTML = `<span style="color:var(--bad);font-size:12px">加载失败：${esc(e.message)}</span>`;
  } finally {
    st.loading = false;
  }
}
function libScroll(){
  if (currentPage() !== "lib" || !LIBSTATE || LIBSTATE.done || LIBSTATE.loading) return;
  const el = document.scrollingElement || document.documentElement;
  if (el.scrollTop + window.innerHeight >= el.scrollHeight - 300) libLoadNext(false);
}
window.addEventListener("scroll", libScroll, { passive: true });

/* ================= 影片详情页 ================= */
let MV_STATE = null;
let SERIES_STATE = null;
/* ================= 剧集：Emby 风格三层（剧集 / 季 / 单集） ================= */
function seriesSeasonLabel(s){ return Number(s) === 0 ? "特别篇" : "第" + Number(s) + "季"; }
function seriesBaseName(f){ return String(f || "").split("/").pop(); }
function seriesGroups(d){
  const map = new Map();
  for (const v of (d.versions || [])){
    const s = Number(v.season);
    const k = isNaN(s) ? 0 : s;
    if (!map.has(k)) map.set(k, []);
    map.get(k).push(v);
  }
  return [...map.entries()].sort((a, b) => {
    const ka = a[0] === 0 ? 1e9 : a[0], kb = b[0] === 0 ? 1e9 : b[0];
    return ka - kb;
  }).map(([season, versions]) => ({ season, versions }));
}
function seriesThumb(d, v){
  if (v && v.poster && v.poster_scope === "version") return v.poster;
  return d.backdrop || d.poster || "";
}
function seriesFileMeta(v){
  const parts = [];
  if (v && v.width && v.height) parts.push(v.width + "×" + v.height);
  if (v && v.size) parts.push(fmtBytes(v.size));
  if (v && v.kind) parts.push(String(v.kind).toUpperCase());
  if (v && v.extZh) parts.push("外挂字幕");
  return parts.join(" · ");
}
function seriesSeasonRoute(id, s){ return "#/movie/" + encodeURIComponent(id) + "/season/" + Number(s); }
function seriesEpisodeRoute(id, v){
  return "#/movie/" + encodeURIComponent(id) + "/episode/" + Number(v.season || 0) + "/" + Number(v.episode || 0);
}
function seriesPlayVersion(d, v){
  if (!v){ openPlayer(d.id); return; }
  if (String(v.id) !== String(d.id)) openPlayer(v.id);
  else if (v.file) openPlayer(d.id, "", v.file);
  else openPlayer(d.id);
}
function seriesBindActions(d, root, rerender){
  const fav = root.querySelector("[data-se-fav]");
  const wch = root.querySelector("[data-se-watched]");
  const paint = (btn, on, onHtml, offHtml) => {
    if (!btn) return;
    btn.classList.toggle("on", !!on);
    btn.innerHTML = on ? onHtml : offHtml;
  };
  paint(fav, d.favorite, "✓ 已收藏", "＋ 收藏");
  paint(wch, d.played, "● 已看", "○ 标为已看");
  const toggle = async (btn, onAct, act, onHtml, offHtml, key) => {
    if (!btn || btn.disabled) return;
    const on = !!d[key];
    btn.disabled = true;
    try {
      await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id:d.id, action: on ? onAct : act }) });
      d[key] = !on;
      if (key === "played" && d.episode_mode){
        (d.versions || []).forEach(v => {
          v.played = d.played;
          if (d.played){ v.progress_ms = 0; v.progress_pct = 0; }
        });
      }
      paint(btn, d[key], onHtml, offHtml);
      if (key === "played" && rerender) rerender();
    } catch(e){ toast("操作失败：" + e.message, true); }
    btn.disabled = false;
  };
  if (fav) fav.onclick = () => toggle(fav, "unfavorite", "favorite", "✓ 已收藏", "＋ 收藏", "favorite");
  if (wch) wch.onclick = () => toggle(wch, "unplayed", "played", "● 已看", "○ 标为已看", "played");
}
function seriesGoBack(d, r){
  if (r.view === "episode"){
    location.hash = seriesSeasonRoute(d.id, r.season || 0);
    return;
  }
  if (r.view === "season"){
    location.hash = "#/movie/" + encodeURIComponent(d.id);
    return;
  }
  location.hash = "#/overview";
}
function seriesBindFileActions(d, root, rerender){
  root.querySelectorAll("[data-se-file-act]").forEach(btn => {
    btn.onclick = async (e) => {
      e.preventDefault(); e.stopPropagation();
      if (btn.disabled) return;
      const fid = Number(btn.dataset.seFileId);
      const v = (d.versions || []).find(x => Number(x.file_id) === fid);
      if (!v) return;
      const key = btn.dataset.seFileAct;
      const on = key === "played" ? !!v.played : !!v.favorite;
      const action = key === "played" ? (on ? "unplayed" : "played") : (on ? "unfavorite" : "favorite");
      btn.disabled = true;
      try {
        await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id:d.id, action, file_id: fid }) });
        v[key] = !on;
        if (key === "played" && v.played){ v.progress_ms = 0; v.progress_pct = 0; }
        d.played = (d.versions || []).length > 0 && (d.versions || []).every(x => x.played);
        if (rerender) rerender();
      } catch(err){ toast("操作失败：" + err.message, true); btn.disabled = false; }
    };
  });
}
function seriesBindNav(d, root, r){
  root.querySelectorAll("[data-se-route]").forEach(el => {
    el.onclick = (e) => {
      if (e.target.closest("button[data-se-play],button[data-se-file-act]")) return;
      location.hash = el.dataset.seRoute;
    };
  });
  root.querySelectorAll("[data-se-play]").forEach(btn => {
    btn.onclick = (e) => {
      e.stopPropagation();
      const file = btn.dataset.sePlay || "";
      const v = (d.versions || []).find(x => x.file === file) || null;
      seriesPlayVersion(d, v);
    };
  });
  root.querySelectorAll("[data-se-back]").forEach(btn => {
    btn.onclick = () => seriesGoBack(d, r);
  });
  root.querySelectorAll("[data-se-back-season]").forEach(btn => {
    btn.onclick = () => { location.hash = seriesSeasonRoute(d.id, btn.dataset.seBackSeason || 0); };
  });
  seriesBindFileActions(d, root, () => renderSeriesRoute(d, [], currentMovieRoute()));
}
/* 键盘回退键（Backspace）逐层返回：单集 → 季 → 剧集 → 首页 */
document.addEventListener("keydown", e => {
  if (e.key !== "Backspace" && e.key !== "BrowserBack") return;
  if (e.ctrlKey || e.metaKey || e.altKey) return;
  const t = e.target;
  if (t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.tagName === "SELECT" || t.isContentEditable)) return;
  if (currentPage() !== "movie") return;
  const r = currentMovieRoute();
  if (SERIES_STATE && SERIES_STATE.d && SERIES_STATE.d.id === r.id){
    e.preventDefault();
    seriesGoBack(SERIES_STATE.d, r);
    return;
  }
  e.preventDefault();
  location.hash = "#/overview";
});
function seriesPct(v){
  const p = Number(v && v.progress_pct);
  return isFinite(p) ? Math.max(0, Math.min(100, p)) : 0;
}
function seriesEpActs(v){
  const fid = (v && v.file_id !== undefined) ? String(v.file_id) : "";
  return `<span class="se-acts">
    <button type="button" class="se-ep-act ${v.played ? "on" : ""}" data-se-file-act="played" data-se-file-id="${esc(fid)}" title="${v.played ? "取消已看" : "标记已看"}" aria-label="已看">${v.played ? "✓" : "○"}</button>
    <button type="button" class="se-ep-act ${v.favorite ? "on" : ""}" data-se-file-act="favorite" data-se-file-id="${esc(fid)}" title="${v.favorite ? "取消收藏" : "收藏"}" aria-label="收藏">${v.favorite ? "♥" : "♡"}</button>
  </span>`;
}
function seriesEpisodeCard(d, v, cur){
  const pct = seriesPct(v);
  return `<div class="se-card ${cur ? "cur" : ""}" role="button" tabindex="0" data-se-route="${esc(seriesEpisodeRoute(d.id, v))}">
    <div class="se-card-img"><img src="${esc(seriesThumb(d, v))}" alt="" loading="lazy">${seriesEpActs(v)}${(!v.played && pct > 0) ? `<div class="se-prog"><i style="width:${pct}%"></i></div>` : ""}</div>
    <div class="se-card-title">${esc(v.episode_code || v.label || "剧集")}${v.played ? " · 已看" : ""}</div>
    <div class="se-card-sub">${esc(v.label || seriesBaseName(v.file))}${(!v.played && pct > 0) ? " · " + pct + "%" : ""}</div>
  </div>`;
}
function renderSeriesRoute(d, shots, r){
  SERIES_STATE = { d, r };
  const groups = seriesGroups(d);
  if (r.view === "season") return renderSeriesSeason(d, groups, r, shots);
  if (r.view === "episode") return renderSeriesEpisode(d, groups, r, shots);
  return renderSeriesHome(d, groups, r, shots);
}
function renderSeriesHome(d, groups, r, shots){
  const c = $("content");
  const vs = d.versions || [];
  const cur = vs.find(v => !v.played && seriesPct(v) > 0) || vs.find(v => v.current) || vs[0] || {};
  const allTags = [...(d.genres || []), ...(d.tags || [])].filter(Boolean);
  const uniq = a => a.filter((x, i) => x && a.indexOf(x) === i);
  const tags = uniq(allTags).slice(0, 8);
  const seasonCount = groups.filter(g => g.season > 0).length;
  const meta = [d.year, d.lib, seasonCount ? "共" + seasonCount + "季" : "", vs.length ? vs.length + "集" : ""].filter(Boolean);
  const hero = d.backdrop || d.poster || "";
  const unwatched = vs.filter(v => !v.played);
  const rowTitle = unwatched.length ? "尚未观看" : "全部已看";
  const row = (unwatched.length ? unwatched : vs).slice(0, 12);
  const curPct = seriesPct(cur);
  const curRoute = cur.episode !== undefined ? seriesEpisodeRoute(d.id, cur) : "";
  const curHtml = cur && cur.label ? `<div class="se-current" ${curRoute ? `data-se-route="${esc(curRoute)}"` : ""}>
    <div class="se-current-img"><img src="${esc(seriesThumb(d, cur))}" alt="" loading="lazy"></div>
    <div class="se-current-info">
      <div class="se-current-k">当前集 · ${esc(cur.episode_code || cur.label)}${(!cur.played && curPct > 0) ? " · 已看 " + curPct + "%" : ""}</div>
      <div class="se-current-t">${esc(cur.label || "")}</div>
      <div class="se-current-f">${esc(seriesBaseName(cur.file))}</div>
      <div class="se-current-p">${esc(d.plot || "暂无简介")}</div>
    </div>
  </div>` : "";
  c.innerHTML = `<div class="se-wrap">
    <div class="se-hero">${hero ? `<img src="${esc(hero)}" alt="">` : ""}
      <div class="se-top"><button class="se-back" type="button" data-se-back aria-label="返回">‹</button><span class="se-crumb">${esc(d.lib || "媒体库")} / ${esc(d.name || "")}</span></div>
    </div>
    <div class="se-inner">
      <div class="se-main">
        <img class="se-poster" src="${esc(d.poster || "")}" alt="" onerror="this.style.visibility='hidden'">
        <div class="se-info">
          <span class="se-kicker">${esc(d.lib || "剧集")}</span>
          <h1>${esc(d.name || "")}</h1>
          <div class="se-meta">${meta.map(x => `<span>${esc(x)}</span>`).join("")}</div>
          ${tags.length ? `<div class="se-tags">${tags.map(t => `<span>${esc(t)}</span>`).join("")}</div>` : ""}
          <div class="se-actions">
            <button class="se-btn primary" type="button" data-se-play="${esc(cur.file || "")}">▶ 播放</button>
            <button class="se-btn" type="button" data-se-watched>○ 标为已看</button>
            <button class="se-btn" type="button" data-se-fav>＋ 收藏</button>
          </div>
          <p class="se-plot">${esc(d.plot || "暂无简介")}</p>
        </div>
      </div>
      ${curHtml}
      <div class="se-section">
        <h2>${rowTitle} <small>${unwatched.length ? "共 " + unwatched.length + " 集未看" : "共 " + vs.length + " 集"}</small></h2>
        <div class="se-row">${row.map(v => seriesEpisodeCard(d, v, v === cur)).join("") || '<div class="empty">没有剧集</div>'}</div>
      </div>
      <div class="se-section">
        <h2>全部剧季 <small>共 ${groups.length} 季</small></h2>
        <div class="se-row">${groups.map(g => `<button type="button" class="se-season" data-se-route="${esc(seriesSeasonRoute(d.id, g.season))}">
          <div class="se-season-img"><img src="${esc(d.poster || "")}" alt="" loading="lazy"><span class="se-badge">${g.versions.length}</span></div>
          <div class="se-season-title">${esc(seriesSeasonLabel(g.season))}</div>
          <div class="se-season-sub">${g.versions.length} 集</div>
        </button>`).join("")}</div>
      </div>
    </div>
  </div>`;
  seriesBindActions(d, c, () => renderSeriesRoute(d, shots, currentMovieRoute()));
  seriesBindNav(d, c, r);
}
function renderSeriesSeason(d, groups, r, shots){
  const c = $("content");
  const g = groups.find(x => x.season === r.season);
  if (!g){ location.hash = "#/movie/" + encodeURIComponent(d.id); return; }
  const seasonName = seriesSeasonLabel(g.season);
  const first = g.versions[0] || {};
  const hero = d.backdrop || d.poster || "";
  c.innerHTML = `<div class="se-wrap">
    <div class="se-hero">${hero ? `<img src="${esc(hero)}" alt="">` : ""}
      <div class="se-top"><button class="se-back" type="button" data-se-back aria-label="返回">‹</button><span class="se-crumb">${esc(d.name || "")} / ${esc(seasonName)}</span></div>
    </div>
    <div class="se-inner">
      <div class="se-main">
        <img class="se-poster" src="${esc(d.poster || "")}" alt="" onerror="this.style.visibility='hidden'">
        <div class="se-info">
          <span class="se-kicker">${esc(d.lib || "剧集")}</span>
          <h1>${esc(d.name || "")}</h1>
          <div class="se-meta"><span>${esc(seasonName)}</span><span>${g.versions.length} 集</span>${d.year ? `<span>${esc(d.year)}</span>` : ""}</div>
          <div class="se-actions">
            <button class="se-btn primary" type="button" data-se-play="${esc(first.file || "")}">▶ 播放本季</button>
            <button class="se-btn" type="button" data-se-back>‹ 剧集详情</button>
          </div>
          <p class="se-plot">${esc(d.plot || "暂无简介")}</p>
        </div>
      </div>
      <div class="se-section">
        <h2>${esc(seasonName)} · 全部剧集 <small>${g.versions.length} 集</small></h2>
        <div class="se-ep-list">${g.versions.map(v => {
          const pct = seriesPct(v);
          return `<div class="se-ep-row" role="button" tabindex="0" data-se-route="${esc(seriesEpisodeRoute(d.id, v))}">
          <div class="se-ep-thumb"><img src="${esc(seriesThumb(d, v))}" alt="" loading="lazy"></div>
          <div class="se-ep-main">
            <div class="se-ep-title">${v.episode_code ? `<span class="se-ep-code">${esc(v.episode_code)}</span>` : ""}<span>${esc(v.label || "剧集")}</span>${v.played ? `<span class="se-ep-seen">已看</span>` : ""}</div>
            <div class="se-ep-file">${esc(seriesBaseName(v.file))}</div>
            <div class="se-ep-meta">${esc(seriesFileMeta(v) || "—")}${(!v.played && pct > 0) ? " · 已看 " + pct + "%" : ""}</div>
            ${(!v.played && pct > 0) ? `<div class="se-ep-prog"><i style="width:${pct}%"></i></div>` : ""}
          </div>
          <div class="se-ep-acts">${seriesEpActs(v)}</div>
        </div>`;
        }).join("")}</div>
      </div>
    </div>
  </div>`;
  seriesBindNav(d, c, r);
}
function renderSeriesEpisode(d, groups, r, shots){
  const c = $("content");
  let g = groups.find(x => x.season === r.season) || groups[0];
  if (!g){ location.hash = "#/movie/" + encodeURIComponent(d.id); return; }
  let idx = g.versions.findIndex(v => Number(v.episode) === Number(r.episode));
  if (idx < 0) idx = 0;
  const v = g.versions[idx] || {};
  const seasonName = seriesSeasonLabel(g.season);
  const hero = d.backdrop || seriesThumb(d, v) || d.poster || "";
  const more = g.versions.map(x => seriesEpisodeCard(d, x, x === v)).join("");
  const epPct = seriesPct(v);
  const epPlayLabel = (!v.played && epPct > 0) ? "▶ 继续播放 " + epPct + "%" : "▶ 播放";
  c.innerHTML = `<div class="se-wrap">
    <div class="se-hero">${hero ? `<img src="${esc(hero)}" alt="">` : ""}
      <div class="se-top"><button class="se-back" type="button" data-se-back-season="${Number(g.season)}" aria-label="返回季页">‹</button><span class="se-crumb">${esc(d.name || "")} / ${esc(seasonName)} / ${esc(v.label || "")}</span></div>
    </div>
    <div class="se-inner">
      <div class="se-info">
        <span class="se-kicker">${esc(seasonName)}${v.episode_code ? " · " + esc(v.episode_code) : ""}</span>
        <h1>${esc(v.label || v.episode_code || "剧集")}</h1>
        <div class="se-meta"><span>${esc(d.name || "")}</span>${d.year ? `<span>${esc(d.year)}</span>` : ""}${v.episode_code ? `<span>${esc(v.episode_code)}</span>` : ""}${v.played ? `<span>已看</span>` : ((!v.played && epPct > 0) ? `<span>已看 ${epPct}%</span>` : "")}</div>
        <div class="se-actions">
          <button class="se-btn primary" type="button" data-se-play="${esc(v.file || "")}">${epPlayLabel}</button>
          <button class="se-btn ${v.played ? "on" : ""}" type="button" data-se-file-act="played" data-se-file-id="${esc(String(v.file_id || ""))}">${v.played ? "✓ 已看" : "○ 标为已看"}</button>
          <button class="se-btn ${v.favorite ? "on" : ""}" type="button" data-se-file-act="favorite" data-se-file-id="${esc(String(v.file_id || ""))}">${v.favorite ? "♥ 已收藏" : "♡ 收藏"}</button>
          <button class="se-btn" type="button" data-se-back-season="${Number(g.season)}">‹ 返回${esc(seasonName)}</button>
        </div>
      </div>
      <div class="se-ep-detail">
        <div>
          <div class="se-section" style="margin-top:0"><h2>剧情简介</h2><p class="se-ep-plot">${esc(d.plot || "暂无简介")}</p></div>
        </div>
        <div class="se-info-card">
          <h3>媒体源信息</h3>
          <dl class="se-info-grid">
            <dt>文件</dt><dd>${esc(seriesBaseName(v.file))}</dd>
            <dt>大小</dt><dd>${v.size ? fmtBytes(v.size) : "—"}</dd>
            <dt>分辨率</dt><dd>${v.width && v.height ? esc(v.width + "×" + v.height) : "—"}</dd>
            <dt>类型</dt><dd>${esc(String(v.kind || "").toUpperCase() || "—")}</dd>
            <dt>字幕</dt><dd>${v.extZh ? "外挂字幕" : "—"}</dd>
            <dt>路径</dt><dd>${esc(v.folder || "")}</dd>
          </dl>
        </div>
      </div>
      <div class="se-section">
        <h2>更多来自：${esc(seasonName)} <small>${g.versions.length} 集</small></h2>
        <div class="se-row">${more}</div>
      </div>
    </div>
  </div>`;
  seriesBindNav(d, c, r);
}

async function renderMovie(){
  const id = currentMovieId();
  const c = $("content");
  if (!id){ c.innerHTML = '<div class="empty">无效的影片 ID</div>'; return; }
  c.innerHTML = '<div class="loading">加载中…</div>';
  let d, shots = [];
  try { d = await api("/api/emby/detail?id=" + encodeURIComponent(id)); }
  catch(e){ c.innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; return; }
  if (currentMovieId() !== id) return;
  if (d.episode_mode){
    MV_STATE = null;
    renderSeriesRoute(d, [], currentMovieRoute());
    return;
  }
  SERIES_STATE = null;
  try { const sh = await api("/api/emby/shots?id=" + encodeURIComponent(id)); shots = (sh && sh.items) || []; } catch(e){}
  const vs = d.versions || [];
  const selIdx = Math.max(0, vs.findIndex(v => v.current));
  MV_STATE = { d, sel: selIdx };
  const allTags = [...(d.genres || []), ...(d.tags || [])].filter(Boolean);
  const uniq = a => a.filter((x, i) => x && a.indexOf(x) === i);
  const mvTitle = (d.num && d.name && d.name.startsWith(d.num)) ? d.name.slice(d.num.length).trim() : (d.name || id);
  const orig = d.original || d.name || "";
  const flags = [];
  if (allTags.some(x => /破解/.test(x))) flags.push("破解");
  if (allTags.some(x => /中字|字幕/.test(x))) flags.push("中字");
  if (allTags.some(x => /LTX/i.test(x))) flags.push("LTX");
  const flagText = flags.length ? flags.join(" · ") : (d.lib || "详情");
  const epMode = !!d.episode_mode;
  const resText = v => {
    if (!v) return "";
    if (epMode && v.file){
      const base = String(v.file).split("/").pop();
      return base.replace(/\.[^.]+$/, "");
    }
    const h = +v.height || 0;
    let r = h >= 2000 ? "4K" : (v.width && v.height ? v.width + "×" + v.height : (h >= 1000 ? "1080p" : h >= 700 ? "720p" : ""));
    const parts = [r, v.size ? fmtBytes(v.size) : (v.kind === "strm" ? "strm" : "")].filter(Boolean);
    return parts.join(" · ");
  };
  const vtag = v => {
    if (!v) return epMode ? "剧集" : "版本";
    if (epMode) return v.label || "剧集";
    if (v.label && /ltx/i.test(v.label)) return "破解 · LTX";
    if (v.label && /中字|字幕/.test(v.label)) return "中字";
    if (v.current && allTags.some(x => /中字|字幕/.test(x))) return "中字";
    return v.label || "版本";
  };
  const meta = [d.premiere, d.studio, d.runtime ? d.runtime + " 分钟" : "", d.lib, resText(vs[selIdx]), d.num].filter(Boolean);
  const verHtml = vs.length ? vs.map((v, i) => `<button class="kb-ver ${epMode ? "kb-ep" : ""} ${i === selIdx ? "on" : ""}" data-i="${i}" title="${esc(v.file || v.label || "")}">
      <span class="tag"><b>${esc(vtag(v))}</b></span>${epMode ? "" : `<span class="vmediatxt">${esc(resText(v))}</span>`}${v.extZh ? '<span class="kb-ext">外挂字幕</span>' : ""}</button>`).join("") : '<div class="empty">没有找到可播放的文件</div>';
  const skipTag = /^(系列:|片商:|发行:|破解$|LTX$)/i;
  const genres = uniq((d.genres || []).concat(d.tags || [])).filter(t => !skipTag.test(t) && t !== d.num && !(d.actors || []).includes(t) && !/^[A-Z]{2,6}$/.test(t)).slice(0, 16);
  const seriesChips = uniq([d.series, d.label || d.publisher || d.studio]).filter(Boolean);
  const actorHtml = (d.actors || []).map(n => `<button class="kb-actor" type="button" title="${esc(n)}"><span class="av">${esc((n || "?").slice(0, 1))}<img src="/api/emby/actor?name=${encodeURIComponent(n)}" alt="" loading="lazy" onerror="this.remove()"></span><span>${esc(n)}</span></button>`).join("");
  const shotHtml = shots.map((x, i) => `<div class="kb-shot" data-src="${esc(x.url)}"><img alt="剧照 ${i + 1}" loading="lazy" src="${esc(x.url)}"></div>`).join("");
  c.innerHTML = `
    <div class="kb-wrap">
      <div class="kb-art">${d.backdrop ? `<img src="${esc(d.backdrop)}" alt="">` : ""}</div>
      <button class="kb-back" id="kbBack" aria-label="返回">‹</button>
      <div class="kb-body">
        <img class="kb-poster" id="kbPoster" src="${esc(d.poster || "")}" alt="" title="点开看大图" onerror="this.style.visibility='hidden'">
        <div class="kb-main">
          <span class="kb-tag"><b>${esc(d.num || d.lib || "影片")}</b><i><span>${esc(flagText)}</span></i></span>
          <h1 class="serif">${esc(mvTitle)}</h1>
          ${orig ? `<p class="kb-orig">${esc(orig)}</p>` : ""}
          <div class="kb-meta">${meta.map(x => `<span>${esc(x)}</span>`).join("")}</div>
          <div class="kb-acts"><button class="kb-play" id="kbPlay">▶ 播放</button></div>
          <div class="kb-mini">
            <button id="kbFav"><b>＋</b>收藏</button>
            <button id="kbWatched"><b>○</b>标为已看</button>
          </div>
          ${d.plot ? `<p class="kb-plot">${esc(d.plot)}</p>` : ""}
          <h3>${epMode ? "剧集" : "版本"} · ${vs.length} ${epMode ? "集" : "个"}</h3>
          <div id="kbVers" class="kb-vers">${verHtml}</div>
          ${actorHtml ? `<h3>演员</h3><div class="kb-actors">${actorHtml}</div>` : ""}
          ${shotHtml ? `<h3>剧照</h3><div class="kb-shots">${shotHtml}</div>` : ""}
          ${genres.length ? `<h3>类型</h3><div class="kb-chips">${genres.map(t => `<span>${esc(t)}</span>`).join("")}</div>` : ""}
          ${seriesChips.length ? `<h3>系列与厂牌</h3><div class="kb-chips">${seriesChips.map(t => `<span>${esc(t)}</span>`).join("")}</div>` : ""}
        </div>
      </div>
    </div>`;
  const playSel = () => {
    if (!MV_STATE) return;
    const v = (MV_STATE.d.versions || [])[MV_STATE.sel];
    const dd = MV_STATE.d;
    if (!v){ openPlayer(dd.id); return; }
    if (String(v.id) !== String(dd.id)) openPlayer(v.id);
    else if (!v.current) openPlayer(dd.id, "", v.file);
    else openPlayer(dd.id);
  };
  $("kbPlay").onclick = playSel;
  const back = $("kbBack");
  if (back) back.onclick = () => { if (history.length > 1) history.back(); else location.hash = "#/"; };
  const vers = $("kbVers");
  if (vers) vers.querySelectorAll(".kb-ver").forEach(b => b.onclick = () => {
    MV_STATE.sel = +b.dataset.i;
    vers.querySelectorAll(".kb-ver").forEach(x => x.classList.toggle("on", x === b));
    const mt = document.querySelector(".kb-meta span:nth-child(5)");
    if (mt) mt.textContent = resText(vs[MV_STATE.sel]);
  });
  const toggleAct = async (btn, act, onAct, onHtml, offHtml) => {
    if (!btn || btn.disabled) return;
    const on = btn.classList.contains("on");
    btn.disabled = true;
    try {
      await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id, action: on ? onAct : act }) });
      btn.classList.toggle("on", !on);
      btn.innerHTML = on ? offHtml : onHtml;
    } catch(e){ toast("操作失败：" + e.message, true); }
    btn.disabled = false;
  };
  const fav = $("kbFav"), wch = $("kbWatched");
  if (fav && d.favorite){ fav.classList.add("on"); fav.innerHTML = "<b>✓</b>已收藏"; }
  if (wch && d.played){ wch.classList.add("on"); wch.innerHTML = "<b>●</b>已看"; }
  if (fav) fav.onclick = () => toggleAct(fav, "favorite", "unfavorite", "<b>✓</b>已收藏", "<b>＋</b>收藏");
  if (wch) wch.onclick = () => toggleAct(wch, "played", "unplayed", "<b>●</b>已看", "<b>○</b>标为已看");
  const light = src => {
    const el = document.createElement("div");
    el.className = "kb-light";
    el.innerHTML = `<img src="${esc(src)}" alt="">`;
    el.onclick = () => el.remove();
    document.body.appendChild(el);
  };
  const poster = $("kbPoster");
  if (poster) poster.onclick = () => light(poster.src);
  document.querySelectorAll(".kb-shot").forEach(x => x.onclick = () => light(x.dataset.src));
}

async function renderSearch(){
  const term = currentSearchTerm();
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">SEARCH</div><div class="h1">搜索：${esc(term)}</div><div class="sub" id="searchSub">搜索中…</div></div><div class="panel" style="padding:14px"><div class="lgrid" id="searchGrid"><div class="loading" style="grid-column:1/-1">加载中…</div></div></div>`;
  const grid = $("searchGrid");
  if (!term){ if (grid) grid.innerHTML = '<div class="empty" style="grid-column:1/-1">输入番号或标题开始搜索</div>'; return; }
  try {
    const r = await api(`/api/emby/items?q=${encodeURIComponent(term)}&filter=all&size=60`);
    const items = r.items || [];
    const sub = $("searchSub"); if (sub) sub.textContent = `${fmtNum(r.total || items.length)} 部结果`;
    if (!grid) return;
    if (!items.length){ grid.innerHTML = '<div class="empty" style="grid-column:1/-1">没有找到匹配的内容</div>'; return; }
    grid.innerHTML = items.map(it => libCard(it, {lib:"", sid:r.sid || ""})).join("");
    grid.addEventListener("click", e => {
      const a = e.target.closest(".lcard"); if (!a || !a.dataset.id) return;
      if (e.ctrlKey || e.metaKey || e.shiftKey) return;
      e.preventDefault(); location.hash = "#/movie/" + encodeURIComponent(a.dataset.id);
    });
  } catch(err) {
    if (grid) grid.innerHTML = `<div class="empty" style="grid-column:1/-1">搜索失败：${esc(err.message || err)}</div>`;
  }
}

async function renderLib(){
  const lib = currentLib();
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">MEDIA LIBRARY</div><div class="h1">${esc(lib)}</div><div class="sub" id="libSub">加载中…</div></div><div class="panel" style="padding:14px"><div class="lgrid style-emby" id="libGrid"><div class="loading" style="grid-column:1/-1">加载中…</div></div></div><div id="libMore" style="text-align:center;padding:14px 0 24px"></div>`;
  const st = await ensureLibs();
  try { const cap = await api("/api/capabilities"); if (cap && cap.lib_card_fields !== undefined) CAP.lib_card_fields = cap.lib_card_fields; } catch(e){}
  const l = ((st && st.libraries) || []).find(x => x.name === lib);
  if (!l){ c.innerHTML = `<div class="empty">没有找到这个库：${esc(lib)}</div>`; return; }
  const grid = $("libGrid");
  if (grid) grid.addEventListener("click", e => {
    const a = e.target.closest(".lcard");
    if (!a) return;
    if (e.ctrlKey || e.metaKey || e.shiftKey) return;
    if (a.dataset.rel !== undefined){
      e.preventDefault();
      openFolderDetail(a.dataset.lib || lib, a.dataset.rel);
      return;
    }
    if (!a.dataset.id) return;
    e.preventDefault();
    location.hash = "#/movie/" + encodeURIComponent(a.dataset.id);
  });
  const hit = LIBCACHE.get(lib);
  if (hit && Date.now() - hit.t < 300000 && hit.items && hit.items.length){
    LIBSTATE = { lib, page: hit.page, size: 60, total: hit.total, loaded: hit.items.length, loading: false, done: hit.done, sid: hit.sid, folder: hit.folder, items: hit.items.slice() };
    if (grid) grid.innerHTML = LIBSTATE.items.map(it => libCardForLib(it, LIBSTATE)).join("");
    libRenderChrome(LIBSTATE);
  } else {
    LIBSTATE = { lib, page: 0, size: 60, total: 0, loaded: 0, loading: false, done: false, sid: "", folder: (l.source === "folder"), items: [] };
    await libLoadNext(true);
  }
  if (LIBSTATE && LIBSTATE.lib === lib) window.scrollTo(0, 0);
}

/* ---------- 收藏页 ---------- */
let FAVSTATE = null;
function favCard(it, st){
  let html = libCard(it, st);
  html = html.replace('class="lcard"', 'class="lcard favcard"');
  html = html.replace('<div class="rimg">', `<div class="rimg"><button class="favbtn" type="button" data-unfav="${esc(it.id)}" title="取消收藏" aria-label="取消收藏">♥</button>`);
  return html;
}
async function favLoadNext(reset){
  const st = FAVSTATE; if (!st || st.loading || (!reset && st.done)) return;
  st.loading = true;
  const page = reset ? 1 : st.page + 1;
  const more = $("favMore");
  if (more) more.innerHTML = '<span style="color:var(--dim2);font-size:12px">加载中…</span>';
  try {
    const d = await api(`/api/favorites?page=${page}&size=${st.size}`);
    if (FAVSTATE !== st) return;
    const items = d.items || [];
    const wrap = $("favGrid"); if (!wrap) return;
    if (reset) wrap.innerHTML = "";
    if (!items.length && reset) wrap.innerHTML = '<div class="empty" style="grid-column:1/-1">还没有收藏影片，去影片详情页点「＋ 收藏」吧</div>';
    else if (items.length) wrap.insertAdjacentHTML("beforeend", items.map(it => favCard(it, st)).join(""));
    if (reset) st.items = [];
    st.items = st.items.concat(items);
    st.page = page;
    st.total = d.total || 0;
    st.loaded = st.items.length;
    st.done = st.loaded >= st.total || items.length < st.size;
    const sub = $("favSub");
    if (sub) sub.textContent = `${fmtNum(st.total)} 部收藏` + (st.loaded < st.total ? ` · 已加载 ${fmtNum(st.loaded)} 部` : "");
    if (more){
      more.innerHTML = st.done ? (st.total ? '<span style="color:var(--dim2);font-size:12px">已全部加载</span>' : "")
        : `<button class="btn" id="favMoreBtn">加载更多（剩余 ${fmtNum(Math.max(0, st.total - st.loaded))}）</button>`;
      const mb = $("favMoreBtn"); if (mb) mb.onclick = () => favLoadNext(false);
    }
  } catch(e){
    if (more) more.innerHTML = `<span style="color:var(--bad);font-size:12px">加载失败：${esc(e.message)}</span>`;
  } finally {
    st.loading = false;
  }
}
async function renderFavorites(){
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">FAVORITES</div><div class="h1">我的收藏</div><div class="sub" id="favSub">加载中…</div></div><div class="panel" style="padding:14px"><div class="lgrid" id="favGrid"><div class="loading" style="grid-column:1/-1">加载中…</div></div></div><div id="favMore" style="text-align:center;padding:14px 0 24px"></div>`;
  const grid = $("favGrid");
  if (!grid) return;
  grid.addEventListener("click", async e => {
    const ub = e.target.closest("[data-unfav]");
    if (ub){
      e.preventDefault(); e.stopPropagation();
      if (ub.disabled) return;
      ub.disabled = true;
      try {
        await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id: ub.dataset.unfav, action: "unfavorite" }) });
        const card = ub.closest(".lcard"); if (card) card.remove();
        if (FAVSTATE){
          const id = ub.dataset.unfav;
          FAVSTATE.items = (FAVSTATE.items || []).filter(x => String(x.id) !== String(id));
          FAVSTATE.total = Math.max(0, FAVSTATE.total - 1);
          FAVSTATE.loaded = Math.max(0, FAVSTATE.loaded - 1);
          if (FAVSTATE.total === 0){ renderFavorites(); }
          else {
            const sub = $("favSub");
            if (sub) sub.textContent = `${fmtNum(FAVSTATE.total)} 部收藏` + (FAVSTATE.loaded < FAVSTATE.total ? ` · 已加载 ${fmtNum(FAVSTATE.loaded)} 部` : "");
          }
        }
        toast("已取消收藏");
      } catch(err){ ub.disabled = false; toast("操作失败：" + (err.message || err), true); }
      return;
    }
    const a = e.target.closest(".lcard");
    if (!a || !a.dataset.id) return;
    if (e.ctrlKey || e.metaKey || e.shiftKey) return;
    e.preventDefault();
    location.hash = "#/movie/" + encodeURIComponent(a.dataset.id);
  });
  FAVSTATE = { page: 0, size: 60, total: 0, loaded: 0, loading: false, done: false, items: [] };
  await favLoadNext(true);
}

/* ---------- 继续播放完整列表 ---------- */
function updateContinueMore(){
  const el = $("continueMore");
  if (!el) return;
  const n = Number(window.__continueTotal) || 0;
  el.style.display = n > 12 ? "" : "none";
  el.textContent = "全部 " + n + " ›";
}
function contCard(it){
  let html = libCard(it, { lib: "", sid: "" });
  html = html.replace('class="lcard"', 'class="lcard watchedcard"');
  const pct = Math.min(100, Math.max(0, Number(it.progress) || 0));
  html = html.replace('<div class="rimg">', `<div class="rimg"><div class="rprog"><i style="width:${pct}%"></i></div><button class="watchedbtn" type="button" data-watched="${esc(it.id)}" title="标记为已看" aria-label="标记为已看">✓</button>`);
  return html;
}
async function renderContinue(){
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">CONTINUE WATCHING</div><div class="h1">继续播放</div><div class="sub" id="contSub">加载中…</div></div><div class="panel" style="padding:14px"><div class="lgrid" id="contGrid"><div class="loading" style="grid-column:1/-1">加载中…</div></div></div>`;
  const grid = $("contGrid");
  if (!grid) return;
  let total = 0;
  grid.addEventListener("click", async e => {
    const wb = e.target.closest("[data-watched]");
    if (wb){
      e.preventDefault(); e.stopPropagation();
      if (wb.disabled) return;
      wb.disabled = true;
      try {
        await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id: wb.dataset.watched, action:"played" }) });
        const card = wb.closest(".lcard"); if (card) card.remove();
        total = Math.max(0, total - 1);
        const sub = $("contSub"); if (sub) sub.textContent = `${total} 部正在观看`;
        toast("已标记为已看");
        if (total === 0) grid.innerHTML = '<div class="empty" style="grid-column:1/-1">没有正在观看的影片</div>';
      } catch(err){ wb.disabled = false; toast("操作失败：" + (err.message || err), true); }
      return;
    }
    const a = e.target.closest(".lcard");
    if (!a || !a.dataset.id) return;
    if (e.ctrlKey || e.metaKey || e.shiftKey) return;
    e.preventDefault();
    location.hash = "#/movie/" + encodeURIComponent(a.dataset.id);
  });
  try {
    const d = await api("/api/home/continue?limit=200");
    const items = d.items || [];
    total = (d.total != null) ? Number(d.total) : items.length;
    const sub = $("contSub");
    if (sub) sub.textContent = `${total} 部正在观看`;
    if (!items.length){
      grid.innerHTML = '<div class="empty" style="grid-column:1/-1">没有正在观看的影片</div>';
      return;
    }
    grid.innerHTML = items.map(contCard).join("");
  } catch(e){
    grid.innerHTML = `<div class="empty" style="grid-column:1/-1">加载失败：${esc(e.message || e)}</div>`;
  }
}

/* ---------- KKB 风格首页 Hero ---------- */
async function renderKkbHero(rails){
  const el = document.getElementById("kkbHero");
  if (!el || !rails || !rails.length) return;
  const slides = [];
  let srcLib = "", its = [];
  try {
    const r = await api("/api/home/hero?limit=8");
    its = (r.items || []).slice(0, 8);
  } catch(e){}
  if (!its.length){
    for (const lib of rails){
      try {
        const r = await api(`/api/home/lib_latest?lib=${encodeURIComponent(lib)}&limit=8`);
        if ((r.items || []).length){ srcLib = lib; its = r.items.slice(0, 8); break; }
      } catch(e){}
    }
  }
  if (!its.length) return;
  its.forEach((it) => {
    const isFolder = !it.id && it.rel !== undefined;
    slides.push({
      item: it, lib: it.lib || srcLib, isFolder,
      id: it.id || "", rel: it.rel, name: it.name || "",
      bg: it.bg || it.poster || "",
      poster: it.poster || "",
      year: it.year || "", studio: it.studio || "", runtime: it.runtime || "",
      num: it.num || "", plot: it.plot || "",
      tags: Array.isArray(it.tags) ? it.tags : []
    });
  });
  if (!slides.length) return;
  el.style.display = "";
  let cur = 0, timer = null;
  const render = () => {
    const s = slides[cur];
    const heroTitle = (s.num && s.name && s.name.startsWith(s.num)) ? s.name.slice(s.num.length).trim() : s.name;
    const langTag = s.tags.some(t => /中字|中文字幕|字幕/.test(t)) ? "中字" : (s.tags.some(t => /破解|LTX/.test(t)) ? "破解" : "高清");
    const metaParts = [s.year, s.studio, s.runtime ? s.runtime + " 分钟" : ""].filter(Boolean);
    const metaHtml = metaParts.map(x => `<span>${esc(x)}</span>`).join("") + (s.num ? `<span class="mono">${esc(s.num)}</span>` : "");
    el.innerHTML = `
      <div class="kkb-hero-bg" style="background-image:url('${esc(s.bg)}')"></div>
      <div class="kkb-hero-shade"></div>
      <div class="kkb-hero-body">
        <div class="kkb-badge"><b>${esc(s.num || s.lib)}</b>${langTag ? `<i>${esc(langTag)}</i>` : ""}</div>
        <h2 class="kkb-title">${esc(heroTitle)}</h2>
        ${metaHtml ? `<div class="kkb-meta">${metaHtml}</div>` : ""}
        ${s.plot ? `<p class="kkb-plot">${esc(s.plot)}</p>` : ""}
        <div class="kkb-acts">
          <button class="kkb-btn primary" data-act="play">▶ 播放</button>
          <button class="kkb-btn ghost" data-act="detail">详情</button>
        </div>
      </div>
      <div class="kkb-dots">${slides.map((_, i) => `<i class="${i === cur ? "on" : ""}" data-i="${i}"></i>`).join("")}</div>`;
    el.querySelector('[data-act="play"]').onclick = () => {
      if (s.isFolder) openFolderPlayer(s.lib, s.rel, "");
      else openPlayer(s.id);
    };
    el.querySelector('[data-act="detail"]').onclick = () => {
      if (s.isFolder) openFolderDetail(s.lib, s.rel);
      else location.hash = "#/movie/" + encodeURIComponent(s.id);
    };
    el.querySelectorAll(".kkb-dots i").forEach(dot => dot.onclick = () => { cur = +dot.dataset.i; render(); restart(); });
  };
  const restart = () => {
    if (timer) clearInterval(timer);
    if (slides.length > 1) timer = setInterval(() => {
      if (!document.getElementById("kkbHero") || currentPage() !== "overview"){ clearInterval(timer); return; }
      cur = (cur + 1) % slides.length; render();
    }, 8000);
  };
  render(); restart();
}

async function renderOverview(){
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">MEDIA WORKSPACE</div><div class="h1">首页</div><div class="sub">Emby 媒体库 · 每个库一条最近入库轮播</div></div><div id="homeRails"><div class="loading">加载中…</div></div>`;
  const st = await ensureLibs();
  const allLibs = (st && st.libraries) || [];
  const rails = allLibs.filter(l => l.home_rail).map(l => l.name);
  const hr = $("homeRails");
  if (!allLibs.length){
    hr.innerHTML = `<div class="panel" id="firstRun">
      <h3>还没有配置媒体库</h3>
      <div class="sub" style="line-height:1.9">
        当前是全新实例：数据库、媒体库都还没有内容，这是正常状态。按下面 3 步就能开始用：<br>
        <b>1.</b> 把视频目录挂进容器/本机（每个片子一个文件夹，放 .mp4/.mkv/.strm，可选同目录 poster.jpg + 同名 .nfo）。<br>
        <b>2.</b> 点下方按钮去「设置 → 媒体库管理」添加一个 <b>本地库</b> 类型媒体库，选到视频根目录。<br>
        <b>3.</b> 回到首页，库就会出现在轮播里；点卡片看详情、点播放。<br>
        <span style="color:var(--dim2)">Emby 库是可选功能：有 Emby library.db 才会出现，没有也能用文件夹库完整播放。</span>
      </div>
      <div style="margin-top:12px;display:flex;gap:8px;flex-wrap:wrap">
        <a class="btn primary" href="#/settings" style="text-decoration:none">去设置添加媒体库</a>
        <button class="btn" onclick="renderOverview()">重新检查</button>
      </div>
    </div>`;
  } else {
    const railHtml = (title, sub, id, trackId, more) => `<div class="heroRail" id="${id}"><div class="railhead">${esc(title)} <span>${esc(sub)}</span>${more || ""}</div><div class="rwrap"><button class="rarrow prev" data-rnav="prev" aria-label="往前">‹</button><div class="rview"><div class="rtrack" id="${trackId}"><div class="loading">加载中…</div></div></div><button class="rarrow next" data-rnav="next" aria-label="往后">›</button></div></div>`;
    hr.innerHTML = `<section class="kkb-hero" id="kkbHero" style="display:none"></section>`
      + railHtml("继续播放", "接着上次进度", "railContinue", "continueTrack", `<a class="rmore" id="continueMore" href="#/continue" style="display:none"></a>`)
      + railHtml("最新入库", "全库最近入库", "railLatest", "latestTrack")
      + rails.map(lib => `<div class="heroRail" data-lib="${esc(lib)}"><div class="railhead">${esc(lib)} <span>最近入库</span><a class="rmore" href="#/lib/${encodeURIComponent(lib)}">更多 ›</a></div><div class="rwrap"><button class="rarrow prev" data-rnav="prev" aria-label="往前">‹</button><div class="rview"><div class="rtrack" data-track="${esc(lib)}"><div class="loading">加载中…</div></div></div><button class="rarrow next" data-rnav="next" aria-label="往后">›</button></div></div>`).join("");
    renderKkbHero(rails);
    const cardHtml = (it, lib, sid, landscape, withWatched) => {
      const cls = landscape ? "rpost landscape" : "rpost";
      const prog = it.progress ? `<div class="rprog"><i style="width:${Math.min(100, Math.max(0, Number(it.progress) || 0))}%"></i></div>` : "";
      const watchBtn = (withWatched && it.id) ? `<button class="watchedbtn" type="button" data-watched="${esc(it.id)}" title="标记为已看" aria-label="标记为已看">✓</button>` : "";
      const rawName = String(it.name || "");
      const num = String(it.num || "");
      let title = rawName;
      if (num && rawName.toUpperCase().startsWith(num.toUpperCase())){
        const rest = rawName.slice(num.length).replace(/^[\s\-_:：·]+/, "");
        if (rest) title = rest;
      }
      const numLine = num ? `<span class="rnum">${esc(num)}</span>` : "";
      const ttl = `<span class="rcap">${numLine}<span class="rtitle">${esc(title)}</span></span>`;
      const imgSrc = (landscape && num && it.id) ? `/api/emby/image?id=${encodeURIComponent(it.id)}&kind=backdrop` : it.poster;
      const imgHtml = imgSrc ? `<img src="${esc(imgSrc)}" loading="lazy" alt="" draggable="false">` : '<div class="loading" style="padding-top:42%">无海报</div>';
      if (!it.id && it.rel !== undefined){
        return `<a class="${cls}" href="#" data-rel="${esc(it.rel)}" data-lib="${esc(it.lib || lib)}" title="${esc(it.name)}"><div class="rimg">${imgHtml}${watchBtn}${prog}${ttl}</div></a>`;
      }
      if (!it.id){
        const pu = imgSrc || "#";
        return `<a class="${cls}" href="${esc(pu)}" target="_blank" rel="noopener" title="${esc(it.name)}"><div class="rimg">${imgHtml}${watchBtn}${prog}${ttl}</div></a>`;
      }
      const url = `http://${location.hostname}:8099/web/index.html#!/item?id=${encodeURIComponent(it.id)}${sid ? "&serverId=" + encodeURIComponent(sid) : ""}`;
      return `<a class="${cls}" href="${esc(url)}" target="_blank" rel="noopener" data-play="${esc(it.id)}" data-url="${esc(url)}" title="${esc(it.name)}"><div class="rimg">${imgHtml}${watchBtn}${prog}${ttl}</div></a>`;
    };
    const bindCards = (wrap, tr, lib) => {
      tr.addEventListener("click", e => {
        const wb = e.target.closest("[data-watched]");
        if (wb){
          e.preventDefault(); e.stopPropagation();
          if (wb.disabled) return;
          wb.disabled = true;
          const id = wb.dataset.watched;
          api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id, action:"played" }) })
            .then(() => {
              const card = wb.closest(".rpost"); if (card) card.remove();
              toast("已标记为已看");
              if (typeof window.__continueTotal === "number" && window.__continueTotal > 0) window.__continueTotal--;
              updateContinueMore();
              const rail = $("railContinue");
              if (rail && !rail.querySelector(".rpost")) rail.style.display = "none";
            })
            .catch(err => { wb.disabled = false; toast("操作失败：" + (err.message || err), true); });
          return;
        }
        const a = e.target.closest(".rpost");
        if (!a) return;
        if (e.ctrlKey || e.metaKey || e.shiftKey) return;
        if (a.dataset.rel !== undefined){ e.preventDefault(); openFolderDetail(a.dataset.lib || lib, a.dataset.rel); return; }
        if (!a.dataset.play) return;
        e.preventDefault();
        location.hash = "#/movie/" + encodeURIComponent(a.dataset.play);
      });
    };
    const loadRail = async (wrap, url, lib, landscape, withWatched) => {
      if (!wrap) return null;
      const tr = wrap.querySelector(".rtrack");
      if (!tr) return null;
      try {
        const r = await api(url);
        const its = r.items || [];
        if (!its.length){ wrap.style.display = "none"; return r; }
        wrap.style.display = "";
        const sid = r.sid || "";
        tr.innerHTML = its.map(it => cardHtml(it, lib, sid, landscape, withWatched)).join("");
        bindCards(wrap, tr, lib);
        startRail(tr);
        return r;
      } catch(e){
        if (!tr.dataset.retried){ tr.dataset.retried = "1"; setTimeout(() => { if (document.body.contains(tr)) loadRail(wrap, url, lib, landscape, withWatched); }, 1500); return null; }
        wrap.style.display = "none"; return null;
      }
    };
    (async () => {
      window.__mmaRefreshContinue = async () => {
        const r = await loadRail($("railContinue"), "/api/home/continue?limit=12", "", true, true);
        if (r){
          window.__continueTotal = (r.total != null) ? Number(r.total) : ((r.items || []).length);
          updateContinueMore();
        }
        return r;
      };
      await window.__mmaRefreshContinue();
      const latestRes = await loadRail($("railLatest"), "/api/home/latest?limit=20", "");
      const latestWrap = $("railLatest");
      if (latestWrap){
        const sub = latestWrap.querySelector(".railhead span");
        const n = latestRes && latestRes.total != null ? latestRes.total : latestWrap.querySelectorAll(".rpost").length;
        const label = latestRes && latestRes.scope === "week" ? "近一周新入库" : "今日新入库";
        if (sub) sub.textContent = `${label} ${fmtNum(n)} 部`;
      }
      const lazyRail = async (wrap, lib) => {
        if (!wrap || wrap.dataset.loaded) return;
        wrap.dataset.loaded = "1";
        await loadRail(wrap, `/api/home/lib_latest?lib=${encodeURIComponent(lib)}&limit=20`, lib);
      };
      const railEls = [...c.querySelectorAll(".heroRail[data-lib]")];
      if ("IntersectionObserver" in window){
        const io = new IntersectionObserver((entries) => {
          for (const en of entries){
            if (!en.isIntersecting) continue;
            io.unobserve(en.target);
            lazyRail(en.target, en.target.dataset.lib);
          }
        }, {rootMargin: "500px 0px"});
        railEls.forEach(w => io.observe(w));
      } else {
        for (const w of railEls) await lazyRail(w, w.dataset.lib);
      }
      setTimeout(() => {
        if (currentPage() !== "overview") return;
        const vis = [...document.querySelectorAll(".heroRail")].filter(x => x.style.display !== "none");
        if (!vis.length && hr && !hr.querySelector("#emptyHint")) hr.insertAdjacentHTML("afterbegin", '<div class="empty" id="emptyHint">媒体库还没有内容：检查挂载目录是否正确、目录里是否有视频文件（.mp4/.mkv/.strm），然后去 <a href="#/settings" style="color:var(--accent)">设置 → 媒体库管理</a> 检查路径。</div>');
      }, 1500);
    })();
  }
}

async function renderMdc(){
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">MDCNG</div><div class="h1">MDCNG 总览</div><div class="sub">只读 mdc_ng.db · 媒体库刮削任务总览</div></div><div class="loading">加载中…</div>`;
  let d;
  try { d = await api("/api/overview"); } catch(e){ c.innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; return; }
  const s = d.stats, st = s.status || {}, ms = s.missing || {};
  const tile = (v, l, cls, go) => `<div class="tile ${cls || ""}" ${go ? `data-go="${go}" style="cursor:pointer"` : ""}><div class="tv">${fmtNum(v)}</div><div class="tl">${l}</div></div>`;
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">MDCNG</div><div class="h1">MDCNG 总览</div><div class="sub">只读 mdc_ng.db · 媒体库刮削任务总览</div></div>
    <div class="heroRail" id="mdcRail"><div class="railhead">最新刮削 <span>MDCNG 任务 · 刚刮削完成</span></div><div class="rwrap"><button class="rarrow prev" data-rnav="prev" aria-label="往前">‹</button><div class="rview"><div class="rtrack" id="mdcTrack"><div class="loading">加载中…</div></div></div><button class="rarrow next" data-rnav="next" aria-label="往后">›</button></div></div>
    <div class="tiles">
      ${tile(s.total, "总任务", "blue")}
      ${tile(st.done, "已完成", "ok")}
      ${tile(st.failed, "失败", "bad")}
      ${tile(st.processing, "处理中", "")}
      ${tile(st.waiting, "等待中", "")}
      ${tile(st.aborted, "已终止", "")}
    </div>
    <div class="tiles">
      ${tile(ms.invalid, "无效", "", "invalid")}
      ${tile(ms.no_poster, "无封面", "", "no_poster")}
      ${tile(ms.no_meta, "无源数据", "", "no_meta")}
      ${tile(ms.error, "有错误", "", "error")}
    </div>
    <div class="panel">
      <h3>今日 · ${new Date().toISOString().slice(0,10)}</h3>
      <div class="statrow">
        <div class="si">今日任务<b>${fmtNum(s.today && s.today.total)}</b></div>
        <div class="si">成功<b>${fmtNum(s.today && s.today.done)}</b></div>
        <div class="si">失败<b>${fmtNum(s.today && s.today.failed)}</b></div>
      </div>
    </div>
    <div class="panel" style="padding:0;overflow:hidden">
      <h3 style="padding:12px 14px 0">最近刮削 <span style="color:var(--dim2);font-weight:400">· 点行看详情</span></h3>
      <div class="tblwrap" style="border:0;border-radius:0">
        <table class="tbl"><thead><tr><th>番号</th><th>标题</th><th>演员</th><th>状态</th><th>耗时</th><th>时间</th></tr></thead>
        <tbody>${(d.recent || []).map(it => `<tr data-id="${it.id}" style="cursor:pointer">
          <td class="numc">${esc(it.number || "—")}</td>
          <td class="cut" title="${esc(it.title)}">${esc(it.title || "（无标题）")}</td>
          <td class="cut">${esc(it.actors || "—")}</td>
          <td><span class="dot ${statusClass(it.status)}" style="display:inline-block;margin-right:5px"></span>${esc(it.status_text)}</td>
          <td>${fmtDur(it.duration)}</td>
          <td style="white-space:nowrap">${fmtTime(it.started_at || it.created_at)}</td></tr>`).join("")}</tbody></table>
      </div>
    </div>`;
  c.querySelectorAll("[data-go]").forEach(x => x.onclick = () => { T.filter = x.dataset.go; T.status = "all"; T.page = 1; T.selected.clear(); location.hash = "#/tasks"; if (currentPage() === "tasks") renderTasks(); });
  c.querySelectorAll("tr[data-id]").forEach(x => x.onclick = () => openMdcDetail(x.dataset.id));
  api("/api/home/mdc_latest?limit=18").then(r => {
    const tr = $("mdcTrack"); if (!tr) return;
    const its = r.items || [];
    if (!its.length){ const hr = $("mdcRail"); if (hr) hr.style.display = "none"; return; }
    const card = it => `<a class="rpost" href="http://${location.hostname}:9208/tasks/${it.id}" target="_blank" data-mdc="${esc(it.id)}" title="${esc(it.number)} ${esc(it.title)}"><div class="rimg"><img src="${esc(it.poster)}" loading="lazy" alt="" draggable="false"><span class="rlib">${esc(it.lib)}</span></div><div class="rnum">${esc(it.number || "—")}</div><div class="rtitle">${esc(it.title)}</div></a>`;
    tr.innerHTML = its.map(card).join("");
    RAIL_MDC = startRail(tr);
    tr.addEventListener("click", e => {
      const a = e.target.closest(".rpost");
      if (!a) return;
      if (e.ctrlKey || e.metaKey || e.shiftKey) return;
      e.preventDefault();
      openMdcDetail(a.dataset.mdc);
    });
  }).catch(() => { const hr = $("mdcRail"); if (hr) hr.style.display = "none"; });
}
let RAIL_BIG = null, RAIL_MDC = null;
function startRail(track){
  const wrap = track.closest(".heroRail");
  const view = track.closest(".rview");
  if (!wrap || !view) return { nudge(){}, update(){} };
  const prev = wrap.querySelector(".rarrow.prev");
  const next = wrap.querySelector(".rarrow.next");
  const update = () => {
    const max = Math.max(0, view.scrollWidth - view.clientWidth);
    if (prev) prev.disabled = view.scrollLeft <= 2;
    if (next) next.disabled = view.scrollLeft >= max - 2;
  };
  const nudge = dir => {
    const max = Math.max(0, view.scrollWidth - view.clientWidth);
    view.scrollLeft = Math.max(0, Math.min(max, view.scrollLeft + dir * view.clientWidth));
    update();
  };
  if (prev) prev.onclick = () => nudge(-1);
  if (next) next.onclick = () => nudge(1);
  view.addEventListener("scroll", update, { passive: true });
  window.addEventListener("resize", update);
  requestAnimationFrame(update);
  return { nudge, update };
}

/* ================= in-dashboard player (alist style) ================= */
let CUR = null, PLAYER = null, PROG_T = 0, RATE = 1, SUB_IDX = 0;
let PL = { items: [], idx: 0, sid: "" };
const ENG_KEY = "mma_engine";
let ENG = localStorage.getItem(ENG_KEY) || "artplayer";
const ENGS = [["artplayer", "ArtPlayer"], ["dplayer", "DPlayer"], ["native", "原生 video"]];
function destroyPlayer(){
  if (CUR){ try { CUR.destroy(); } catch(_){} CUR = null; }
  const box = $("pvideo"); if (box){ box.innerHTML = ""; box.className = ""; }
}
function curVideo(){ return CUR && CUR.video ? CUR.video : null; }
function sendProgress(stopped){
  if (!PLAYER || !CUR) return;
  if (PLAYER.kind === "folder") return;
  const v = curVideo() || {};
  const t = (typeof CUR.time === "function") ? CUR.time() : (v.currentTime || 0);
  const ticks = Math.round(((t || 0) + (PLAYER._t0 || 0)) * 1e7);
  const dur = Number(v.duration);
  const durTicks = (isFinite(dur) && dur > 0) ? Math.round(dur * 1e7) : 0;
  return fetch("/api/emby/progress", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id:PLAYER.id, ver:PLAYER.ver || "", msid:PLAYER.msid, session:PLAYER.session, ticks, duration_ticks: durTicks, stopped: !!stopped, paused: !!(v && v.paused) }) }).catch(() => {});
}
function transcodeURL(meta, start){
  const st = Math.max(0, start || 0).toFixed(3);
  if (meta && meta.kind === "folder"){
    return `/api/transcode?lib=${encodeURIComponent(meta.lib)}&rel=${encodeURIComponent(meta.rel)}&ver=${encodeURIComponent(meta.file || "")}&start=${st}`;
  }
  const id = (meta && (meta.baseId || meta.id)) || "";
  const ver = (meta && meta.ver) || "";
  return `/api/transcode?id=${encodeURIComponent(id)}&ver=${encodeURIComponent(ver)}&start=${st}`;
}
function mountEngine(eng, src, pos, meta){
  const box = $("pvideo");
  destroyPlayer();
  const transcoded = !!(meta && meta.__transcoding);
  if (PLAYER) PLAYER._t0 = transcoded ? pos : 0;
  const subs = (meta && meta.subtitles) || [];
  const sub = (SUB_IDX >= 0 && subs[SUB_IDX]) ? subs[SUB_IDX] : null;
  if (eng === "artplayer" && typeof Artplayer !== "undefined"){
    const artOpts = {
      container: box, url: src, autoplay: true, volume: 0.8, pip: true, fullscreen: true,
      fullscreenWeb: true, setting: true, playbackRate: true, aspectRatio: true, hotkey: true,
      fastForward: true, autoMini: true, backdrop: true, airplay: false, theme: "#4c8dff", lang: "zh-cn",
      moreVideoAttr: { preload: "auto", playsinline: true },
      customType: { mp4: function(video, url){ video.src = url; } },
    };
    if (sub) artOpts.subtitle = { url: sub.url, type: "vtt", encoding: "utf-8", name: sub.label || "外挂字幕", escape: false };
    const art = new Artplayer(artOpts);
    CUR = { kind: "artplayer", video: art.video, art,
      time: () => art.currentTime, seek: (t) => { try { art.currentTime = t; } catch(_){} },
      rate: (r) => { try { art.playbackRate = r; } catch(_){} }, destroy: () => art.destroy() };
    art.on("ready", () => { if (pos > 1 && (!art.duration || pos < art.duration - 5)) CUR.seek(pos); CUR.rate(RATE); });
  } else if (eng === "dplayer" && typeof DPlayer !== "undefined"){
    const dpOpts = { container: box, autoplay: true, theme: "#4c8dff", video: { url: src, pic: "" }, danmaku: false };
    if (sub) dpOpts.subtitle = { url: sub.url, type: "webvtt" };
    const dp = new DPlayer(dpOpts);
    CUR = { kind: "dplayer", video: dp.video, dp,
      time: () => dp.video.currentTime, seek: (t) => { try { dp.seek(t); } catch(_){} },
      rate: (r) => { try { dp.video.playbackRate = r; } catch(_){} }, destroy: () => dp.destroy() };
    if (pos > 1){
      const trySeek = () => { const v = dp.video; if (v && (!v.duration || pos < v.duration - 5)) CUR.seek(pos); };
      dp.on("loadedmetadata", trySeek); dp.on("canplay", trySeek);
    }
    CUR.rate(RATE);
  } else {
    box.innerHTML = '<video id="pnative" controls autoplay playsinline preload="auto" style="display:block;width:100%;height:min(68vh,calc(92vw*0.5625));background:#000"></video>';
    const v = $("pnative"); v.src = src;
    if (sub){ const tr = document.createElement("track"); tr.kind = "subtitles"; tr.src = sub.url; tr.srclang = sub.lang || "zh"; tr.label = sub.label || "外挂字幕"; tr.default = true; v.appendChild(tr); }
    CUR = { kind: "native", video: v,
      time: () => v.currentTime, seek: (t) => { try { v.currentTime = t; } catch(_){} },
      rate: (r) => { try { v.playbackRate = r; } catch(_){} },
      destroy: () => { try { v.pause(); v.removeAttribute("src"); v.load(); } catch(_){} } };
    v.addEventListener("loadedmetadata", () => { if (pos > 1 && (!v.duration || pos < v.duration - 5)) CUR.seek(pos); CUR.rate(RATE); });
  }
  const v = curVideo();
  if (!v) return;
  v.addEventListener("timeupdate", () => {
    if (!CUR || CUR.video !== v || !PLAYER) return;
    const now = Date.now(); if (now - PROG_T < 10000) return; PROG_T = now;
    sendProgress(false);
  });
  v.addEventListener("ended", () => {
    if (!CUR || CUR.video !== v) return;
    sendProgress(true);
    if ($("pautonext") && $("pautonext").checked) playNext();
  });
  v.addEventListener("error", () => {
    if (!CUR || CUR.video !== v) return;
    if (!transcoded && PLAYER){
      const t = (typeof CUR.time === "function") ? CUR.time() : 0;
      toast("当前浏览器不支持该编码，切换 ffmpeg 转码");
      const m2 = Object.assign({}, meta || {}, { __transcoding: true });
      mountEngine(ENG, transcodeURL(meta, t), t, m2);
      return;
    }
    $("pfoot").textContent = "播放出错（编码 " + ((meta && meta.codec) || "未知") + "），可切换播放器或点外部播放";
  });
  const foot = [meta && meta.container,
    meta && meta.codec && meta.acodec ? meta.codec + "/" + meta.acodec : (meta && meta.codec),
    meta && meta.width ? meta.width + "×" + meta.height : ""].filter(Boolean).join(" · ");
  $("pfoot").textContent = foot + (transcoded ? (foot ? " · " : "") + "ffmpeg 转码" : "");
}
function renderEngines(){
  const box = $("pengines"); if (!box) return;
  box.innerHTML = `<span style="font-size:11.5px;color:var(--dim2);align-self:center;margin-right:2px">播放器</span>` +
    ENGS.map(([k, n]) => `<button class="al-eng ${ENG === k ? "active" : ""}" data-eng="${k}">${n}</button>`).join("");
  box.querySelectorAll("[data-eng]").forEach(b => b.onclick = () => {
    ENG = b.dataset.eng; localStorage.setItem(ENG_KEY, ENG);
    renderEngines();
    if (PLAYER) mountEngine(ENG, PLAYER.src, CUR ? CUR.time() : 0, PLAYER);
  });
}
function playNext(){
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
  if (!PL.items || !PL.items.length) return;
  const nx = PL.idx + 1;
  if (nx >= PL.items.length){ toast("已是最后一个"); return; }
  playItem(nx);
}
async function playItem(i){
  const it = PL.items[i]; if (!it) return;
  PL.idx = i;
  if ($("pfile")) $("pfile").value = String(i);
  if (PL.folder || it.rel !== undefined) await startFolderItem(it.lib, it.rel);
  else await startItem(it.id);
}
let PENDING = null;
function renderSubs(){
  const sel = $("psub"); if (!sel) return;
  const subs = (PLAYER && PLAYER.subtitles) || [];
  if (!subs.length){ sel.style.display = "none"; sel.innerHTML = ""; return; }
  sel.style.display = "inline-block";
  sel.innerHTML = `<option value="-1" ${SUB_IDX < 0 ? "selected" : ""}>字幕：关闭</option>` + subs.map((s, i) => `<option value="${i}" ${i === SUB_IDX ? "selected" : ""}>字幕：${esc(s.label || s.file || "外挂字幕")}</option>`).join("");
  sel.onchange = () => { SUB_IDX = +sel.value; if (PLAYER) mountEngine(ENG, PLAYER.src, CUR ? CUR.time() : 0, PLAYER); };
}
function playerVersionInfo(){
  const vs = (PLAYER && PLAYER.versions) || [];
  if (!PLAYER || !vs.length) return null;
  const bn = f => String(f || "").split("/").pop();
  let idx = vs.findIndex(v => v.current && (PLAYER.kind === "folder" || String(v.id) === String(PLAYER.id)));
  if (idx < 0) idx = vs.findIndex(v => bn(v.file) === bn(PLAYER.file));
  if (idx < 0 && PLAYER.ver) idx = vs.findIndex(v => bn(v.file) === bn(PLAYER.ver));
  if (idx < 0) idx = 0;
  return { vs, idx, v: vs[idx] };
}
function playerEpisodeInfo(){
  if (!PLAYER || !PLAYER.episode_mode) return null;
  return playerVersionInfo();
}
function renderEpisodeBadge(){
  const b = $("pepbadge"); if (!b) return;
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
function updatePlayerTitle(){
  if (!PLAYER) return;
  const info = playerEpisodeInfo();
  const base = PLAYER.name || PLAYER.id || "";
  $("ptitle").textContent = info ? base + " · " + ((info.v && info.v.label) || ("第" + (info.idx + 1) + "集")) : base;
}
function renderVersions(){
  const sel = $("pver");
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
async function switchVersion(v){
  if (!PLAYER) return;
  const t = CUR ? CUR.time() : 0;
  if (PLAYER.kind === "folder"){
    try {
      const d = await api(`/api/lib/play?lib=${encodeURIComponent(PLAYER.lib)}&rel=${encodeURIComponent(PLAYER.rel)}&ver=${encodeURIComponent(v.file || "")}`);
      PLAYER = d; PLAYER.baseId = d.id; PLAYER.ver = v.file || "";
      SUB_IDX = 0; renderVersions(); renderSubs();
      mountEngine(ENG, d.src, t > 1 ? t : d.position_ticks / 1e7, d);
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
    PLAYER = d; PLAYER.baseId = baseId; PLAYER.ver = vf;
    SUB_IDX = 0; renderVersions(); renderSubs();
    mountEngine(ENG, d.src, t > 1 ? t : d.position_ticks / 1e7, d);
    if (d.offline) $("pfoot").textContent += ($("pfoot").textContent ? " · " : "") + "本地直读";
    toast((d.episode_mode ? "已切换剧集：" : "已切换版本：") + v.label);
  } catch(e){ toast("切换版本失败：" + e.message, true); }
}
async function startItem(id, verFile){
  let vf = verFile || "";
  if (!vf && PENDING && PENDING.id === String(id)) vf = PENDING.file;
  if (PENDING && PENDING.id === String(id)) PENDING = null;
  $("ptitle").textContent = "加载中…";
  $("pfoot").textContent = "";
  SUB_IDX = 0;
  destroyPlayer();
  try {
    const d = await api("/api/emby/play?id=" + encodeURIComponent(id) + (vf ? "&ver=" + encodeURIComponent(vf) : ""));
    PLAYER = d; PLAYER.baseId = String(id); PLAYER.ver = vf;
    $("ptitle").textContent = d.name || id;
    const url = `http://${location.hostname}:8099/web/index.html#!/item?id=${encodeURIComponent(id)}${PL.sid ? "&serverId=" + encodeURIComponent(PL.sid) : ""}`;
    $("pdetail").href = url; $("pdetail").style.display = "";
    renderVersions();
    renderSubs();
    mountEngine(ENG, d.src, d.position_ticks / 1e7, d);
    if (d.offline) $("pfoot").textContent += ($("pfoot").textContent ? " · " : "") + "本地直读";
  } catch(e){ $("ptitle").textContent = "打开失败"; $("pfoot").textContent = e.message; }
}
async function openPlayer(id, detailUrl, verFile){
  const m = $("pmodal"); if (!m) return;
  m.classList.add("show");
  PENDING = verFile ? { id: String(id), file: verFile } : null;
  $("ptitle").textContent = "加载中…"; $("pfoot").textContent = "";
  $("pdetail").style.display = "none";
  if ($("pver")){ $("pver").style.display = "none"; $("pver").innerHTML = ""; }
  if ($("psub")){ $("psub").style.display = "none"; $("psub").innerHTML = ""; }
  if ($("pepbadge")){ $("pepbadge").style.display = "none"; $("pepbadge").innerHTML = ""; }
  if ($("pfile")) $("pfile").innerHTML = "";
  PL = { items: [], idx: 0, sid: "" };
  renderEngines();
  try {
    const pl = await api("/api/emby/playlist?id=" + encodeURIComponent(id));
    PL = { items: pl.items || [], idx: pl.index || 0, sid: pl.sid || "" };
  } catch(e){ PL = { items: [{ id, name: "" }], idx: 0, sid: "" }; }
  if (!PL.items.length) PL.items = [{ id, name: "" }];
  const sel = $("pfile");
  if (sel){
    sel.innerHTML = PL.items.map((x, i) => `<option value="${i}">${esc(x.name || x.id)}</option>`).join("");
    sel.value = String(PL.idx);
    sel.onchange = () => playItem(+sel.value);
  }
  if (detailUrl && !PL.sid){ $("pdetail").href = detailUrl; }
  await startItem(PL.items[PL.idx].id || id);
}
function closePlayer(){
  const m = $("pmodal"); if (!m || !m.classList.contains("show")) return;
  let pr = null;
  if (PLAYER && CUR) pr = sendProgress(false);
  destroyPlayer();
  exitPlayerLandscape();
  m.classList.remove("show"); PLAYER = null; PL = { items: [], idx: 0, sid: "" }; PENDING = null;
  const refresh = () => { if (window.__mmaRefreshContinue) window.__mmaRefreshContinue(); };
  if (pr && pr.finally) pr.finally(() => setTimeout(refresh, 200)); else setTimeout(refresh, 300);
}

/* ---------- 详情页（Emby 风格，多版本） ---------- */
let DETAIL = null;
function closeDetail(){
  const m = $("dmodal"); if (!m || !m.classList.contains("show")) return;
  m.classList.remove("show"); DETAIL = null;
}
function playDetailVersion(v){
  if (!DETAIL) return;
  const d = DETAIL; closeDetail();
  if (d.kind === "folder"){
    openFolderPlayer(d.lib, d.rel, (v && !v.current) ? v.file : "");
    return;
  }
  if (v && String(v.id) !== String(d.id)) openPlayer(v.id);
  else if (v && !v.current) openPlayer(d.id, "", v.file);
  else openPlayer(d.id);
}
async function openDetail(id){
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
        <span class="dvsize">${v.size ? fmtBytes(v.size) : (v.kind === "strm" ? "strm" : "")}${v.width ? " · " + v.width + "×" + v.height : ""}</span>
        <button class="btn" data-v="${i}">播放</button></div>`).join("") : '<div class="empty">没有找到文件</div>';
    $("dvers").querySelectorAll("button[data-v]").forEach(b => b.onclick = () => playDetailVersion(vs[+b.dataset.v]));
    $("dpath").textContent = d.folder || d.path || "";
    $("demby").href = `http://${location.hostname}:8099/web/index.html#!/item?id=${encodeURIComponent(d.id)}${PL.sid ? "&serverId=" + encodeURIComponent(PL.sid) : ""}`;
    $("dplay").disabled = false;
    $("dplay").onclick = () => { const dd = d; closeDetail(); openPlayer(dd.id); };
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
      <span class="dvsize">${v.size ? fmtBytes(v.size) : (v.kind === "strm" ? "strm" : "")}${v.width ? " · " + v.width + "×" + v.height : ""}</span>
      <button class="btn" data-v="${i}">播放</button></div>`).join("") : '<div class="empty">没有找到文件</div>';
  $("dvers").querySelectorAll("button[data-v]").forEach(b => b.onclick = () => playDetailVersion(vs[+b.dataset.v]));
  $("dpath").textContent = d.folder || d.path || "";
}
async function openFolderDetail(lib, rel){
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
    $("dplay").onclick = () => { const dd = d; closeDetail(); openFolderPlayer(dd.lib, dd.rel, ""); };
  } catch(e){
    $("dtitle").textContent = "加载失败"; $("dplot").textContent = e.message;
  }
}
async function startFolderItem(lib, rel, verFile){
  $("ptitle").textContent = "加载中…";
  $("pfoot").textContent = "";
  SUB_IDX = 0;
  destroyPlayer();
  try {
    const d = await api(`/api/lib/play?lib=${encodeURIComponent(lib)}&rel=${encodeURIComponent(rel)}` + (verFile ? "&ver=" + encodeURIComponent(verFile) : ""));
    PLAYER = d; PLAYER.baseId = d.id; PLAYER.ver = verFile || ""; PLAYER.kind = "folder";
    $("ptitle").textContent = d.name || rel;
    $("pdetail").style.display = "none";
    if ($("aEmby")) $("aEmby").style.display = "none";
    renderVersions();
    renderSubs();
    mountEngine(ENG, d.src, d.position_ticks / 1e7, d);
    if (d.offline) $("pfoot").textContent += ($("pfoot").textContent ? " · " : "") + "本地直读";
  } catch(e){ $("ptitle").textContent = "打开失败"; $("pfoot").textContent = e.message; }
}
async function openFolderPlayer(lib, rel, verFile){
  const m = $("pmodal"); if (!m) return;
  m.classList.add("show");
  $("ptitle").textContent = "加载中…"; $("pfoot").textContent = "";
  $("pdetail").style.display = "none";
  if ($("aEmby")) $("aEmby").style.display = "";
  if ($("pver")){ $("pver").style.display = "none"; $("pver").innerHTML = ""; }
  if ($("psub")){ $("psub").style.display = "none"; $("psub").innerHTML = ""; }
  if ($("pepbadge")){ $("pepbadge").style.display = "none"; $("pepbadge").innerHTML = ""; }
  if ($("pfile")) $("pfile").innerHTML = "";
  PL = { items: [], idx: 0, sid: "", folder: true };
  renderEngines();
  try {
    const d = await api(`/api/lib/play?lib=${encodeURIComponent(lib)}&rel=${encodeURIComponent(rel)}` + (verFile ? "&ver=" + encodeURIComponent(verFile) : ""));
    PL = { items: d.playlist || [], idx: d.index || 0, sid: "", folder: true };
    const sel = $("pfile");
    if (sel){
      sel.innerHTML = PL.items.map((x, i) => `<option value="${i}">${esc(x.name || x.rel)}</option>`).join("");
      sel.value = String(PL.idx);
      sel.onchange = () => playItem(+sel.value);
    }
    PLAYER = d; PLAYER.baseId = d.id; PLAYER.ver = verFile || ""; PLAYER.kind = "folder";
    $("ptitle").textContent = d.name || rel;
    SUB_IDX = 0;
    renderVersions();
    renderSubs();
    mountEngine(ENG, d.src, d.position_ticks / 1e7, d);
    if (d.offline) $("pfoot").textContent += ($("pfoot").textContent ? " · " : "") + "本地直读";
  } catch(e){ $("ptitle").textContent = "打开失败"; $("pfoot").textContent = e.message; }
}


function isMobileUI(){
  return /Android|iPhone|iPad|iPod|Mobile/i.test(navigator.userAgent) || (navigator.maxTouchPoints > 1 && window.innerWidth < 900);
}
function lockPlayerLandscape(){
  try { if (screen.orientation && screen.orientation.lock) screen.orientation.lock("landscape").catch(()=>{}); } catch(_){}
}
function enterPlayerFullscreen(){
  const m = $("pmodal"); if (!m) return;
  if (document.fullscreenElement){
    try { if (document.exitFullscreen) document.exitFullscreen().catch(()=>{}); } catch(_){}
    return;
  }
  const target = $("pvideo") || m;
  try {
    const p = target.requestFullscreen ? target.requestFullscreen({ navigationUI: "hide" }) : null;
    if (p && p.then){
      p.then(() => { if (isMobileUI()) lockPlayerLandscape(); })
       .catch(() => { if (isMobileUI()) lockPlayerLandscape(); });
    } else if (target.webkitRequestFullscreen){
      target.webkitRequestFullscreen();
      if (isMobileUI()) lockPlayerLandscape();
    } else if (isMobileUI()){
      lockPlayerLandscape();
    }
  } catch(_){}
}
function exitPlayerLandscape(){
  const m = $("pmodal"); if (!m) return;
  m.classList.remove("landscape-fs");
  try { if (screen.orientation && screen.orientation.unlock) screen.orientation.unlock(); } catch(_){}
  try { if (document.fullscreenElement && document.exitFullscreen) document.exitFullscreen().catch(()=>{}); } catch(_){}
}
document.addEventListener("fullscreenchange", () => {
  const m = $("pmodal");
  if (document.fullscreenElement){
    if (m && m.classList.contains("show")){
      m.classList.add("landscape-fs");
      if (isMobileUI()) lockPlayerLandscape();
    }
  } else if (m){
    m.classList.remove("landscape-fs");
    try { if (screen.orientation && screen.orientation.unlock) screen.orientation.unlock(); } catch(_){}
  }
});

function playerStreamURL(){
  if (!PLAYER || !PLAYER.src) return "";
  return location.origin + PLAYER.src;
}
function extScheme(kind, url){
  const enc = encodeURIComponent(url);
  const ios = /iPhone|iPad|iPod/i.test(navigator.userAgent);
  if (kind === "vlc") return ios ? "vlc-x-callback://x-callback-url/stream?url=" + enc : "vlc://" + url;
  if (kind === "potplayer") return "potplayer://" + url;
  if (kind === "iina") return "iina://weblink?url=" + enc;
  if (kind === "infuse") return "infuse://x-callback-url/play?url=" + enc;
  return url;
}
function closeExt(){ const m = $("extModal"); if (m) m.classList.remove("show"); }
function openExt(){
  const url = playerStreamURL();
  if (!url){ toast("当前没有可播放的链接", true); return; }
  const u = $("extUrl"); if (u) u.textContent = url;
  const m = $("extModal"); if (m) m.classList.add("show");
}
function bindPlayer(){
  const m = $("pmodal");
  if (m) m.addEventListener("click", e => { if (e.target === m) closePlayer(); });
  if ($("pclose")) $("pclose").onclick = closePlayer;
  const dm = $("dmodal");
  if (dm) dm.addEventListener("click", e => { if (e.target === dm) closeDetail(); });
  if ($("dclose")) $("dclose").onclick = closeDetail;
  if ($("aExt")) $("aExt").onclick = openExt;
  if ($("extClose")) $("extClose").onclick = closeExt;
  const em = $("extModal");
  if (em) em.addEventListener("click", e => { if (e.target === em) closeExt(); });
  document.querySelectorAll("#extModal [data-ext]").forEach(b => b.onclick = () => {
    const url = playerStreamURL(); if (!url) return;
    const kind = b.dataset.ext;
    if (kind === "copy"){
      if (navigator.clipboard) navigator.clipboard.writeText(url).catch(()=>{});
      toast("已复制播放链接"); closeExt(); return;
    }
    if (kind === "open"){ window.open(url, "_blank"); closeExt(); return; }
    toast("正在唤起外部播放器…");
    try { location.href = extScheme(kind, url); } catch(_){}
    setTimeout(closeExt, 600);
  });
  document.addEventListener("keydown", e => { if (e.key === "Escape"){ closeDetail(); closePlayer(); closeMdcDetail(); closeExt(); } });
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

/* ================= MDCNG detail modal ================= */
let MDC_TASK = null;
const MDC_ST = {2:"已完成","-1":"失败","-2":"已终止",0:"等待",1:"处理中",3:"整理等待",4:"整理中",5:"跳过"};
function closeMdcDetail(){
  const m = $("mdmodal"); if (!m || !m.classList.contains("show")) return;
  m.classList.remove("show"); MDC_TASK = null;
}
function mdcTaskHtml(t){
  const meta = t.metadata || {}, em = (t.parse_result || {}).extra_meta || {}, ir = t.image_result || {};
  const poster = ir.poster ? "/img?p=" + encodeURIComponent(ir.poster) : "";
  const stLabel = MDC_ST[t.status] || ("状态 " + t.status);
  const stCls = t.status === 2 ? "ok" : (t.status === -1 || t.status === -2 ? "bad" : "");
  const res = em.resolution || meta.ResolutionPrefix || "";
  const badges = [stLabel, t.number, meta.Release, meta.Runtime ? meta.Runtime + " 分钟" : "", res,
    em.part ? ("分段 " + em.part) : "", em.is_uncensored ? "无码" : "", em.is_uncensored_leak ? "流出" : "",
    em.is_uncensored_hack ? "破解" : "", em.is_ltx ? "流出(ltx)" : "", em.has_subtitle ? "字幕" : ""].filter(Boolean);
  const kv = (k, v) => v ? `<div class="mdc-kv"><b>${esc(k)}</b>${esc(v)}</div>` : "";
  const tags = (meta.Tags || "").split(",").filter(Boolean).map(x => `<span class="mdc-badge">${esc(x)}</span>`).join("");
  const paths = [
    ["监控目录", t.watch_dir_path || meta.SourcePath],
    ["源文件", t.source_path],
    ["刮削目录", t.target_path],
    ["海报", ir.poster], ["fanart", ir.fanart], ["thumb", ir.thumb],
  ].filter(x => x[1]);
  const time = x => x ? String(x).replace("T", " ").slice(5, 19) : "";
  return `
  <div class="mdc-top">
    <div class="mdc-poster">${poster ? `<img src="${esc(poster)}" alt="">` : ""}</div>
    <div class="mdc-info">
      <div class="mdc-num">${esc(t.number || "")} ${meta.OriginalTitle && meta.OriginalTitle !== t.title ? "" : ""}</div>
      <div class="mdc-title">${esc(t.title || meta.OriginalTitle || "")}</div>
      <div class="mdc-badges">${badges.map(b => `<span class="mdc-badge ${stCls}">${esc(b)}</span>`).join("")}</div>
      ${tags ? `<div class="mdc-badges">${tags}</div>` : ""}
      <div class="mdc-grid">
        ${kv("演员", meta.Actors || t.actors)}
        ${kv("系列", meta.SerialName ? meta.SerialName + "-" + (meta.SerialNumber || "") : "")}
        ${kv("片商", meta.Studio)}
        ${kv("发行商", meta.Publisher)}
        ${kv("导演", meta.Director)}
        ${kv("发行日期", meta.Release)}
        ${kv("时长", meta.Runtime ? meta.Runtime + " 分钟" : "")}
        ${kv("分类", meta.Category || ((t.parse_result || {}).category || {}).JP)}
        ${kv("分辨率", res)}
        ${kv("来源", meta.Source)}
        ${kv("DMM", meta.DMMCid)}
        ${kv("创建", time(t.created_at))}
        ${kv("开始", time(t.started_at))}
        ${kv("结束", time(t.end_at))}
      </div>
    </div>
  </div>
  ${(meta.OriginalPlot || meta.Outline) ? `<div class="mdc-plot">${esc(meta.OriginalPlot || meta.Outline)}</div>` : ""}
  ${t.error_message ? `<div class="mdc-plot" style="color:#e5484d">${esc(t.error_message)}</div>` : ""}
  <div class="mdc-paths">${paths.map(([k, v]) => `<div class="mdc-path"><b>${esc(k)}</b><code>${esc(v)}</code></div>`).join("")}</div>
  <div class="mdc-acts">
    <button data-mact="restart">重试</button>
    <button data-mact="retranslate">重译</button>
    <button data-mact="reorganize">重整理</button>
    <button data-mact="delete" class="del">删除 MDC 记录</button>
  </div>`;
}
async function openMdcDetail(tid){
  const m = $("mdmodal"); if (!m || !tid) return;
  m.classList.add("show");
  $("mdtitle").textContent = "加载中…";
  $("mdbd").innerHTML = '<div class="loading">加载中…</div>';
  $("mdprev").style.visibility = "hidden"; $("mdnext").style.visibility = "hidden";
  try {
    const t = await api("/api/mdc/task?id=" + encodeURIComponent(tid));
    MDC_TASK = t;
    $("mdtitle").textContent = (t.number ? t.number + " · " : "") + (t.title || "");
    $("mdweb").href = `http://${location.hostname}:9208/tasks/${t.id}`;
    $("mdprev").style.visibility = t.prev ? "visible" : "hidden";
    $("mdnext").style.visibility = t.next ? "visible" : "hidden";
    $("mdbd").innerHTML = mdcTaskHtml(t);
    $("mdbd").querySelectorAll("[data-mact]").forEach(b => b.onclick = async () => {
      const act = b.dataset.mact;
      await doAction([Number(t.id)], act, b, b.textContent);
      if (act === "delete"){ closeMdcDetail(); }
      else setTimeout(() => openMdcDetail(t.id), 1200);
    });
  } catch(e){
    $("mdbd").innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`;
  }
}
function bindMdcDetail(){
  const m = $("mdmodal"); if (!m) return;
  m.addEventListener("click", e => { if (e.target === m) closeMdcDetail(); });
  if ($("mdclose")) $("mdclose").onclick = closeMdcDetail;
  if ($("mdprev")) $("mdprev").onclick = () => MDC_TASK && MDC_TASK.prev && openMdcDetail(MDC_TASK.prev.id);
  if ($("mdnext")) $("mdnext").onclick = () => MDC_TASK && MDC_TASK.next && openMdcDetail(MDC_TASK.next.id);
}
function diskHtml(d){
  if (d.error) return `<div class="diskrow"><div class="dl"><span>${esc(d.name)}</span><span>${esc(d.error)}</span></div></div>`;
  const pct = d.total ? Math.round(d.used / d.total * 100) : 0;
  return `<div class="diskrow"><div class="dl"><span>${esc(d.name)} · ${esc(d.path)}</span><span>${fmtBytes(d.used)} / ${fmtBytes(d.total)} · 剩余 ${fmtBytes(d.free)}</span></div><div class="bar"><i style="width:${pct}%"></i></div></div>`;
}

/* ================= 刮削记录 ================= */
const STABS = [["all","全部"],["waiting","等待中"],["processing","处理中"],["done","已完成"],["failed","失败"],["aborted","已终止"]];
const FCHIPS = [["all","全部"],["invalid","无效"],["no_poster","无封面"],["no_meta","无源数据"],["error","有错误"]];

function renderTasks(){
  const c = $("content");
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">MEDIA WORKSPACE</div><div class="h1">刮削记录</div><div class="sub">只读 mdc_ng.db · 任务记录库</div></div>
    <div class="panel filterbar">
      <div class="statusTabs" id="statusTabs"></div>
      <div class="fright">
        <input id="tq" class="search" placeholder="搜索番号 / 标题 / 演员 / 文件路径…" value="${esc(T.q)}">
        <button class="btn" id="viewBtn"></button>
        <button class="btn primary" id="refreshBtn">刷新</button>
      </div>
    </div>
    <div class="statrow" id="statRow"></div>
    <div class="chiprow" id="chipRow"></div>
    <div class="bulkbar" id="bulkBar"></div>
    <div id="listWrap"><div class="loading">加载中…</div></div>
    <div class="pager" id="pager"></div>`;
  $("viewBtn").textContent = T.view === "card" ? "▤ 表格" : "▦ 卡片";
  $("viewBtn").onclick = () => { T.view = T.view === "card" ? "table" : "card"; $("viewBtn").textContent = T.view === "card" ? "▤ 表格" : "▦ 卡片"; renderList(); };
  $("refreshBtn").onclick = () => { loadStats().then(() => { renderStatusTabs(); renderChips(); loadTasks(); }); };
  let timer;
  $("tq").addEventListener("input", e => { clearTimeout(timer); timer = setTimeout(() => { T.q = e.target.value.trim(); T.page = 1; T.selected.clear(); loadTasks(); }, 300); });
  renderStatusTabs(); renderChips(); renderBulk(); loadTasks();
}
function renderStatusTabs(){
  const st = STATS.status || {};
  $("statusTabs").innerHTML = STABS.map(([k, n]) => {
    const v = k === "all" ? STATS.total : st[k];
    return `<div class="stab ${T.status===k?"active":""}" data-k="${k}">${n}${v != null ? " " + fmtNum(v) : ""}</div>`;
  }).join("");
  $("statusTabs").querySelectorAll(".stab").forEach(t => t.onclick = () => { T.status = t.dataset.k; T.page = 1; T.selected.clear(); renderStatusTabs(); loadTasks(); });
  const rs = $("statRow");
  if (rs) rs.innerHTML = [["全部", STATS.total], ["等待", st.waiting], ["处理中", st.processing], ["已完成", st.done], ["失败", st.failed], ["已终止", st.aborted]]
    .map(([l, v]) => `<div class="si">${l}<b>${fmtNum(v)}</b></div>`).join("");
}
function renderChips(){
  const ms = STATS.missing || {};
  $("chipRow").innerHTML = FCHIPS.map(([k, n]) => {
    const v = k === "all" ? STATS.total : ms[k];
    return `<div class="chip ${T.filter===k?"active":""}" data-k="${k}">${n}<b>${v != null ? fmtNum(v) : "…"}</b></div>`;
  }).join("");
  $("chipRow").querySelectorAll(".chip").forEach(x => x.onclick = () => { T.filter = x.dataset.k; T.page = 1; T.selected.clear(); renderChips(); loadTasks(); });
}
function renderBulk(){
  const n = T.selected.size;
  const bar = $("bulkBar"); if (!bar) return;
  bar.innerHTML = `<span>已选择 <b>${n}</b> 条记录</span>
    <button class="btn sm" id="selAll" ${T.total ? "" : "disabled"}>全选全部 (${fmtNum(T.total)})</button>
    <button class="btn sm" id="selPage" ${T.items.length ? "" : "disabled"}>全选本页 (${T.items.length})</button>
    ${n ? '<button class="btn sm" id="selClear">清除选择</button>' : ""}
    <div class="bacts">
      <button class="btn sm" data-bact="stop" ${n?"":"disabled"}>停止</button>
      <button class="btn sm" data-bact="restart" ${n?"":"disabled"}>重新刮削</button>
      <button class="btn sm" data-bact="retranslate" ${n?"":"disabled"}>重译</button>
      <button class="btn sm" data-bact="reorganize" ${n?"":"disabled"}>重整理</button>
      <button class="btn sm danger" data-bact="delete" ${n?"":"disabled"}>删除</button>
    </div>`;
  $("selPage").onclick = () => { T.items.forEach(it => T.selected.add(it.id)); renderList(); renderBulk(); };
  $("selAll").onclick = async () => {
    try {
      const p = new URLSearchParams({ status:T.status, filter:T.filter, q:T.q, limit:200 });
      const d = await api("/api/ids?" + p);
      T.selected = new Set(d.ids);
      if (d.total > d.ids.length) toast(`共 ${fmtNum(d.total)} 条，接口单次上限 ${d.ids.length} 条，已选前 ${d.ids.length} 条`);
      renderList(); renderBulk();
    } catch(e){ toast("全选失败：" + e.message, true); }
  };
  const sc = $("selClear"); if (sc) sc.onclick = () => { T.selected.clear(); renderList(); renderBulk(); };
  bar.querySelectorAll("[data-bact]").forEach(b => b.onclick = () => doAction([...T.selected], b.dataset.bact, b, b.textContent));
}
function brk(p){ return esc(p).replace(/\//g, "/<wbr>"); }
function versionChips(it){
  const v = it.version || {};
  const out = [];
  if (v.resolution) out.push(`<span class="vt res">${esc(v.resolution)}</span>`);
  if (v.uncensored) out.push('<span class="vt unc">无码</span>');
  if (v.hack) out.push('<span class="vt hack">破解</span>');
  if (v.leak) out.push('<span class="vt leak">流出</span>');
  if (v.censored) out.push('<span class="vt cen">有码</span>');
  if (v.subtitle) out.push('<span class="vt sub">中字</span>');
  if (v.ltx) out.push('<span class="vt ltx">LTX</span>');
  if (v.part) out.push(`<span class="vt">${esc(v.part)}</span>`);
  return out.join("");
}
function cardHtml(it){
  const img = it.poster ? `<img src="/img?p=${encodeURIComponent(it.poster)}" loading="lazy" onerror="this.remove()">` : "无封面";
  const sel = T.selected.has(it.id);
  const badges = `${it.error ? '<span class="badge errb">错误</span>' : ''}${it.subtitle ? '<span class="badge sub">字幕</span>' : ''}${it.ltx ? '<span class="badge ltx">LTX</span>' : ''}`;
  const err = it.error ? `<div class="err" title="${esc(it.error)}">${esc(it.error)}</div>` : "";
  return `<div class="card ${sel?"sel":""}" data-id="${it.id}">
    <div class="thumb">
      <input type="checkbox" class="cardchk" data-id="${it.id}" ${sel?"checked":""}>
      ${img}${badges}
    </div>
    <div class="body">
      <div class="num" title="${esc(it.number)}">${esc(it.number || "(无番号)")}</div>
      <div class="chips">${versionChips(it)}${it.category ? `<span class="tag">${esc(it.category)}</span>` : ""}</div>
      <div class="line" title="${esc(it.title)}">标题：${esc(it.title || "（无标题）")}</div>
      <div class="line">演员：${esc(it.actors || "—")}</div>
      ${it.series ? `<div class="line" title="${esc(it.series)}">系列：${esc(it.series)}</div>` : ""}
      <div class="line wrap" title="${esc(it.watch_dir)}"><span class="pl">监控：</span>${brk(it.watch_dir || "—")}</div>
      <div class="line wrap" title="${esc(it.scrape_dir)}"><span class="pl">刮削：</span>${brk(it.scrape_dir || "—")}</div>
      <div class="line wrap" title="${esc(it.strm_dir)}"><span class="pl">STRM：</span>${brk(it.strm_dir || "—")}</div>
      <div class="line wrap" title="${esc(it.file)}"><span class="pl">文件：</span>${brk(it.file)}</div>
      ${err}
      <div class="status"><span class="dot ${statusClass(it.status)}"></span>${esc(it.status_text)} · ${esc(it.trigger_text)} · ${esc(it.link_text)}${it.duration != null ? " · " + fmtDur(it.duration) : ""}</div>
      <div class="acts">
        <button data-act="restart" title="重新刮削">重试</button>
        <button data-act="retranslate" title="重新翻译">重译</button>
        <button data-act="reorganize" title="重新整理">重整理</button>
        <button data-act="delete" class="del" title="从 MDC 数据库删除这条记录（不删文件）">删除</button>
      </div>
    </div>
  </div>`;
}
function tableHtml(){
  const rows = T.items.map(it => {
    const sel = T.selected.has(it.id);
    return `<tr data-id="${it.id}" class="${sel?"sel":""}">
      <td><input type="checkbox" class="rowchk" data-id="${it.id}" ${sel?"checked":""}></td>
      <td class="numc">${esc(it.number || "—")}</td>
      <td><div class="chips">${versionChips(it)}</div></td>
      <td class="cut" title="${esc(it.title)}">${esc(it.title || "（无标题）")}${it.error ? `<div class="err" title="${esc(it.error)}">${esc(it.error)}</div>` : ""}</td>
      <td class="cut" title="${esc(it.actors)}">${esc(it.actors || "—")}</td>
      <td class="cut" title="${esc(it.series)}">${esc(it.series || "")}</td>
      <td class="cut dcell" title="监控：${esc(it.watch_dir)}&#10;刮削：${esc(it.scrape_dir)}&#10;STRM：${esc(it.strm_dir)}">
        <div>监控：${esc(it.watch_dir || "—")}</div>
        <div>刮削：${esc(it.scrape_dir || "—")}</div>
        <div>STRM：${esc(it.strm_dir || "—")}</div>
      </td>
      <td style="white-space:nowrap"><span class="dot ${statusClass(it.status)}" style="display:inline-block;margin-right:5px"></span>${esc(it.status_text)}</td>
      <td>${fmtDur(it.duration)}</td>
      <td><div class="tacts">
        <button class="btn sm" data-act="restart">重试</button>
        <button class="btn sm" data-act="retranslate">重译</button>
        <button class="btn sm" data-act="reorganize">重整理</button>
        <button class="btn sm danger" data-act="delete">删除</button>
      </div></td></tr>`;
  }).join("");
  return `<div class="tblwrap"><table class="tbl">
    <thead><tr><th><input type="checkbox" id="chkPage"></th><th>番号</th><th>版本</th><th>标题</th><th>演员</th><th>系列</th><th>监控 / 刮削 / STRM 目录</th><th>状态</th><th>耗时</th><th>操作</th></tr></thead>
    <tbody>${rows}</tbody></table></div>`;
}
function renderList(){
  const wrap = $("listWrap"); if (!wrap) return;
  if (!T.items.length){ wrap.innerHTML = '<div class="empty">没有匹配的记录</div>'; return; }
  if (T.view === "card"){
    wrap.innerHTML = `<div class="grid">${T.items.map(cardHtml).join("")}</div>`;
    wrap.querySelectorAll(".card").forEach(c => c.onclick = e => {
      if (e.target.closest("button,input")) return;
      openMdcDetail(c.dataset.id);
    });
    wrap.querySelectorAll(".cardchk").forEach(ch => ch.onchange = () => { const id = Number(ch.dataset.id); ch.checked ? T.selected.add(id) : T.selected.delete(id); ch.closest(".card").classList.toggle("sel", ch.checked); renderBulk(); });
    wrap.querySelectorAll(".acts button").forEach(b => b.onclick = e => { e.stopPropagation(); doAction([Number(b.closest(".card").dataset.id)], b.dataset.act, b, b.textContent); });
  } else {
    wrap.innerHTML = tableHtml();
    const cp = $("chkPage");
    cp.checked = T.items.length > 0 && T.items.every(it => T.selected.has(it.id));
    cp.onchange = () => { T.items.forEach(it => cp.checked ? T.selected.add(it.id) : T.selected.delete(it.id)); renderList(); renderBulk(); };
    wrap.querySelectorAll(".rowchk").forEach(ch => ch.onchange = () => { const id = Number(ch.dataset.id); ch.checked ? T.selected.add(id) : T.selected.delete(id); renderBulk(); });
    wrap.querySelectorAll("tr[data-id]").forEach(tr => tr.ondblclick = e => { if (e.target.closest("button,input")) return; openMdcDetail(tr.dataset.id); });
    wrap.querySelectorAll(".tacts button").forEach(b => b.onclick = e => { e.stopPropagation(); doAction([Number(b.closest("tr").dataset.id)], b.dataset.act, b, b.textContent); });
  }
}
function renderPager(){
  const pg = $("pager"); if (!pg) return;
  const pages = Math.max(1, Math.ceil(T.total / T.size));
  pg.innerHTML = `<button class="btn" id="prev" ${T.page<=1?"disabled":""}>上一页</button><span>${T.page} / ${pages} · 共 ${fmtNum(T.total)} 条</span><button class="btn" id="next" ${T.page>=pages?"disabled":""}>下一页</button>`;
  $("prev").onclick = () => { if (T.page > 1){ T.page--; loadTasks(); window.scrollTo(0,0); } };
  $("next").onclick = () => { if (T.page < pages){ T.page++; loadTasks(); window.scrollTo(0,0); } };
}
async function loadTasks(){
  const p = new URLSearchParams({ status:T.status, filter:T.filter, q:T.q, page:T.page, size:T.size });
  try {
    const d = await api("/api/tasks?" + p);
    T.items = d.items; T.total = d.total;
    renderList(); renderBulk(); renderPager();
  } catch(e){ $("listWrap").innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; }
}

/* ================= 演员管理 ================= */
async function renderActresses(){
  const c = $("content");
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">MEDIA WORKSPACE</div><div class="h1">演员管理</div><div class="sub" id="asub">演员档案 · 只读 mdc_ng.db</div></div>
    <div class="panel filterbar">
      <div class="fright" style="margin-left:0">
        <input id="aq" class="search" placeholder="搜索演员名 / 别名…" value="${esc(A.q)}">
        <button class="btn primary" id="abtn">搜索</button>
      </div>
    </div>
    <div id="alist"><div class="loading">加载中…</div></div>
    <div class="pager" id="apager"></div>`;
  const go = () => { A.page = 1; loadActresses(); };
  $("abtn").onclick = go;
  $("aq").onkeydown = e => { if (e.key === "Enter") go(); };
  loadActresses();
}
async function loadActresses(){
  const p = new URLSearchParams({ q:A.q, page:A.page, size:A.size });
  try {
    const d = await api("/api/actresses?" + p);
    $("asub").textContent = `演员档案 · 共 ${fmtNum(d.total)} 位（按作品数排序）`;
    $("alist").innerHTML = d.items.length ? `<div class="agrid">${d.items.map(a => `
      <div class="acard" data-name="${esc(a.name)}">
        <div class="av">${a.avatar ? `<img src="${a.avatar}" loading="lazy" onerror="this.parentNode.textContent='${esc((a.name||"?").slice(0,1))}'">` : esc((a.name || "?").slice(0,1))}</div>
        <div class="an" title="${esc(a.name)}">${esc(a.name)}</div>
        <div class="aw">作品 ${fmtNum(a.work_count)}</div>
      </div>`).join("")}</div>` : '<div class="empty">没有匹配的演员</div>';
    $("alist").querySelectorAll(".acard").forEach(x => x.onclick = () => window.open(`http://${location.hostname}:9208/persons?q=${encodeURIComponent(x.dataset.name)}`, "_blank"));
    const pages = Math.max(1, Math.ceil(d.total / d.size));
    $("apager").innerHTML = `<button class="btn" id="aprev" ${d.page<=1?"disabled":""}>上一页</button><span>${d.page} / ${pages}</span><button class="btn" id="anext" ${d.page>=pages?"disabled":""}>下一页</button>`;
    $("aprev").onclick = () => { if (A.page > 1){ A.page--; loadActresses(); } };
    $("anext").onclick = () => { if (A.page < pages){ A.page++; loadActresses(); } };
  } catch(e){ $("alist").innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; }
}

/* ================= 数据源 ================= */
async function renderData(){
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">SYSTEM</div><div class="h1">数据源</div><div class="sub">存储挂载 · 路径映射 · 数据库</div></div><div class="loading">加载中…</div>`;
  let d;
  try { d = await api("/api/config"); CFG = d; renderTopDisk(); } catch(e){ c.innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; return; }
  const db = d.db || {};
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">SYSTEM</div><div class="h1">数据源</div><div class="sub">存储挂载 · 路径映射 · 数据库</div></div>
    <div class="panel"><h3>存储空间</h3>${(d.disks||[]).map(diskHtml).join("")}</div>
    <div class="panel"><h3>容器路径 → 宿主路径</h3>
      <table class="tbl"><thead><tr><th>容器内</th><th>宿主</th></tr></thead><tbody>
      ${(d.path_map||[]).map(m => `<tr><td><code>${esc(m.container)}</code></td><td><code>${esc(m.host)}</code></td></tr>`).join("")}
      </tbody></table></div>
    <div class="panel"><h3>数据库 mdc_ng.db</h3>
      <div class="statrow" style="padding-bottom:0">
        <div class="si">文件大小<b>${fmtBytes(db.size)}</b></div>
        ${Object.entries(db.counts||{}).map(([k,v]) => `<div class="si">${esc(k)}<b>${fmtNum(v)}</b></div>`).join("")}
      </div></div>`;
}

/* ================= 设置 ================= */
const CFG_NAMES = {common:"通用", watermark:"水印", parser:"解析", naming:"命名", download:"下载", metadata:"元数据", provider:"数据源 Provider", nfo:"NFO", proxy:"代理", actress:"演员", system:"系统", webhook:"Webhook", wash:"洗版"};
function featPanelHtml(f){
  const det = f.mdc_detected || {};
  const srcTxt = {auto:"自动检测", config:"配置文件", env:"环境变量 MMA_MDC"}[f.mdc_source] || f.mdc_source;
  return `<div class="panel" id="featPanel">
    <h3>功能开关</h3>
    <div class="kv">
      <div class="k"><b>MDCNG 刮削集成</b>：<span style="color:${f.mdc ? "#30a46c" : "#e5484d"};font-weight:700">${f.mdc ? "已开启" : "已关闭"}</span> <span style="color:var(--dim)">· ${esc(srcTxt)} · ${esc(f.mdc_reason || "")}</span></div>
      <div class="k"><b>自动检测</b>：mdc_ng.db ${det.db ? "可读" : "未找到"} · MDC 后端 9207 ${det.api ? "可达" : "不可达"}</div>
      <div class="k"><b>Emby</b>：${f.emby ? "已检测到" : "未检测到"} <span style="color:var(--dim)">· 配置文件 ${esc(f.config_file || "")}</span></div>
    </div>
    <div style="display:flex;gap:8px;margin-top:10px;flex-wrap:wrap">
      <button class="btn primary" id="featOn">开启 MDCNG</button>
      <button class="btn" id="featOff">关闭 MDCNG</button>
      <button class="btn" id="featAuto">恢复自动检测</button>
      <button class="btn" id="featRedetect">重新检测</button>
    </div>
    ${f.mdc_source === "env" ? '<div class="sub" style="margin-top:8px">当前由环境变量 MMA_MDC 控制，界面开关会写入配置文件但会被环境变量覆盖。</div>' : ""}
  </div>`;
}
async function renderSettings(){
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">SYSTEM</div><div class="h1">设置</div><div class="sub">功能开关 · 媒体库管理</div></div><div class="loading">加载中…</div>`;
  let f;
  try { f = await api("/api/capabilities"); } catch(e){ f = { mdc: !!CAP.mdc, mdc_source: "auto", mdc_detected: {}, mdc_reason: "", config_file: "" }; }
  await ensureLibs();
  const wireFeat = () => {
    const post = async (body) => {
      try {
        const r = await api("/api/features", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify(body) });
        CAP.mdc = !!r.mdc; applyCapabilities();
        toast(r.mdc ? "MDCNG 集成已开启" : "MDCNG 集成已关闭");
        STATS = await api("/api/stats").catch(() => STATS);
        if (!r.mdc && MDC_PAGES.includes(currentPage())) location.hash = "#/overview";
        renderSettings();
      } catch(e){ toast("操作失败：" + e.message, true); }
    };
    if ($("featOn")) $("featOn").onclick = () => post({ mdc: true });
    if ($("featOff")) $("featOff").onclick = () => post({ mdc: false });
    if ($("featAuto")) $("featAuto").onclick = () => post({ mdc: null });
    if ($("featRedetect")) $("featRedetect").onclick = () => post({});
  };
  const roots = (f.media_roots || []).map(x => `<code style="font-size:12px">${esc(x.path)}</code>`).join(" · ") || "（无可用媒体目录）";
  const runtimePanel = `<div class="panel" id="runtimePanel">
    <h3>运行信息 <span style="color:var(--dim2);font-weight:400">· 路径由环境变量/配置文件决定，改完重启生效</span></h3>
    <div style="display:flex;flex-direction:column;gap:6px;font-size:13px">
      <div class="k"><b>版本</b>：v${esc(f.version || CAP.version || "")}</div>
      <div class="k"><b>配置文件</b>：<code style="font-size:12px">${esc(f.config_file || "")}</code></div>
      <div class="k"><b>进度文件</b>：<code style="font-size:12px">${esc(f.progress_file || "")}</code></div>
      <div class="k"><b>媒体目录</b>：${roots}</div>
      <div class="k"><b>Emby 数据库</b>：${f.emby_db ? "已找到" : "未配置（仅文件夹库模式）"} <code style="font-size:12px">${esc(f.emby_db_path || "")}</code> · 服务端 ${f.emby_up ? "在线" : "离线/未连接"}</div>
      <div class="k"><b>媒体库</b>：共 ${f.libraries || 0} 个（文件夹 ${f.libraries_folder || 0} / Emby ${f.libraries_emby || 0}）</div>
    </div>
  </div>`;
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">SYSTEM</div><div class="h1">设置</div><div class="sub">功能开关 · 媒体库管理 · 运行信息</div></div>` +
    runtimePanel + featPanelHtml(f) + libManagerHtml();
  wireFeat(); wireLibManager();
}

/* ================= 日志 ================= */
async function renderLogs(){
  const c = $("content");
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">SYSTEM</div><div class="h1">日志</div><div class="sub">mdc_ng.db · log 表（最新在前）</div></div>
    <div class="panel filterbar">
      <div class="statusTabs" id="lvlTabs"></div>
      <div class="fright">
        <input id="ltid" class="search" style="width:160px" placeholder="按任务 ID 过滤" value="${esc(L.tid)}">
        <button class="btn primary" id="lbtn">查询</button>
      </div>
    </div>
    <div id="llist"><div class="loading">加载中…</div></div>
    <div class="pager" id="lpager"></div>`;
  const tabs = [["all","全部"],["Error","Error"],["Warn","Warn"],["Info","Info"]];
  $("lvlTabs").innerHTML = tabs.map(([k, n]) => `<div class="stab ${L.level===k?"active":""}" data-k="${k}">${n}</div>`).join("");
  $("lvlTabs").querySelectorAll(".stab").forEach(t => t.onclick = () => { L.level = t.dataset.k; L.page = 1; $("lvlTabs").querySelectorAll(".stab").forEach(x => x.classList.toggle("active", x.dataset.k === L.level)); loadLogs(); });
  $("lbtn").onclick = () => { L.tid = $("ltid").value.trim(); L.page = 1; loadLogs(); };
  $("ltid").onkeydown = e => { if (e.key === "Enter") $("lbtn").click(); };
  loadLogs();
}
async function loadLogs(){
  const p = new URLSearchParams({ level:L.level, task_id:L.tid, page:L.page, size:L.size });
  try {
    const d = await api("/api/logs?" + p);
    $("llist").innerHTML = d.items.length ? `<div class="tblwrap"><table class="tbl">
      <thead><tr><th>任务</th><th>阶段</th><th>级别</th><th>内容</th></tr></thead>
      <tbody>${d.items.map(x => `<tr>
        <td><a href="http://${location.hostname}:9208/tasks/${x.task_id}" target="_blank" style="color:var(--accent);text-decoration:none">#${x.task_id}</a></td>
        <td>${x.stage}</td>
        <td><span style="color:${x.level==="Error"?"var(--bad)":x.level==="Warn"?"var(--warn)":"var(--dim)"};font-weight:600">${esc(x.level)}</span></td>
        <td style="word-break:break-all">${esc(x.message)}</td></tr>`).join("")}</tbody></table></div>` : '<div class="empty">没有日志</div>';
    $("lpager").innerHTML = `<button class="btn" id="lprev" ${d.page<=1?"disabled":""}>上一页</button><span>第 ${d.page} 页</span><button class="btn" id="lnext" ${d.has_more?"":"disabled"}>下一页</button>`;
    $("lprev").onclick = () => { if (L.page > 1){ L.page--; loadLogs(); } };
    $("lnext").onclick = () => { if (d.has_more){ L.page++; loadLogs(); } };
  } catch(e){ $("llist").innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; }
}

/* ================= Emby 媒体库（仅 JAV 27 库） ================= */
const E = { lib:"", filter:"any", q:"", page:1, size:24, items:[], total:0 };
const ETABS = [["any","全部缺失"],["overview","无源数据"],["poster","无海报"],["all","全部"]];
let EOV = null;

async function renderEmby(){
  const c = $("content");
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">MEDIA LIBRARY</div><div class="h1">Emby 媒体库</div><div class="sub">对接 <b id="elibcnt">—</b> 个库（设置 → 媒体库管理里自定义）· 直读 Emby library.db · 手动补刮</div></div>
    <div class="tiles" id="embyTiles"><div class="loading" style="grid-column:1/-1">加载中…</div></div>
    <div class="panel filterbar">
      <div class="statusTabs" id="etabs"></div>
      <div class="fright">
        <select class="sel" id="elib"></select>
        <input id="eq" class="search" placeholder="搜索番号 / 名称 / 路径…" value="${esc(E.q)}">
        <button class="btn" id="elibmgr">库管理</button>
        <button class="btn primary" id="erefresh">刷新</button>
      </div>
    </div>
    <div class="panel" id="libmgrPanel" style="display:none"></div>
    <div class="elibrow" id="elibrow"></div>
    <div id="elistWrap"><div class="loading">加载中…</div></div>
    <div class="pager" id="epager"></div>`;
  $("etabs").innerHTML = ETABS.map(([k, n]) => `<div class="stab ${E.filter===k?"active":""}" data-k="${k}">${n}</div>`).join("");
  $("etabs").querySelectorAll(".stab").forEach(t => t.onclick = () => { E.filter = t.dataset.k; E.page = 1; $("etabs").querySelectorAll(".stab").forEach(x => x.classList.toggle("active", x.dataset.k === E.filter)); loadEmby(); });
  $("elib").onchange = e => { E.lib = e.target.value; E.page = 1; loadEmby(); };
  let timer;
  $("eq").addEventListener("input", e => { clearTimeout(timer); timer = setTimeout(() => { E.q = e.target.value.trim(); E.page = 1; loadEmby(); }, 300); });
  $("erefresh").onclick = () => { EOV = null; loadEmbyOverview(true).then(renderEmbyTiles); loadEmby(); };
  await ensureLibs();
  if ($("elibcnt")) $("elibcnt").textContent = (LIBS.libraries || []).length;
  if ($("elibmgr")) $("elibmgr").onclick = () => {
    const mp = $("libmgrPanel");
    if (!mp) return;
    if (mp.style.display !== "none"){ mp.style.display = "none"; return; }
    const em = (LIBS.libraries || []);
    mp.innerHTML = `<h3>对接库管理 <span style="color:var(--dim2);font-weight:400">· 勾选要在 Emby 媒体库页显示的库（增删库去 设置 → 媒体库管理）</span></h3>` +
      `<div style="display:flex;flex-wrap:wrap;gap:6px;margin-top:8px">` +
      (em.length ? em.map(l => `<label style="display:inline-flex;align-items:center;gap:4px;padding:4px 8px;border:1px solid var(--line);border-radius:6px;cursor:pointer;font-size:12.5px;background:var(--card)"><input type="checkbox" data-embychk="${esc(l.name)}" ${l.emby_page ? "checked" : ""}>${esc(l.name)}</label>`).join("") : '<span class="sub">还没有媒体库</span>') +
      `</div>` +
      `<div style="display:flex;gap:8px;margin-top:10px"><button class="btn" id="emby_chkAll">全选</button><button class="btn" id="emby_chkNone">全不选</button><button class="btn primary" id="emby_chkSave">保存</button></div>`;
    mp.style.display = "";
    const boxes = () => [...mp.querySelectorAll("[data-embychk]")];
    $("emby_chkAll").onclick = () => boxes().forEach(b => { b.checked = true; });
    $("emby_chkNone").onclick = () => boxes().forEach(b => { b.checked = false; });
    $("emby_chkSave").onclick = async () => {
      const on = new Set(boxes().filter(b => b.checked).map(b => b.dataset.embychk));
      const arr = (LIBS.libraries || []).map(l => Object.assign({}, l, { emby_page: on.has(l.name) }));
      if (await saveLibraries(arr, `已保存，对接 ${on.size} 个库`)){
        EOV = null;
        if (E.lib && !on.has(E.lib)) E.lib = "";
        E.page = 1;
        renderEmby();
      }
    };
  };
  await loadEmbyOverview();
  renderEmbyTiles();
  renderEmbyLibSelect();
  loadEmby();
}
async function loadEmbyOverview(force){
  try { EOV = await api("/api/emby/overview" + (force ? "?force=1" : "")); } catch(e){ EOV = null; toast("Emby 概览加载失败：" + e.message, true); }
}
function renderEmbyTiles(){
  const t = $("embyTiles"); if (!t) return;
  const d = EOV;
  if (!d) { t.innerHTML = '<div class="empty" style="grid-column:1/-1">无法读取 Emby library.db</div>'; return; }
  const tile = (v, l, cls) => `<div class="tile ${cls||""}"><div class="tv">${fmtNum(v)}</div><div class="tl">${l}</div></div>`;
  t.innerHTML = tile(d.total, "JAV 电影总数", "blue") + tile(d.no_overview, "无源数据（缺简介）", "") + tile(d.no_poster, "无海报", "bad") + tile((d.libs||[]).length, "已对接库数", "");
}
function renderEmbyLibSelect(){
  const s = $("elib"); if (!s || !EOV) return;
  s.innerHTML = `<option value="">全部 ${(EOV.libs||[]).length} 库</option>` + (EOV.libs||[]).map(l => `<option value="${esc(l.name)}" ${E.lib===l.name?"selected":""}>${esc(l.name)} (${fmtNum(l.total)})</option>`).join("");
  const row = $("elibrow"); if (!row) return;
  row.innerHTML = (EOV.libs||[]).map(l => `<div class="elib ${E.lib===l.name?"active":""}" data-lib="${esc(l.name)}" title="缺源数据 ${l.no_overview} · 缺海报 ${l.no_poster}">${esc(l.name.replace("小姐姐",""))}<b>${fmtNum(l.total)}</b></div>`).join("");
  row.querySelectorAll(".elib").forEach(x => x.onclick = () => { E.lib = E.lib === x.dataset.lib ? "" : x.dataset.lib; E.page = 1; $("elib").value = E.lib; renderEmbyLibSelect(); loadEmby(); });
}
function embyCard(it){
  const badges = `${!it.has_poster ? '<span class="badge errb">无海报</span>' : ""}${!it.has_overview ? '<span class="badge ltx" style="left:6px;right:auto;background:#6b7280">无源数据</span>' : ""}`;
  return `<div class="card" data-eid="${esc(it.id)}">
    <div class="thumb"><img src="${esc(it.poster)}" loading="lazy" onerror="this.remove()">${badges}</div>
    <div class="body">
      <div class="num" title="${esc(it.name)}">${esc(it.name || "(无名称)")}</div>
      <div class="chips"><span class="tag">${esc(it.lib)}</span>${it.has_nfo ? '<span class="vt sub">有NFO</span>' : '<span class="vt cen">无NFO</span>'}${it.has_poster_file ? '<span class="vt res">有海报文件</span>' : '<span class="vt cen">无海报文件</span>'}${(CAP.mdc && it.mdc_id) ? `<span class="vt">MDC #${it.mdc_id}</span>` : ""}</div>
      <div class="line wrap" title="${esc(it.folder)}"><span class="pl">目录：</span>${brk(it.folder)}</div>
      <div class="line wrap" title="${esc(it.path)}"><span class="pl">文件：</span>${brk(it.path.split("/").pop())}</div>
      <div class="acts">
        <button data-eact="refresh" title="Emby 重新刮削（走 Emby 插件 MovieDb/MetaTube/ThePornDB）">Emby 刷新</button>
        <button data-eact="nfo_push" title="把目录 NFO 的简介/类型写回 Emby">NFO 回写</button>
        ${(CAP.mdc && it.mdc_id) ? '<button data-eact="mdc_restart" title="让 MDC 重刮这条任务">MDC 重刮</button>' : ""}
      </div>
    </div>
  </div>`;
}
async function loadEmby(){
  const p = new URLSearchParams({ lib:E.lib, filter:E.filter, q:E.q, page:E.page, size:E.size });
  try {
    const d = await api("/api/emby/items?" + p);
    E.items = d.items; E.total = d.total;
    const wrap = $("elistWrap");
    wrap.innerHTML = d.items.length ? `<div class="grid">${d.items.map(embyCard).join("")}</div>` : '<div class="empty">没有匹配的条目</div>';
    wrap.querySelectorAll(".card").forEach(card => {
      const id = card.dataset.eid;
      card.querySelectorAll(".acts button").forEach(b => b.onclick = e => { e.stopPropagation(); embyAction(id, b.dataset.eact, b); });
    });
    const pages = Math.max(1, Math.ceil(E.total / E.size));
    $("epager").innerHTML = `<button class="btn" id="eprev" ${E.page<=1?"disabled":""}>上一页</button><span>${E.page} / ${pages} · 共 ${fmtNum(E.total)} 条</span><button class="btn" id="enext" ${E.page>=pages?"disabled":""}>下一页</button>`;
    $("eprev").onclick = () => { if (E.page > 1){ E.page--; loadEmby(); window.scrollTo(0,0); } };
    $("enext").onclick = () => { if (E.page < pages){ E.page++; loadEmby(); window.scrollTo(0,0); } };
  } catch(e){ $("elistWrap").innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; }
}
async function embyAction(id, act, btn){
  const old = btn ? btn.textContent : "";
  if (btn){ btn.disabled = true; btn.textContent = "…"; }
  try {
    const d = await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id, action: act }) });
    if (act === "refresh") toast("Emby 刷新已提交，稍后重载看结果");
    else if (act === "nfo_push"){
      if (d.changed && d.changed.length) toast(`NFO 已回写：${d.changed.join(" / ")}${d.empty_plot ? "（plot 为空）" : ""}`);
      else toast(d.empty_plot ? "NFO 里 plot 是空的，没有可回写的内容" : "NFO 里没有可回写的字段", true);
    } else if (act === "mdc_restart") toast(`已提交 MDC 重刮 #${d.mdc_id}`);
    if (act === "refresh") setTimeout(() => loadEmby(), 4000);
  } catch(e){ toast("操作失败：" + e.message, true); }
  finally { if (btn){ btn.disabled = false; btn.textContent = old; } }
}

bindPlayer();
bindMdcDetail();
/* ================= boot ================= */
async function loadStats(){ try { STATS = await api("/api/stats"); } catch(e){} }
(async () => {
  try {
    const me = await fetch("/api/me", { credentials: "same-origin" });
    if (!me.ok) {
      document.body.classList.remove("logged-in");
      return;
    }
    document.body.classList.add("logged-in");
  } catch(e) { return; }
  try {
    const cap = await api("/api/capabilities");
    CAP = Object.assign({ mdc:true, emby:true }, cap);
  } catch(e){}
  applyCapabilities();
  wireFolderPicker();
  await Promise.all([
    CAP.mdc ? loadStats() : Promise.resolve(),
    api("/api/config").then(d => { CFG = d; }).catch(() => {})
  ]);
  renderTopDisk();
  route();
  initRealtime();
})();

/* ================= 实时更新（SSE） ================= */
let _rtTimer = null;
function initRealtime(){
  if (!window.EventSource) return;
  let es;
  try { es = new EventSource("/api/events"); } catch(e){ return; }
  es.addEventListener("item", ev => {
    let d = {};
    try { d = JSON.parse((ev && ev.data) || "{}"); } catch(e){}
    const pg = currentPage();
    clearTimeout(_rtTimer);
    _rtTimer = setTimeout(() => {
      const sy = window.scrollY;
      if (pg === "overview"){
        renderOverview().then(() => window.scrollTo(0, sy));
      } else if (pg === "lib"){
        if (!d.lib || d.lib === currentLib()) renderLib().then(() => window.scrollTo(0, sy));
      } else if (pg === "movie"){
        if (d.id === currentMovieId() || d.action === "removed") renderMovie();
      } else if (pg === "emby"){
        renderEmby().then(() => window.scrollTo(0, sy));
      }
    }, 700);
  });
}
/* PWA：注册 Service Worker（仅 https 或 localhost 生效，局域网 http 下浏览器会跳过，不影响使用） */
