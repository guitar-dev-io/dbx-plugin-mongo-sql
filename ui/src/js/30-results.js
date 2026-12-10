/* ---------- results ---------- */
const ICON = {
  play: '<svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="m8 9-3 3 3 3M16 9l3 3-3 3M13.5 6l-3 12"/></svg>',
  err: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><circle cx="12" cy="12" r="9"/><path d="M12 8v5M12 16.5v.01"/></svg>',
  ok: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="m8 12 3 3 5-6"/></svg>',
  none: '<svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><path d="M4 7h16M4 12h10M4 17h6"/><path d="m16 15 4 4m0-4-4 4"/></svg>',
};
const TYPE_LABEL = { oid: 'id', date: 'date', num: '123', str: 'abc', true: 'bool', false: 'bool', json: '{}', bin: 'bin' };
const fmtMs = ms => ms < 1000 ? Math.round(ms) + ' ms' : (ms / 1000).toFixed(2) + ' s';
function setStat(nodes) { const s = $('stat'); s.textContent = ''; nodes.forEach((n, i) => { if (i) s.append(el('span', null, '  ·  ')); s.append(typeof n === 'string' ? document.createTextNode(n) : n); }); }
function setConn(state, text) { const c = $('conn'); c.textContent = ''; c.append(el('span', 'dot ' + state), text); }
function showEmpty() {
  $('rbar').hidden = true; S.plan = null;
  const d = $('res'); d.textContent = '';
  const box = el('div', 'empty'), art = el('div', 'art'); art.innerHTML = ICON.play;
  box.append(art, el('h3', null, 'Query MongoDB with SQL'), el('div', null, 'Pick a collection on the left, or start from an example.'));
  const ex = el('div', 'ex'), c = qid(active || S.allColls[0] || 'users');
  [[`SELECT * FROM ${c} LIMIT 100`, 'browse'], [`SELECT COUNT(*) AS total FROM ${c}`, 'count'], [`SELECT * FROM ${c} ORDER BY _id DESC LIMIT 20`, 'newest']].forEach(([q, tag]) => {
    const b = el('button'); b.append(el('code', null, q), el('span', null, tag)); b.onclick = () => { setSql(q); run(); }; ex.append(b);
  });
  const tips = el('div', 'tips'); tips.innerHTML = '<span><kbd>⌘↵</kbd> run</span><span><kbd>⌃Space</kbd> autocomplete</span><span><kbd>⇧⌥F</kbd> format</span>';
  box.append(ex, tips); d.append(box);
}
function showError(e) {
  $('rbar').hidden = true; closeDetail();
  const d = $('res'); d.textContent = '';
  const b = el('div', 'errbox'), ic = el('span'); ic.innerHTML = ICON.err;
  const t = el('div'); t.append(el('b', null, 'Query failed'), el('pre', null, msg(e)));
  b.append(ic, t); d.append(b);
}
// INSERT/UPDATE/DELETE: a summary instead of a result grid; the Query tab still shows the plan.
function showWrite(r, ms) {
  S.cols = []; S.rows = []; S.view = []; S.plan = r.plan; S.sort = null; S.write = r; closeDetail();
  setStat([r.message, fmtMs(ms)]);
  $('fstat').textContent = `${$('db').value} · ${r.plan.kind}(${r.plan.collection})`;
  renderTab();
}
function renderWrite() {
  const r = S.write, d = $('res'); d.textContent = '';
  const b = el('div', 'okbox'), ic = el('span'); ic.innerHTML = ICON.ok;
  const t = el('div'), kv = el('div', 'kv'), row = r.rows[0] || {};
  for (const k of r.columns) { if (k === 'insertedIds') continue; const s = el('span', null, k + ' '); s.append(el('b', null, nf(row[k]))); kv.append(s); }
  t.append(el('b', null, r.message), kv);
  b.append(ic, t); d.append(b);
}
function mkRow(i, row) {
  const cells = S.cols.map(c => norm(row[c]));
  return { i, row, cells, q: cells.map(c => c.d ? `${c.t} ${fmtDate(c.d)} ${fmtIso(c.d)}` : c.t).join('\u0001').toLowerCase() };
}
function load(r, ms) {
  S.write = null; S.editing = null;
  S.cols = r.columns.length ? r.columns : [...new Set(r.rows.flatMap(Object.keys))];
  S.plan = r.plan;
  S.rows = r.rows.map((row, i) => mkRow(i, row));
  S.ids = r.ids || r.rows.map(x => x._id);
  // dominant value kind per column, for the header type chip and number alignment
  S.colKinds = S.cols.map((_, j) => {
    const n = {}; let best = null;
    for (const r of S.rows) { let k = r.cells[j].k; if (k === 'null' || k === 'miss') continue; if (k === 'false') k = 'true'; n[k] = (n[k] || 0) + 1; if (!best || n[k] > n[best]) best = k; }
    return best;
  });
  S.numCols = S.colKinds.map(k => k === 'num');
  S.sort = null; S.sel = -1; closeDetail();
  const parts = [`${nf(r.rows.length)} row${r.rows.length === 1 ? '' : 's'}`, `${nf(S.cols.length)} column${S.cols.length === 1 ? '' : 's'}`, fmtMs(ms)];
  if (r.truncated) parts.push(el('span', 'warn', 'Capped at 1,000 rows — add LIMIT'));
  setStat(parts);
  $('fstat').textContent = `${$('db').value} · ${r.plan.kind}(${r.plan.collection})`;
  applyView();
}
function applyView() {
  const f = S.filter.trim().toLowerCase();
  let v = S.rows.filter(r => !r.deleted && (!f || r.q.includes(f)));
  if (S.sort) {
    const { j, dir } = S.sort;
    v.sort((a, b) => {
      const x = a.cells[j].s, y = b.cells[j].s;
      if (x == null || y == null) return x == null && y == null ? 0 : x == null ? 1 : -1;
      const c = typeof x === 'number' && typeof y === 'number' ? x - y : String(x).localeCompare(String(y), undefined, { numeric: true });
      return c * dir;
    });
  }
  S.view = v;
  $('rinfo').textContent = f ? `${nf(v.length)} of ${nf(S.rows.length)}` : '';
  renderTab();
}
function renderTab() {
  document.querySelectorAll('#tabs button').forEach(t => t.classList.toggle('on', t.dataset.t === S.tab));
  if (!S.plan) return;
  $('rbar').hidden = false;
  const tableish = S.tab !== 'query' && S.tab !== 'plan' && !S.write;
  ['rfilterBox', 'rinfo', 'cpjson', 'cpcsv', 'dispbtn', 'exportbtn'].forEach(id => { $(id).style.visibility = tableish ? '' : 'hidden'; });
  $('insbtn').hidden = !(tableish && canInsert());
  if (S.write && S.tab !== 'query' && S.tab !== 'plan') renderWrite();
  else if (S.tab === 'table') renderTable();
  else if (S.tab === 'json') renderCode(S.view.map(r => plain(r.row)));
  else if (S.tab === 'plan') renderCode(S.plan);
  else renderShell(S.plan);
}
function renderCode(obj) { const d = $('res'); d.textContent = ''; const p = el('pre', 'json'); p.innerHTML = hl(obj); d.append(p); }
function renderTable() {
  const d = $('res'); d.textContent = '';
  if (!S.cols.length || !S.view.length) {
    const e = el('div', 'empty'), art = el('div', 'art'); art.innerHTML = ICON.none;
    e.append(art, el('h3', null, S.rows.length ? 'No rows match the filter' : 'No documents'), el('div', null, S.rows.length ? 'Clear the filter to see all rows.' : 'The query ran but returned no documents.'));
    d.append(e); return;
  }
  const t = el('table'), h = t.createTHead().insertRow();
  h.append(el('th', 'rn', '#'));
  S.cols.forEach((c, j) => {
    const th = el('th', S.numCols[j] ? 'num' : null), box = el('div', 'h'), k = S.colKinds[j];
    th.title = `${c} — click to sort`;
    box.append(el('span', null, c));
    if (k) box.append(el('span', 'ty ' + (k === 'true' ? 'bool' : k), k === 'oid' && DISP.oid === 'date' ? 'id→date' : TYPE_LABEL[k] || k));
    box.append(el('span', 'ar', S.sort && S.sort.j === j ? (S.sort.dir > 0 ? '▲' : '▼') : ''));
    th.append(box);
    th.onclick = () => { S.sort = !S.sort || S.sort.j !== j ? { j, dir: 1 } : S.sort.dir > 0 ? { j, dir: -1 } : null; applyView(); };
    h.append(th);
  });
  const edCols = S.cols.map(colEditable);
  const b = t.createTBody(), frag = document.createDocumentFragment();
  S.view.forEach(r => {
    const tr = document.createElement('tr'); tr.dataset.i = r.i; if (r.i === S.sel) tr.className = 'sel';
    tr.append(el('td', 'rn', r.i + 1));
    r.cells.forEach((c, j) => {
      const td = el('td', 'v-' + c.k + (S.numCols[j] ? ' num' : '') + (c.d ? ' has-card' : '') + (edCols[j] && c.k !== 'bin' ? ' ed' : ''), c.k === 'miss' ? '—' : disp(c));
      if (c.k === 'oid' && DISP.oid === 'both') td.append(el('span', 'sub', fmtMode(c.d)));
      if (c.k === 'str' && isUrl(c.t)) {
        const img = isImageUrl(c.t, S.cols[j]);
        td.textContent = ''; td.classList.add('has-link');
        if (img) { td.classList.add('has-card'); td.append(thumbEl(c.t, 'cellimg')); }
        td.append(linkEl(c.t));
      }
      if (!c.d && !td.classList.contains('has-link')) td.title = c.title || c.t;
      tr.append(td);
    });
    frag.append(tr);
  });
  b.append(frag); d.append(t);
}
$('res').addEventListener('click', e => {
  // The document panel opens from the row number only, so clicking cells doesn't cover the table.
  const tr = e.target.closest('tbody tr'); if (!tr || !e.target.closest('td.rn')) return;
  if (S.editing) { toast('Save or cancel the document being edited first'); return; }
  openDetail(+tr.dataset.i);
});
/* hover card: every reading of a date / ObjectId */
let hcT = null;
function showCard(td) {
  const r = S.rows[+td.parentNode.dataset.i], c = r && r.cells[td.cellIndex - 1];
  if (!c) return;
  const h = $('hcard'); h.textContent = '';
  if (!c.d) {
    if (!(c.k === 'str' && isImageUrl(c.t, S.cols[td.cellIndex - 1]))) return;
    const im = thumbEl(c.t, 'bigimg'); im.dataset.open = c.t; im.style.pointerEvents = 'none';
    h.classList.add('imgcard'); h.append(im, el('div', 'imgurl', clip(c.t, 120))); h.hidden = false;
    im.onload = () => placeCard(td, h);
    placeCard(td, h); return;
  }
  h.classList.remove('imgcard');
  const head = el('div', 'hh'), dl = el('dl');
  const add = (k, v, mut) => { dl.append(el('dt', null, k), el('dd', mut ? 'mut' : null, v)); };
  if (c.k === 'oid') {
    head.append(el('span', 'tag oid', 'ObjectId'), 'Created ' + fmtRel(c.d));
    add('Id', c.t);
    add('Created', fmtLocal(c.d));
    add('UTC', fmtIso(c.d));
    add('Unix', String(c.d.getTime() / 1000));
  } else {
    head.append(el('span', 'tag date', c.k === 'date' ? 'Date' : 'String'), fmtRel(c.d));
    add('Locale', c.d.toLocaleString());
    add('Local', fmtLocal(c.d));
    add('ISO (UTC)', fmtIso(c.d));
    add('Unix ms', String(c.d.getTime()));
    if (c.k === 'str') add('Stored', 'as a string, not a BSON Date', true);
  }
  if (TZ) add('Time zone', TZ + ' (UTC' + tzOffset(c.d) + ')', true);
  h.append(head, dl); h.hidden = false;
  placeCard(td, h);
}
function placeCard(td, h) {
  const b = td.getBoundingClientRect(), w = h.offsetWidth, hh = h.offsetHeight;
  h.style.left = Math.max(8, Math.min(b.left, innerWidth - w - 8)) + 'px';
  h.style.top = (b.bottom + 6 + hh > innerHeight ? Math.max(8, b.top - hh - 6) : b.bottom + 6) + 'px';
}
function hideCard() { clearTimeout(hcT); $('hcard').hidden = true; }
$('res').addEventListener('mouseover', e => {
  const td = e.target.closest('td.has-card'); clearTimeout(hcT);
  if (!td) return hideCard();
  hcT = setTimeout(() => showCard(td), 280);
});
$('res').addEventListener('mouseleave', hideCard);
$('res').addEventListener('scroll', hideCard, true);

/* display menu */
function renderDisp() {
  const p = $('disp'); p.textContent = '';
  const seg = (label, key, opts) => {
    const row = el('div', 'row'), g = el('div', 'seg');
    opts.forEach(([v, t]) => { const b = el('button', DISP[key] === v ? 'on' : null, t); b.onclick = e => { e.stopPropagation(); setDisp(key, v); }; g.append(b); });
    row.append(el('span', null, label), g); p.append(row);
  };
  seg('Dates', 'date', [['both', 'Local + relative'], ['local', 'Local'], ['iso', 'ISO (UTC)'], ['rel', 'Relative']]);
  seg('ObjectId', 'oid', [['id', 'Id'], ['both', 'Id + created'], ['date', 'Created date']]);
  const sample = new Date(), n = el('div', 'note');
  n.append('Local time: ', el('b', null, TZ || 'browser'), ` (UTC${tzOffset(sample)}). Hover a date or ObjectId cell for every format; click values in the document panel to copy.`);
  p.append(n);
}
function setDisp(k, v) {
  DISP[k] = v; store.set('disp', DISP);
  renderDisp(); if (S.tab === 'table' && !S.write) renderTable(); if (S.sel >= 0) openDetail(S.sel);
}
$('dispbtn').onclick = e => {
  e.stopPropagation();
  const p = $('disp'); if (!p.hidden) { p.hidden = true; return; }
  renderDisp(); p.hidden = false;
  const b = $('dispbtn').getBoundingClientRect();
  p.style.top = b.bottom + 6 + 'px'; p.style.left = Math.max(8, Math.min(b.right - p.offsetWidth, innerWidth - p.offsetWidth - 8)) + 'px';
};
document.addEventListener('click', e => { if (!e.target.closest('#disp')) $('disp').hidden = true; });
$('res').addEventListener('dblclick', e => {
  const td = e.target.closest('tbody td'); if (!td || td.classList.contains('rn') || td.classList.contains('editing')) return;
  // Objects/arrays (and any editable cell with Alt held) open the value dialog, which also changes the data type.
  if (td.classList.contains('ed') && (td.classList.contains('v-json') || e.altKey)) { hideCard(); openValueDialog(td); return; }
  if (td.classList.contains('ed')) { hideCard(); startEdit(td); return; }
  const r = S.rows[+td.parentNode.dataset.i], c = r.cells[td.cellIndex - 1];
  copy(typeof c.p === 'object' && c.p !== null ? JSON.stringify(c.p) : c.t, 'Cell copied');
});
function openDetail(i) {
  const r = S.rows[i]; if (!r) return;
  S.sel = i;
  document.querySelectorAll('tbody tr').forEach(tr => {
    const on = +tr.dataset.i === i; tr.classList.toggle('sel', on);
    if (on) tr.scrollIntoView({ block: 'nearest' });
  });
  $('dtitle').textContent = `Document ${i + 1} of ${nf(S.rows.length)}`;
  const idc = r.row._id !== undefined ? norm(r.row._id) : null;
  $('did').textContent = idc ? idc.t : '';
  $('did').title = idc && idc.k === 'oid' ? 'Created ' + fmtLocal(idc.d) + ' · ' + fmtRel(idc.d) : '';
  $('dbody').textContent = ''; const p = el('pre', 'json doc'); p.innerHTML = docHtml(r.row); $('dbody').append(p);
  $('detail').hidden = false;
  ['dedit', 'ddup', 'ddel'].forEach(id => { $(id).hidden = !canEdit(); });
  ['dprev', 'dnext', 'dcopy'].forEach(id => { $(id).hidden = false; });
  disarmDelete();
}
// Document view in mongosh style: ObjectId("…"), ISODate("…"), with local-time notes. Click a value to copy it.
// Joins entries with commas placed before any trailing // note.
const list = items => items.map((x, i) => i === items.length - 1 ? x : x.replace(/( <span class="ann">[^<]*<\/span>)$|$/, ',$1')).join('\n');
function docHtml(v, ind = '', key = '') {
  const esc = x => String(x).replace(/[&<>"]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));
  const cv = (cls, text, copyVal) => `<span class="cv ${cls}" data-copy="${esc(copyVal)}" title="Click to copy">${esc(text)}</span>`;
  const ann = t => ` <span class="ann">// ${esc(t)}</span>`;
  if (v === null || v === undefined) return '<span class="j-z">null</span>';
  if (Array.isArray(v)) {
    if (!v.length) return '[]';
    const inner = ind + '  ';
    return '[\n' + list(v.map(x => inner + docHtml(x, inner, key))) + '\n' + ind + ']';
  }
  if (typeof v === 'object') {
    const ks = Object.keys(v);
    if (ks.length && ks[0][0] === '$') {
      const c = norm(v);
      if (c.k === 'oid') return cv('j-o', `ObjectId("${c.t}")`, c.t) + ann(`created ${fmtLocal(c.d)} · ${fmtRel(c.d)}`);
      if (c.k === 'date' && c.d) return cv('j-d', `ISODate("${fmtIso(c.d)}")`, fmtIso(c.d)) + ann(`${fmtLocal(c.d)} · ${fmtRel(c.d)}`);
      if (c.k !== 'json') return cv(c.k === 'num' ? 'j-n' : 'j-s', c.k === 'bin' && /^[0-9a-f-]{36}$/.test(c.t) ? `UUID("${c.t}")` : c.t, c.p);
    }
    if (!ks.length) return '{}';
    const inner = ind + '  ';
    return '{\n' + list(ks.map(k => `${inner}<span class="j-k">${esc(JSON.stringify(k))}</span>: ${docHtml(v[k], inner, k)}`)) + '\n' + ind + '}';
  }
  if (typeof v === 'string') {
    const c = norm(v);
    if (isUrl(v)) {
      const u = esc(v);
      return cv('j-s', JSON.stringify(v), v) + ` <a class="lnk ext" href="${u}" data-open="${u}" target="_blank" rel="noopener noreferrer" title="Open in browser">↗</a>` +
        (isImageUrl(v, key) ? `<span class="imgrow"><img class="docimg" src="${u}" data-open="${u}" loading="lazy" referrerpolicy="no-referrer" alt=""></span>` : '');
    }
    return cv('j-s', JSON.stringify(v), v) + (c.d ? ann(`${fmtLocal(c.d)} · ${fmtRel(c.d)}`) : '');
  }
  if (typeof v === 'boolean') return cv('j-b', String(v), String(v));
  return cv('j-n', String(v), String(v));
}
$('dbody').addEventListener('click', e => { const x = e.target.closest('.cv'); if (x) copy(x.dataset.copy, 'Value copied'); });
function stepDetail(d) {
  const pos = S.view.findIndex(r => r.i === S.sel), next = S.view[pos + d];
  if (next) openDetail(next.i);
}
function closeDetail() { $('detail').hidden = true; S.sel = -1; S.editing = null; document.querySelectorAll('tbody tr.sel').forEach(tr => tr.classList.remove('sel')); }
$('dclose').onclick = closeDetail;
$('dprev').onclick = () => stepDetail(-1);
$('dnext').onclick = () => stepDetail(1);
document.addEventListener('keydown', e => {
  if ($('detail').hidden || e.target === sqlEl || e.target.tagName === 'INPUT' || e.target.tagName === 'TEXTAREA') return;
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); stepDetail(e.key === 'ArrowDown' ? 1 : -1); }
});
$('dcopy').onclick = () => { const r = S.rows[S.sel]; if (r) copy(JSON.stringify(plain(r.row), null, 2), 'Document copied'); };
$('cpjson').onclick = () => copy(JSON.stringify(S.view.map(r => plain(r.row)), null, 2), `Copied ${nf(S.view.length)} rows as JSON`);
$('cpcsv').onclick = () => {
  const q = s => /[",\n\r]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s;
  const val = c => c.k === 'miss' || c.k === 'null' ? '' : typeof c.p === 'object' ? JSON.stringify(c.p) : String(c.p);
  copy([S.cols.map(q).join(','), ...S.view.map(r => r.cells.map(c => q(val(c))).join(','))].join('\n'), `Copied ${nf(S.view.length)} rows as CSV`);
};
let ft; $('rfilter').oninput = e => { clearTimeout(ft); ft = setTimeout(() => { S.filter = e.target.value; applyView(); }, 120); };
$('tabs').onclick = e => { const t = e.target.closest('button'); if (t) { S.tab = t.dataset.t; store.set('tab', S.tab); renderTab(); } };

