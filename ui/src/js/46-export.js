/* ---------- export: CSV / TSV / JSON / JSON Lines / Markdown / SQL INSERT ---------- */
// Columns are chosen by path (nested fields as "a.b"), can be renamed and reordered, and the rows can be
// re-fetched from the database beyond the grid's row cap. Option sets can be saved as presets.
const EXPORT_DEFAULTS = {
  format: 'csv', scope: 'view', date: 'iso', oid: 'string', pretty: true, header: true, delim: ',', quoteAll: false,
  bom: true, nulls: 'empty', sqlTable: '', sqlBatch: 100, sqlQuote: 'none', maxRows: 100000,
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
  const cols = exportCols(o), data = rows.map(r => cols.map(c => exVal(getPath(r, c.path), o)));
  const rec = row => { const x = {}; cols.forEach((c, i) => { x[c.name] = row[i]; }); return x; };
  switch (o.format) {
    case 'json': return JSON.stringify(data.map(rec), null, o.pretty ? 2 : 0);
    case 'ndjson': return data.map(r => JSON.stringify(rec(r))).join('\n');
    case 'md': {
      const esc = v => (v === null || v === undefined ? '' : typeof v === 'object' ? JSON.stringify(v) : String(v)).replace(/\|/g, '\\|').replace(/\r?\n/g, ' ');
      return [`| ${cols.map(c => esc(c.name)).join(' | ')} |`, `| ${cols.map(() => '---').join(' | ')} |`, ...data.map(r => `| ${r.map(esc).join(' | ')} |`)].join('\n');
    }
    case 'sql': {
      const t = sqlQuoteId(o.sqlTable || S.plan.collection, o.sqlQuote), head = `INSERT INTO ${t} (${cols.map(c => sqlQuoteId(c.name, o.sqlQuote)).join(', ')}) VALUES`;
      const n = Math.max(1, +o.sqlBatch || 1), out = [];
      for (let i = 0; i < data.length; i += n) out.push(head + '\n' + data.slice(i, i + n).map(r => '  (' + r.map(sqlLit).join(', ') + ')').join(',\n') + ';');
      return out.join('\n');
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
  return lines.join('\r\n');
}
function downloadText(text, name, mime, bom) {
  const blob = new Blob([bom ? '\ufeff' : '', text], { type: mime + ';charset=utf-8' });
  const a = el('a'); a.href = URL.createObjectURL(blob); a.download = name; document.body.append(a); a.click();
  setTimeout(() => { URL.revokeObjectURL(a.href); a.remove(); }, 1000);
}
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
  // entries: [{ path, name, on, parent }] in output order; children are shown only while their parent is open
  const open = new Set(), entries = [];
  const ensureEntry = (path, parent, on) => { let e = entries.find(x => x.path === path); if (!e) { e = { path, name: path, on, parent }; entries.push(e); } return e; };
  const fromSaved = Array.isArray(saved.cols) ? saved.cols : null;
  if (fromSaved) {
    fromSaved.forEach(c => {
      const top = c.path.split('.')[0];
      if (!S.cols.includes(top) && !S.cols.some(k => c.path === k || c.path.startsWith(k + '.'))) return;
      const parentPath = c.path.includes('.') ? c.path.slice(0, c.path.lastIndexOf('.')) : '';
      if (parentPath) open.add(parentPath);
      entries.push({ path: c.path, name: c.name || c.path, on: c.on !== false, parent: parentPath });
    });
    S.cols.forEach(f => { if (!entries.some(e => e.path === f)) entries.push({ path: f, name: f, on: false, parent: '' }); });
  } else S.cols.forEach(f => entries.push({ path: f, name: f, on: true, parent: '' }));
  if (!entries.some(e => e.on)) entries.forEach(e => { if (!e.parent) e.on = true; });
  // a child's ancestors must be open
  const visible = () => entries.filter(e => { let p = e.parent; while (p) { if (!open.has(p)) return false; const pe = entries.find(x => x.path === p); p = pe ? pe.parent : ''; } return true; });

  const back = el('div', 'modal'), box = el('div', 'mbox xbox'), head = el('div', 'mhead');
  back.id = 'exdlg';
  const closeX = el('button', 'ghost icon', '✕'); head.append(el('b', null, `Export · ${S.plan.collection}`), el('span', 'sp'), closeX);
  const body = el('div', 'xbody'), left = el('div', 'xfields'), right = el('div', 'xopts');

  /* ---- fields ---- */
  const fh = el('div', 'xfh'), all = el('button', 'ghost', 'All'), none = el('button', 'ghost', 'None'), expand = el('button', 'ghost', 'Expand'), fcount = el('span', 'mut');
  expand.title = 'Show the sub-fields of every object field';
  fh.append(el('b', null, 'Columns'), fcount, el('span', 'sp'), expand, all, none);
  const flist = el('div', 'xflist');
  left.append(fh, flist);
  function drawFields() {
    flist.textContent = '';
    const vis = visible();
    vis.forEach((e, vi) => {
      const row = el('div', 'xf'), depth = e.path.split('.').length - 1;
      row.style.paddingLeft = 4 + depth * 14 + 'px'; row.draggable = true; row.dataset.path = e.path;
      const cb = el('input'); cb.type = 'checkbox'; cb.checked = e.on; cb.onchange = () => { e.on = cb.checked; refresh(); updateCount(); };
      const kids = childPaths(e.path), tw = el('button', 'ghost icon xtw', kids.length ? (open.has(e.path) ? '▾' : '▸') : ''); tw.disabled = !kids.length; tw.tabIndex = -1;
      tw.onclick = () => {
        if (open.has(e.path)) open.delete(e.path); else {
          open.add(e.path);
          let at = entries.indexOf(e) + 1; kids.forEach(k => { if (!entries.some(x => x.path === k)) entries.splice(at++, 0, { path: k, name: k, on: false, parent: e.path }); });
        }
        drawFields();
      };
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
  expand.onclick = () => {
    [...entries].forEach(e => {
      const kids = childPaths(e.path); if (!kids.length || open.has(e.path)) return;
      open.add(e.path); let at = entries.indexOf(e) + 1;
      kids.forEach(k => { if (!entries.some(x => x.path === k)) entries.splice(at++, 0, { path: k, name: k, on: false, parent: e.path }); });
    });
    drawFields();
  };

  /* ---- options ---- */
  const ctl = {}, rows = {};
  const line = (label, node, key) => { const l = el('label', 'xl', label); right.append(l, node); rows[key || label] = [l, node]; return node; };
  const select = (key, opts) => { const s = el('select'); opts.forEach(([v, t]) => { const x = el('option', null, t); x.value = v; s.append(x); }); s.value = String(o[key]); s.onchange = () => { o[key] = s.value; refresh(); }; ctl[key] = s; return s; };
  const num = (key, min, max) => { const i = el('input'); i.type = 'number'; i.min = min; i.max = max; i.value = o[key]; i.oninput = () => { o[key] = +i.value; refresh(); }; ctl[key] = i; return i; };
  const text = key => { const i = el('input'); i.value = o[key]; i.spellcheck = false; i.oninput = () => { o[key] = i.value.trim(); refresh(); }; ctl[key] = i; return i; };
  const check = (key, label) => { const w = el('label', 'xc'), c = el('input'); c.type = 'checkbox'; c.checked = !!o[key]; c.onchange = () => { o[key] = c.checked; refresh(); }; w.append(c, label); ctl[key] = c; return w; };

  // presets
  const presets = () => store.get('exportPresets', []);
  const presetSel = el('select'), presetSave = el('button', 'ghost', 'Save'), presetDel = el('button', 'ghost icon', '✕'), presetBox = el('div', 'xpreset');
  presetDel.title = 'Delete this preset'; presetBox.append(presetSel, presetSave, presetDel);
  const drawPresets = sel => { presetSel.textContent = ''; const none = el('option', null, 'Preset…'); none.value = ''; presetSel.append(none); presets().forEach(p => { const x = el('option', null, p.name); x.value = p.name; presetSel.append(x); }); presetSel.value = sel || ''; presetDel.disabled = !presetSel.value; };
  line('Preset', presetBox, 'preset');

  line('Format', select('format', EX_FORMATS));
  line('Rows', select('scope', [['view', `Shown rows (${nf(S.view.length)})`], ['all', `All loaded rows (${nf(S.rows.filter(r => !r.deleted).length)})`], ['full', 'Re-run query, up to max rows']]), 'scope');
  line('Max rows', num('maxRows', 1, ExportMaxClient), 'maxRows');
  line('Dates', select('date', [['iso', 'ISO 8601 (UTC)'], ['local', 'Local  YYYY-MM-DD HH:mm:ss'], ['utc', 'UTC  YYYY-MM-DD HH:mm:ss'], ['epoch', 'Unix ms'], ['ext', 'Extended JSON {$date}']]));
  line('ObjectId', select('oid', [['string', 'Plain string'], ['ext', 'Extended JSON {$oid}']]));
  line('Delimiter', select('delim', [[',', 'Comma ,'], [';', 'Semicolon ;'], ['|', 'Pipe |']]), 'delim');
  line('Null values', select('nulls', [['empty', 'Empty'], ['null', 'NULL']]), 'nulls');
  line('SQL table', text('sqlTable'), 'sqlTable'); ctl.sqlTable.placeholder = S.plan.collection;
  line('Quote names', select('sqlQuote', [['none', 'None'], ['backtick', '`backticks` (MySQL)'], ['double', '"double" (PostgreSQL)'], ['bracket', '[brackets] (SQL Server)']]), 'sqlQuote');
  line('Rows / INSERT', num('sqlBatch', 1, 1000), 'sqlBatch');
  const checks = el('div', 'xchecks');
  checks.append(check('pretty', 'Pretty-print JSON'), check('header', 'Header row'), check('quoteAll', 'Quote every CSV value'), check('bom', 'UTF-8 BOM (Excel reads Thai correctly)'));
  right.append(el('span'), checks);
  body.append(left, right);

  const prev = el('textarea', 'xprev'); prev.readOnly = true; prev.wrap = 'off';
  const name = el('input'); name.spellcheck = false; name.title = 'File name';
  const foot = el('div', 'dfoot'), msgEl = el('span', 'msg ok'), copyBtn = el('button', 'ghost', 'Copy'), dl = el('button', 'acc', 'Download');
  foot.append(name, msgEl, copyBtn, dl);
  box.append(head, body, el('div', 'xph', 'Preview (first rows)'), prev, foot); back.append(box); document.body.append(back);

  const fileStamp = () => { const d = new Date(); return `${d.getFullYear()}${pad(d.getMonth() + 1)}${pad(d.getDate())}-${pad(d.getHours())}${pad(d.getMinutes())}${pad(d.getSeconds())}`; };
  let customName = false; name.oninput = () => { customName = true; };
  const current = () => ({ ...o, cols: entries.map(e => ({ path: e.path, name: e.name, on: e.on })) });
  const sourceRows = () => o.scope === 'all' ? S.rows.filter(r => !r.deleted).map(r => r.row) : S.view.map(r => r.row);
  function refresh() {
    const csv = o.format === 'csv' || o.format === 'tsv', sql = o.format === 'sql';
    const show = (k, on) => rows[k].forEach(n => { n.hidden = !on; });
    show('delim', o.format === 'csv'); show('nulls', csv); show('sqlTable', sql); show('sqlQuote', sql); show('sqlBatch', sql); show('maxRows', o.scope === 'full');
    ctl.pretty.parentNode.hidden = o.format !== 'json'; ctl.header.parentNode.hidden = !(csv || o.format === 'md'); ctl.quoteAll.parentNode.hidden = o.format !== 'csv'; ctl.bom.parentNode.hidden = !(csv || o.format === 'md' || sql);
    [...ctl.scope.options].forEach(x => { if (x.value === 'full') x.disabled = !canFull; });
    const n = exportCols(current()).length; dl.disabled = copyBtn.disabled = !n;
    if (!customName) name.value = `${S.plan.collection}-${fileStamp()}.${EX_EXT[o.format]}`; else name.value = name.value.replace(/\.\w+$/, '.' + EX_EXT[o.format]);
    try { prev.value = n ? exportText(current(), sourceRows().slice(0, 5)) : 'Select at least one column'; msgEl.className = 'msg ok'; msgEl.textContent = o.scope === 'full' ? 'Rows are fetched when you download' : ''; }
    catch (e) { prev.value = ''; msgEl.className = 'msg'; msgEl.textContent = msg(e); }
    store.set('export', current());
  }
  const applyPreset = p => {
    Object.assign(o, EXPORT_DEFAULTS, p.opts); if (o.scope === 'full' && !canFull) o.scope = 'view';
    Object.entries(ctl).forEach(([k, c]) => { if (c.type === 'checkbox') c.checked = !!o[k]; else c.value = o[k]; });
    entries.length = 0; open.clear();
    p.cols.forEach(c => { if (!c.path.split('.').length) return; const parent = c.path.includes('.') ? c.path.slice(0, c.path.lastIndexOf('.')) : ''; if (parent) open.add(parent); entries.push({ path: c.path, name: c.name || c.path, on: true, parent }); });
    S.cols.forEach(f => { if (!entries.some(e => e.path === f)) entries.push({ path: f, name: f, on: false, parent: '' }); });
    drawFields(); refresh();
  };
  presetSel.onchange = () => { const p = presets().find(x => x.name === presetSel.value); presetDel.disabled = !p; if (p) applyPreset(p); };
  presetSave.onclick = async () => {
    const nm = await askName(presetSel.value || '', 'Save export preset'); if (!nm) return;
    const cur = current(), p = { name: nm, opts: { ...cur, cols: undefined }, cols: cur.cols.filter(c => c.on) };
    store.set('exportPresets', [p, ...presets().filter(x => x.name !== nm)]); drawPresets(nm); toast(`Saved preset “${nm}”`);
  };
  presetDel.onclick = () => { store.set('exportPresets', presets().filter(x => x.name !== presetSel.value)); drawPresets(''); };

  const close = () => back.remove();
  closeX.onclick = close;
  // rows for the file: the grid's rows, or a fresh run of the query with a higher cap
  async function rowsToExport() {
    if (o.scope !== 'full') return { rows: sourceRows(), note: '' };
    msgEl.className = 'msg ok'; msgEl.textContent = 'Fetching rows…';
    const r = await call('sql/execute', { sql: S.lastSql, database: S.lastDb, maxRows: Math.max(1, Math.min(ExportMaxClient, +o.maxRows || ExportMaxClient)) });
    return { rows: r.rows, note: r.truncated ? ` (stopped at the ${nf(r.rows.length)} row limit)` : '' };
  }
  async function runExport(kind) {
    dl.disabled = copyBtn.disabled = true;
    try {
      const { rows: data, note } = await rowsToExport(), text = exportText(current(), data);
      if (kind === 'copy') copy(text, `Copied ${nf(data.length)} rows as ${o.format.toUpperCase()}${note}`);
      else { downloadText(text, name.value.trim() || `export.${EX_EXT[o.format]}`, EX_MIME[o.format], o.bom && ['csv', 'tsv', 'md', 'sql'].includes(o.format)); toast(`Exported ${nf(data.length)} rows${note}`); close(); return; }
      refresh();
    } catch (e) { msgEl.className = 'msg'; msgEl.textContent = msg(e); dl.disabled = copyBtn.disabled = false; }
  }
  copyBtn.onclick = () => runExport('copy'); dl.onclick = () => runExport('download');
  back.addEventListener('keydown', e => { e.stopPropagation(); if (e.key === 'Escape') { e.preventDefault(); close(); } });
  drawPresets(''); drawFields(); refresh(); dl.focus();
}
const ExportMaxClient = 100000;
$('exportbtn').onclick = openExport;
