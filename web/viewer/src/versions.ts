// @ts-nocheck
// 播放器版本 / 剧集 / 字幕控制模块。
// 通过 initVersions 注入播放器状态与引擎挂载函数，避免反向依赖 player.ts。
import { initVersionsView, renderSubs, renderVersions } from "./versionsview";
import { initVersionsSwitch, switchVersion } from "./versionswitch";

interface VersionsDeps {
  getPLAYER: () => any;
  setPLAYER: (v: any) => void;
  getSUB_IDX: () => number;
  setSUB_IDX: (n: number) => void;
  mountEngine: (src: string, pos: number, meta: any) => void;
}

export function initVersions(d: VersionsDeps): void {
  initVersionsView({
    getPLAYER: d.getPLAYER,
    getSUB_IDX: d.getSUB_IDX,
    setSUB_IDX: d.setSUB_IDX,
    mountEngine: d.mountEngine,
    switchVersion: (v) => switchVersion(v),
  });
  initVersionsSwitch({
    getPLAYER: d.getPLAYER,
    setPLAYER: d.setPLAYER,
    setSUB_IDX: d.setSUB_IDX,
    mountEngine: d.mountEngine,
    render: () => { renderVersions(); renderSubs(); },
  });
}

export { renderSubs, renderVersions, switchVersion };
