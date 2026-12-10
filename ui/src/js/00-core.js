const $ = id => document.getElementById(id);
const bridge = window.dbxPlugin;
let connectionId = null;
const call = (m, p = {}) => bridge.invoke(m, { connectionId, ...p });
const msg = e => (e && (e.message || (e.error && e.error.message))) || String(e);
// UI state lives in the backend (ui/preferences-*), per connection: the frame's localStorage is lost on reopen.
// Reads come from memory (filled by store.load()); writes go to the backend a moment later.
const PREF = {}, dirtyPrefs = new Set();
let prefTimer = null;
const store = {
  get(k, d) { const v = PREF[k]; if (v === undefined) return d; try { return JSON.parse(v); } catch { return d; } },
  set(k, v) {
    const s = JSON.stringify(v); if (PREF[k] === s) return;
    PREF[k] = s; dirtyPrefs.add(k); clearTimeout(prefTimer); prefTimer = setTimeout(store.flush, 400);
  },
  flush() {
    clearTimeout(prefTimer); if (!connectionId) return;
    const ks = [...dirtyPrefs]; dirtyPrefs.clear();
    ks.forEach(k => call('ui/preferences-set', { key: k, value: PREF[k] }).catch(() => dirtyPrefs.add(k)));
  },
  async load() { const r = await call('ui/preferences-get'); Object.assign(PREF, (r && r.values) || {}); },
};
addEventListener('pagehide', () => store.flush());
document.addEventListener('visibilitychange', () => { if (document.hidden) store.flush(); });
const el = (tag, cls, text) => { const e = document.createElement(tag); if (cls) e.className = cls; if (text != null) e.textContent = text; return e; };
const S = { cols: [], rows: [], view: [], sort: null, filter: '', tab: 'table', plan: null, sel: -1, running: false, allColls: [] };

