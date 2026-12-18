// @ts-nocheck
import { $, esc, api } from "../../shared/src/index";

export interface MdcDeps {
  doAction: (ids: any, act: any, btn: any, label?: any) => any;
}

let deps: MdcDeps;

export function initMdc(d: MdcDeps): void {
  deps = d;
}

/* ================= MDCNG detail modal ================= */
let MDC_TASK = null;
const MDC_ST = {2:"已完成","-1":"失败","-2":"已终止",0:"等待",1:"处理中",3:"整理等待",4:"整理中",5:"跳过"};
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
