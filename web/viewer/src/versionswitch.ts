// @ts-nocheck
import { $, api, toast } from "../../shared/src/index";
import { absTime } from "./engine";

export interface VersionsSwitchDeps {
  getPLAYER: () => any;
  setPLAYER: (v: any) => void;
  setSUB_IDX: (n: number) => void;
  mountEngine: (src: string, pos: number, meta: any) => void;
  render: () => void;
}

let deps: VersionsSwitchDeps;

export function initVersionsSwitch(d: VersionsSwitchDeps): void {
  deps = d;
}

export async function switchVersion(v: any): Promise<void> {
  const PLAYER = deps.getPLAYER();
  if (!PLAYER) return;
  const t = absTime();
  const wasEpisode = !!PLAYER.episode_mode;
  const startAt = wasEpisode ? 0 : t;
  if (PLAYER.kind === "folder"){
    try {
      const d = await api(`/api/lib/play?lib=${encodeURIComponent(PLAYER.lib)}&rel=${encodeURIComponent(PLAYER.rel)}&ver=${encodeURIComponent(v.file || "")}`);
      d.baseId = d.id; d.ver = v.file || "";
      deps.setPLAYER(d);
      deps.setSUB_IDX(0); deps.render();
      deps.mountEngine(d.src, startAt > 1 ? startAt : d.position_ticks / 1e7, d);
      toast((d.episode_mode ? "已切换剧集：" : "已切换版本：") + v.label);
    } catch(e){ toast("切换版本失败：" + e.message, true); }
    return;
  }
  const baseId = PLAYER.baseId || PLAYER.id;
  const useBase = String(v.id) === String(baseId);
  const id = useBase ? baseId : v.id;
  const vf = (useBase && !v.current) ? v.file : "";
  try {
    const d = await api("/api/emby/play?id=" + encodeURIComponent(id) + (vf ? "&ver=" + encodeURIComponent(vf) : ""));
    d.baseId = baseId; d.ver = vf;
    deps.setPLAYER(d);
    deps.setSUB_IDX(0); deps.render();
    deps.mountEngine(d.src, startAt > 1 ? startAt : d.position_ticks / 1e7, d);
    if (d.offline) $("pfoot").textContent += ($("pfoot").textContent ? " · " : "") + "本地直读";
    toast((d.episode_mode ? "已切换剧集：" : "已切换版本：") + v.label);
  } catch(e){ toast("切换版本失败：" + e.message, true); }
}
