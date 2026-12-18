// @ts-nocheck
import { $, esc, fmtBytes, fmtNum, api, toast } from "../../shared/src/index";

export interface SeriesDeps {
  getCap: () => any;
  currentPage: () => string;
  currentLib: () => string;
  currentMovieId: () => string;
  currentMovieRoute: () => any;
  currentSearchTerm: () => string;
  ensureLibs: () => Promise<any>;
  openFolderDetail: (lib: any, rel: any) => any;
  openPlayer: (id: any, detailUrl?: any, verFile?: any) => any;
}

let deps: SeriesDeps;

export function initSeries(d: SeriesDeps): void {
  deps = d;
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
  const cap = deps.getCap();
  const raw = cap && cap.lib_card_fields != null ? String(cap.lib_card_fields) : "num,title,date";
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
export function libCard(it, st){
  if (!it.id && it.rel !== undefined){
    const p = it.poster || "";
    return `<a class="lcard" href="#" data-rel="${esc(it.rel)}" data-lib="${esc(st.lib)}" title="${esc(it.name)}"><div class="rimg">${p ? `<img src="${esc(p)}" loading="lazy" alt="" draggable="false">` : ""}${it.num ? `<span class="rnumtag">${esc(it.num)}</span>` : `<span class="rlib">${esc(it.lib || st.lib)}</span>`}</div><div class="rtitle">${esc(it.name || "(无名称)")}</div></a>`;
  }
  const url = it.id ? `http://${location.hostname}:8099/web/index.html#!/item?id=${encodeURIComponent(it.id)}${st.sid ? "&serverId=" + encodeURIComponent(st.sid) : ""}` : (it.poster || "#");
  const pa = it.id ? `data-id="${esc(it.id)}" data-url="${esc(url)}"` : `target="_blank" rel="noopener"`;
  return `<a class="lcard" href="${esc(url)}" ${pa} title="${esc(it.name)}"><div class="rimg">${it.poster ? `<img src="${esc(it.poster)}" loading="lazy" alt="" draggable="false">` : ""}${it.num ? `<span class="rnumtag">${esc(it.num)}</span>` : `<span class="rlib">${esc(it.lib || st.lib)}</span>`}</div><div class="rtitle">${esc(it.name || "(无名称)")}</div></a>`;
}
export function libRenderChrome(st){
  const sub = $("libSub");
  if (sub) sub.textContent = `${fmtNum(st.total)} 部 · 已加载 ${fmtNum(st.loaded)} 部` + (st.folder ? " · 文件夹库" : " · Emby 库");
  const more = $("libMore");
  if (more){
    more.innerHTML = st.done ? (st.total ? '<span style="color:var(--dim2);font-size:12px">已全部加载</span>' : "")
      : `<button class="btn" id="libMoreBtn">加载更多（剩余 ${fmtNum(Math.max(0, st.total - st.loaded))}）</button>`;
    const mb = $("libMoreBtn"); if (mb) mb.onclick = () => libLoadNext(false);
  }
}
export async function libLoadNext(reset){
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
    if (reset && !st.folder && st.total === 0){
      st.emptyRetries = (st.emptyRetries || 0) + 1;
      if (st.emptyRetries <= 10){
        setTimeout(() => {
          if (LIBSTATE === st && deps.currentPage() === "lib" && deps.currentLib() === st.lib) libLoadNext(true);
        }, 2000);
      }
    }
  } catch(e){
    if (more) more.innerHTML = `<span style="color:var(--bad);font-size:12px">加载失败：${esc(e.message)}</span>`;
  } finally {
    st.loading = false;
  }
}
export function libScroll(){
  if (deps.currentPage() !== "lib" || !LIBSTATE || LIBSTATE.done || LIBSTATE.loading) return;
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
  if (!v){ deps.openPlayer(d.id); return; }
  if (String(v.id) !== String(d.id)) deps.openPlayer(v.id);
  else if (v.file) deps.openPlayer(d.id, "", v.file);
  else deps.openPlayer(d.id);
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
  seriesBindFileActions(d, root, () => renderSeriesRoute(d, [], deps.currentMovieRoute()));
}
/* 键盘回退键（Backspace）逐层返回：单集 → 季 → 剧集 → 首页 */
document.addEventListener("keydown", e => {
  if (e.key !== "Backspace" && e.key !== "BrowserBack") return;
  if (e.ctrlKey || e.metaKey || e.altKey) return;
  const t = e.target;
  if (t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.tagName === "SELECT" || t.isContentEditable)) return;
  if (deps.currentPage() !== "movie") return;
  const r = deps.currentMovieRoute();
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
  seriesBindActions(d, c, () => renderSeriesRoute(d, shots, deps.currentMovieRoute()));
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

export async function renderSearch(){
  const term = deps.currentSearchTerm();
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

export async function renderLib(){
  const lib = deps.currentLib();
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">MEDIA LIBRARY</div><div class="h1">${esc(lib)}</div><div class="sub" id="libSub">加载中…</div></div><div class="panel" style="padding:14px"><div class="lgrid style-emby" id="libGrid"><div class="loading" style="grid-column:1/-1">加载中…</div></div></div><div id="libMore" style="text-align:center;padding:14px 0 24px"></div>`;
  const st = await deps.ensureLibs();
  try { const cap = await api("/api/capabilities"); if (cap && cap.lib_card_fields !== undefined) deps.getCap().lib_card_fields = cap.lib_card_fields; } catch(e){}
  const l = ((st && st.libraries) || []).find(x => x.name === lib);
  if (!l){ c.innerHTML = `<div class="empty">没有找到这个库：${esc(lib)}</div>`; return; }
  const grid = $("libGrid");
  if (grid) grid.addEventListener("click", e => {
    const a = e.target.closest(".lcard");
    if (!a) return;
    if (e.ctrlKey || e.metaKey || e.shiftKey) return;
    if (a.dataset.rel !== undefined){
      e.preventDefault();
      deps.openFolderDetail(a.dataset.lib || lib, a.dataset.rel);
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
