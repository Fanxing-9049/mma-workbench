// @ts-nocheck
import { $, esc, fmtBytes, api, toast } from "../../shared/src/index";
import { clearSeriesState } from "./seriesdetail";
import { renderSeriesRoute } from "./episodedetail";

export interface MovieDetailDeps {
  currentMovieId: () => string;
  currentMovieRoute: () => any;
  openPlayer: (id: any, detailUrl?: any, verFile?: any) => any;
}

let deps: MovieDetailDeps;

export function initMovieDetail(d: MovieDetailDeps): void {
  deps = d;
}

let MV_STATE = null;

export async function renderMovie(){
  const id = deps.currentMovieId();
  const c = $("content");
  if (!id){ c.innerHTML = '<div class="empty">无效的影片 ID</div>'; return; }
  c.innerHTML = '<div class="loading">加载中…</div>';
  let d, shots = [];
  try { d = await api("/api/emby/detail?id=" + encodeURIComponent(id)); }
  catch(e){ c.innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; return; }
  if (deps.currentMovieId() !== id) return;
  if (d.episode_mode){
    MV_STATE = null;
    renderSeriesRoute(d, [], deps.currentMovieRoute());
    return;
  }
  clearSeriesState();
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
    if (!v){ deps.openPlayer(dd.id); return; }
    if (String(v.id) !== String(dd.id)) deps.openPlayer(v.id);
    else if (!v.current) deps.openPlayer(dd.id, "", v.file);
    else deps.openPlayer(dd.id);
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
