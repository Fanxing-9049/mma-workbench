// @ts-nocheck
import { $, esc, fmtNum, api, toast } from "../../shared/src/index";
import { brk } from "./tasks";

export interface EmbyDeps {
  getCap: () => any;
  getLibs: () => any;
  currentPage: () => string;
  ensureLibs: () => Promise<any>;
  saveLibraries: (libs: any, msg: string) => Promise<any>;
  openAdminDetail: (id: any) => void;
  adMdcClass: (st: any) => string;
  getMdcSt: () => any;
}

let deps: EmbyDeps;

export function initEmby(d: EmbyDeps): void {
  deps = d;
}

/* ================= Emby 媒体库（仅 JAV 27 库） ================= */
const E = { lib:"", filter:"all", q:"", page:1, size:24, items:[], total:0 };
const ETABS = [["all","全部"],["any","全部缺失"],["overview","无源数据"],["poster","无海报"]];
let EOV = null;
export const ELIB_CACHE = new Map();
let ELIB_REQ = 0, ELIB_CTL = null;

export async function renderEmby(){
  const c = $("content");
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">MEDIA LIBRARY</div><div class="h1">MMA 媒体库</div><div class="sub">对接 <b id="elibcnt">—</b> 个库（设置 → 媒体库管理里自定义）· 读取 MMA 自己的索引库 mma_catalog.db · 不依赖 Emby</div></div>
    <div class="tiles" id="embyTiles"><div class="loading" style="grid-column:1/-1">加载中…</div></div>
    <div class="panel" id="watchPanel" style="margin-bottom:14px"><div class="loading">监控状态加载中…</div></div>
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
  $("elib").onchange = e => { E.lib = e.target.value; E.page = 1; syncEmbyLibActive(); loadEmby(); };
  let timer;
  $("eq").addEventListener("input", e => { clearTimeout(timer); timer = setTimeout(() => { E.q = e.target.value.trim(); E.page = 1; loadEmby(); }, 300); });
  $("erefresh").onclick = () => { EOV = null; ELIB_CACHE.clear(); loadEmbyOverview(true).then(renderEmbyTiles); loadEmby(); loadWatchStatus(); };
  await deps.ensureLibs();
  if ($("elibcnt")) $("elibcnt").textContent = (deps.getLibs() && deps.getLibs().libraries || []).length;
  if ($("elibmgr")) $("elibmgr").onclick = () => {
    const mp = $("libmgrPanel");
    if (!mp) return;
    if (mp.style.display !== "none"){ mp.style.display = "none"; return; }
    const em = (deps.getLibs() && deps.getLibs().libraries || []);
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
      const arr = (deps.getLibs() && deps.getLibs().libraries || []).map(l => Object.assign({}, l, { emby_page: on.has(l.name) }));
      if (await deps.saveLibraries(arr, `已保存，对接 ${on.size} 个库`)){
        EOV = null;
        if (E.lib && !on.has(E.lib)) E.lib = "";
        E.page = 1;
        renderEmby();
      }
    };
  };
  loadEmbyOverview().then(() => { renderEmbyTiles(); renderEmbyLibSelect(); });
  loadEmby();
  startWatchPoll();
}
let WATCH_TIMER = null;
export function stopWatchPoll(){
  if (WATCH_TIMER){ clearInterval(WATCH_TIMER); WATCH_TIMER = null; }
}
function startWatchPoll(){
  stopWatchPoll();
  loadWatchStatus();
  WATCH_TIMER = setInterval(() => {
    if (deps.currentPage() !== "emby"){ stopWatchPoll(); return; }
    loadWatchStatus();
  }, 10000);
}
async function loadWatchStatus(){
  const p = $("watchPanel"); if (!p) return;
  try {
    const d = await api("/api/catalog/watch/status", { timeout: 15000 });
    renderWatchPanel(d);
    const btn = $("watchToggle");
    if (btn) btn.onclick = async () => {
      const enabled = btn.dataset.en === "1";
      btn.disabled = true;
      try {
        await api("/api/system-config", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ catalog_watch: enabled ? "1" : "0" }) });
        toast(enabled ? "实时监控已开启" : "实时监控已关闭");
        setTimeout(loadWatchStatus, 400);
      } catch(e){ toast("操作失败：" + e.message, true); btn.disabled = false; }
    };
  } catch(e){
    p.innerHTML = `<div class="empty">监控状态加载失败：${esc(e.message)}</div>`;
  }
}
function renderWatchPanel(d){
  const p = $("watchPanel"); if (!p) return;
  const max = Number(d.max_user_watches) || 0;
  const watches = Number(d.watches) || 0;
  const pct = max ? Math.round(watches / max * 100) : 0;
  const failed = d.failed || [];
  const roots = d.roots || [];
  const state = d.enabled ? `<span class="pill" style="margin-left:8px">运行中</span>` : `<span class="pill" style="margin-left:8px;color:var(--bad)">未运行</span>`;
  const failHtml = failed.length
    ? `<div style="margin-top:8px;font-size:12px;color:var(--bad);word-break:break-all">失败 watch：${failed.slice(0,5).map(f => `<code>${esc(f.path)}</code> (${f.attempts} 次)`).join(" · ")}${failed.length > 5 ? ` 等 ${failed.length} 个` : ""}</div>`
    : "";
  const errHtml = d.last_error ? `<div style="margin-top:6px;font-size:12px;color:var(--bad);word-break:break-all">最近错误：${esc(d.last_error)}${d.last_error_at ? " · " + esc(d.last_error_at) : ""}</div>` : "";
  const rootsHtml = roots.length
    ? `<details style="margin-top:8px"><summary style="cursor:pointer;color:var(--dim2);font-size:12px">媒体库根目录（${roots.length}）</summary><div style="margin-top:6px;font-size:12px;color:var(--dim2);word-break:break-all;line-height:1.7">${roots.map(r => `<code>${esc(r)}</code>`).join(" · ")}</div></details>`
    : "";
  const btn = d.enabled
    ? `<button class="btn sm" id="watchToggle" data-en="0">关闭监控</button>`
    : `<button class="btn sm primary" id="watchToggle" data-en="1">开启监控</button>`;
  p.innerHTML = `
    <div style="display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap">
      <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap"><b>实时监控</b>${state}${btn}</div>
      <div style="font-size:12px;color:var(--dim2)">inotify watch ${fmtNum(watches)} / ${fmtNum(max)}（${pct}%） · 重试 ${fmtNum(d.retries || 0)} · 事件 ${fmtNum(d.events || 0)}</div>
    </div>
    <div style="margin-top:6px;font-size:12px;color:var(--dim2)">媒体库根目录 ${fmtNum(roots.length)} 个 · 失败 ${fmtNum(d.failed_count || 0)} 个${d.started_at ? " · 启动 " + esc(d.started_at) : ""}${d.last_event ? " · 最近事件 " + esc(d.last_event) : ""}</div>
    ${failHtml}${errHtml}${rootsHtml}`;
}
async function loadEmbyOverview(force){
  try { EOV = await api("/api/emby/overview" + (force ? "?force=1" : ""), { timeout: 15000 }); } catch(e){ EOV = null; toast("MMA 媒体库概览加载失败：" + e.message, true); }
}
function renderEmbyTiles(){
  const t = $("embyTiles"); if (!t) return;
  const d = EOV;
  if (!d) { t.innerHTML = '<div class="empty" style="grid-column:1/-1">无法读取 MMA 索引库 mma_catalog.db</div>'; return; }
  const tile = (v, l, cls) => `<div class="tile ${cls||""}"><div class="tv">${fmtNum(v)}</div><div class="tl">${l}</div></div>`;
  t.innerHTML = tile(d.total, "媒体总数", "blue") + tile(d.no_overview, "无源数据（缺简介）", "") + tile(d.no_poster, "无海报", "bad") + tile((d.libs||[]).length, "媒体库数", "");
}
function renderEmbyLibSelect(){
  const s = $("elib"); if (!s || !EOV) return;
  s.innerHTML = `<option value="">全部 ${(EOV.libs||[]).length} 库</option>` + (EOV.libs||[]).map(l => `<option value="${esc(l.name)}" ${E.lib===l.name?"selected":""}>${esc(l.name)} (${fmtNum(l.total)})</option>`).join("");
  const row = $("elibrow"); if (!row) return;
  row.innerHTML = (EOV.libs||[]).map(l => `<div class="elib ${E.lib===l.name?"active":""}" data-lib="${esc(l.name)}" title="缺源数据 ${l.no_overview} · 缺海报 ${l.no_poster}">${esc(l.name.replace("小姐姐",""))}<b>${fmtNum(l.total)}</b></div>`).join("");
  row.querySelectorAll(".elib").forEach(x => x.onclick = () => { E.lib = E.lib === x.dataset.lib ? "" : x.dataset.lib; E.page = 1; syncEmbyLibActive(); loadEmby(); });
}
function syncEmbyLibActive(){
  const row = $("elibrow");
  if (row) row.querySelectorAll(".elib").forEach(x => x.classList.toggle("active", x.dataset.lib === E.lib));
  const s = $("elib");
  if (s) s.value = E.lib;
}
function mdcCardTag(it){
  if (!deps.getCap().mdc) return "";
  if (!it.local) return it.mdc_id ? `<span class="vt">MDC #${it.mdc_id}</span>` : "";
  if (it.mdc_lib === false) return '<span class="vt mdc-none">非 MDC 库</span>';
  if (it.mdc_state === "unlinked" || !it.mdc_id) return '<span class="vt mdc-none">未关联 MDC</span>';
  const st = Number(it.mdc_status);
  const label = st === 2 ? "MDC 已刮削" : ((st === -1 || st === -2) ? "MDC 失败" : ((st === 0 || st === 1 || st === 3 || st === 4) ? "MDC 进行中" : ("MDC " + (deps.getMdcSt()[st] || st))));
  return `<span class="${deps.adMdcClass(st)}" title="MDC #${it.mdc_id}">${esc(label)}</span>`;
}
function embyCard(it){
  const badges = `${!it.has_poster ? '<span class="badge errb">无海报</span>' : ""}${!it.has_overview ? '<span class="badge ltx" style="left:6px;right:auto;background:#6b7280">无源数据</span>' : ""}`;
  const typeTag = it.is_series ? `<span class="tag">剧集 · ${fmtNum(it.episode_count || 0)} 集</span>` : '<span class="tag">影片</span>';
  const acts = it.local
    ? '<button data-eact="open" title="在后台内嵌查看详情并播放">查看详情</button>'
    : `<button data-eact="refresh" title="Emby 重新刮削（走 Emby 插件 MovieDb/MetaTube/ThePornDB）">Emby 刷新</button>
        <button data-eact="nfo_push" title="把目录 NFO 的简介/类型写回 Emby">NFO 回写</button>
        ${(deps.getCap().mdc && it.mdc_id) ? '<button data-eact="mdc_restart" title="让 MDC 重刮这条任务">MDC 重刮</button>' : ""}`;
  return `<div class="card" data-eid="${esc(it.id)}">
    <div class="thumb"><img src="${esc(it.poster)}" loading="lazy" onerror="this.remove()">${badges}</div>
    <div class="body">
      <div class="num" title="${esc(it.name)}">${esc(it.name || "(无名称)")}</div>
      <div class="chips"><span class="tag">${esc(it.lib)}</span>${typeTag}${it.has_nfo ? '<span class="vt sub">有NFO</span>' : '<span class="vt cen">无NFO</span>'}${it.has_poster_file ? '<span class="vt res">有海报文件</span>' : '<span class="vt cen">无海报文件</span>'}${mdcCardTag(it)}</div>
      <div class="line wrap" title="${esc(it.folder)}"><span class="pl">目录：</span>${brk(it.folder)}</div>
      <div class="line wrap" title="${esc(it.path)}"><span class="pl">文件：</span>${brk(it.path.split("/").pop())}</div>
      <div class="acts">${acts}</div>
    </div>
  </div>`;
}
export async function loadEmby(){
  const seq = ++ELIB_REQ;
  if (ELIB_CTL){ try { ELIB_CTL.abort(); } catch(_){} }
  const ctl = new AbortController(); ELIB_CTL = ctl;
  const p = new URLSearchParams({ lib:E.lib, filter:E.filter, q:E.q, page:E.page, size:E.size });
  const key = p.toString();
  const wrap = $("elistWrap");
  const hit = ELIB_CACHE.get(key);
  if (hit && Date.now() - hit.at < 60000){ renderEmbyList(hit.data); return; }
  if (wrap){
    if (!wrap.querySelector(".card")) wrap.innerHTML = '<div class="loading">加载中…</div>';
    else wrap.style.opacity = ".55";
  }
  try {
    const d = await api("/api/emby/items?" + p, { signal: ctl.signal });
    if (seq !== ELIB_REQ) return;
    ELIB_CACHE.set(key, { at: Date.now(), data: d });
    if (ELIB_CACHE.size > 40) ELIB_CACHE.delete(ELIB_CACHE.keys().next().value);
    renderEmbyList(d);
  } catch(e){
    if (e.name === "AbortError" || seq !== ELIB_REQ) return;
    if (wrap) wrap.innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`;
  } finally {
    if (seq === ELIB_REQ && wrap) wrap.style.opacity = "";
  }
}
function renderEmbyList(d){
  E.items = d.items; E.total = d.total;
  const wrap = $("elistWrap"); if (!wrap) return;
  wrap.innerHTML = d.items.length ? `<div class="grid">${d.items.map(embyCard).join("")}</div>` : '<div class="empty">没有匹配的条目</div>';
  wrap.querySelectorAll(".card").forEach(card => {
    const id = card.dataset.eid;
    card.onclick = e => { if (e.target.closest(".acts")) return; deps.openAdminDetail(id); };
    card.querySelectorAll(".acts button").forEach(b => b.onclick = e => {
      e.stopPropagation();
      if (b.dataset.eact === "open"){ deps.openAdminDetail(id); return; }
      embyAction(id, b.dataset.eact, b);
    });
  });
  const pages = Math.max(1, Math.ceil(E.total / E.size));
  $("epager").innerHTML = `<button class="btn" id="eprev" ${E.page<=1?"disabled":""}>上一页</button><span>${E.page} / ${pages} · 共 ${fmtNum(E.total)} 条</span><button class="btn" id="enext" ${E.page>=pages?"disabled":""}>下一页</button>`;
  $("eprev").onclick = () => { if (E.page > 1){ E.page--; loadEmby(); window.scrollTo(0,0); } };
  $("enext").onclick = () => { if (E.page < pages){ E.page++; loadEmby(); window.scrollTo(0,0); } };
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
