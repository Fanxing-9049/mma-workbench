// @ts-nocheck
import { esc } from "../../shared/src/index";

// 横向海报阈值：宽高比 >= 1.15 视为横向海报/剧照
export const LANDSCAPE_RATIO = 1.15;

let heroCleanup = null;

// 详情页顶部背景：把 backdrop 和所有剧照串成 Emby 风格自动轮播（6s 淡入淡出 + 圆点指示）。
export function mountHero(container, d, shots, fallback){
  if (heroCleanup){ try { heroCleanup(); } catch(e){} heroCleanup = null; }
  if (!container) return;
  const urls = [];
  (shots || []).forEach(x => {
    const u = typeof x === "string" ? x : (x && x.url);
    if (u) urls.push(u);
  });
  if (!urls.length && d && d.backdrop) urls.push(d.backdrop);
  if (!urls.length && fallback) urls.push(fallback);
  if (!urls.length && d && d.poster) urls.push(d.poster);
  const uniq = [];
  urls.forEach(u => { if (u && uniq.indexOf(u) < 0) uniq.push(u); });
  if (!uniq.length){ container.innerHTML = ""; return; }
  container.innerHTML = uniq.map((u, i) =>
    `<img class="bd-slide${i === 0 ? " on" : ""}" src="${esc(u)}" alt=""${i === 0 ? "" : ' loading="lazy"'}>`
  ).join("") + (uniq.length > 1
    ? `<div class="bd-dots">${uniq.map((_, i) => `<span class="${i === 0 ? "on" : ""}"></span>`).join("")}</div>`
    : "");
  if (uniq.length <= 1) return;
  const slides = Array.from(container.querySelectorAll(".bd-slide"));
  const dots = Array.from(container.querySelectorAll(".bd-dots span"));
  let idx = 0;
  const show = i => {
    idx = i;
    slides.forEach((s, k) => s.classList.toggle("on", k === i));
    dots.forEach((dt, k) => dt.classList.toggle("on", k === i));
  };
  const timer = window.setInterval(() => show((idx + 1) % uniq.length), 6000);
  heroCleanup = () => window.clearInterval(timer);
}

// 海报按真实宽高比适配：横向海报加 landscape 类，并让所在容器切宽列。
export function adaptPoster(img){
  if (!img) return;
  const check = () => {
    if (!img.naturalWidth || !img.naturalHeight) return;
    const wide = img.naturalWidth / img.naturalHeight >= LANDSCAPE_RATIO;
    img.classList.toggle("landscape", wide);
    const parent = img.closest(".kb-body, .se-main, .dposterWrap");
    if (parent) parent.classList.toggle("has-landscape-poster", wide);
  };
  img.addEventListener("load", check);
  if (img.complete) check();
}

// 剧照点击放大（详情页 / 剧集页共用）
export function bindShotLightbox(root){
  (root || document).querySelectorAll(".kb-shot").forEach(x => {
    x.onclick = () => {
      const el = document.createElement("div");
      el.className = "kb-light";
      el.innerHTML = `<img src="${esc(x.dataset.src)}" alt="">`;
      el.onclick = () => el.remove();
      document.body.appendChild(el);
    };
  });
}

export function shotGalleryHtml(shots){
  if (!shots || !shots.length) return "";
  return shots.map((x, i) =>
    `<div class="kb-shot" data-src="${esc(x.url)}"><img alt="剧照 ${i + 1}" loading="lazy" src="${esc(x.url)}" onerror="this.closest('.kb-shot').remove()"></div>`
  ).join("");
}
