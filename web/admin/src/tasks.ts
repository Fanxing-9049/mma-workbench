import { $, esc, fmtDur, fmtNum, api, toast } from "../../shared/src/index";

export const T = { status: "all", filter: "all", q: "", page: 1, size: 30, view: "card", selected: new Set<number>(), items: [] as any[], total: 0 };

export interface TaskDeps {
  getStats: () => any;
  doAction: (ids: any, act: string, btn: any, label: string) => Promise<any>;
  loadStats: () => Promise<void>;
  statusClass: (st: any) => string;
  openMdcDetail: (tid: any) => void;
}

let deps: TaskDeps;

export function initTasks(d: TaskDeps): void {
  deps = d;
}

/* ================= 刮削记录 ================= */
const STABS = [["all","全部"],["waiting","等待中"],["processing","处理中"],["done","已完成"],["failed","失败"],["aborted","已终止"]];
const FCHIPS = [["all","全部"],["invalid","无效"],["no_poster","无封面"],["no_meta","无源数据"],["error","有错误"]];

export function renderTasks(){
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
  $("refreshBtn").onclick = () => { deps.loadStats().then(() => { renderStatusTabs(); renderChips(); loadTasks(); }); };
  let timer;
  $("tq").addEventListener("input", e => { clearTimeout(timer); timer = setTimeout(() => { T.q = e.target.value.trim(); T.page = 1; T.selected.clear(); loadTasks(); }, 300); });
  renderStatusTabs(); renderChips(); renderBulk(); loadTasks();
}
export function renderStatusTabs(){
  const st = deps.getStats().status || {};
  $("statusTabs").innerHTML = STABS.map(([k, n]) => {
    const v = k === "all" ? deps.getStats().total : st[k];
    return `<div class="stab ${T.status===k?"active":""}" data-k="${k}">${n}${v != null ? " " + fmtNum(v) : ""}</div>`;
  }).join("");
  $("statusTabs").querySelectorAll(".stab").forEach(t => t.onclick = () => { T.status = t.dataset.k; T.page = 1; T.selected.clear(); renderStatusTabs(); loadTasks(); });
  const rs = $("statRow");
  if (rs) rs.innerHTML = [["全部", deps.getStats().total], ["等待", st.waiting], ["处理中", st.processing], ["已完成", st.done], ["失败", st.failed], ["已终止", st.aborted]]
    .map(([l, v]) => `<div class="si">${l}<b>${fmtNum(v)}</b></div>`).join("");
}
export function renderChips(){
  const ms = deps.getStats().missing || {};
  $("chipRow").innerHTML = FCHIPS.map(([k, n]) => {
    const v = k === "all" ? deps.getStats().total : ms[k];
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
      const p = new URLSearchParams({ status:T.status, filter:T.filter, q:T.q, limit:String(200) });
      const d = await api("/api/ids?" + p);
      T.selected = new Set(d.ids);
      if (d.total > d.ids.length) toast(`共 ${fmtNum(d.total)} 条，接口单次上限 ${d.ids.length} 条，已选前 ${d.ids.length} 条`);
      renderList(); renderBulk();
    } catch(e){ toast("全选失败：" + e.message, true); }
  };
  const sc = $("selClear"); if (sc) sc.onclick = () => { T.selected.clear(); renderList(); renderBulk(); };
  bar.querySelectorAll("[data-bact]").forEach(b => b.onclick = () => deps.doAction([...T.selected], b.dataset.bact, b, b.textContent));
}
export function brk(p){ return esc(p).replace(/\//g, "/<wbr>"); }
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
      <div class="status"><span class="dot ${deps.statusClass(it.status)}"></span>${esc(it.status_text)} · ${esc(it.trigger_text)} · ${esc(it.link_text)}${it.duration != null ? " · " + fmtDur(it.duration) : ""}</div>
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
      <td style="white-space:nowrap"><span class="dot ${deps.statusClass(it.status)}" style="display:inline-block;margin-right:5px"></span>${esc(it.status_text)}</td>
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
      deps.openMdcDetail(c.dataset.id);
    });
    wrap.querySelectorAll(".cardchk").forEach(ch => ch.onchange = () => { const id = Number(ch.dataset.id); ch.checked ? T.selected.add(id) : T.selected.delete(id); ch.closest(".card").classList.toggle("sel", ch.checked); renderBulk(); });
    wrap.querySelectorAll(".acts button").forEach(b => b.onclick = e => { e.stopPropagation(); deps.doAction([Number(b.closest(".card").dataset.id)], b.dataset.act, b, b.textContent); });
  } else {
    wrap.innerHTML = tableHtml();
    const cp = $("chkPage");
    cp.checked = T.items.length > 0 && T.items.every(it => T.selected.has(it.id));
    cp.onchange = () => { T.items.forEach(it => cp.checked ? T.selected.add(it.id) : T.selected.delete(it.id)); renderList(); renderBulk(); };
    wrap.querySelectorAll(".rowchk").forEach(ch => ch.onchange = () => { const id = Number(ch.dataset.id); ch.checked ? T.selected.add(id) : T.selected.delete(id); renderBulk(); });
    wrap.querySelectorAll("tr[data-id]").forEach(tr => tr.ondblclick = e => { if (e.target.closest("button,input")) return; deps.openMdcDetail(tr.dataset.id); });
    wrap.querySelectorAll(".tacts button").forEach(b => b.onclick = e => { e.stopPropagation(); deps.doAction([Number(b.closest("tr").dataset.id)], b.dataset.act, b, b.textContent); });
  }
}
function renderPager(){
  const pg = $("pager"); if (!pg) return;
  const pages = Math.max(1, Math.ceil(T.total / T.size));
  pg.innerHTML = `<button class="btn" id="prev" ${T.page<=1?"disabled":""}>上一页</button><span>${T.page} / ${pages} · 共 ${fmtNum(T.total)} 条</span><button class="btn" id="next" ${T.page>=pages?"disabled":""}>下一页</button>`;
  $("prev").onclick = () => { if (T.page > 1){ T.page--; loadTasks(); window.scrollTo(0,0); } };
  $("next").onclick = () => { if (T.page < pages){ T.page++; loadTasks(); window.scrollTo(0,0); } };
}
export async function loadTasks(){
  const p = new URLSearchParams({ status:T.status, filter:T.filter, q:T.q, page:String(T.page), size:String(T.size) });
  try {
    const d = await api("/api/tasks?" + p);
    T.items = d.items; T.total = d.total;
    renderList(); renderBulk(); renderPager();
  } catch(e){ $("listWrap").innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; }
}
