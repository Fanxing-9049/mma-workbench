// @ts-nocheck
import { $ } from "../../shared/src/index";
import { getDeps, absTime } from "./enginecore";
import { mountEngine } from "./enginemount";

export { initEngine, destroyPlayer, absTime, fmtClock, sendProgress, transcodeURL } from "./enginecore";
export { mountEngine };

const ENGS = [["artplayer", "ArtPlayer"], ["dplayer", "DPlayer"], ["native", "原生 video"]];
const ENG_KEY = "mma_engine";
export function renderEngines(){
  const box = $("pengines"); if (!box) return;
  const deps = getDeps();
  const eng = deps.getENG();
  box.innerHTML = `<span style="font-size:11.5px;color:var(--dim2);align-self:center;margin-right:2px">播放器</span>` +
    ENGS.map(([k, n]) => `<button class="al-eng ${eng === k ? "active" : ""}" data-eng="${k}">${n}</button>`).join("");
  box.querySelectorAll("[data-eng]").forEach(b => b.onclick = () => {
    deps.setENG(b.dataset.eng); localStorage.setItem(ENG_KEY, deps.getENG());
    renderEngines();
    const p = deps.getPLAYER();
    if (p) mountEngine(deps.getENG(), p.src, absTime(), p);
  });
}
