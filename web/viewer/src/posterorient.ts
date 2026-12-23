// 自动识别横向海报：图片加载完成后，如果 naturalWidth/naturalHeight >= LANDSCAPE_RATIO，
// 就给所在卡片加上 landscape 类，让 CSS 把封面切换为 16/9 横向并跨两列显示。
export const LANDSCAPE_RATIO = 1.15;
const CARD_SEL = ".lcard, .rpost, .favcard, .watchedcard";

function markLandscape(img){
  if (!img || !img.naturalWidth || !img.naturalHeight) return;
  const card = img.closest(CARD_SEL);
  if (!card) return;
  if (img.naturalWidth / img.naturalHeight >= LANDSCAPE_RATIO){
    card.classList.add("landscape");
  }
}

export function initPosterOrient(){
  // load 事件不冒泡，用捕获阶段监听所有图片（含懒加载、innerHTML 重渲染的新图）。
  document.addEventListener("load", (e) => {
    const t = e.target as HTMLElement;
    if (t && t.tagName === "IMG") markLandscape(t);
  }, true);
  // 监听注册前已经加载完成的图片（浏览器缓存命中）。
  document.querySelectorAll<HTMLImageElement>(".rimg img").forEach(img => {
    if (img.complete) markLandscape(img);
  });
}
