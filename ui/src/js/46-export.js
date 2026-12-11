/* ---------- export: CSV / TSV / JSON / JSON Lines / Markdown / SQL INSERT ---------- */
// Columns are chosen by path (nested fields as "a.b"), can be renamed and reordered, and the rows can be
// re-fetched from the database beyond the grid's row cap. Option sets can be saved as presets.
const EXPORT_DEFAULTS = {
  format: 'csv', scope: 'view', date: 'iso', oid: 'string', pretty: true, header: true, delim: ',', quoteAll: false,
  bom: true, nulls: 'empty', sqlTable: '', sqlBatch: 100, sqlQuote: 'none', maxRows: 100000,
  source: 'result', colls: [], zip: false, eol: 'auto',
};
const EX_FORMATS = [['csv', 'CSV'], ['tsv', 'TSV'], ['json', 'JSON (array)'], ['ndjson', 'JSON Lines'], ['md', 'Markdown table'], ['sql', 'SQL INSERT']];
const EX_EXT = { json: 'json', ndjson: 'jsonl', csv: 'csv', tsv: 'tsv', md: 'md', sql: 'sql' };
const EX_MIME = { json: 'application/json', ndjson: 'application/x-ndjson', csv: 'text/csv', tsv: 'text/tab-separated-values', md: 'text/markdown', sql: 'application/sql' };

// Reads "a.b" from a row; a literal key containing dots wins over a path.
function getPath(o, path) {
  if (o === null || typeof o !== 'object') return undefined;
  if (path in o) return o[path];
  for (let i = path.indexOf('.'); i >= 0; i = path.indexOf('.', i + 1)) {
    const head = path.slice(0, i);
    if (head in o) { const r = getPath(o[head], path.slice(i + 1)); if (r !== undefined) return r; }
  }
  return undefined;
}
const stamp2 = d => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
const stampUtc = d => `${d.getUTCFullYear()}-${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())} ${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())}:${pad(d.getUTCSeconds())}`;
// Extended JSON value -> plain value under the export options.
function exVal(v, o) {
  if (v === null || v === undefined) return null;
  if (Array.isArray(v)) return v.map(x => exVal(x, o));
  if (typeof v !== 'object') return v;
  const ks = Object.keys(v);
  if (ks.length && ks[0][0] === '$') {
    const c = norm(v);
    if (c.k === 'oid') return o.oid === 'ext' ? { $oid: c.t } : c.t;
    if (c.k === 'date' && c.d) {
      switch (o.date) {
        case 'ext': return { $date: c.d.toISOString() };
        case 'epoch': return c.d.getTime();
        case 'local': return stamp2(c.d);
        case 'utc': return stampUtc(c.d);
        default: return c.d.toISOString();
      }
    }
    if (c.k === 'num') return typeof c.p === 'number' ? c.p : c.t;
    if (c.k !== 'json') return c.t;
  }
  const out = {}; ks.forEach(k => { out[k] = exVal(v[k], o); }); return out;
}
// The chosen columns, in order, with unique output names.
function exportCols(o) {
  const used = new Map();
  return o.cols.filter(c => c.on).map(c => {
    let n = (c.name || c.path).trim() || c.path; const k = used.get(n) || 0; used.set(n, k + 1);
    if (k) n = `${n}_${k + 1}`;
    return { path: c.path, name: n };
  });
}
const sqlQuoteId = (s, q) => q === 'backtick' ? '`' + s.replace(/`/g, '``') + '`' : q === 'double' ? '"' + s.replace(/"/g, '""') + '"' : q === 'bracket' ? '[' + s.replace(/]/g, ']]') + ']' : s;
function sqlLit(v) {
  if (v === null || v === undefined) return 'NULL';
  if (typeof v === 'number') return isFinite(v) ? String(v) : 'NULL';
  if (typeof v === 'boolean') return v ? 'TRUE' : 'FALSE';
  const s = typeof v === 'object' ? JSON.stringify(v) : String(v);
  return "'" + s.replace(/'/g, "''") + "'";
}
function exportText(o, rows) {
  const NL = o.eol === 'lf' ? '\n' : o.eol === 'crlf' ? '\r\n' : (o.format === 'csv' || o.format === 'tsv') ? '\r\n' : '\n';
  const cols = exportCols(o), data = rows.map(r => cols.map(c => exVal(getPath(r, c.path), o)));
  const rec = row => { const x = {}; cols.forEach((c, i) => { x[c.name] = row[i]; }); return x; };
  switch (o.format) {
    case 'json': return JSON.stringify(data.map(rec), null, o.pretty ? 2 : 0);
    case 'ndjson': return data.map(r => JSON.stringify(rec(r))).join(NL);
    case 'md': {
      const esc = v => (v === null || v === undefined ? '' : typeof v === 'object' ? JSON.stringify(v) : String(v)).replace(/\|/g, '\\|').replace(/\r?\n/g, ' ');
      return [`| ${cols.map(c => esc(c.name)).join(' | ')} |`, `| ${cols.map(() => '---').join(' | ')} |`, ...data.map(r => `| ${r.map(esc).join(' | ')} |`)].join(NL);
    }
    case 'sql': {
      const t = sqlQuoteId(o.sqlTable || S.plan.collection, o.sqlQuote), head = `INSERT INTO ${t} (${cols.map(c => sqlQuoteId(c.name, o.sqlQuote)).join(', ')}) VALUES`;
      const n = Math.max(1, +o.sqlBatch || 1), out = [];
      for (let i = 0; i < data.length; i += n) out.push(head + '\n' + data.slice(i, i + n).map(r => '  (' + r.map(sqlLit).join(', ') + ')').join(',\n') + ';');
      return out.join(NL);
    }
  }
  const delim = o.format === 'tsv' ? '\t' : o.delim;
  const cell = v => {
    const s = v === null || v === undefined ? (o.nulls === 'null' ? 'NULL' : '') : typeof v === 'object' ? JSON.stringify(v) : String(v);
    if (o.format === 'tsv') return s.replace(/[\t\r\n]+/g, ' ');
    return o.quoteAll || s.includes(delim) || /["\r\n]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s;
  };
  const lines = data.map(r => r.map(cell).join(delim));
  if (o.header) lines.unshift(cols.map(c => cell(c.name)).join(delim));
  return lines.join(NL);
}
// Minimal ZIP writer (STORE, no compression): enough for a handful of text exports, no library needed.
const CRC_T = (() => { const t = new Uint32Array(256); for (let n = 0; n < 256; n++) { let c = n; for (let k = 0; k < 8; k++) c = c & 1 ? 0xEDB88320 ^ (c >>> 1) : c >>> 1; t[n] = c >>> 0; } return t; })();
const crc32 = b => { let c = 0xFFFFFFFF; for (let i = 0; i < b.length; i++) c = CRC_T[(c ^ b[i]) & 255] ^ (c >>> 8); return (c ^ 0xFFFFFFFF) >>> 0; };
function makeZip(files) {
  const enc = new TextEncoder(), parts = [], central = [], d = new Date();
  const time = (d.getHours() << 11) | (d.getMinutes() << 5) | (d.getSeconds() >> 1), date = ((d.getFullYear() - 1980) << 9) | ((d.getMonth() + 1) << 5) | d.getDate();
  let off = 0, csize = 0;
  files.forEach(f => {
    const name = enc.encode(f.name), crc = crc32(f.data), size = f.data.length;
    const lh = new DataView(new ArrayBuffer(30));
    lh.setUint32(0, 0x04034b50, true); lh.setUint16(4, 20, true); lh.setUint16(6, 0x0800, true); lh.setUint16(10, time, true); lh.setUint16(12, date, true);
    lh.setUint32(14, crc, true); lh.setUint32(18, size, true); lh.setUint32(22, size, true); lh.setUint16(26, name.length, true);
    parts.push(lh.buffer, name, f.data);
    const ch = new DataView(new ArrayBuffer(46));
    ch.setUint32(0, 0x02014b50, true); ch.setUint16(4, 20, true); ch.setUint16(6, 20, true); ch.setUint16(8, 0x0800, true); ch.setUint16(12, time, true); ch.setUint16(14, date, true);
    ch.setUint32(16, crc, true); ch.setUint32(20, size, true); ch.setUint32(24, size, true); ch.setUint16(28, name.length, true); ch.setUint32(42, off, true);
    central.push(ch.buffer, name); csize += 46 + name.length; off += 30 + name.length + size;
  });
  const end = new DataView(new ArrayBuffer(22));
  end.setUint32(0, 0x06054b50, true); end.setUint16(8, files.length, true); end.setUint16(10, files.length, true); end.setUint32(12, csize, true); end.setUint32(16, off, true);
  return new Blob([...parts, ...central, end.buffer], { type: 'application/zip' });
}
const fmtBytes = n => n < 1024 ? n + ' B' : n < 1048576 ? (n / 1024).toFixed(1) + ' KB' : (n / 1048576).toFixed(1) + ' MB';
const safeName = n => String(n).replace(/[\\/:*?"<>|\s]+/g, '_') || 'export';
// Sub-fields of a field, read from the loaded rows (objects only; ids, dates and numbers are leaves).
const childCache = new Map();
function childPaths(path) {
  if (childCache.has(path)) return childCache.get(path);
  const seen = new Set();
  S.rows.slice(0, 300).forEach(r => {
    const v = getPath(r.row, path);
    if (v && typeof v === 'object' && !Array.isArray(v)) { const ks = Object.keys(v); if (ks.length && ks[0][0] !== '$') ks.forEach(k => seen.add(k)); }
  });
  const out = [...seen].slice(0, 60).map(k => path + '.' + k);
  childCache.set(path, out); return out;
}

function openExport() {
  if (!S.plan || !S.cols.length || document.getElementById('exdlg')) return;
  childCache.clear();
  const saved = store.get('export', {});
  const o = { ...EXPORT_DEFAULTS, ...saved, cols: null };
  if (!['view', 'all', 'full'].includes(o.scope)) o.scope = 'view';
  const canFull = !!S.lastSql && (S.plan.kind === 'find' || S.plan.kind === 'aggregate');
  if (o.scope === 'full' && !canFull) o.scope = 'view';
  if (!['result', 'colls'].includes(o.source)) o.source = 'result';
  o.colls = (Array.isArray(o.colls) ? o.colls : []).filter(c => S.allColls.includes(c));
  // entries: [{ path, name, on, parent }] in output order; children show only while their parent is open
  const open = new Set(), entries = [];
  const fromSaved = Array.isArray(saved.cols) ? saved.cols : null;
  const addKids = (e, kids) => { let at = entries.indexOf(e) + 1; kids.forEach(k => { if (!entries.some(x => x.path === k)) entries.splice(at++, 0, { path: k, name: k, on: false, parent: e.path }); }); };
  if (fromSaved) {
    fromSaved.forEach(c => {
      if (!S.cols.some(k => c.path === k || c.path.startsWith(k + '.'))) return;
      const parentPath = c.path.includes('.') ? c.path.slice(0, c.path.lastIndexOf('.')) : '';
      if (parentPath) open.add(parentPath);
      entries.push({ path: c.path, name: c.name || c.path, on: c.on !== false, parent: parentPath });
    });
    S.cols.forEach(f => { if (!entries.some(e => e.path === f)) entries.push({ path: f, name: f, on: false, parent: '' }); });
  } else S.cols.forEach(f => entries.push({ path: f, name: f, on: true, parent: '' }));
  if (!entries.some(e => e.on)) entries.forEach(e => { if (!e.parent) e.on = true; });
  const visible = () => entries.filter(e => { let p = e.parent; while (p) { if (!open.has(p)) return false; const pe = entries.find(x => x.path === p); p = pe ? pe.parent : ''; } return true; });

  const back = el('div', 'modal'), box = el('div', 'mbox xbox'), head = el('div', 'mhead');
  back.id = 'exdlg';
  const closeX = el('button', 'ghost icon', '✕'); head.append(el('b', null, 'Export'), el('span', 'mut', `${$('db').value} · ${S.plan.collection}`), el('span', 'sp'), closeX);
  const cfg = el('div', 'xcfg'), srcPane = el('div', 'xpane'), tgtPane = el('div', 'xpane');
  srcPane.append(el('h3', null, 'Source configuration')); tgtPane.append(el('h3', null, 'Target configuration'));
  const srcBody = el('div', 'xsrcbody'), right = el('div', 'xopts');
  srcPane.append(srcBody); tgtPane.append(right); cfg.append(srcPane, el('div', 'xarrow', '➜'), tgtPane);

  /* ---- source: switch, then either the query result's columns or a list of collections ---- */
  const sw = el('div', 'seg xsw'), bRes = el('button', null, 'Current result'), bCol = el('button', null, 'Collections');
  sw.append(bRes, bCol);
  const resPane = el('div', 'xrespane'), colPane = el('div', 'xcolpane');
  srcBody.append(sw, resPane, colPane);

  // result: rows scope + columns
  const sopts = el('div', 'xsopts');
  const fh = el('div', 'xfh'), all = el('button', 'ghost', 'All'), none = el('button', 'ghost', 'None'), expand = el('button', 'ghost', 'Expand'), fcount = el('span', 'mut');
  expand.title = 'Show the sub-fields of every object field';
  fh.append(el('b', null, 'Columns'), fcount, el('span', 'sp'), expand, all, none);
  const flist = el('div', 'xflist');
  resPane.append(sopts, fh, flist);
  function drawFields() {
    flist.textContent = '';
    const vis = visible();
    vis.forEach((e, vi) => {
      const row = el('div', 'xf'), depth = e.path.split('.').length - 1;
      row.style.paddingLeft = 4 + depth * 14 + 'px'; row.draggable = true; row.dataset.path = e.path;
      const cb = el('input'); cb.type = 'checkbox'; cb.checked = e.on; cb.onchange = () => { e.on = cb.checked; refresh(); updateCount(); };
      const kids = childPaths(e.path), tw = el('button', 'ghost icon xtw', kids.length ? (open.has(e.path) ? '▾' : '▸') : ''); tw.disabled = !kids.length; tw.tabIndex = -1;
      tw.onclick = () => { if (open.has(e.path)) open.delete(e.path); else { open.add(e.path); addKids(e, kids); } drawFields(); };
      const label = el('span', 'xname', e.path.slice(e.parent ? e.parent.length + 1 : 0)); label.title = e.path;
      const alias = el('input', 'xalias'); alias.value = e.name === e.path ? '' : e.name; alias.placeholder = e.path; alias.title = 'Column name in the export'; alias.spellcheck = false;
      alias.oninput = () => { e.name = alias.value.trim() || e.path; refresh(); };
      const up = el('button', 'ghost icon', '↑'), dn = el('button', 'ghost icon', '↓'); up.title = 'Move up'; dn.title = 'Move down';
      up.disabled = vi === 0; dn.disabled = vi === vis.length - 1;
      const swap = d => { const o2 = vis[vi + d]; if (!o2) return; const a = entries.indexOf(e), b = entries.indexOf(o2); [entries[a], entries[b]] = [entries[b], entries[a]]; drawFields(); refresh(); };
      up.onclick = () => swap(-1); dn.onclick = () => swap(1);
      row.append(cb, tw, label, alias, up, dn); flist.append(row);
      row.addEventListener('dragstart', ev => { ev.dataTransfer.setData('text/plain', e.path); ev.dataTransfer.effectAllowed = 'move'; row.classList.add('drag'); });
      row.addEventListener('dragend', () => row.classList.remove('drag'));
      row.addEventListener('dragover', ev => { ev.preventDefault(); row.classList.add('over'); });
      row.addEventListener('dragleave', () => row.classList.remove('over'));
      row.addEventListener('drop', ev => {
        ev.preventDefault(); row.classList.remove('over');
        const from = entries.find(x => x.path === ev.dataTransfer.getData('text/plain')); if (!from || from === e) return;
        entries.splice(entries.indexOf(from), 1); entries.splice(entries.indexOf(e), 0, from); drawFields(); refresh();
      });
    });
    updateCount();
  }
  const updateCount = () => { fcount.textContent = `${entries.filter(e => e.on).length} selected`; };
  all.onclick = () => { visible().forEach(e => { e.on = true; }); drawFields(); refresh(); };
  none.onclick = () => { entries.forEach(e => { e.on = false; }); drawFields(); refresh(); };
  expand.onclick = () => { [...entries].forEach(e => { const kids = childPaths(e.path); if (!kids.length || open.has(e.path)) return; open.add(e.path); addKids(e, kids); }); drawFields(); };

  // collections
  const ch = el('div', 'xfh'), cAll = el('button', 'ghost', 'All'), cNone = el('button', 'ghost', 'None'), ccount = el('span', 'mut');
  const cfilter = el('input', 'xcfilter'); cfilter.placeholder = 'Filter collections'; cfilter.spellcheck = false;
  ch.append(el('b', null, 'Tables / collections'), ccount, el('span', 'sp'), cAll, cNone);
  const clist = el('div', 'xflist'), cnote = el('div', 'xnote', 'Every field of each collection is exported (SELECT * … up to Max rows). One file per collection.');
  colPane.append(ch, cfilter, clist, cnote);
  const drawColls = () => {
    clist.textContent = ''; const f = cfilter.value.trim().toLowerCase();
    S.allColls.filter(n => n.toLowerCase().includes(f)).forEach(n => {
      const lab = el('label', 'xf xc1'), cb = el('input'); cb.type = 'checkbox'; cb.checked = o.colls.includes(n);
      cb.onchange = () => { o.colls = cb.checked ? [...o.colls, n] : o.colls.filter(x => x !== n); ccount.textContent = `${o.colls.length} selected`; refresh(); };
      lab.append(cb, el('span', 'xname', n)); clist.append(lab);
    });
    ccount.textContent = `${o.colls.length} selected`;
  };
  cfilter.oninput = drawColls;
  cAll.onclick = () => { const f = cfilter.value.trim().toLowerCase(); o.colls = [...new Set([...o.colls, ...S.allColls.filter(n => n.toLowerCase().includes(f))])]; drawColls(); refresh(); };
  cNone.onclick = () => { o.colls = []; drawColls(); refresh(); };

  /* ---- target options ---- */
  const ctl = {}, rows = {};
  const line = (label, node, key, parent = right) => { const l = el('label', 'xl', label); parent.append(l, node); rows[key || label] = [l, node]; return node; };
  const select = (key, opts) => { const s = el('select'); opts.forEach(([v, t]) => { const x = el('option', null, t); x.value = v; s.append(x); }); s.value = String(o[key]); s.onchange = () => { o[key] = s.value; refresh(); }; ctl[key] = s; return s; };
  const num = (key, min, max) => { const i = el('input'); i.type = 'number'; i.min = min; i.max = max; i.value = o[key]; i.oninput = () => { o[key] = +i.value; refresh(); }; ctl[key] = i; return i; };
  const text = key => { const i = el('input'); i.value = o[key]; i.spellcheck = false; i.oninput = () => { o[key] = i.value.trim(); refresh(); }; ctl[key] = i; return i; };
  const check = (key, label) => { const w = el('label', 'xc'), c = el('input'); c.type = 'checkbox'; c.checked = !!o[key]; c.onchange = () => { o[key] = c.checked; refresh(); }; w.append(c, label); ctl[key] = c; return w; };

  // source-side options (rows scope / max rows) live in the source pane
  line('Rows', select('scope', [['view', `Shown rows (${nf(S.view.length)})`], ['all', `All loaded rows (${nf(S.rows.filter(r => !r.deleted).length)})`], ['full', 'Re-run query, up to max rows']]), 'scope', sopts);
  line('Max rows', num('maxRows', 1, ExportMaxClient), 'maxRows', sopts);

  const presets = () => store.get('exportPresets', []);
  const presetSel = el('select'), presetSave = el('button', 'ghost', 'Save'), presetDel = el('button', 'ghost icon', '✕'), presetBox = el('div', 'xpreset');
  presetDel.title = 'Delete this preset'; presetBox.append(presetSel, presetSave, presetDel);
  const drawPresets = sel => { presetSel.textContent = ''; const none = el('option', null, 'Preset…'); none.value = ''; presetSel.append(none); presets().forEach(p => { const x = el('option', null, p.name); x.value = p.name; presetSel.append(x); }); presetSel.value = sel || ''; presetDel.disabled = !presetSel.value; };
  line('Preset', presetBox, 'preset');
  line('Storage type', select('format', EX_FORMATS), 'format');
  line('Delimiter', select('delim', [[',', 'Comma ,'], [';', 'Semicolon ;'], ['|', 'Pipe |']]), 'delim');
  line('Record delimiter', select('eol', [['auto', 'Default for the format'], ['crlf', 'CRLF (Windows)'], ['lf', 'LF (Unix)']]), 'eol');
  line('Dates', select('date', [['iso', 'ISO 8601 (UTC)'], ['local', 'Local  YYYY-MM-DD HH:mm:ss'], ['utc', 'UTC  YYYY-MM-DD HH:mm:ss'], ['epoch', 'Unix ms'], ['ext', 'Extended JSON {$date}']]), 'date');
  line('ObjectId', select('oid', [['string', 'Plain string'], ['ext', 'Extended JSON {$oid}']]), 'oid');
  line('Null values', select('nulls', [['empty', 'Empty'], ['null', 'NULL']]), 'nulls');
  line('SQL table', text('sqlTable'), 'sqlTable'); ctl.sqlTable.placeholder = S.plan.collection;
  line('Quote names', select('sqlQuote', [['none', 'None'], ['backtick', '`backticks` (MySQL)'], ['double', '"double" (PostgreSQL)'], ['bracket', '[brackets] (SQL Server)']]), 'sqlQuote');
  line('Rows / INSERT', num('sqlBatch', 1, 1000), 'sqlBatch');
  const checks = el('div', 'xchecks');
  checks.append(check('zip', 'Export to ZIP file'), check('pretty', 'Pretty-print JSON'), check('header', 'Has header row'), check('quoteAll', 'Quoted (every CSV value)'), check('bom', 'Write BOM (UTF-8, Excel reads Thai correctly)'));
  right.append(el('span'), checks);

  /* ---- bottom: preview | output files + messages ---- */
  const low = el('div', 'xlow'), pv = el('div', 'xpv'), prev = el('textarea', 'xprev'); prev.readOnly = true; prev.wrap = 'off';
  pv.append(el('div', 'xph', 'Preview (first rows)'), prev);
  const outp = el('div', 'xout'), outHead = el('div', 'xph', 'Output files'), outTable = el('div', 'xfiles'), logHead = el('div', 'xph', 'Messages'), logBox = el('div', 'xlog');
  outp.append(outHead, outTable, logHead, logBox); low.append(pv, outp);
  const name = el('input'); name.spellcheck = false; name.title = 'File name';
  const foot = el('div', 'dfoot'), msgEl = el('span', 'msg ok'), copyBtn = el('button', 'ghost', 'Copy'), dl = el('button', 'acc', 'Export');
  foot.append(name, msgEl, copyBtn, dl);
  box.append(head, cfg, low, foot); back.append(box); document.body.append(back);

  const fileStamp = () => { const d = new Date(); return `${d.getFullYear()}${pad(d.getMonth() + 1)}${pad(d.getDate())}-${pad(d.getHours())}${pad(d.getMinutes())}${pad(d.getSeconds())}`; };
  const hms = () => { const d = new Date(); return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`; };
  const log = (t, bad) => { const r = el('div', bad ? 'bad' : null); r.append(el('span', 'mut', hms() + '  '), t); logBox.append(r); logBox.scrollTop = logBox.scrollHeight; };
  let customName = false; name.oninput = () => { customName = true; };
  const current = () => ({ ...o, cols: entries.map(e => ({ path: e.path, name: e.name, on: e.on })) });
  const sourceRows = () => o.scope === 'all' ? S.rows.filter(r => !r.deleted).map(r => r.row) : S.view.map(r => r.row);
  const multi = () => o.source === 'colls';
  const asZip = () => o.zip || false;

  function refresh() {
    const csv = o.format === 'csv' || o.format === 'tsv', sql = o.format === 'sql', res = !multi();
    resPane.hidden = !res; colPane.hidden = res; bRes.classList.toggle('on', res); bCol.classList.toggle('on', !res);
    const show = (k, on) => rows[k].forEach(n => { n.hidden = !on; });
    show('delim', o.format === 'csv'); show('nulls', csv); show('sqlTable', sql && res); show('sqlQuote', sql); show('sqlBatch', sql); show('maxRows', multi() || o.scope === 'full');
    ctl.pretty.parentNode.hidden = o.format !== 'json'; ctl.header.parentNode.hidden = !(csv || o.format === 'md'); ctl.quoteAll.parentNode.hidden = o.format !== 'csv'; ctl.bom.parentNode.hidden = !(csv || o.format === 'md' || sql);
    [...ctl.scope.options].forEach(x => { if (x.value === 'full') x.disabled = !canFull; });
    const ncols = exportCols(current()).length, ready = multi() ? o.colls.length > 0 : ncols > 0;
    dl.disabled = !ready; copyBtn.disabled = !ready || multi();
    const base = multi() ? `export-${fileStamp()}` : `${S.plan.collection}-${fileStamp()}`;
    const single = !multi() || asZip(), ext = asZip() ? 'zip' : EX_EXT[o.format];
    name.disabled = !single; name.placeholder = single ? '' : 'one file per collection';
    if (single) { if (!customName) name.value = `${base}.${ext}`; else name.value = name.value.replace(/\.\w+$/, '.' + ext); } else name.value = '';
    try {
      prev.value = multi() ? (o.colls.length ? o.colls.map(c => `${c}.${EX_EXT[o.format]}`).join('\n') : 'Select at least one collection') : (ncols ? exportText(current(), sourceRows().slice(0, 5)) : 'Select at least one column');
      msgEl.className = 'msg ok'; msgEl.textContent = multi() || o.scope === 'full' ? 'Rows are fetched when you export' : '';
    } catch (e) { prev.value = ''; msgEl.className = 'msg'; msgEl.textContent = msg(e); }
    store.set('export', current());
  }
  bRes.onclick = () => { o.source = 'result'; refresh(); }; bCol.onclick = () => { o.source = 'colls'; drawColls(); refresh(); };

  const applyPreset = p => {
    Object.assign(o, EXPORT_DEFAULTS, p.opts, { colls: o.colls }); if (o.scope === 'full' && !canFull) o.scope = 'view';
    Object.entries(ctl).forEach(([k, c]) => { if (c.type === 'checkbox') c.checked = !!o[k]; else c.value = o[k]; });
    entries.length = 0; open.clear();
    p.cols.forEach(c => { const parent = c.path.includes('.') ? c.path.slice(0, c.path.lastIndexOf('.')) : ''; if (parent) open.add(parent); entries.push({ path: c.path, name: c.name || c.path, on: true, parent }); });
    S.cols.forEach(f => { if (!entries.some(e => e.path === f)) entries.push({ path: f, name: f, on: false, parent: '' }); });
    drawFields(); refresh();
  };
  presetSel.onchange = () => { const p = presets().find(x => x.name === presetSel.value); presetDel.disabled = !p; if (p) applyPreset(p); };
  presetSave.onclick = async () => {
    const nm = await askName(presetSel.value || '', 'Save export preset'); if (!nm) return;
    const cur = current(), p = { name: nm, opts: { ...cur, cols: undefined, colls: undefined }, cols: cur.cols.filter(c => c.on) };
    store.set('exportPresets', [p, ...presets().filter(x => x.name !== nm)]); drawPresets(nm); toast(`Saved preset “${nm}”`);
  };
  presetDel.onclick = () => { store.set('exportPresets', presets().filter(x => x.name !== presetSel.value)); drawPresets(''); };

  const close = () => { urls.forEach(u => URL.revokeObjectURL(u)); back.remove(); };
  closeX.onclick = close;

  // produced files: [{ name, blob }] shown in the Output files table with download links
  const urls = [];
  const showFiles = files => {
    urls.splice(0).forEach(u => URL.revokeObjectURL(u)); outTable.textContent = '';
    const t = el('table'), hr = t.createTHead().insertRow(); ['Name', 'Size', 'Download'].forEach(h => hr.append(el('th', null, h)));
    const b = t.createTBody();
    files.forEach(f => {
      const r = b.insertRow(), url = URL.createObjectURL(f.blob); urls.push(url);
      const a = el('a', 'lnk', 'download'); a.href = url; a.download = f.name; a.rel = 'noopener';
      r.insertCell().textContent = f.name; r.insertCell().textContent = fmtBytes(f.blob.size); r.insertCell().append(a);
    });
    outTable.append(t);
  };
  const enc = new TextEncoder();
  const fileBytes = (o2, text) => enc.encode((o2.bom && ['csv', 'tsv', 'md', 'sql'].includes(o2.format) ? '\ufeff' : '') + text);
  const maxRowsOpt = () => Math.max(1, Math.min(ExportMaxClient, +o.maxRows || ExportMaxClient));

  async function exportNow() {
    dl.disabled = copyBtn.disabled = true; msgEl.className = 'msg ok'; msgEl.textContent = 'Exporting…';
    const t0 = performance.now(), cur = current(), files = [];
    try {
      if (multi()) {
        for (const c of o.colls) {
          log(`Reading ${c}…`);
          const r = await call('sql/execute', { sql: `SELECT * FROM ${qid(c)}`, database: $('db').value, maxRows: maxRowsOpt() });
          const cols = (r.columns || []).map(p => ({ path: p, name: p, on: true }));
          const text = exportText({ ...cur, cols, sqlTable: c }, r.rows);
          files.push({ name: `${safeName(c)}.${EX_EXT[o.format]}`, data: fileBytes(cur, text), mime: EX_MIME[o.format] });
          log(`${c}: ${nf(r.rows.length)} rows${r.truncated ? ` (stopped at the ${nf(maxRowsOpt())} row limit)` : ''}`);
        }
      } else {
        let data = sourceRows();
        if (o.scope === 'full') {
          log('Re-running the query…');
          const r = await call('sql/execute', { sql: S.lastSql, database: S.lastDb, maxRows: maxRowsOpt() });
          data = r.rows; log(`Fetched ${nf(data.length)} rows${r.truncated ? ` (stopped at the ${nf(maxRowsOpt())} row limit)` : ''}`);
        }
        const nm = (name.value.trim() || `export.${EX_EXT[o.format]}`).replace(/\.zip$/i, asZip() ? '' : '.zip');
        files.push({ name: asZip() ? nm.replace(/\.\w+$/, '') + '.' + EX_EXT[o.format] : nm, data: fileBytes(cur, exportText(cur, data)), mime: EX_MIME[o.format], rows: data.length });
        log(`Prepared ${files[0].name} (${nf(data.length)} rows)`);
      }
      let out;
      if (asZip()) {
        const zname = (name.value.trim() || `export-${fileStamp()}.zip`).replace(/\.\w+$/, '') + '.zip';
        out = [{ name: zname, blob: makeZip(files) }]; log(`Zipped ${files.length} file${files.length === 1 ? '' : 's'} into ${zname}`);
      } else out = files.map(f => ({ name: f.name, blob: new Blob([f.data], { type: f.mime + ';charset=utf-8' }) }));
      showFiles(out);
      log(`Finished in ${fmtMs(performance.now() - t0)}. Use the download links.`);
      msgEl.className = 'msg ok'; msgEl.textContent = `${out.length} file${out.length === 1 ? '' : 's'} ready`; toast('Export ready');
    } catch (e) { log(msg(e), true); msgEl.className = 'msg'; msgEl.textContent = msg(e); }
    finally { dl.disabled = false; copyBtn.disabled = multi(); }
  }
  dl.onclick = exportNow;
  copyBtn.onclick = async () => {
    try {
      let data = sourceRows();
      if (o.scope === 'full') data = (await call('sql/execute', { sql: S.lastSql, database: S.lastDb, maxRows: maxRowsOpt() })).rows;
      copy(exportText(current(), data), `Copied ${nf(data.length)} rows as ${o.format.toUpperCase()}`);
    } catch (e) { msgEl.className = 'msg'; msgEl.textContent = msg(e); }
  };
  back.addEventListener('keydown', e => { e.stopPropagation(); if (e.key === 'Escape') { e.preventDefault(); close(); } });
  log('Ready. Choose a source and target, then Export.');
  drawPresets(''); drawFields(); drawColls(); refresh(); dl.focus();
}
const ExportMaxClient = 100000;
$('exportbtn').onclick = openExport;
