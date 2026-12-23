import { $, esc, api, toast } from "../../shared/src/index";

export interface SettingsDeps {
  getCap: () => any;
  getStats: () => any;
  setStats: (s: any) => void;
  applyCapabilities: () => void;
  currentPage: () => string;
  isMdcPage: (p: string) => boolean;
  ensureLibs: () => Promise<any>;
  libManagerHtml: () => string;
  wireLibManager: () => void;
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
      <div class="k"><b>实时监控</b>：<span style="color:${f.watch_enabled ? "#30a46c" : "#e5484d"};font-weight:700">${f.watch_enabled ? "运行中" : "未运行"}</span> <span style="color:var(--dim)">· 监听媒体库目录变化，自动增量索引</span></div>
      <div class="k"><b>自动检测</b>：mdc_ng.db ${det.db ? "可读" : "未找到"} · MDC 后端 9207 ${det.api ? "可达" : "不可达"}</div>
      <div class="k"><b>Emby</b>：${f.emby ? "已检测到" : "未检测到"} <span style="color:var(--dim)">· 配置文件 ${esc(f.config_file || "")}</span></div>
    </div>
    <div style="display:flex;gap:8px;margin-top:10px;flex-wrap:wrap">
      <button class="btn primary" id="featOn">开启 MDCNG</button>
      <button class="btn" id="featOff">关闭 MDCNG</button>
      <button class="btn" id="featAuto">恢复自动检测</button>
      <button class="btn" id="featRedetect">重新检测</button>
      <button class="btn primary" id="watchOn">开启实时监控</button>
      <button class="btn" id="watchOff">关闭实时监控</button>
    </div>
    ${f.mdc_source === "env" ? '<div class="sub" style="margin-top:8px">当前由环境变量 MMA_MDC 控制，界面开关会写入配置文件但会被环境变量覆盖。</div>' : ""}
  </div>`;
}

function mdcPanelHtml(n){
  return `<div class="panel" id="mdcPanel">
    <h3>MDCNG 连接</h3>
    <div class="sub" style="margin-bottom:10px">后台 MDCNG 页面直接读 mdc_ng.db；刮削/重刮/日志跳转走 MDC API。容器部署时这些路径需要挂载进容器。</div>
    <div class="kv">
      <div class="k"><b>MDC API</b>：<input id="mdcApi" class="search" style="width:380px;max-width:100%" value="${esc(n.mdc_api || "")}" placeholder="http://172.21.0.2:9207"></div>
      <div class="k"><b>mdc_ng.db</b>：<input id="mdcDb" class="search" style="width:480px;max-width:100%" value="${esc(n.mdc_db || "")}"></div>
      <div class="k"><b>config.json</b>：<input id="mdcConfig" class="search" style="width:480px;max-width:100%" value="${esc(n.mdc_config || "")}"></div>
      <div class="k"><b>演员图片目录</b>：<input id="mdcPhotos" class="search" style="width:480px;max-width:100%" value="${esc(n.actor_photos || "")}"></div>
    </div>
    <div style="margin-top:10px"><button class="btn primary" id="mdcSave">保存 MDCNG 连接</button></div>
  </div>`;
}

function pathPanelHtml(n){
  const pm = String(n.path_map || "").split(";").map(x => x.trim()).filter(Boolean).join("\n");
  return `<div class="panel" id="pathPanel">
    <h3>路径映射</h3>
    <div class="sub" style="margin-bottom:10px">每行一条：<code>容器内路径=实际路径</code>。例如挂载 <code>/媒体库</code> 时填 <code>/av1/=/媒体库/</code>；前台媒体库路径写 <code>/av1/电影</code> 即可。保存后即时生效，无需重启。</div>
    <textarea id="pmText" class="search" rows="4" style="width:100%;max-width:760px;font-family:ui-monospace,Menlo,Consolas,monospace;line-height:1.6;resize:vertical" placeholder="/av1/=/media/115/">${esc(pm)}</textarea>
    <div class="sub" style="margin:12px 0 6px">存储空间（顶栏显示）：<code>名称=路径</code>，分号分隔。例如 <code>媒体库=/media/115</code></div>
    <input id="pmDisks" class="search" style="width:100%;max-width:760px" value="${esc(n.disks || "")}" placeholder="媒体库=/media/115">
    <div style="margin-top:10px"><button class="btn primary" id="pmSave">保存路径映射</button></div>
  </div>`;
}

function libCardPanelHtml(n){
  const fields = String(n.lib_card_fields == null ? "num,title,date" : n.lib_card_fields).split(",").map(x => x.trim()).filter(Boolean);
  const has = k => fields.includes(k);
  return `<div class="panel" id="libCardPanel">
    <h3>库页卡片显示</h3>
    <div class="sub" style="margin-bottom:10px">前台媒体库详情页（Emby 卡片风格）显示的字段；修改后刷新前台页面生效。</div>
    <div class="kv">
      <div class="k"><label><input type="checkbox" id="lcNum" ${has("num")?"checked":""}> 番号</label> &nbsp; <label><input type="checkbox" id="lcTitle" ${has("title")?"checked":""}> 标题</label> &nbsp; <label><input type="checkbox" id="lcDate" ${has("date")?"checked":""}> 发行日期</label></div>
    </div>
    <div style="margin-top:10px"><button class="btn primary" id="lcSave">保存卡片显示</button></div>
  </div>`;
}
function notifyPanelHtml(n){
  const en = ["1","true","on"].includes(String(n.notify_enabled||"").toLowerCase());
  const poster = String(n.notify_send_poster||"1").toLowerCase() !== "0";
  const evNew = String(n.notify_new_item||"1").toLowerCase() !== "0";
  const evEp = String(n.notify_new_episode||"1").toLowerCase() !== "0";
  const tokenSet = !!n.tg_token_set;
  return `<div class="panel" id="notifyPanel">
    <h3>入库通知（Telegram）</h3>
    <div class="sub" style="margin-bottom:10px">通知只由后端发送；新增条目 / 新增集数触发。可复用现有 Emby 通知的 TG 机器人配置。</div>
    <div class="kv">
      <div class="k"><label><input type="checkbox" id="nEnabled" ${en?"checked":""}> 启用 TG 通知</label></div>
      <div class="k"><b>TG Token</b>：<input id="nToken" class="search" type="password" style="width:420px;max-width:100%" placeholder="${tokenSet?"已保存，留空不改":"粘贴 Bot Token"}"></div>
      <div class="k"><b>Chat ID</b>：<input id="nChat" class="search" style="width:260px" value="${esc(n.tg_chat_id||"")}" placeholder="-100..."></div>
      <div class="k"><b>代理</b>：<input id="nProxy" class="search" style="width:320px" value="${esc(n.tg_proxy||"")}" placeholder="http://127.0.0.1:7890"></div>
      <div class="k"><b>API 地址</b>：<input id="nApi" class="search" style="width:320px" value="${esc(n.tg_api_base||"")}" placeholder="https://api.telegram.org"></div>
      <div class="k"><label><input type="checkbox" id="nPoster" ${poster?"checked":""}> 发送海报（失败自动回退纯文本）</label></div>
      <div class="k"><label><input type="checkbox" id="nEvNew" ${evNew?"checked":""}> 新入库</label> &nbsp; <label><input type="checkbox" id="nEvEp" ${evEp?"checked":""}> 新增集 / 新版本</label></div>
    </div>
    <div style="display:flex;gap:8px;margin-top:10px;flex-wrap:wrap">
      <button class="btn primary" id="nSave">保存通知设置</button>
      <button class="btn" id="nTest">发送测试消息</button>
      <button class="btn" id="nImport">从现有 Emby 通知导入</button>
      <button class="btn" id="nLogBtn">刷新发送记录</button>
    </div>
    <div id="nLog" class="sub" style="margin-top:10px;white-space:pre-wrap"></div>
  </div>`;
}
function wireNotify(){
  if (!$("notifyPanel")) return;
  const loadLog = async () => {
    try {
      const d = await api("/api/notify/log");
      const rows = (d.items||[]).slice(0,8).map(x => `${x.ok?"✅":"❌"} ${new Date((x.created_at||0)*1000).toLocaleString()} ${x.event} ${x.title||""}${x.error?" · "+x.error:""}`);
      $("nLog").textContent = rows.length ? rows.join("\n") : "暂无发送记录";
    } catch(e){ $("nLog").textContent = "记录加载失败：" + e.message; }
  };
  $("nSave").onclick = async () => {
    const body: Record<string, any> = {
      notify_enabled: $("nEnabled").checked ? "1" : "0",
      tg_chat_id: $("nChat").value.trim(),
      tg_proxy: $("nProxy").value.trim(),
      tg_api_base: $("nApi").value.trim(),
      notify_send_poster: $("nPoster").checked ? "1" : "0",
      notify_new_item: $("nEvNew").checked ? "1" : "0",
      notify_new_episode: $("nEvEp").checked ? "1" : "0",
    };
    const tok = $("nToken").value.trim();
    if (tok) body.tg_token = tok;
    try {
      await api("/api/system-config", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify(body) });
      toast("通知设置已保存"); renderSettings();
    } catch(e){ toast("保存失败：" + e.message, true); }
  };
  $("nTest").onclick = async () => {
    try {
      const r = await api("/api/notify/test", { method:"POST", headers:{"Content-Type":"application/json"}, body:"{}" });
      toast(r.ok ? "测试消息已发送" : "发送失败：" + (r.error||"未知错误"), !r.ok);
      loadLog();
    } catch(e){ toast("测试失败：" + e.message, true); }
  };
  $("nImport").onclick = async () => {
    try {
      const r = await api("/api/notify/import-emby", { method:"POST", headers:{"Content-Type":"application/json"}, body:"{}" });
      if (r.ok){ toast("已导入 TG Token / Chat ID"); renderSettings(); }
      else toast("导入失败：" + (r.error||"未知错误"), true);
    } catch(e){ toast("导入失败：" + e.message, true); }
  };
  $("nLogBtn").onclick = loadLog;
  loadLog();
}

function webhookPanelHtml(n){
  const on = v => ["1","true","on"].includes(String(v||"").toLowerCase());
  const en = on(n.webhook_enabled);
  const ap = on(n.webhook_allow_private);
  const eps = Array.isArray(n.webhook_endpoints) ? n.webhook_endpoints : [];
  const rows = eps.map((ep,i)=>{
    const evs = Array.isArray(ep.events) ? ep.events.join(",") : "";
    const lvl = ep.min_level || "info";
    return `<div class="whRow" data-i="${i}" style="border:1px solid var(--border,#2a2a2a);border-radius:8px;padding:8px;margin-bottom:8px">
      <div style="display:flex;gap:6px;flex-wrap:wrap;align-items:center">
        <input class="search whName" style="width:140px" placeholder="名称" value="${esc(ep.name||"")}">
        <input class="search whUrl" style="flex:1;min-width:220px" placeholder="https://example.com/hook" value="${esc(ep.url||"")}">
        <label><input type="checkbox" class="whEnabled" ${ep.enabled?"checked":""}> 启用</label>
      </div>
      <div style="display:flex;gap:6px;flex-wrap:wrap;margin-top:6px;align-items:center">
        <input class="search whSecret" style="width:200px" type="password" placeholder="${ep.secret_set?"密钥已保存，留空不改":"签名密钥（可选）"}">
        <input class="search whEvents" style="flex:1;min-width:180px" placeholder="事件过滤，如 scan.*,auth.*,notify.* 或 *" value="${esc(evs)}">
        <select class="search whLevel" style="width:100px">
          <option value="info" ${lvl==="info"?"selected":""}>info+</option>
          <option value="warn" ${lvl==="warn"?"selected":""}>warn+</option>
          <option value="error" ${lvl==="error"?"selected":""}>error</option>
        </select>
        <button class="btn whDel" data-i="${i}">删除</button>
      </div>
    </div>`;
  }).join("");
  return `<div class="panel" id="webhookPanel">
    <h3>Webhook（事件推送）</h3>
    <div class="sub" style="margin-bottom:10px">把错误和事项 POST 到指定 URL。请求头带 <code>X-MMA-Event</code>、<code>X-MMA-Delivery</code>、<code>X-MMA-Timestamp</code>、<code>X-MMA-Signature: sha256=HMAC(secret, timestamp + "." + body)</code>；失败自动重试 3 次。事件类别：scan / auth / user / config / mdc / notify / item / transcode / emby / system。</div>
    <div class="kv">
      <div class="k"><label><input type="checkbox" id="whEnabled" ${en?"checked":""}> 启用 Webhook</label> &nbsp; <label><input type="checkbox" id="whAllowPrivate" ${ap?"checked":""}> 允许推送到局域网 / 回环地址</label></div>
      <div class="k"><b>入站 Token</b>：<input id="whInboundToken" class="search" type="password" style="width:320px;max-width:100%" placeholder="${n.webhook_inbound_token_set?"已设置，留空不改":"未设置（入站接口关闭）"}"> <span style="color:var(--dim)">POST /api/webhook/inbound，头 <code>X-MMA-Token</code></span> <label style="margin-left:8px"><input type="checkbox" id="whInboundClear"> 清除已设置的 Token</label></div>
      <div class="k"><b>静默窗口</b>：<input id="whSilence" class="search" style="width:90px" value="${esc(n.webhook_silence_sec||"")}" placeholder="60"> 秒（同一事件在窗口内只记一次，0=关闭）</div>
    </div>
    <div id="whRows" style="margin-top:10px">${rows || '<div class="sub">还没有端点，点下面「添加端点」。</div>'}</div>
    <div style="display:flex;gap:8px;margin-top:10px;flex-wrap:wrap">
      <button class="btn" id="whAdd">添加端点</button>
      <button class="btn primary" id="whSave">保存 Webhook 设置</button>
      <button class="btn" id="whTest">发送测试事件</button>
    </div>
    <div style="display:flex;gap:6px;margin-top:12px;flex-wrap:wrap;align-items:center">
      <span class="sub" style="margin:0">最近投递</span>
      <select id="whLogLevel" class="search" style="width:96px">
        <option value="">全部级别</option><option value="info">info</option><option value="warn">warn</option><option value="error">error</option>
      </select>
      <select id="whLogOk" class="search" style="width:96px">
        <option value="">全部结果</option><option value="0">失败</option><option value="1">成功</option>
      </select>
      <input id="whLogQ" class="search" style="flex:1;min-width:160px" placeholder="搜索 action / message / endpoint / error">
      <button class="btn" id="whLogBtn">刷新记录</button>
      <button class="btn" id="whRetryFailed">重试失败</button>
      <button class="btn" id="whExport">导出 CSV</button>
    </div>
    <div id="whLog" class="sub" style="margin-top:4px"></div>
    <div style="display:flex;gap:6px;align-items:center;margin-top:4px" class="sub">
      <button class="btn" id="whPrev">上一页</button><span id="whPage">-</span><button class="btn" id="whNext">下一页</button>
    </div>
    <div class="sub" style="margin-top:8px">最近事件</div>
    <div style="display:flex;gap:6px;margin-top:4px;flex-wrap:wrap;align-items:center">
      <select id="whEvLevel" class="search" style="width:96px">
        <option value="">全部级别</option><option value="info">info</option><option value="warn">warn</option><option value="error">error</option>
      </select>
      <input id="whEvQ" class="search" style="flex:1;min-width:160px" placeholder="搜索事件 action / message">
    </div>
    <div id="whEvents" class="sub" style="margin-top:4px;white-space:pre-wrap"></div>
  </div>`;
}
function wireWebhook(n){
  if (!$("webhookPanel")) return;
  let eps = (Array.isArray(n.webhook_endpoints) ? n.webhook_endpoints : []).map(ep => ({
    name: ep.name || "", url: ep.url || "", secret: "", secret_set: !!ep.secret_set,
    events: Array.isArray(ep.events) ? ep.events.join(",") : "", min_level: ep.min_level || "info", enabled: !!ep.enabled,
  }));
  const renderRows = () => {
    const box = $("whRows");
    if (!box) return;
    if (!eps.length){ box.innerHTML = '<div class="sub">还没有端点，点下面「添加端点」。</div>'; return; }
    box.innerHTML = eps.map((ep,i)=>`<div class="whRow" data-i="${i}" style="border:1px solid var(--border,#2a2a2a);border-radius:8px;padding:8px;margin-bottom:8px">
      <div style="display:flex;gap:6px;flex-wrap:wrap;align-items:center">
        <input class="search whName" style="width:140px" placeholder="名称" value="${esc(ep.name||"")}">
        <input class="search whUrl" style="flex:1;min-width:220px" placeholder="https://example.com/hook" value="${esc(ep.url||"")}">
        <label><input type="checkbox" class="whEnabled" ${ep.enabled?"checked":""}> 启用</label>
      </div>
      <div style="display:flex;gap:6px;flex-wrap:wrap;margin-top:6px;align-items:center">
        <input class="search whSecret" style="width:200px" type="password" placeholder="${ep.secret_set?"密钥已保存，留空不改":"签名密钥（可选）"}">
        <input class="search whEvents" style="flex:1;min-width:180px" placeholder="事件过滤，如 scan.*,auth.*,notify.* 或 *" value="${esc(ep.events||"")}">
        <select class="search whLevel" style="width:100px">
          <option value="info" ${ep.min_level==="info"?"selected":""}>info+</option>
          <option value="warn" ${ep.min_level==="warn"?"selected":""}>warn+</option>
          <option value="error" ${ep.min_level==="error"?"selected":""}>error</option>
        </select>
        <button class="btn whDel" data-i="${i}">删除</button>
      </div>
    </div>`).join("");
    box.querySelectorAll(".whDel").forEach(b => b.onclick = () => { collect(); eps.splice(Number(b.dataset.i), 1); renderRows(); });
  };
  const collect = () => {
    const box = $("whRows");
    if (!box) return;
    box.querySelectorAll(".whRow").forEach(row => {
      const i = Number(row.dataset.i);
      if (!eps[i]) return;
      eps[i].name = row.querySelector(".whName").value.trim();
      eps[i].url = row.querySelector(".whUrl").value.trim();
      const sec = row.querySelector(".whSecret").value.trim();
      if (sec){ eps[i].secret = sec; eps[i].secret_set = true; }
      eps[i].events = row.querySelector(".whEvents").value.split(",").map(x=>x.trim()).filter(Boolean);
      eps[i].min_level = row.querySelector(".whLevel").value;
      eps[i].enabled = row.querySelector(".whEnabled").checked;
    });
  };
  let logOffset = 0;
  const logFilterQs = () => {
    const qs = new URLSearchParams({limit:"20"});
    const lv = $("whLogLevel") ? $("whLogLevel").value : ""; if (lv) qs.set("level", lv);
    const okv = $("whLogOk") ? $("whLogOk").value : ""; if (okv !== "") qs.set("ok", okv);
    const qq = $("whLogQ") ? $("whLogQ").value.trim() : ""; if (qq) qs.set("q", qq);
    return qs;
  };
  const loadLog = async () => {
    try {
      const qs = logFilterQs();
      qs.set("offset", String(logOffset));
      const d = await api("/api/webhook/log?" + qs.toString());
      const items = d.items || [];
      const total = Number(d.total || 0);
      const page = Math.floor(logOffset / 20) + 1;
      const pages = Math.max(1, Math.ceil(total / 20));
      if (logOffset >= total && logOffset > 0) { logOffset = Math.max(0, (pages - 1) * 20); }
      if ($("whPage")) $("whPage").textContent = `第 ${page} / ${pages} 页 · 共 ${total} 条`;
      if ($("whPrev")) ($("whPrev") as HTMLButtonElement).disabled = logOffset <= 0;
      if ($("whNext")) ($("whNext") as HTMLButtonElement).disabled = logOffset + 20 >= total;
      const box = $("whLog");
      if (!items.length) { box.textContent = "暂无投递记录"; }
      else {
        box.innerHTML = items.map(x => `<div style="display:flex;gap:6px;align-items:center;margin:2px 0"><span style="flex:1;word-break:break-all">${esc(`${x.ok?"✅":"❌"} ${new Date((x.ts||0)*1000).toLocaleString()} ${x.action||""} → ${x.endpoint||x.url||""} ${x.status||""}${x.error?" · "+x.error:""}${x.attempts>1?" ("+x.attempts+"次)":""}`)}</span><button class="btn whRetry" data-id="${x.id}">重发</button></div>`).join("");
        box.querySelectorAll(".whRetry").forEach(b => b.onclick = async () => {
          b.disabled = true;
          try {
            const r = await api("/api/webhook/retry", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id: Number(b.dataset.id) }) });
            toast(r.ok ? "已重发，状态 " + (r.status || "") : "重发失败：" + (r.error || ""));
          } catch(e){ toast("重发失败：" + e.message); }
          loadLog();
        });
      }
    } catch(e){ $("whLog").textContent = "投递记录加载失败：" + e.message; }
    try {
      const qs2 = new URLSearchParams({limit:"20"});
      const lv2 = $("whEvLevel") ? $("whEvLevel").value : ""; if (lv2) qs2.set("level", lv2);
      const qq2 = $("whEvQ") ? $("whEvQ").value.trim() : ""; if (qq2) qs2.set("q", qq2);
      const e2 = await api("/api/webhook/events?" + qs2.toString());
      const lines = (e2.events||[]).map(x => `${new Date((x.ts||0)*1000).toLocaleString()} [${x.level}] ${x.category}/${x.action} ${x.message||""}`);
      $("whEvents").textContent = lines.length ? lines.join("\n") : "暂无事件";
    } catch(e){ $("whEvents").textContent = "事件加载失败：" + e.message; }
  };
  ["whLogLevel","whLogOk"].forEach(id => { const el = $(id); if (el) el.onchange = () => { logOffset = 0; loadLog(); }; });
  if ($("whLogQ")) $("whLogQ").onkeydown = (ev) => { if (ev.key === "Enter") { logOffset = 0; loadLog(); } };
  if ($("whPrev")) $("whPrev").onclick = () => { if (logOffset >= 20) { logOffset -= 20; loadLog(); } };
  if ($("whNext")) $("whNext").onclick = () => { logOffset += 20; loadLog(); };
  if ($("whExport")) $("whExport").onclick = () => {
    const qs = logFilterQs(); qs.set("format", "csv");
    window.open("/api/webhook/log?" + qs.toString(), "_blank");
  };
  if ($("whRetryFailed")) $("whRetryFailed").onclick = async () => {
    try {
      const r = await api("/api/webhook/retry", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ failed: true, limit: 20 }) });
      toast(`重试完成：成功 ${r.succeeded||0} / 失败 ${r.failed||0}`, (r.failed||0) > 0);
      loadLog();
    } catch(e){ toast("重试失败：" + e.message, true); }
  };
  if ($("whEvLevel")) $("whEvLevel").onchange = () => loadLog();
  if ($("whEvQ")) $("whEvQ").onkeydown = (ev) => { if (ev.key === "Enter") loadLog(); };
  $("whAdd").onclick = () => { collect(); eps.push({ name:"", url:"", secret:"", secret_set:false, events:"*", min_level:"info", enabled:true }); renderRows(); };
  $("whSave").onclick = async () => {
    collect();
    const body: Record<string, any> = {
      webhook_enabled: $("whEnabled").checked ? "1" : "0",
      webhook_allow_private: $("whAllowPrivate").checked ? "1" : "0",
      webhook_endpoints: eps.map(ep => ({ name: ep.name, url: ep.url, secret: ep.secret || "", events: ep.events, min_level: ep.min_level, enabled: !!ep.enabled })),
    };
    const inboundTok = $("whInboundToken") ? $("whInboundToken").value.trim() : "";
    if (inboundTok) body.webhook_inbound_token = inboundTok;
    const sil = $("whSilence") ? $("whSilence").value.trim() : "";
    if (sil !== "") body.webhook_silence_sec = sil;
    if ($("whInboundClear") && $("whInboundClear").checked) body.webhook_inbound_token_clear = "1";
    try {
      await api("/api/system-config", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify(body) });
      toast("Webhook 设置已保存"); renderSettings();
    } catch(e){ toast("保存失败：" + e.message, true); }
  };
  $("whTest").onclick = async () => {
    try {
      const r = await api("/api/webhook/test", { method:"POST", headers:{"Content-Type":"application/json"}, body:"{}" });
      const lines = (r.results||[]).map(x => `${x.ok?"✅":"❌"} ${x.name||x.url} ${x.status||""}${x.error?" · "+x.error:""}`);
      toast(r.ok ? "测试事件已送达" : ("测试失败：" + (r.error || (lines.join("; ") || "未知错误"))), !r.ok);
      loadLog();
    } catch(e){ toast("测试失败：" + e.message, true); }
  };
  $("whLogBtn").onclick = loadLog;
  renderRows();
  loadLog();
}

export async function renderSettings(){
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">SYSTEM</div><div class="h1">设置</div><div class="sub">功能开关 · 媒体库管理</div></div><div class="loading">加载中…</div>`;
  let f;
  try { f = await api("/api/capabilities"); } catch(e){ f = { mdc: !!deps.getCap().mdc, mdc_source: "auto", mdc_detected: {}, mdc_reason: "", config_file: "" }; }
  let n = {};
  try { n = await api("/api/system-config"); } catch(e){ n = {}; }
  await deps.ensureLibs();
  const wireFeat = () => {
    const post = async (body) => {
      try {
        const r = await api("/api/features", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify(body) });
        deps.getCap().mdc = !!r.mdc; deps.applyCapabilities();
        toast(r.mdc ? "MDCNG 集成已开启" : "MDCNG 集成已关闭");
        deps.setStats(await api("/api/stats").catch(() => deps.getStats()));
        if (!r.mdc && deps.isMdcPage(deps.currentPage())) location.hash = "#/overview";
        renderSettings();
      } catch(e){ toast("操作失败：" + e.message, true); }
    };
    if ($("featOn")) $("featOn").onclick = () => post({ mdc: true });
    if ($("featOff")) $("featOff").onclick = () => post({ mdc: false });
    if ($("featAuto")) $("featAuto").onclick = () => post({ mdc: null });
    if ($("featRedetect")) $("featRedetect").onclick = () => post({});
    const postWatch = async (enabled) => {
      try {
        await api("/api/system-config", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ catalog_watch: enabled ? "1" : "0" }) });
        toast(enabled ? "实时监控已开启" : "实时监控已关闭");
        renderSettings();
      } catch(e){ toast("操作失败：" + e.message, true); }
    };
    if ($("watchOn")) $("watchOn").onclick = () => postWatch(true);
    if ($("watchOff")) $("watchOff").onclick = () => postWatch(false);
  };
  const wireMdc = () => {
    if (!$("mdcSave")) return;
    $("mdcSave").onclick = async () => {
      try {
        await api("/api/system-config", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({
          mdc_api: $("mdcApi").value.trim(),
          mdc_db: $("mdcDb").value.trim(),
          mdc_config: $("mdcConfig").value.trim(),
          actor_photos: $("mdcPhotos").value.trim(),
        })});
        const r = await api("/api/features", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({}) });
        deps.getCap().mdc = !!r.mdc; deps.applyCapabilities();
        toast("MDCNG 连接已保存");
        renderSettings();
      } catch(e){ toast("保存失败：" + e.message, true); }
    };
  };
  const wireLibCard = () => {
    if (!$("lcSave")) return;
    $("lcSave").onclick = async () => {
      const fields = [["num","lcNum"],["title","lcTitle"],["date","lcDate"]].filter(([k,id]) => $(id) && $(id).checked).map(([k]) => k).join(",");
      try {
        await api("/api/system-config", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ lib_card_fields: fields }) });
        toast("卡片显示设置已保存");
        renderSettings();
      } catch(e){ toast("保存失败：" + e.message, true); }
    };
  };
  const wirePath = () => {
    if (!$("pmSave")) return;
    $("pmSave").onclick = async () => {
      const lines = $("pmText").value.split(/\r?\n/).map(x => x.trim()).filter(Boolean);
      for (const line of lines) {
        if (!line.includes("=") || !line.split("=")[0].trim() || !line.split("=").slice(1).join("=").trim()) {
          toast("路径映射格式错误：" + line + "（应为 容器内路径=实际路径）", true);
          return;
        }
      }
      try {
        await api("/api/system-config", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({
          path_map: lines.join(";"),
          disks: $("pmDisks").value.trim(),
        }) });
        toast("路径映射已保存");
        renderSettings();
      } catch(e){ toast("保存失败：" + e.message, true); }
    };
  };
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">SYSTEM</div><div class="h1">设置</div><div class="sub">功能开关 · 实时监控 · 路径映射 · MDCNG 连接 · 媒体库管理 · 通知设置 · Webhook · 卡片显示</div></div>` +
    featPanelHtml(f) + pathPanelHtml(n) + mdcPanelHtml(n) + libCardPanelHtml(n) + notifyPanelHtml(n) + webhookPanelHtml(n) + deps.libManagerHtml();
  wireFeat(); wirePath(); wireMdc(); wireLibCard(); wireNotify(); wireWebhook(n); deps.wireLibManager();
}
