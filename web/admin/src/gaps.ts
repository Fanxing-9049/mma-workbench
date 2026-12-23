import { $, esc, fmtNum, api, toast } from "../../shared/src/index";

export interface GapDeps {
  currentPage: () => string;
  ensureLibs: () => Promise<any>;
  getLibs: () => any;
  openDetail: (id: string) => void;
}

let deps: GapDeps;

export function initGaps(d: GapDeps): void {
  deps = d;
}

const G = { filter: "any", lib: "", q: "", page: 1, size: 30, stats: null as any, items: [] as any[], total: 0 };
let GAP_REQ = 0;
let GAP_STATS_TIMER: any = null;
let GAP_BATCH_TIMER: any = null, GAP_BATCH_ID: any = null;

/* ================= 查缺补漏工作台 ================= */
function gapTag(text, color = ""){
  return `<span class="tag"${color ? ` style="color:var(--${color});border-color:var(--${color})"` : ""}>${esc(text)}</span>`;
}
function gapTabsHtml(){
  const tabs = [["all","全部"],["poster","缺海报"],["overview","缺简介"],["ep_plot","缺分集简介"],["any","缺任一"],["mdc_unlinked","未关联 MDC"],["mdc_linked","已关联 MDC"],["mdc_failed","任务失败"]];
  if (G.stats && G.stats.western_enabled) {
    tabs.push(["western_all","欧美全部"],["western_done","欧美已刮削"],["western_failed","欧美失败/限流"],["western_unknown","欧美未刮削"],["western_missing","欧美缺元数据"]);
  }
  return tabs.map(([k,n]) => `<div class="stab ${G.filter===k?"active":""}" data-gapk="${k}">${n}</div>`).join("");
}
function syncGapTabs(){
  const el = $("gapTabs"); if (!el) return;
  el.innerHTML = gapTabsHtml();
  el.querySelectorAll(".stab").forEach(t => t.onclick = () => setGapFilter(t.dataset.gapk));
}
function gapBatchVisible(){
  if (G.filter.startsWith("western_")) return false;
  return ["poster","overview","any","mdc_failed","mdc_linked"].includes(G.filter);
}
function gapSyncBatchBtn(){
  const b = $("gapBatch");
  if (b) b.style.display = gapBatchVisible() ? "" : "none";
  const isWestern = G.filter.startsWith("western_");
  const be = $("gapBatchEp");
  if (be) be.style.display = !isWestern && G.filter === "ep_plot" ? "" : "none";
  const bt = $("gapBatchTmdb");
  if (bt) bt.style.display = !isWestern && ["poster","overview","any"].includes(G.filter) ? "" : "none";
}
function setGapFilter(f){
  G.filter = f; G.page = 1; G.items = []; G.total = 0;
  syncGapTabs();
  gapSyncBatchBtn();
  loadGapItems();
}
function stopGapBatchPoll(){
  if (GAP_BATCH_TIMER){ clearInterval(GAP_BATCH_TIMER); GAP_BATCH_TIMER = null; }
}
function renderGapBatch(j){
  const p = $("gapBatchPanel");
  if (!p) return;
  if (!j){ p.style.display = "none"; return; }
  p.style.display = "";
  const pct = j.total ? Math.round((j.done || 0) * 100 / j.total) : 100;
  const head = $("gapBatchHead"), fill = $("gapBatchFill"), list = $("gapBatchItems");
  if (head){
    const epJob = j.kind === "episodes";
    const tmdbJob = j.kind === "tmdb";
    head.innerHTML = (epJob
      ? `批量补分集简介 <b>${j.status === "running" ? "进行中" : "已完成"}</b> · 完成 ${fmtNum(j.done)}/${fmtNum(j.total)} · 补全 ${fmtNum(j.filled)} · 跳过 ${fmtNum(j.skipped)} · 失败 ${fmtNum(j.failed)}`
      : (tmdbJob
        ? `批量 TMDB 补全 <b>${j.status === "running" ? "进行中" : "已完成"}</b> · 完成 ${fmtNum(j.done)}/${fmtNum(j.total)} · 补全 ${fmtNum(j.filled)} · 跳过 ${fmtNum(j.skipped)} · 失败 ${fmtNum(j.failed)}`
        : `批量重刮 <b>${j.status === "running" ? "进行中" : "已完成"}</b> · 完成 ${fmtNum(j.done)}/${fmtNum(j.total)} · 提交 ${fmtNum(j.submitted)} · 重扫 ${fmtNum(j.rescanned)} · 跳过 ${fmtNum(j.skipped)} · 失败 ${fmtNum(j.failed)}`)) +
      (j.matched > j.total ? ` <span style="color:var(--dim)">（当前筛选共 ${fmtNum(j.matched)} 条，本轮处理前 ${fmtNum(j.limit)} 条）</span>` : "");
  }
  if (fill) fill.style.width = Math.max(0, Math.min(100, pct)) + "%";
  if (list){
    const label = { queued:"排队中", waiting:"等待 MDC", rescanned:"已重扫", skipped:"跳过", failed:"失败", planned:"计划处理", filled:"已补全" };
    list.innerHTML = (j.items || []).map(it => {
      const act = label[it.action] || it.action;
      const color = it.action === "failed" ? "bad" : (it.action === "skipped" ? "dim" : ((it.action === "rescanned" || it.action === "filled") ? "ok" : ""));
      const tag = `<span class="tag"${color ? ` style="color:var(--${color});border-color:var(--${color})"` : ""}>${esc(act)}</span>`;
      return `<div style="padding:2px 0"><b>${esc(it.num || "")}</b> ${esc(it.name || "")} ${tag}${it.reason ? ` <span style="color:var(--dim)">${esc(it.reason)}</span>` : ""}</div>`;
    }).join("");
  }
}
async function startGapBatchPoll(id){
  stopGapBatchPoll();
  const tick = async () => {
    if (deps.currentPage() !== "gaps"){ stopGapBatchPoll(); return; }
    try {
      const j = await api("/api/gaps/batch/status?id=" + encodeURIComponent(id));
      renderGapBatch(j);
      if (j.status !== "running"){
        stopGapBatchPoll();
        if (GAP_BATCH_ID === j.id) GAP_BATCH_ID = null;
        await loadGapStats(true);
        await loadGapItems();
        if (j.kind === "episodes") toast(`批量补分集简介完成：补全 ${j.filled || 0} · 跳过 ${j.skipped || 0} · 失败 ${j.failed || 0}`);
        else if (j.kind === "tmdb") toast(`批量 TMDB 补全完成：补全 ${j.filled || 0} · 跳过 ${j.skipped || 0} · 失败 ${j.failed || 0}`);
        else toast(`批量重刮完成：重扫 ${j.rescanned || 0} · 跳过 ${j.skipped || 0} · 失败 ${j.failed || 0}`);
      }
    } catch(e){ /* 轮询失败等下一次 */ }
  };
  GAP_BATCH_TIMER = setInterval(tick, 2000);
  tick();
}
async function gapBatchStart(){
  if (!confirm("将批量重刮当前筛选的已关联 MDC 条目（最多 50 条，最多 2 个并发；未关联 MDC / 源文件不存在会跳过）。\n只重刮 MDC 任务，不移动或删除媒体文件。确定开始吗？")) return;
  const btn = $("gapBatch"); if (btn){ btn.disabled = true; btn.textContent = "提交中…"; }
  try {
    const r = await api("/api/gaps/batch/restart", {
      method:"POST", headers:{"Content-Type":"application/json"},
      body: JSON.stringify({ lib:G.lib, filter:G.filter, q:G.q, limit:50 })
    });
    GAP_BATCH_ID = r.id;
    renderGapBatch(r);
    toast("批量重刮已开始");
    startGapBatchPoll(r.id);
  } catch(e){
    toast("批量重刮失败：" + e.message, true);
  } finally {
    if (btn){ btn.disabled = false; btn.textContent = "批量重刮"; }
  }
}
async function gapBatchTmdbStart(){
  if (!confirm("将用 TMDB 为当前筛选的缺失条目补全整剧元数据（最多 50 条，最多 2 个并发；只补空字段，不覆盖现有内容，不写媒体目录；仅正经库，MDC 库会跳过）。确定开始吗？")) return;
  const btn = $("gapBatchTmdb"); if (btn){ btn.disabled = true; btn.textContent = "提交中…"; }
  try {
    const r = await api("/api/gaps/batch/tmdb", {
      method:"POST", headers:{"Content-Type":"application/json"},
      body: JSON.stringify({ lib:G.lib, filter:G.filter, q:G.q, limit:50 })
    });
    GAP_BATCH_ID = r.id;
    renderGapBatch(r);
    toast("批量 TMDB 补全已开始");
    startGapBatchPoll(r.id);
  } catch(e){
    toast("批量 TMDB 补全失败：" + e.message, true);
  } finally {
    if (btn){ btn.disabled = false; btn.textContent = "批量TMDB补全"; }
  }
}
async function gapBatchEpStart(){
  if (!confirm("将用 TMDB 为当前筛选的缺分集简介条目补全分集标题/简介（最多 50 条，最多 2 个并发；只补空字段，已有 NFO 优先，不写媒体目录；仅正经库，MDC 库会跳过）。确定开始吗？")) return;
  const btn = $("gapBatchEp"); if (btn){ btn.disabled = true; btn.textContent = "提交中…"; }
  try {
    const r = await api("/api/gaps/batch/episodes", {
      method:"POST", headers:{"Content-Type":"application/json"},
      body: JSON.stringify({ lib:G.lib, filter:G.filter, q:G.q, limit:50 })
    });
    GAP_BATCH_ID = r.id;
    renderGapBatch(r);
    toast("批量补分集简介已开始");
    startGapBatchPoll(r.id);
  } catch(e){
    toast("批量补分集简介失败：" + e.message, true);
  } finally {
    if (btn){ btn.disabled = false; btn.textContent = "批量补分集简介"; }
  }
}
async function gapPollTask(id, tid){
  const tick = async () => {
    if (deps.currentPage() !== "gaps") return;
    try {
      const t = await api("/api/mdc/task?id=" + encodeURIComponent(tid));
      const st = Number(t.status);
      if (st === 2){
        await api("/api/catalog/rescan?item=" + encodeURIComponent(id), { method: "POST" });
        await loadGapStats(true); await loadGapItems();
        toast("MDC 完成，已重扫并刷新");
        return;
      }
      if (st < 0 || st === 5){ await loadGapStats(true); await loadGapItems(); return; }
    } catch(e){}
    setTimeout(tick, 2500);
  };
  setTimeout(tick, 1500);
}
async function gapPollJob(id, jobId){
  const tick = async () => {
    if (deps.currentPage() !== "gaps") return;
    try {
      const j = await api("/api/mdc/job?id=" + encodeURIComponent(jobId));
      const st = Number(j.status);
      if (st === 2){
        await api("/api/catalog/rescan?item=" + encodeURIComponent(id), { method: "POST" });
        await loadGapStats(true); await loadGapItems();
        toast("MDCNG 刮削完成，已重扫并刷新");
        return;
      }
      if (st < 0){ await loadGapStats(true); await loadGapItems(); return; }
    } catch(e){}
    setTimeout(tick, 2500);
  };
  setTimeout(tick, 1500);
}
function renderGapStats(){
  const el = $("gapTiles"); if (!el || !G.stats) return;
  const s = G.stats;
  const tile = (k, v, l, cls, title = "") => `<div class="tile click ${cls || ""}" data-gapfilter="${k}"${title ? ` title="${esc(title)}"` : ""}><div class="tv">${fmtNum(v)}</div><div class="tl">${l}</div></div>`;
  const wTiles = s.western_enabled ? (
    tile("western_all", s.western_total, "欧美条目", "blue") +
    tile("western_failed", s.western_problem, "欧美失败/限流", "bad", `失败 ${s.western_failed || 0} · 限流 ${s.western_rate_limited || 0}`) +
    tile("western_done", s.western_done, "欧美已刮削", "ok") +
    tile("western_unknown", s.western_unknown, "欧美未刮削", "warn") +
    tile("western_missing", s.western_missing_any, "欧美缺元数据", "warn", `缺海报 ${s.western_no_poster || 0} · 缺简介 ${s.western_no_overview || 0}`)
  ) : "";
  el.innerHTML =
    tile("all", s.total, "总条目", "blue") +
    tile("poster", s.no_poster, "缺海报", "warn") +
    tile("overview", s.no_overview, "缺简介", "warn") +
    tile("ep_plot", s.items_no_ep_plot, "缺分集简介", "warn", `共 ${s.no_ep_plot || 0}/${s.episode_total || 0} 集缺简介`) +
    tile("mdc_linked", s.mdc_linked, "MDC 已关联", "ok") +
    tile("mdc_unlinked", s.mdc_unlinked, "未关联 MDC", "") +
    tile("mdc_failed", s.mdc_failed, "任务失败", "bad", `MDC 任务失败 ${s.mdc_task_failed || 0} 条`) +
    wTiles;
  el.querySelectorAll("[data-gapfilter]").forEach(x => x.onclick = () => setGapFilter(x.dataset.gapfilter));
  syncGapTabs();
  gapSetRefreshBtn(!!(G.stats && G.stats.refreshing));
}
function gapSetRefreshBtn(refreshing){
  const b = $("gapRefresh"); if (!b) return;
  b.disabled = !!refreshing;
  b.textContent = refreshing ? "后台刷新中…" : "刷新统计";
}
function scheduleGapStatsPoll(){
  if (GAP_STATS_TIMER) return;
  GAP_STATS_TIMER = setTimeout(async () => {
    GAP_STATS_TIMER = null;
    if (deps.currentPage() !== "gaps") return;
    await loadGapStats();
    if (G.stats && G.stats.refreshing) scheduleGapStatsPoll();
    else loadGapItems();
  }, 2500);
}
async function loadGapStats(force = false){
  try {
    const d = await api("/api/gaps/stats" + (force ? "?refresh=1" : ""));
    G.stats = d;
    renderGapStats();
    gapSetRefreshBtn(!!d.refreshing);
    if (d.refreshing) scheduleGapStatsPoll();
  } catch(e){
    gapSetRefreshBtn(false);
    const el = $("gapTiles");
    if (el) el.innerHTML = `<div class="empty" style="grid-column:1/-1">统计加载失败：${esc(e.message)}</div>`;
  }
}
function gapRowHtml(it){
  const tags = [];
  if (!it.has_poster) tags.push(gapTag("缺海报", "warn"));
  if (!it.has_overview) tags.push(gapTag("缺简介", "warn"));
  if (it.ep_no_plot > 0) tags.push(gapTag(`缺分集简介 ${it.ep_no_plot}/${it.ep_count}`, "warn"));
  if (it.western_lib){
    const ws = it.western_state || "unscraped";
    if (ws === "done") tags.push(gapTag("欧美已刮削", "ok"));
    else if (ws === "failed") tags.push(gapTag("欧美失败", "bad"));
    else if (ws === "rate_limited") tags.push(gapTag("欧美限流", "warn"));
    else if (ws === "processing" || ws === "running" || ws === "pending" || ws === "queued") tags.push(gapTag("欧美处理中", "warn"));
    else tags.push(gapTag("欧美未刮削", "dim"));
    if (it.western_merged_into) tags.push(gapTag("已合并"));
  } else if (it.mdc_state === "linked"){
    const st = it.mdc_status;
    const failed = st === -1 || st === -2;
    const running = st === 0 || st === 1 || st === 3 || st === 4;
    tags.push(gapTag(failed ? "MDC 失败" : (running ? "MDC 处理中" : "MDC 已刮削"), failed ? "bad" : (running ? "warn" : "ok")));
    if (it.mdc_id) tags.push(gapTag("#" + it.mdc_id));
  } else if (it.mdc_state === "unlinked"){
    tags.push(gapTag("未关联 MDC", "dim"));
  }
  let acts = `<button class="btn" data-gapact="detail" data-id="${esc(it.id)}">详情</button>`;
  if (it.western_lib){
    acts += ` <button class="btn" data-gapact="rescan" data-id="${esc(it.id)}">重扫</button>`;
  } else if (it.mdc_state === "linked"){
    acts += ` <button class="btn" data-gapact="rescan" data-id="${esc(it.id)}">重扫</button>`;
    if (it.mdc_id) acts += ` <button class="btn${(it.mdc_status === -1 || it.mdc_status === -2) ? " primary" : ""}" data-gapact="restart" data-id="${esc(it.id)}">重刮</button>`;
  } else if (it.mdc_state === "unlinked"){
    acts += ` <button class="btn primary" data-gapact="add" data-id="${esc(it.id)}">加入刮削</button>`;
  } else {
    acts += ` <button class="btn primary" data-gapact="tmdb" data-id="${esc(it.id)}">TMDB 补全</button>`;
    if (it.ep_no_plot > 0) acts += ` <button class="btn" data-gapact="tmdbep" data-id="${esc(it.id)}">补分集简介</button>`;
    acts += ` <button class="btn" data-gapact="rescan" data-id="${esc(it.id)}">重扫</button>`;
  }
  const errText = it.western_error || it.mdc_error || "";
  const err = errText ? `<div class="sub" style="color:var(--bad);margin-top:3px" title="${esc(errText)}">${esc(String(errText).slice(0, 80))}</div>` : "";
  return `<tr data-gaprow="${esc(it.id)}">
    <td><img src="${esc(it.poster)}" alt="" loading="lazy" style="width:44px;height:62px;object-fit:cover;border-radius:5px;background:var(--fill)"></td>
    <td style="min-width:240px"><div><b>${esc(it.num || "")}</b> ${esc(it.name || "")}</div><div class="sub" style="word-break:break-all">${esc(it.path || "")}</div>${err}</td>
    <td>${esc(it.lib || "")}</td>
    <td><div style="display:flex;gap:5px;flex-wrap:wrap">${tags.join("")}</div></td>
    <td style="white-space:nowrap">${acts}</td>
  </tr>`;
}
function renderGapPager(){
  const el = $("gapPager"); if (!el) return;
  const totalPages = Math.max(1, Math.ceil((G.total || 0) / G.size));
  el.innerHTML = `<button class="btn" id="gapPrev" ${G.page <= 1 ? "disabled" : ""}>上一页</button>
    <span style="color:var(--dim);font-size:12.5px;margin:0 8px">第 ${G.page} / ${totalPages} 页 · 共 ${fmtNum(G.total)} 条</span>
    <button class="btn" id="gapNext" ${G.page >= totalPages ? "disabled" : ""}>下一页</button>`;
  if ($("gapPrev")) $("gapPrev").onclick = () => { if (G.page > 1){ G.page--; loadGapItems(); } };
  if ($("gapNext")) $("gapNext").onclick = () => { if (G.page < totalPages){ G.page++; loadGapItems(); } };
}

async function loadGapWesternQueues(){
  const p = $("gapWesternPanel"); if (!p) return;
  try {
    const q = await api("/api/gaps/western/queues");
    renderGapWesternQueues(q);
  } catch(e){
    p.style.display = "";
    const head = $("gapWesternHead"); if (head) head.innerHTML = `<span style="color:var(--bad)">欧美队列加载失败：${esc(e.message)}</span>`;
    const body = $("gapWesternBody"); if (body) body.innerHTML = "";
  }
}
function gapFmtTs(ts){
  if (!ts) return "";
  const d = new Date(Number(ts) * 1000);
  if (isNaN(d.getTime())) return "";
  return d.toLocaleString("zh-CN", { hour12:false });
}
function gapQueueItemHtml(it){
  const st = it.status || "pending";
  const label = st === "pending" ? "待整理" : (st === "failed" ? "失败" : (st === "rate_limited" ? "限流" : (st === "processing" || st === "running" ? "处理中" : st)));
  const color = st === "failed" ? "bad" : (st === "rate_limited" ? "warn" : (st === "pending" ? "dim" : "warn"));
  const tags = [gapTag(label, color)];
  if (st !== "pending") tags.push(it.ready ? gapTag("可重试", "ok") : gapTag("等待重试", "dim"));
  if (it.studio) tags.push(gapTag(it.studio));
  const next = it.next_retry_at ? `<span style="color:var(--dim)"> · 下次重试 ${esc(gapFmtTs(it.next_retry_at))}</span>` : "";
  const err = it.error ? `<div class="sub" style="color:var(--bad);margin-top:2px;word-break:break-all">${esc(String(it.error).slice(0, 160))}</div>` : "";
  return `<div style="padding:4px 0;border-bottom:1px solid var(--line)">
    <div><b>${esc(it.name || it.base || it.key || "")}</b> ${tags.join("")}${next}</div>${err}
  </div>`;
}
function renderGapWesternQueues(q){
  const p = $("gapWesternPanel"), head = $("gapWesternHead"), body = $("gapWesternBody");
  if (!p || !head || !body) return;
  if (!q || !q.enabled){ p.style.display = "none"; return; }
  p.style.display = "";
  const c = q.counts || {};
  const pending = q.pending || [], retry = q.retry || [];
  head.innerHTML = `欧美刮削队列（只读） · 待整理 <b>${fmtNum(c.pending || 0)}</b> · 重试 <b>${fmtNum(c.retry || 0)}</b> · 可重试 <b>${fmtNum(c.ready || 0)}</b>` +
    (q.status_updated_at ? ` <span style="color:var(--dim)">· 快照 ${esc(gapFmtTs(q.status_updated_at))}</span>` : "");
  let html = "";
  if (q.status_error) html += `<div style="color:var(--warn);margin-bottom:6px">${esc(q.status_error)}</div>`;
  if (q.state_error) html += `<div style="color:var(--bad);margin-bottom:6px">state 读取失败：${esc(q.state_error)}</div>`;
  if (!q.pending_available) html += `<div style="color:var(--dim);margin-bottom:6px">待整理队列需要 western-watch 写入 status 快照后显示；当前只显示 state 里的重试队列。</div>`;
  html += `<div style="color:var(--dim);margin-bottom:4px">待整理（${fmtNum(pending.length)}）</div>`;
  html += pending.length ? pending.slice(0, 50).map(gapQueueItemHtml).join("") + (pending.length > 50 ? `<div style="color:var(--dim);padding:4px 0">还有 ${fmtNum(pending.length - 50)} 条…</div>` : "") : `<div style="color:var(--dim);padding:4px 0 8px">没有待整理条目</div>`;
  html += `<div style="color:var(--dim);margin:10px 0 4px">重试（${fmtNum(retry.length)}）</div>`;
  html += retry.length ? retry.slice(0, 50).map(gapQueueItemHtml).join("") + (retry.length > 50 ? `<div style="color:var(--dim);padding:4px 0">还有 ${fmtNum(retry.length - 50)} 条…</div>` : "") : `<div style="color:var(--dim);padding:4px 0">没有重试条目</div>`;
  body.innerHTML = html;
}
function renderGapItems(){
  const wrap = $("gapListWrap"); if (!wrap) return;
  if (!G.items.length){
    wrap.innerHTML = '<div class="panel"><div class="empty">没有符合条件的条目</div></div>';
    renderGapPager();
    return;
  }
  wrap.innerHTML = `<div class="panel" style="padding:0;overflow:hidden"><div class="tblwrap"><table class="tbl">
    <thead><tr><th style="width:58px">封面</th><th>影片</th><th>媒体库</th><th>状态</th><th style="width:220px">处理</th></tr></thead>
    <tbody>${G.items.map(gapRowHtml).join("")}</tbody>
  </table></div></div>`;
  wrap.querySelectorAll("[data-gapact]").forEach(b => b.onclick = () => gapAction(b.dataset.gapact, b.dataset.id, b));
  renderGapPager();
}
async function loadGapItems(){
  const wrap = $("gapListWrap"); if (!wrap) return;
  const seq = ++GAP_REQ;
  if (!G.items.length) wrap.innerHTML = '<div class="loading">加载中…</div>';
  const qs = new URLSearchParams({ filter:G.filter, page:String(G.page), size:String(G.size) });
  if (G.lib) qs.set("lib", G.lib);
  if (G.q) qs.set("q", G.q);
  try {
    const d = await api("/api/gaps/items?" + qs.toString());
    if (seq !== GAP_REQ) return;
    G.items = d.items || []; G.total = d.total || 0;
    renderGapItems();
  } catch(e){
    if (seq !== GAP_REQ) return;
    wrap.innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`;
  }
}
async function gapAction(act, id, btn){
  if (act === "detail"){ deps.openDetail(id); return; }
  const old = btn.textContent;
  btn.disabled = true; btn.textContent = "处理中…";
  try {
    if (act === "rescan"){
      await api("/api/catalog/rescan?item=" + encodeURIComponent(id), { method: "POST" });
      toast("已重扫当前条目");
    } else if (act === "add"){
      const r = await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id, action:"mdc_add" }) });
      toast("已提交 MDCNG 刮削" + (r.job_id ? ` #${r.job_id}` : ""));
      if (r.job_id) gapPollJob(id, r.job_id);
    } else if (act === "tmdb"){
      const r = await api("/api/item/scrape", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id }) });
      const filled = (r.filled || []).join(",") || "无新增";
      toast(`TMDB 已补全：${filled}`);
    } else if (act === "tmdbep"){
      const r = await api("/api/item/scrape/episodes", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id }) });
      toast(`TMDB 分集补全：${r.filled || 0} 集（剧照 ${r.stills || 0}，已有 ${r.existing || 0}，无匹配 ${r.missing || 0}）`);
    } else if (act === "restart"){
      const r = await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id, action:"mdc_restart" }) });
      toast("已提交 MDC 重刮" + (r.mdc_id ? ` #${r.mdc_id}` : ""));
      if (r.mdc_id) gapPollTask(id, r.mdc_id);
    }
    await loadGapStats(true);
    await loadGapItems();
    if (act === "add" || act === "restart"){
      setTimeout(() => { if (deps.currentPage() === "gaps"){ loadGapStats(true).then(loadGapItems); } }, 2500);
    }
  } catch(e){
    toast("操作失败：" + e.message, true);
    btn.disabled = false; btn.textContent = old;
  }
}
export async function renderGaps(){
  const c = $("content");
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">GAP WORKBENCH</div><div class="h1">查缺补漏工作台</div><div class="sub">索引库 + MDC 任务只读统计 · 未关联 MDC 的 JAV 只有手动点击才会加入刮削 · 非 MDC 库走 TMDB 刮削 / MMA 重扫</div></div>
    <div class="tiles" id="gapTiles"><div class="loading" style="grid-column:1/-1">加载中…</div></div>
    <div class="panel filterbar">
      <div class="statusTabs" id="gapTabs">${gapTabsHtml()}</div>
      <div class="fright">
        <select class="sel" id="gapLib"></select>
        <input id="gapQ" class="search" placeholder="搜索番号 / 名称…" value="${esc(G.q)}">
        <button class="btn" id="gapBatch" style="display:none" title="批量重刮当前筛选：最多 2 个并发，未关联 MDC / 源文件不存在会跳过">批量重刮</button>
        <button class="btn" id="gapBatchTmdb" style="display:none" title="用 TMDB 批量补整剧元数据：最多 2 个并发，只补空字段，仅正经库">批量TMDB补全</button>
        <button class="btn" id="gapBatchEp" style="display:none" title="用 TMDB 批量补分集简介：最多 2 个并发，只补空字段，仅正经库">批量补分集简介</button>
        <button class="btn" id="gapRefresh">刷新统计</button>
      </div>
    </div>
    <div class="panel" id="gapBatchPanel" style="display:none;margin-bottom:14px">
      <div id="gapBatchHead" style="font-size:13px;margin-bottom:8px"></div>
      <div style="height:6px;background:var(--fill);border-radius:3px;overflow:hidden"><div id="gapBatchFill" style="height:100%;width:0;background:var(--accent);transition:width .3s"></div></div>
      <div id="gapBatchItems" style="margin-top:8px;max-height:170px;overflow:auto;font-size:12.5px;line-height:1.6"></div>
    </div>
    <div class="panel" id="gapWesternPanel" style="display:none;margin-bottom:14px">
      <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;margin-bottom:8px">
        <div id="gapWesternHead" style="font-size:13px"></div>
        <span class="tag">只读预览 · 不写 state</span>
      </div>
      <div id="gapWesternBody" style="font-size:12.5px;line-height:1.6;max-height:260px;overflow:auto"></div>
    </div>
    <div id="gapListWrap"><div class="loading">加载中…</div></div>
    <div class="pager" id="gapPager"></div>`;
  syncGapTabs();
  gapSyncBatchBtn();
  if (G.stats) renderGapStats();
  if (G.items && G.items.length) renderGapItems();
  await deps.ensureLibs();
  const libSel = $("gapLib");
  if (libSel){
    libSel.innerHTML = `<option value="">全部库</option>` + ((deps.getLibs() && deps.getLibs().libraries) || []).map(l => `<option value="${esc(l.name)}" ${G.lib === l.name ? "selected" : ""}>${esc(l.name)}</option>`).join("");
    libSel.onchange = e => { G.lib = e.target.value; G.page = 1; G.items = []; G.total = 0; loadGapItems(); };
  }
  let timer;
  if ($("gapQ")) $("gapQ").addEventListener("input", e => {
    clearTimeout(timer);
    timer = setTimeout(() => { G.q = e.target.value.trim(); G.page = 1; G.items = []; G.total = 0; loadGapItems(); }, 300);
  });
  if ($("gapBatch")) $("gapBatch").onclick = () => gapBatchStart();
  if ($("gapBatchEp")) $("gapBatchEp").onclick = () => gapBatchEpStart();
  if ($("gapBatchTmdb")) $("gapBatchTmdb").onclick = () => gapBatchTmdbStart();
  if ($("gapRefresh")) $("gapRefresh").onclick = () => { loadGapStats(true); loadGapWesternQueues(); };
  await Promise.all([loadGapStats(), loadGapItems(), loadGapWesternQueues()]);
  stopGapBatchPoll();
  api("/api/gaps/batch/status").then(r => {
    const jobs = (r && r.jobs) || [];
    const j = jobs[0];
    if (!j) return;
    if (j.status === "running"){ GAP_BATCH_ID = j.id; renderGapBatch(j); startGapBatchPoll(j.id); }
    else if (j.finished_at && Date.now() / 1000 - j.finished_at < 300){ renderGapBatch(j); }
  }).catch(() => {});
}
