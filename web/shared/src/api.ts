export type ApiOptions = RequestInit & { timeout?: number };

// changePasswordPrompt asks for the current password plus a new one (min 8 chars)
// and calls POST /api/me/password. Resolves true on success.
export async function changePasswordPrompt(reason?: string): Promise<boolean> {
  const old = window.prompt((reason || "需要修改密码") + "\n请输入当前密码：");
  if (old == null) return false;
  const n1 = window.prompt("请输入新密码（至少 8 位）：");
  if (!n1) return false;
  const n2 = window.prompt("请再次输入新密码：");
  if (n2 !== n1) {
    window.alert("两次输入的新密码不一致");
    return false;
  }
  const r = await fetch("/api/me/password", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ old, new: n1 }),
  });
  const d = await r.json().catch(() => ({}));
  if (!r.ok || !d.ok) {
    window.alert(d.error || "修改密码失败");
    return false;
  }
  return true;
}

export async function api(url: string, opt?: ApiOptions): Promise<any> {
  let opts: ApiOptions = opt || {};
  let timer: ReturnType<typeof setTimeout> | null = null;
  if (!opts.signal && opts.timeout) {
    const ctl = new AbortController();
    opts = Object.assign({}, opts, { signal: ctl.signal });
    timer = setTimeout(() => ctl.abort(), opts.timeout);
  }
  try {
    const r = await fetch(url, opts);
    const d = await r.json().catch(() => ({}));
    if (r.status === 403 && d && d.must_change_pw && url !== "/api/me/password") {
      if (timer) { clearTimeout(timer); timer = null; }
      if (await changePasswordPrompt("必须先修改密码才能继续使用")) {
        return api(url, opt);
      }
    }
    if (!r.ok) throw new Error(d.message || d.error || ("HTTP " + r.status));
    return d;
  } finally {
    if (timer) clearTimeout(timer);
  }
}
