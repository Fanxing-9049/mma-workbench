// @ts-nocheck
import { $ } from "../../shared/src/index";
import { initDetail, closeDetail, openDetail, openFolderDetail } from "./detail";
import { initFolder, openFolderPlayer } from "./folder";
import { initExt } from "./ext";
import { initFullscreen } from "./fullscreen";
import { initEngine, destroyPlayer, mountEngine, renderEngines } from "./engine";
import { initVersions, renderSubs, renderVersions } from "./versions";
import { initPlaylist, playNext, playItem, openPlayer } from "./playlist";
import { initControls, bindPlayer } from "./controls";

export interface PlayerDeps {}

let deps: PlayerDeps = {};

export function initPlayer(d: PlayerDeps): void {
  deps = d || {};
}

let CUR = null, PLAYER = null, PROG_T = 0, RATE = 1, SUB_IDX = 0;
let LAST_POS = 0;
let PL = { items: [], idx: 0, sid: "" };
let ENG = localStorage.getItem("mma_engine") || "artplayer";
initEngine({
  getCUR: () => CUR, setCUR: (v) => { CUR = v; },
  getPLAYER: () => PLAYER,
  getRATE: () => RATE,
  getSUB_IDX: () => SUB_IDX,
  getLAST_POS: () => LAST_POS, setLAST_POS: (v) => { LAST_POS = v; },
  getPROG_T: () => PROG_T, setPROG_T: (v) => { PROG_T = v; },
  getENG: () => ENG, setENG: (v) => { ENG = v; },
  playNext,
});
initVersions({
  getPLAYER: () => PLAYER,
  setPLAYER: (v) => { PLAYER = v; },
  getSUB_IDX: () => SUB_IDX,
  setSUB_IDX: (n) => { SUB_IDX = n; },
  mountEngine: (src, pos, meta) => mountEngine(ENG, src, pos, meta),
});
initPlaylist({
  getPLAYER: () => PLAYER,
  setPLAYER: (v) => { PLAYER = v; },
  getCUR: () => CUR,
  getPL: () => PL,
  setPL: (v) => { PL = v; },
  getSUB_IDX: () => SUB_IDX,
  setSUB_IDX: (n) => { SUB_IDX = n; },
  getLAST_POS: () => LAST_POS,
  setLAST_POS: (v) => { LAST_POS = v; },
  getENG: () => ENG,
});
initControls({
  getPLAYER: () => PLAYER,
  getCUR: () => CUR,
  getRATE: () => RATE,
  setRATE: (n) => { RATE = n; },
  getENG: () => ENG,
  getLAST_POS: () => LAST_POS,
});
initFullscreen();

function playerStreamURL(){
  if (!PLAYER || !PLAYER.src) return "";
  return location.origin + PLAYER.src;
}
initExt({ getURL: playerStreamURL });

initFolder({
  setPlayer: (v) => { PLAYER = v; },
  setPL: (v) => { PL = v; },
  setSubIdx: (n) => { SUB_IDX = n; },
  renderEngines, playItem, renderVersions, renderSubs,
  mount: (src, pos, meta) => mountEngine(ENG, src, pos, meta),
  destroy: destroyPlayer,
});
initDetail({ openPlayer, openFolderPlayer, getSid: () => PL.sid });

export { openDetail, openFolderDetail, closeDetail, openFolderPlayer, openPlayer };

export { bindPlayer };
