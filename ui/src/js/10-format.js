/* ---------- value formatting (Mongo Extended JSON -> display) ---------- */
const pad = (n, w = 2) => String(n).padStart(w, '0');
function fmtDate(d) {
  if (isNaN(d)) return 'Invalid date';
  const ms = d.getMilliseconds();
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}` + (ms ? '.' + pad(ms, 3) : '');
}
// Display options: how dates and ObjectIds read (persisted per user).
const DISP = { date: 'both', oid: 'id' };
const TZ = (() => { try { return Intl.DateTimeFormat().resolvedOptions().timeZone; } catch { return ''; } })();
function tzOffset(d) {
  const m = -d.getTimezoneOffset(), a = Math.abs(m);
  return (m >= 0 ? '+' : '-') + pad(Math.floor(a / 60)) + ':' + pad(a % 60);
}
const fmtLocal = d => isNaN(d) ? 'Invalid date' : fmtDate(d) + ' ' + tzOffset(d);
const fmtIso = d => isNaN(d) ? 'Invalid date' : d.toISOString();
const RTF = (() => { try { return new Intl.RelativeTimeFormat('en', { numeric: 'auto' }); } catch { return null; } })();
function fmtRel(d) {
  if (isNaN(d)) return 'Invalid date';
  const sec = (d.getTime() - Date.now()) / 1000, a = Math.abs(sec);
  const [n, u] = a < 45 ? [sec, 'second'] : a < 2700 ? [sec / 60, 'minute'] : a < 79200 ? [sec / 3600, 'hour'] : a < 2592000 ? [sec / 86400, 'day']
    : a < 31536000 ? [sec / 2592000, 'month'] : [sec / 31536000, 'year'];
  return RTF ? RTF.format(Math.round(n), u) : fmtDate(d);
}
const fmtBoth = d => isNaN(d) ? 'Invalid date' : d.toLocaleString(undefined, { year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: '2-digit', second: '2-digit' }) + ' - ' + fmtRel(d);
const fmtMode = d => DISP.date === 'both' ? fmtBoth(d) : DISP.date === 'iso' ? fmtIso(d) : DISP.date === 'rel' ? fmtRel(d) : fmtDate(d);
// The 4-byte timestamp at the start of every ObjectId is its creation time.
const oidDate = hex => new Date(parseInt(hex.slice(0, 8), 16) * 1000);
const ISO_STR = /^\d{4}-\d{2}-\d{2}(?:[T ]\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?:Z|[+-]\d{2}:?\d{2})?)?$/;
/** Cell text under the current display options. */
function disp(c) {
  if (c.k === 'date' && c.d) return fmtMode(c.d);
  if (c.k === 'oid' && DISP.oid === 'date') return fmtMode(c.d);
  return c.t;
}
function clip(s, n = 160) { return s.length > n ? s.slice(0, n) + '…' : s; }
// Returns {k: kind, t: display text, s: sort key, p: plain JS value, title?}
function norm(v) {
  if (v === undefined) return { k: 'miss', t: '', s: null, p: undefined };
  if (v === null) return { k: 'null', t: 'NULL', s: null, p: null };
  if (typeof v === 'boolean') return { k: v ? 'true' : 'false', t: String(v), s: v ? 1 : 0, p: v };
  if (typeof v === 'number') return { k: 'num', t: String(v), s: v, p: v };
  if (typeof v === 'string') {
    const d = ISO_STR.test(v) ? new Date(v.length === 10 ? v + 'T00:00:00Z' : v.replace(' ', 'T')) : null;
    return { k: 'str', t: v, s: v, p: v, d: d && !isNaN(d) ? d : null };
  }
  if (!Array.isArray(v)) {
    const ks = Object.keys(v);
    if (ks.length && ks[0][0] === '$') {
      if ('$oid' in v) return { k: 'oid', t: v.$oid, s: v.$oid, p: v.$oid, d: oidDate(v.$oid) };
      if ('$date' in v) {
        const raw = v.$date, d = new Date(typeof raw === 'object' ? Number(raw.$numberLong) : raw);
        const iso = isNaN(d) ? String(raw) : d.toISOString();
        return { k: 'date', t: fmtDate(d), s: d.getTime(), p: iso, d: isNaN(d) ? null : d };
      }
      for (const n of ['$numberLong', '$numberInt', '$numberDouble', '$numberDecimal'])
        if (n in v) { const x = Number(v[n]); return { k: 'num', t: String(v[n]), s: x, p: n === '$numberDecimal' || !Number.isSafeInteger(x) && n === '$numberLong' ? String(v[n]) : x }; }
      if ('$binary' in v) { const b = v.$binary; const t = b.subType === '04' ? uuid(b.base64) : `Binary(${b.subType}, ${b.base64})`; return { k: 'bin', t, s: t, p: t }; }
      if ('$uuid' in v) return { k: 'bin', t: v.$uuid, s: v.$uuid, p: v.$uuid };
      if ('$regularExpression' in v) { const r = v.$regularExpression, t = `/${r.pattern}/${r.options}`; return { k: 'str', t, s: t, p: t }; }
      if ('$timestamp' in v) { const t = `Timestamp(${v.$timestamp.t}, ${v.$timestamp.i})`; return { k: 'date', t, s: v.$timestamp.t, p: t }; }
      if ('$minKey' in v || '$maxKey' in v) { const t = '$minKey' in v ? 'MinKey' : 'MaxKey'; return { k: 'json', t, s: t, p: t }; }
    }
  }
  const p = plain(v), t = JSON.stringify(p);
  return { k: 'json', t: clip(t), s: t, p, title: clip(t, 2000) };
}
function plain(v) {
  if (v === null || typeof v !== 'object') return v;
  if (Array.isArray(v)) return v.map(x => norm(x).p);
  const n = Object.keys(v)[0];
  if (n && n[0] === '$') { const r = norm(v); if (r.k !== 'json') return r.p; }
  const o = {}; for (const k in v) o[k] = norm(v[k]).p; return o;
}
function uuid(b64) {
  try { const h = [...atob(b64)].map(c => c.charCodeAt(0).toString(16).padStart(2, '0')).join('');
    return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`; } catch { return b64; }
}
function hl(obj) {
  const esc = s => s.replace(/[&<>]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;' }[c]));
  return esc(JSON.stringify(obj, null, 2) ?? 'undefined').replace(
    /("(?:\\.|[^"\\])*")(\s*:)?|\b(true|false)\b|\bnull\b|-?\b\d+(?:\.\d+)?(?:[eE][+-]?\d+)?\b/g,
    (m, str, colon, bool) => str ? (colon ? `<span class="j-k">${str}</span>${colon}` : `<span class="j-s">${str}</span>`)
      : bool ? `<span class="j-b">${m}</span>` : m === 'null' ? `<span class="j-z">${m}</span>` : `<span class="j-n">${m}</span>`);
}

