// @ts-nocheck
import { $, esc, fmtNum, api, toast } from "../../shared/src/index";

const PERM_LABELS: Record<string, string> = {
  "library.view": "查看媒体库与搜索",
  "library.play": "播放与获取流地址",
  "library.manage": "新增/编辑/删除媒体库",
  "library.scan": "触发扫描与重建索引",
  "metadata.edit": "编辑元数据与海报",
  "user.manage": "管理用户与角色",
  "system.settings": "修改系统设置",
  "logs.view": "查看运行日志与审计",
  "emby.access": "允许 Emby 协议访问",
};

let USERS: any[] = [];
let ROLES: any[] = [];
let ME: any = null;
let MODAL_SAVE: any = null;

function fmtTs(sec: any) {
  if (!sec) return "—";
  const d = new Date(Number(sec) * 1000);
  if (isNaN(d.getTime())) return "—";
  return d.toLocaleString("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false });
}

function roleName(id: string) {
  const r = ROLES.find(x => x.id === id);
  return r ? r.name : id;
}

function ensureModal() {
  if ($("uModal")) return;
  const el = document.createElement("div");
  el.className = "pmodal";
  el.id = "uModal";
  el.innerHTML = `<div class="pbox" style="width:min(700px,94vw)">
    <div class="phead">
      <div class="pt" id="uModalTitle"></div>
      <div class="pacts"><button id="uModalClose" title="关闭 (Esc)">✕</button></div>
    </div>
    <div class="umodal-body" id="uModalBody"></div>
    <div class="umodal-foot">
      <button class="btn" id="uModalCancel">取消</button>
      <button class="btn primary" id="uModalSave">保存</button>
    </div>
  </div>`;
  document.body.appendChild(el);
  const close = () => el.classList.remove("show");
  $("uModalClose").onclick = close;
  $("uModalCancel").onclick = close;
  $("uModalSave").onclick = async () => {
    if (!MODAL_SAVE) return;
    const btn = $("uModalSave") as HTMLButtonElement;
    const old = btn.textContent;
    btn.disabled = true; btn.textContent = "保存中…";
    try {
      await MODAL_SAVE();
      close();
    } catch (e: any) {
      toast("保存失败：" + (e.message || e), true);
    } finally {
      btn.disabled = false; btn.textContent = old;
    }
  };
}

function openModal(title: string, html: string, onSave: any) {
  ensureModal();
  $("uModalTitle").textContent = title;
  $("uModalBody").innerHTML = html;
  MODAL_SAVE = onSave;
  const save = $("uModalSave") as HTMLButtonElement;
  save.style.display = onSave ? "" : "none";
  $("uModal").classList.add("show");
}

function closeModal() {
  const m = $("uModal");
  if (m) m.classList.remove("show");
}

function openUserForm(u: any) {
  const edit = !!u;
  const canChooseAdmin = ME && ME.is_owner;
  const curRole = edit ? u.role_id : "user";
  const roleOpts = (ROLES || []).filter(r => r.id !== "owner" && (canChooseAdmin || r.id === "user"))
    .map(r => `<option value="${esc(r.id)}" ${r.id === curRole ? "selected" : ""}>${esc(r.name)}</option>`).join("");
  openModal(edit ? `编辑用户 · ${u.username}` : "新建用户", `
    <div class="uform">
      <label>用户名<input id="ufUsername" value="${edit ? esc(u.username) : ""}" ${edit ? "disabled" : ""} placeholder="登录名，例如 alice"></label>
      <label>显示名称<input id="ufDisplay" value="${edit ? esc(u.display_name || "") : ""}" placeholder="可选"></label>
      <label>${edit ? "重置密码（留空则不改）" : "初始密码"}<input id="ufPass" type="password" autocomplete="new-password" placeholder="${edit ? "留空保持原密码" : "至少 6 位"}"></label>
      <label>角色<select id="ufRole" ${edit && u.is_owner ? "disabled" : ""}>${edit && u.is_owner ? '<option value="owner" selected>系统所有者</option>' : roleOpts}</select></label>
      <label>最大设备数<input id="ufMaxDev" type="number" min="0" value="${edit ? (u.max_devices ?? 2) : 2}"></label>
      <label class="ucheck"><input id="ufEnabled" type="checkbox" ${edit ? (u.enabled ? "checked" : "") : "checked"}> 启用账号</label>
      ${edit && u.is_owner ? '<div class="uhint">系统所有者受保护，不能降级、禁用或删除。</div>' : ""}
      ${edit ? '<div class="uhint">重置密码或禁用账号会让该用户现有会话立即失效。</div>' : ""}
    </div>`, async () => {
    const username = ($("ufUsername") as HTMLInputElement).value.trim();
    const display_name = ($("ufDisplay") as HTMLInputElement).value.trim();
    const password = ($("ufPass") as HTMLInputElement).value;
    const role_id = ($("ufRole") as HTMLSelectElement).value;
    const max_devices = Number(($("ufMaxDev") as HTMLInputElement).value || 0);
    const enabled = ($("ufEnabled") as HTMLInputElement).checked;
    if (!edit && !username) throw new Error("请填写用户名");
    if (!edit && !password) throw new Error("请填写初始密码");
    if (edit) {
      const body: any = { display_name, max_devices, enabled };
      if (!u.is_owner) body.role_id = role_id;
      if (password) body.password = password;
      await api(`/api/admin/users/${encodeURIComponent(u.id)}`, {
        method: "PATCH", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
      });
      toast("用户已更新");
    } else {
      const body: any = { username, display_name, password, role_id, max_devices, enabled };
      await api("/api/admin/users", {
        method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
      });
      toast("用户已创建");
    }
    await renderUsers();
  });
}

async function openLibAcl(u: any) {
  if (u.is_owner || u.role_id === "admin") {
    openModal(`媒体库授权 · ${u.username}`, `<div class="uhint">${u.is_owner ? "系统所有者" : "管理员"}默认拥有全部媒体库访问权，无需单独授权。</div>`, null);
    return;
  }
  let libs: any[] = [];
  try {
    const d = await api(`/api/admin/users/${encodeURIComponent(u.id)}/libraries`);
    libs = d.libraries || [];
  } catch (e: any) {
    toast("加载媒体库授权失败：" + (e.message || e), true);
    return;
  }
  const rows = libs.map(l => `<tr data-pid="${esc(l.library_public_id)}" data-name="${esc(l.name)}">
      <td><b>${esc(l.name)}</b></td>
      <td><input type="checkbox" class="ucv" ${l.can_view ? "checked" : ""}></td>
      <td><input type="checkbox" class="ucp" ${l.can_play ? "checked" : ""}></td>
    </tr>`).join("");
  openModal(`媒体库授权 · ${u.username}`, `
    <div class="uhint" style="margin-bottom:10px">勾选可查看的媒体库；勾选播放会同时允许查看。普通用户没有任何授权时前台为空。</div>
    ${libs.length ? `<div class="tblwrap"><table class="tbl"><thead><tr><th>媒体库</th><th style="width:90px">可查看</th><th style="width:90px">可播放</th></tr></thead><tbody>${rows}</tbody></table></div>` : '<div class="empty" style="padding:24px 0">暂无媒体库</div>'}
  `, async () => {
    const out: any[] = [];
    document.querySelectorAll("#uModalBody tbody tr").forEach(tr => {
      const cv = (tr.querySelector(".ucv") as HTMLInputElement).checked;
      const cp = (tr.querySelector(".ucp") as HTMLInputElement).checked;
      if (cv || cp) out.push({ library_public_id: tr.getAttribute("data-pid"), can_view: cv || cp, can_play: cp });
    });
    await api(`/api/admin/users/${encodeURIComponent(u.id)}/libraries`, {
      method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ libraries: out }),
    });
    toast(`已保存 ${out.length} 个媒体库授权`);
    await renderUsers();
  });
  document.querySelectorAll("#uModalBody .ucp").forEach(cb => {
    cb.addEventListener("change", () => {
      if ((cb as HTMLInputElement).checked) {
        const cv = cb.closest("tr")?.querySelector(".ucv") as HTMLInputElement;
        if (cv) cv.checked = true;
      }
    });
  });
  document.querySelectorAll("#uModalBody .ucv").forEach(cb => {
    cb.addEventListener("change", () => {
      if (!(cb as HTMLInputElement).checked) {
        const cp = cb.closest("tr")?.querySelector(".ucp") as HTMLInputElement;
        if (cp) cp.checked = false;
      }
    });
  });
}

async function resetPw(u: any) {
  const pw = prompt(`为 ${u.username} 设置新密码：`);
  if (!pw) return;
  if (pw.length < 6) { toast("密码至少 6 位", true); return; }
  try {
    await api(`/api/admin/users/${encodeURIComponent(u.id)}/reset-pw`, {
      method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ password: pw }),
    });
    toast("密码已重置，该用户需要重新登录");
    await renderUsers();
  } catch (e: any) {
    toast("重置失败：" + (e.message || e), true);
  }
}

async function deleteUser(u: any) {
  if (!confirm(`确定删除用户 ${u.username}？\n会同时删除其会话、播放进度和收藏记录。`)) return;
  try {
    await api(`/api/admin/users/${encodeURIComponent(u.id)}`, { method: "DELETE" });
    toast("用户已删除");
    await renderUsers();
  } catch (e: any) {
    toast("删除失败：" + (e.message || e), true);
  }
}

function renderRoleCards() {
  const canEdit = !!(ME && ME.is_owner);
  return (ROLES || []).map(r => {
    const perms = new Set(r.permissions || []);
    const locked = r.id === "owner" || !canEdit;
    const checks = (Object.keys(PERM_LABELS)).map(p => {
      const checked = r.id === "owner" || perms.has(p);
      const disabled = r.id === "owner" || !canEdit || (r.id === "admin" && p === "system.settings");
      return `<label class="uperm ${disabled ? "locked" : ""}"><input type="checkbox" data-perm="${esc(p)}" ${checked ? "checked" : ""} ${disabled ? "disabled" : ""}> <span>${esc(PERM_LABELS[p])}</span><code>${esc(p)}</code></label>`;
    }).join("");
    return `<div class="rolecard" data-role="${esc(r.id)}">
      <div class="rolehead">
        <div><b>${esc(r.name)}</b> <span class="vt">${esc(r.id)}</span></div>
        <div class="rolesub">${esc(r.description || "")}</div>
        ${canEdit && r.id !== "owner" ? `<button class="btn sm primary" data-role-save="${esc(r.id)}">保存权限</button>` : `<span class="vt">${r.id === "owner" ? "固定全部权限" : "只读"}</span>`}
      </div>
      <div class="uperms">${checks}</div>
    </div>`;
  }).join("");
}

async function saveRolePerms(roleId: string) {
  const card = document.querySelector(`.rolecard[data-role="${roleId}"]`);
  if (!card) return;
  const perms: string[] = [];
  card.querySelectorAll("input[data-perm]").forEach(cb => {
    if ((cb as HTMLInputElement).checked) perms.push(cb.getAttribute("data-perm") || "");
  });
  try {
    await api(`/api/admin/roles/${encodeURIComponent(roleId)}/permissions`, {
      method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ permissions: perms }),
    });
    toast("角色权限已保存");
    await renderUsers();
  } catch (e: any) {
    toast("保存失败：" + (e.message || e), true);
  }
}

export async function renderUsers() {
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">ACCESS CONTROL</div><div class="h1">用户与权限</div><div class="sub">用户账号 · 角色权限 · 媒体库观影授权 · 审计日志</div></div><div class="loading">加载中…</div>`;
  try {
    ME = await api("/api/me");
  } catch (e: any) {
    c.innerHTML = `<div class="empty">登录状态失效，请重新登录：${esc(e.message || e)}</div>`;
    return;
  }
  if (!ME || !ME.auth || !(ME.permissions || []).includes("user.manage")) {
    c.innerHTML = `<div class="pagehead"><div class="eyebrow">ACCESS CONTROL</div><div class="h1">用户与权限</div></div><div class="empty">当前账号没有用户管理权限</div>`;
    return;
  }
  let users: any[] = [], roles: any[] = [], libs: any[] = [], audit: any[] = [];
  try {
    const [u, r, l, a] = await Promise.all([
      api("/api/admin/users"),
      api("/api/admin/roles"),
      api("/api/admin/libraries"),
      api("/api/admin/audit?limit=80"),
    ]);
    users = u.users || [];
    roles = r.roles || [];
    libs = l.libraries || [];
    audit = a.logs || [];
  } catch (e: any) {
    c.innerHTML = `<div class="empty">加载失败：${esc(e.message || e)}</div>`;
    return;
  }
  USERS = users;
  ROLES = roles;
  const enabled = users.filter(u => u.enabled).length;
  const ownerCount = users.filter(u => u.is_owner).length;
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">ACCESS CONTROL</div><div class="h1">用户与权限</div><div class="sub">用户账号 · 角色权限 · 媒体库观影授权 · 审计日志</div></div>
    <div class="tiles">
      <div class="tile"><div class="tv">${fmtNum(users.length)}</div><div class="tl">用户总数</div></div>
      <div class="tile"><div class="tv">${fmtNum(enabled)}</div><div class="tl">已启用</div></div>
      <div class="tile"><div class="tv">${fmtNum(roles.length)}</div><div class="tl">角色</div></div>
      <div class="tile"><div class="tv">${fmtNum(libs.length)}</div><div class="tl">媒体库</div></div>
    </div>

    <div class="panel">
      <div style="display:flex;align-items:center;gap:8px;margin-bottom:10px">
        <h3 style="margin:0">用户</h3>
        <div style="margin-left:auto"><button class="btn primary" id="uNew">+ 新建用户</button></div>
      </div>
      <div class="tblwrap"><table class="tbl">
        <thead><tr><th>用户名</th><th>显示名</th><th>角色</th><th>状态</th><th>设备上限</th><th>授权库</th><th>最近登录</th><th>操作</th></tr></thead>
        <tbody>${users.map(u => {
          const libsTxt = u.is_owner || u.role_id === "admin" ? "全部" : ((u.libraries || []).length ? (u.libraries || []).map((x: any) => x.name).join("、") : "无");
          const protectedRow = u.is_owner;
          const canManage = ME.is_owner || (u.role_id === "user" && u.id !== ME.id);
          return `<tr>
            <td><b>${esc(u.username)}</b>${u.is_owner ? ' <span class="vt">owner</span>' : ""}</td>
            <td>${esc(u.display_name || "")}</td>
            <td><span class="vt">${esc(u.role_name || roleName(u.role_id))}</span></td>
            <td>${u.enabled ? '<span class="vt mdc-ok">启用</span>' : '<span class="vt mdc-bad">禁用</span>'}</td>
            <td class="mono">${u.max_devices ?? 2}</td>
            <td class="cut" title="${esc(libsTxt)}">${esc(libsTxt)}</td>
            <td>${fmtTs(u.last_login_at)}</td>
            <td><div class="tacts">
              ${canManage ? `<button class="btn sm" data-act="edit" data-id="${esc(u.id)}">编辑</button>` : ""}
              ${canManage && !protectedRow && u.role_id === "user" ? `<button class="btn sm" data-act="libs" data-id="${esc(u.id)}">授权</button>` : ""}
              ${canManage && !protectedRow ? `<button class="btn sm" data-act="reset" data-id="${esc(u.id)}">重置密码</button>` : ""}
              ${canManage && !protectedRow && u.id !== ME.id ? `<button class="btn sm danger" data-act="delete" data-id="${esc(u.id)}">删除</button>` : ""}
              ${!canManage ? '<span class="vt">受保护</span>' : ""}
            </div></td>
          </tr>`;
        }).join("")}</tbody>
      </table></div>
    </div>

    <div class="panel">
      <h3>角色与权限</h3>
      <div class="roles">${renderRoleCards()}</div>
      <div class="uhint" style="margin-top:8px">${ME.is_owner ? "修改角色权限会影响所有使用该角色的用户；owner 权限固定，admin 不能拥有系统设置权限。" : "只有系统所有者可以修改角色权限。"}</div>
    </div>

    <div class="panel">
      <div style="display:flex;align-items:center;gap:8px;margin-bottom:10px">
        <h3 style="margin:0">最近审计</h3>
        <div style="margin-left:auto"><button class="btn sm" id="uAuditRefresh">刷新</button></div>
      </div>
      <div class="tblwrap"><table class="tbl">
        <thead><tr><th>时间</th><th>用户</th><th>动作</th><th>目标</th><th>详情</th><th>IP</th></tr></thead>
        <tbody>${audit.length ? audit.map(a => `<tr>
          <td class="mono">${fmtTs(a.created_at)}</td>
          <td>${esc(a.username || "—")}</td>
          <td><code>${esc(a.action)}</code></td>
          <td>${esc(a.target_type || "")}${a.target_id ? " · " + esc(a.target_id) : ""}</td>
          <td class="cut" title="${esc(a.detail || "")}">${esc(a.detail || "")}</td>
          <td class="mono">${esc(a.ip || "")}</td>
        </tr>`).join("") : '<tr><td colspan="6" style="text-align:center;color:var(--dim);padding:22px">暂无审计记录</td></tr>'}</tbody>
      </table></div>
    </div>`;

  const byId = (id: string) => USERS.find(x => x.id === id);
  $("uNew").onclick = () => openUserForm(null);
  $("uAuditRefresh").onclick = () => renderUsers();
  document.querySelectorAll("[data-act]").forEach(btn => {
    btn.addEventListener("click", () => {
      const id = btn.getAttribute("data-id") || "";
      const u = byId(id);
      if (!u) return;
      const act = btn.getAttribute("data-act");
      if (act === "edit") openUserForm(u);
      else if (act === "libs") openLibAcl(u);
      else if (act === "reset") resetPw(u);
      else if (act === "delete") deleteUser(u);
    });
  });
  document.querySelectorAll("[data-role-save]").forEach(btn => {
    btn.addEventListener("click", () => saveRolePerms(btn.getAttribute("data-role-save") || ""));
  });
}

export function initUserModalEsc() {
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape") closeModal();
  });
}
