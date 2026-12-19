// @ts-nocheck
import { $, esc, fmtBytes } from "../../shared/src/index";

export function fillDetailCommon(d, onPlay){
  $("dtitle").textContent = d.name || "";
  $("dsub").textContent = [d.lib, d.year, d.premiere].filter(Boolean).join(" · ");
  if (d.backdrop){ $("dback").src = d.backdrop; $("dback").style.display = ""; }
  if (d.poster) $("dposter").src = d.poster; else $("dposter").removeAttribute("src");
  const meta = [];
  if (d.num) meta.push(["番号", d.num]);
  if (d.studio) meta.push(["片商", d.studio]);
  if (d.year) meta.push(["年份", d.year]);
  if (d.premiere) meta.push(["发行", d.premiere]);
  if (d.runtime) meta.push(["时长", d.runtime + " 分钟"]);
  if (d.width) meta.push(["分辨率", d.width + "×" + d.height]);
  if (d.size) meta.push(["大小", fmtBytes(d.size)]);
  if (d.actors && d.actors.length) meta.push(["演员", d.actors.join(" / ")]);
  $("dmeta").innerHTML = meta.map(([k, v]) => `<div class="drow"><span class="dk">${esc(k)}</span><span class="dv">${esc(String(v))}</span></div>`).join("");
  const tags = [...(d.genres || []), ...(d.tags || [])].filter((x, i, a) => x && a.indexOf(x) === i).slice(0, 14);
  $("dtags").innerHTML = tags.map(t => `<span class="tag">${esc(t)}</span>`).join("");
  $("dplot").textContent = d.plot || "（无简介）";
  const vs = d.versions || [];
  $("dvers").innerHTML = vs.length ? vs.map((v, i) => `<div class="dver ${v.current ? "cur" : ""}">
      <span class="dvlab">${esc(v.label)}</span>
      <span class="dvfile" title="${esc(v.file)}">${esc(v.file)}</span>
      <span class="dvsize">${v.size ? fmtBytes(v.size) : (v.kind === "strm" ? "strm" : "")}${v.width ? " · " + esc(v.width) + "×" + esc(v.height) : ""}</span>
      <button class="btn" data-v="${i}">播放</button></div>`).join("") : '<div class="empty">没有找到文件</div>';
  $("dvers").querySelectorAll("button[data-v]").forEach(b => b.onclick = () => onPlay(vs[+b.dataset.v]));
  $("dpath").textContent = d.folder || d.path || "";
}
