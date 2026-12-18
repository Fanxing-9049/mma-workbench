// @ts-nocheck
import { $, esc, api, toast } from "../../shared/src/index";

export interface SettingsDeps {
  getCap: () => any;
  getStats: () => any;
  setStats: (v: any) => void;
  applyCapabilities: () => void;
  currentPage: () => string;
  ensureLibs: () => Promise<any>;
  libManagerHtml: () => string;
  wireLibManager: () => void;
  mdcPages: string[];
}

let deps: SettingsDeps;

export function initSettings(d: SettingsDeps): void {
  deps = d;
}

/* ================= 设置 ================= */
const CFG_NAMES = {common:"通用", watermark:"水印", parser:"解析", naming:"命名", download:"下载", metadata:"元数据", provider:"数据源 Provider", nfo:"NFO", proxy:"代理", actress:"演员", system:"系统", webhook:"Webhook", wash:"洗版"};
function featPanelHtml(f){
  const det = f.mdc_detected || {};
  const srcTxt = {auto:"自动检测", config:"配置文件", env:"环境变量 MMA_MDC"}[f.mdc_source] || f.mdc_source;
  return `<div class="panel" id="featPanel">
    <h3>功能开关</h3>
    <div class="kv">
      <div class="k"><b>MDCNG 刮削集成</b>：<span style="color:${f.mdc ? "#30a46c" : "#e5484d"};font-weight:700">${f.mdc ? "已开启" : "已关闭"}</span> <span style="color:var(--dim)">· ${esc(srcTxt)} · ${esc(f.mdc_reason || "")}</span></div>
      <div class="k"><b>自动检测</b>：mdc_ng.db ${det.db ? "可读" : "未找到"} · MDC 后端 9207 ${det.api ? "可达" : "不可达"}</div>
      <div class="k"><b>Emby</b>：${f.emby ? "已检测到" : "未检测到"} <span style="color:var(--dim)">· 配置文件 ${esc(f.config_file || "")}</span></div>
    </div>
    <div style="display:flex;gap:8px;margin-top:10px;flex-wrap:wrap">
      <button class="btn primary" id="featOn">开启 MDCNG</button>
      <button class="btn" id="featOff">关闭 MDCNG</button>
      <button class="btn" id="featAuto">恢复自动检测</button>
      <button class="btn" id="featRedetect">重新检测</button>
    </div>
    ${f.mdc_source === "env" ? '<div class="sub" style="margin-top:8px">当前由环境变量 MMA_MDC 控制，界面开关会写入配置文件但会被环境变量覆盖。</div>' : ""}
  </div>`;
}
export async function renderSettings(){
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">SYSTEM</div><div class="h1">设置</div><div class="sub">功能开关 · 媒体库管理</div></div><div class="loading">加载中…</div>`;
  let f;
  try { f = await api("/api/capabilities"); } catch(e){ f = { mdc: !!deps.getCap().mdc, mdc_source: "auto", mdc_detected: {}, mdc_reason: "", config_file: "" }; }
  await deps.ensureLibs();
  const wireFeat = () => {
    const post = async (body) => {
      try {
        const r = await api("/api/features", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify(body) });
        deps.getCap().mdc = !!r.mdc; deps.applyCapabilities();
        toast(r.mdc ? "MDCNG 集成已开启" : "MDCNG 集成已关闭");
        deps.setStats(await api("/api/stats").catch(() => deps.getStats()));
        if (!r.mdc && deps.mdcPages.includes(deps.currentPage())) location.hash = "#/overview";
        renderSettings();
      } catch(e){ toast("操作失败：" + e.message, true); }
    };
    if ($("featOn")) $("featOn").onclick = () => post({ mdc: true });
    if ($("featOff")) $("featOff").onclick = () => post({ mdc: false });
    if ($("featAuto")) $("featAuto").onclick = () => post({ mdc: null });
    if ($("featRedetect")) $("featRedetect").onclick = () => post({});
  };
  const roots = (f.media_roots || []).map(x => `<code style="font-size:12px">${esc(x.path)}</code>`).join(" · ") || "（无可用媒体目录）";
  const runtimePanel = `<div class="panel" id="runtimePanel">
    <h3>运行信息 <span style="color:var(--dim2);font-weight:400">· 路径由环境变量/配置文件决定，改完重启生效</span></h3>
    <div style="display:flex;flex-direction:column;gap:6px;font-size:13px">
      <div class="k"><b>版本</b>：v${esc(f.version || deps.getCap().version || "")}</div>
      <div class="k"><b>配置文件</b>：<code style="font-size:12px">${esc(f.config_file || "")}</code></div>
      <div class="k"><b>进度文件</b>：<code style="font-size:12px">${esc(f.progress_file || "")}</code></div>
      <div class="k"><b>媒体目录</b>：${roots}</div>
      <div class="k"><b>Emby 数据库</b>：${f.emby_db ? "已找到" : "未配置（仅文件夹库模式）"} <code style="font-size:12px">${esc(f.emby_db_path || "")}</code> · 服务端 ${f.emby_up ? "在线" : "离线/未连接"}</div>
      <div class="k"><b>媒体库</b>：共 ${f.libraries || 0} 个（文件夹 ${f.libraries_folder || 0} / Emby ${f.libraries_emby || 0}）</div>
    </div>
  </div>`;
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">SYSTEM</div><div class="h1">设置</div><div class="sub">功能开关 · 媒体库管理 · 运行信息</div></div>` +
    runtimePanel + featPanelHtml(f) + deps.libManagerHtml();
  wireFeat(); deps.wireLibManager();
}
