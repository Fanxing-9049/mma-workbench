// @ts-nocheck
import { $, esc, fmtNum, api } from "../../shared/src/index";

/* ================= 浏览记录 ================= */
export async function renderHistory(){
  const c = $("content");
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">WATCH HISTORY</div><div class="h1">浏览记录</div><div class="sub">播放历史 · 最近播放 · 观看进度</div></div>
    <div class="tiles" id="htiles"><div class="loading" style="grid-column:1/-1">加载中…</div></div>
    <div class="panel" id="hlist"><div class="loading">加载中…</div></div>`;
  try {
    const d = await api("/api/play/history?limit=100");
    const items = d.items || [];
    const tile = (v, l) => `<div class="tile"><div class="tv">${fmtNum(v)}</div><div class="tl">${l}</div></div>`;
    $("htiles").innerHTML = tile(d.total || 0, "浏览过的影片") + tile(d.today || 0, "今日播放") +
      tile(items.filter(x => x.last_event !== "stop" && x.position_ms > 0).length, "进行中");
    if (!items.length){ $("hlist").innerHTML = '<div class="empty">暂无浏览记录，前台播放一部影片后会出现在这里</div>'; return; }
    $("hlist").innerHTML = `<div class="tblwrap"><table class="tbl">
      <thead><tr><th style="width:64px">封面</th><th>影片</th><th>媒体库</th><th>进度</th><th>状态</th><th>最近播放</th><th>次数</th></tr></thead>
      <tbody>${items.map(x => {
        const secs = Math.round((x.position_ms || 0) / 1000);
        const pos = secs > 0 ? `${String(Math.floor(secs / 60)).padStart(2,"0")}:${String(secs % 60).padStart(2,"0")}` : "—";
        const st = x.last_event === "stop" ? '<span class="tag">已结束</span>' : (x.position_ms > 0 ? '<span class="tag">播放中</span>' : "—");
        const ts = x.last_played_at ? new Date(x.last_played_at * 1000).toLocaleString("zh-CN", { month:"2-digit", day:"2-digit", hour:"2-digit", minute:"2-digit", hour12:false }) : "—";
        return `<tr>
          <td><img src="${esc(x.poster)}" alt="" loading="lazy" style="width:44px;height:62px;object-fit:cover;border-radius:5px;background:var(--fill)"></td>
          <td><a href="/#/movie/${encodeURIComponent(x.id)}" target="_blank" rel="noopener" style="color:var(--text);text-decoration:none"><b>${esc(x.num || "")}</b> ${esc(x.name || "")}</a></td>
          <td>${esc(x.lib || "")}</td>
          <td class="mono">${pos}</td>
          <td>${st}</td>
          <td>${esc(ts)}</td>
          <td class="mono">${x.play_count || 1}</td>
        </tr>`;
      }).join("")}</tbody></table></div>`;
  } catch(e) {
    $("hlist").innerHTML = `<div class="empty">加载失败：${esc(e.message || e)}</div>`;
  }
}
