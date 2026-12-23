import { $ } from "../../shared/src/index";

function isMobileUI(){
  return /Android|iPhone|iPad|iPod|Mobile/i.test(navigator.userAgent) || (navigator.maxTouchPoints > 1 && window.innerWidth < 900);
}
function lockPlayerLandscape(){
  try { if (screen.orientation && (screen.orientation as any).lock) (screen.orientation as any).lock("landscape").catch(()=>{}); } catch(_){}
}
export function enterPlayerFullscreen(){
  const m = $("pmodal"); if (!m) return;
  if (document.fullscreenElement){
    try { if (document.exitFullscreen) document.exitFullscreen().catch(()=>{}); } catch(_){}
    return;
  }
  const target = $("pvideo") || m;
  try {
    const p = target.requestFullscreen ? target.requestFullscreen({ navigationUI: "hide" }) : null;
    if (p && p.then){
      p.then(() => { if (isMobileUI()) lockPlayerLandscape(); })
       .catch(() => { if (isMobileUI()) lockPlayerLandscape(); });
    } else if (target.webkitRequestFullscreen){
      target.webkitRequestFullscreen();
      if (isMobileUI()) lockPlayerLandscape();
    } else if (isMobileUI()){
      lockPlayerLandscape();
    }
  } catch(_){}
}
export function exitPlayerLandscape(){
  const m = $("pmodal"); if (!m) return;
  m.classList.remove("landscape-fs");
  try { if (screen.orientation && screen.orientation.unlock) screen.orientation.unlock(); } catch(_){}
  try { if (document.fullscreenElement && document.exitFullscreen) document.exitFullscreen().catch(()=>{}); } catch(_){}
}
export function initFullscreen(){
  document.addEventListener("fullscreenchange", () => {
    const m = $("pmodal");
    if (document.fullscreenElement){
      if (m && m.classList.contains("show") && isMobileUI()){
        m.classList.add("landscape-fs");
        lockPlayerLandscape();
      }
    } else if (m){
      m.classList.remove("landscape-fs");
      try { if (screen.orientation && screen.orientation.unlock) screen.orientation.unlock(); } catch(_){}
    }
  });
}
