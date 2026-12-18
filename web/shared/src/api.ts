export type ApiOptions = RequestInit & { timeout?: number };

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
    if (!r.ok) throw new Error(d.message || d.error || ("HTTP " + r.status));
    return d;
  } finally {
    if (timer) clearTimeout(timer);
  }
}
