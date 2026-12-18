// @ts-nocheck
import { $, esc, fmtNum, fmtDur, fmtTime, api } from "../../shared/src/index";
import { T, renderTasks } from "./tasks";

export interface MdcDeps {
  doAction: (ids: any, act: string, btn: any, label: string) => Promise<any>;
  statusClass: (st: any) => string;
  currentPage: () => string;
}

let deps: MdcDeps;

export function initMdc(d: MdcDeps): void {
  deps = d;
}

export async function renderMdc(){
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">MDCNG</div><div class="h1">MDCNG 总览</div><div class="sub">只读 mdc_ng.db · 媒体库刮削任务总览</div></div><div class="loading">加载中…</div>`;
  let d;
  try { d = await api("/api/overview"); } catch(e){ c.innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; return; }
  const s = d.stats, st = s.status || {}, ms = s.missing || {};
  const tile = (v, l, cls, go) => `<div class="tile ${cls || ""}" ${go ? `data-go="${go}" style="cursor:pointer"` : ""}><div class="tv">${fmtNum(v)}</div><div class="tl">${l}</div></div>`;
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">MDCNG</div><div class="h1">MDCNG 总览</div><div class="sub">只读 mdc_ng.db · 媒体库刮削任务总览</div></div>
    <div class="heroRail" id="mdcRail"><div class="railhead">最新刮削 <span>MDCNG 任务 · 刚刮削完成</span><div class="rnav"><button id="mdcPrev" title="后退">‹</button><button id="mdcNext" title="前进">›</button></div></div><div class="rtrack" id="mdcTrack"><div class="loading">加载中…</div></div></div>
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
          <td><span class="dot ${deps.statusClass(it.status)}" style="display:inline-block;margin-right:5px"></span>${esc(it.status_text)}</td>
          <td>${fmtDur(it.duration)}</td>
          <td style="white-space:nowrap">${fmtTime(it.started_at || it.created_at)}</td></tr>`).join("")}</tbody></table>
      </div>
    </div>`;
  c.querySelectorAll("[data-go]").forEach(x => x.onclick = () => { T.filter = x.dataset.go; T.status = "all"; T.page = 1; T.selected.clear(); location.hash = "#/tasks"; if (deps.currentPage() === "tasks") renderTasks(); });
  c.querySelectorAll("tr[data-id]").forEach(x => x.onclick = () => openMdcDetail(x.dataset.id));
  api("/api/home/mdc_latest?limit=18").then(r => {
    const tr = $("mdcTrack"); if (!tr) return;
    const its = r.items || [];
    if (!its.length){ const hr = $("mdcRail"); if (hr) hr.style.display = "none"; return; }
    const card = it => `<a class="rpost" href="http://${location.hostname}:9208/tasks/${it.id}" target="_blank" data-mdc="${esc(it.id)}" title="${esc(it.number)} ${esc(it.title)}"><div class="rimg"><img src="${esc(it.poster)}" loading="lazy" alt="" draggable="false"><span class="rlib">${esc(it.lib)}</span></div><div class="rnum">${esc(it.number || "—")}</div><div class="rtitle">${esc(it.title)}</div></a>`;
    tr.innerHTML = its.map(card).join("") + its.map(card).join("");
    RAIL_MDC = startRail(tr, 18);
    tr.addEventListener("click", e => {
      const a = e.target.closest(".rpost");
      if (!a) return;
      if (e.ctrlKey || e.metaKey || e.shiftKey) return;
      e.preventDefault();
      openMdcDetail(a.dataset.mdc);
    });
    const mp = $("mdcPrev"), mn = $("mdcNext");
    if (mp) mp.onclick = () => RAIL_MDC && RAIL_MDC.nudge(-1);
    if (mn) mn.onclick = () => RAIL_MDC && RAIL_MDC.nudge(1);
  }).catch(() => { const hr = $("mdcRail"); if (hr) hr.style.display = "none"; });
}
let RAIL_BIG = null, RAIL_MDC = null;
function startRail(track, speed){
  let x = 0, paused = false, half = 0, last = performance.now();
  let dragging = false, sx = 0, sx0 = 0, moved = 0;
  const norm = v => half ? ((v % half) + half) % half : 0;
  const measure = () => { half = track.scrollWidth / 2 || 0; };
  const frame = now => {
    if (!track.isConnected) return;
    const dt = Math.min(0.05, (now - last) / 1000); last = now;
    if (!paused && !dragging && half > 0){ x = (x + speed * dt) % half; track.style.transform = `translateX(${-x}px)`; }
    requestAnimationFrame(frame);
  };
  track.addEventListener("mouseenter", () => paused = true);
  track.addEventListener("mouseleave", () => paused = false);
  const onMove = e => {
    if (!dragging) return;
    const dx = e.clientX - sx;
    moved = Math.max(moved, Math.abs(dx));
    if (moved > 6){
      x = norm(sx0 - dx);
      track.style.transform = `translateX(${-x}px)`;
    }
  };
  const endDrag = () => {
    if (!dragging) return;
    dragging = false; track.style.cursor = "grab";
    window.removeEventListener("pointermove", onMove);
    window.removeEventListener("pointerup", endDrag);
    window.removeEventListener("pointercancel", endDrag);
    setTimeout(() => { moved = 0; }, 80);
  };
  track.addEventListener("pointerdown", e => {
    if (e.button !== 0) return;
    dragging = true; sx = e.clientX; sx0 = x; moved = 0;
    track.style.cursor = "grabbing";
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", endDrag);
    window.addEventListener("pointercancel", endDrag);
  });
  track.addEventListener("click", e => {
    if (moved > 6){ e.preventDefault(); e.stopPropagation(); moved = 0; }
  }, true);
  measure(); requestAnimationFrame(frame);
  return {
    nudge(dir){
      if (!half) measure();
      const card = track.querySelector(".rpost");
      const gap = card ? (parseFloat(getComputedStyle(card).marginRight) || 0) : 0;
      const step = card ? (card.offsetWidth + gap) * 2 : 400;
      x = norm(x + dir * step);
      track.style.transform = `translateX(${-x}px)`;
    },
  };
}


/* ================= MDCNG detail modal ================= */
let MDC_TASK = null;
export const MDC_ST = {2:"已完成","-1":"失败","-2":"已终止",0:"等待",1:"处理中",3:"整理等待",4:"整理中",5:"跳过"};
export function closeMdcDetail(){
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
export async function openMdcDetail(tid){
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
      await deps.doAction([Number(t.id)], act, b, b.textContent);
      if (act === "delete"){ closeMdcDetail(); }
      else setTimeout(() => openMdcDetail(t.id), 1200);
    });
  } catch(e){
    $("mdbd").innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`;
  }
}
export function bindMdcDetail(){
  const m = $("mdmodal"); if (!m) return;
  m.addEventListener("click", e => { if (e.target === m) closeMdcDetail(); });
  if ($("mdclose")) $("mdclose").onclick = closeMdcDetail;
  if ($("mdprev")) $("mdprev").onclick = () => MDC_TASK && MDC_TASK.prev && openMdcDetail(MDC_TASK.prev.id);
  if ($("mdnext")) $("mdnext").onclick = () => MDC_TASK && MDC_TASK.next && openMdcDetail(MDC_TASK.next.id);
}
