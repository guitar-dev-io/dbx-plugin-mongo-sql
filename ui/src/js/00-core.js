const $ = id => document.getElementById(id);
const bridge = window.dbxPlugin;
let connectionId = null;
const call = (m, p = {}) => bridge.invoke(m, { connectionId, ...p });
const msg = e => (e && (e.message || (e.error && e.error.message))) || String(e);
const store = {
  get(k, d) { try { const v = localStorage.getItem('mongosql:' + k); return v == null ? d : JSON.parse(v); } catch { return d; } },
  set(k, v) { try { localStorage.setItem('mongosql:' + k, JSON.stringify(v)); } catch {} },
};
const el = (tag, cls, text) => { const e = document.createElement(tag); if (cls) e.className = cls; if (text != null) e.textContent = text; return e; };
const S = { cols: [], rows: [], view: [], sort: null, filter: '', tab: 'table', plan: null, sel: -1, running: false, allColls: [] };

