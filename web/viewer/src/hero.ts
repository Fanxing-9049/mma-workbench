import { $, esc, api } from "../../shared/src/index";

export interface HeroDeps {
  currentPage: () => string;
  openFolderDetail: (lib: any, rel: any) => any;
  openFolderPlayer: (lib: any, rel: any, verFile?: any) => any;
  openPlayer: (id: any, detailUrl?: any, verFile?: any) => any;
}

let deps: HeroDeps;

export function initHero(d: HeroDeps): void {
  deps = d;
}

export async function renderKkbHero(rails){
  const el = document.getElementById("kkbHero");
  if (!el || !rails || !rails.length){ if (el) el.style.display = "none"; return; }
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
  if (!its.length){ el.style.display = "none"; return; }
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
  if (!slides.length){ el.style.display = "none"; return; }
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
    el.querySelector<HTMLElement>('[data-act="play"]').onclick = () => {
      if (s.isFolder) deps.openFolderPlayer(s.lib, s.rel, "");
      else deps.openPlayer(s.id);
    };
    el.querySelector<HTMLElement>('[data-act="detail"]').onclick = () => {
      if (s.isFolder) deps.openFolderDetail(s.lib, s.rel);
      else location.hash = "#/movie/" + encodeURIComponent(s.id);
    };
    el.querySelectorAll<HTMLElement>(".kkb-dots i").forEach(dot => dot.onclick = () => { cur = +dot.dataset.i; render(); restart(); });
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
