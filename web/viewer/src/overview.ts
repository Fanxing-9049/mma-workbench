// @ts-nocheck
import { $, esc, fmtNum, api, toast } from "../../shared/src/index";
import { libCard } from "./library";

export interface OverviewDeps {
  currentPage: () => string;
  ensureLibs: () => Promise<any>;
  openFolderDetail: (lib: any, rel: any) => any;
  openFolderPlayer: (lib: any, rel: any) => any;
  openPlayer: (id: any, detailUrl?: any, verFile?: any) => any;
  startRail: (track: any) => any;
}

let deps: OverviewDeps;

export function initOverview(d: OverviewDeps): void {
  deps = d;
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
export async function renderFavorites(){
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
export async function renderContinue(){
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
export async function renderKkbHero(rails){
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
      if (s.isFolder) deps.openFolderPlayer(s.lib, s.rel, "");
      else deps.openPlayer(s.id);
    };
    el.querySelector('[data-act="detail"]').onclick = () => {
      if (s.isFolder) deps.openFolderDetail(s.lib, s.rel);
      else location.hash = "#/movie/" + encodeURIComponent(s.id);
    };
    el.querySelectorAll(".kkb-dots i").forEach(dot => dot.onclick = () => { cur = +dot.dataset.i; render(); restart(); });
  };
  const restart = () => {
    if (timer) clearInterval(timer);
    if (slides.length > 1) timer = setInterval(() => {
      if (!document.getElementById("kkbHero") || deps.currentPage() !== "overview"){ clearInterval(timer); return; }
      cur = (cur + 1) % slides.length; render();
    }, 8000);
  };
  render(); restart();
}

export async function renderOverview(){
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">MEDIA WORKSPACE</div><div class="h1">首页</div><div class="sub">Emby 媒体库 · 每个库一条最近入库轮播</div></div><div id="homeRails"><div class="loading">加载中…</div></div>`;
  const st = await deps.ensureLibs();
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
        if (a.dataset.rel !== undefined){ e.preventDefault(); deps.openFolderDetail(a.dataset.lib || lib, a.dataset.rel); return; }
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
        deps.startRail(tr);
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
        if (deps.currentPage() !== "overview") return;
        const vis = [...document.querySelectorAll(".heroRail")].filter(x => x.style.display !== "none");
        if (!vis.length && hr && !hr.querySelector("#emptyHint")) hr.insertAdjacentHTML("afterbegin", '<div class="empty" id="emptyHint">媒体库还没有内容：检查挂载目录是否正确、目录里是否有视频文件（.mp4/.mkv/.strm），然后去 <a href="#/settings" style="color:var(--accent)">设置 → 媒体库管理</a> 检查路径。</div>');
      }, 1500);
    })();
  }
}
