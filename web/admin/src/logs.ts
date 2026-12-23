import { $, esc, api } from "../../shared/src/index";

const L = { level: "all", tid: "", page: 1, size: 50 };

/* ================= 日志 ================= */
export async function renderLogs(){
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
  const p = new URLSearchParams({ level:L.level, task_id:L.tid, page:String(L.page), size:String(L.size) });
  try {
    const d = await api("/api/logs?" + p);
    $("llist").innerHTML = d.items.length ? `<div class="tblwrap"><table class="tbl">
      <thead><tr><th>任务</th><th>阶段</th><th>级别</th><th>内容</th></tr></thead>
      <tbody>${d.items.map(x => `<tr>
        <td><a href="http://${esc(location.hostname)}:9208/tasks/${encodeURIComponent(String(x.task_id ?? ""))}" target="_blank" rel="noopener" style="color:var(--accent);text-decoration:none">#${esc(x.task_id)}</a></td>
        <td>${esc(x.stage)}</td>
        <td><span style="color:${x.level==="Error"?"var(--bad)":x.level==="Warn"?"var(--warn)":"var(--dim)"};font-weight:600">${esc(x.level)}</span></td>
        <td style="word-break:break-all">${esc(x.message)}</td></tr>`).join("")}</tbody></table></div>` : '<div class="empty">没有日志</div>';
    $("lpager").innerHTML = `<button class="btn" id="lprev" ${d.page<=1?"disabled":""}>上一页</button><span>第 ${d.page} 页</span><button class="btn" id="lnext" ${d.has_more?"":"disabled"}>下一页</button>`;
    $("lprev").onclick = () => { if (L.page > 1){ L.page--; loadLogs(); } };
    $("lnext").onclick = () => { if (d.has_more){ L.page++; loadLogs(); } };
  } catch(e){ $("llist").innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; }
}
