/* ---------- editing documents ---------- */
// Rows are editable when they come from one collection by find (SELECT … FROM coll WHERE …),
// which the backend returns with each row's _id. Edits address documents by _id.
const target = () => ({ collection: S.plan.collection, database: S.plan.database || $('db').value });
const canInsert = () => !!(S.plan && S.plan.kind === 'find' && !S.write);
const canEdit = () => canInsert() && Array.isArray(S.ids) && S.ids.length === S.rows.length && S.ids.every(x => x !== undefined && x !== null);
const colEditable = c => canEdit() && c !== '_id' && (!S.plan.projection || S.plan.projection[c] === 1);
// "2024-03-01 17:00[:00[.000]]" is local time; with Z or ±hh:mm it is that zone.
function parseWhen(text) {
  const m = text.trim().match(/^(\d{4})-(\d{2})-(\d{2})(?:[ T](\d{2}):(\d{2})(?::(\d{2})(?:\.(\d{1,3})\d*)?)?)?\s*(Z|[+-]\d{2}:?\d{2})?$/i);
  if (!m) return null;
  const [, y, mo, d, h = '00', mi = '00', sec = '00', ms = '0', z] = m;
  const date = z ? new Date(`${y}-${mo}-${d}T${h}:${mi}:${sec}.${ms.padEnd(3, '0')}${z.toUpperCase() === 'Z' ? 'Z' : z.length === 5 ? z.slice(0, 3) + ':' + z.slice(3) : z}`)
    : new Date(+y, +mo - 1, +d, +h, +mi, +sec, +ms.padEnd(3, '0'));
  return isNaN(date) ? null : date;
}
function editText(c, raw) {
  switch (c.k) {
    case 'miss': case 'null': return '';
    case 'true': case 'false': return c.k;
    case 'date': return c.d ? (DISP.date === 'iso' ? fmtIso(c.d) : fmtLocal(c.d)) : c.t;
    case 'json': return JSON.stringify(raw);
  }
  return c.t;
}
// The edited text as Extended JSON; the backend converts it to the field's stored type.
function editValue(c, text) {
  const t = text.trim();
  if (t === 'null') return 'null';
  switch (c.k) {
    case 'str': return JSON.stringify(text);
    case 'num': case 'true': case 'false': case 'oid': return t === '' ? 'null' : JSON.stringify(t);
    case 'date': {
      if (t === '') return 'null';
      const d = parseWhen(t); if (!d) throw new Error('Not a date: use 2024-03-01 17:00:00 (local) or an ISO time with Z');
      return JSON.stringify({ $date: d.toISOString() });
    }
    case 'json': JSON.parse(t); return t;
  }
  if (t === '') return 'null';
  try { JSON.parse(t); return t; } catch { return JSON.stringify(text); }
}
// Keeps the row's shape: a projected query shows only its columns.
function rowFromDoc(doc, old) {
  if (!S.plan.projection) return doc;
  const row = {}; S.cols.forEach(c => { if (c in doc) row[c] = doc[c]; });
  if (old && '_id' in old) row._id = doc._id;
  return row;
}
function rerender(fn) {
  const res = $('res'), top = res.scrollTop, left = res.scrollLeft;
  fn(); res.scrollTop = top; res.scrollLeft = left;
}
function replaceRow(i, doc) {
  const r = S.rows[i]; S.rows[i] = mkRow(i, rowFromDoc(doc, r.row)); S.ids[i] = doc._id;
  rerender(applyView);
}
function startEdit(td) {
  const i = +td.parentNode.dataset.i, j = td.cellIndex - 1, r = S.rows[i], c = r.cells[j], col = S.cols[j];
  const before = editText(c, r.row[col]);
  const inp = el('input'); inp.value = before; inp.spellcheck = false;
  td.textContent = ''; td.classList.add('editing'); td.append(inp); inp.focus(); inp.select();
  let done = false;
  const finish = async save => {
    if (done) return; done = true;
    if (!save || inp.value === before) { rerender(applyView); return; }
    let value;
    try { value = editValue(c, inp.value); } catch (e) { toast(msg(e), true); done = false; inp.focus(); return; }
    td.classList.add('saving'); inp.disabled = true;
    try {
      const res = await call('doc/set', { ...target(), id: S.ids[i], path: col, value, keepType: true });
      replaceRow(i, res.doc); toast(`Saved ${col}`);
      if (S.sel === i) openDetail(i);
    } catch (e) { toast('Not saved: ' + msg(e), true); rerender(applyView); }
  };
  inp.addEventListener('keydown', e => {
    e.stopPropagation();
    if (e.key === 'Enter' || e.key === 'Tab') { e.preventDefault(); finish(true); }
    else if (e.key === 'Escape') { e.preventDefault(); finish(false); }
  });
  inp.addEventListener('blur', () => finish(true));
  inp.addEventListener('dblclick', e => e.stopPropagation());
}
// Document editor in the side panel: mode 'edit' (replace row i) or 'insert'.
function openEditor(mode, text, i) {
  S.editing = { mode, i };
  $('dtitle').textContent = mode === 'edit' ? 'Edit document' : 'New document';
  $('did').textContent = mode === 'edit' ? norm(S.ids[i]).t : S.plan.collection;
  ['dedit', 'ddup', 'ddel', 'dprev', 'dnext', 'dcopy'].forEach(id => { $(id).hidden = true; });
  const box = el('div', 'dedit'), hint = el('div', 'hint'), ta = el('textarea'), foot = el('div', 'dfoot'), m = el('span', 'msg');
  hint.textContent = mode === 'edit'
    ? 'Whole document, as Extended JSON. Numbers, dates and ids keep their stored types. ⌘S to save, Esc to cancel.'
    : 'Extended JSON, e.g. {"name": "Ann", "at": {"$date": "2024-03-01T00:00:00Z"}}. Leave out _id to generate one. ⌘S to save.';
  ta.value = text; ta.spellcheck = false;
  const cancel = el('button', 'ghost', 'Cancel'), save = el('button', 'acc', mode === 'edit' ? 'Save' : 'Insert');
  foot.append(m, cancel, save); box.append(hint, ta, foot);
  $('dbody').textContent = ''; $('dbody').append(box); $('detail').hidden = false;
  const close = () => { S.editing = null; if (mode === 'edit' && S.rows[i]) openDetail(i); else closeDetail(); };
  const submit = async () => {
    try { JSON.parse(ta.value); } catch (e) { m.className = 'msg'; m.textContent = 'Invalid JSON: ' + e.message; return; }
    save.disabled = true; m.className = 'msg ok'; m.textContent = 'Saving…';
    try {
      if (mode === 'edit') {
        const res = await call('doc/replace', { ...target(), id: S.ids[i], doc: ta.value });
        replaceRow(i, res.doc); S.editing = null; openDetail(i); toast('Document saved');
      } else {
        const res = await call('doc/insert', { ...target(), doc: ta.value });
        const n = S.rows.length; S.rows.push(mkRow(n, rowFromDoc(res.doc, { _id: 1 }))); S.ids.push(res.doc._id);
        if (!S.cols.length) { S.cols = Object.keys(res.doc); S.rows[n] = mkRow(n, res.doc); S.colKinds = S.cols.map(() => null); S.numCols = S.cols.map(() => false); }
        S.editing = null; rerender(applyView); openDetail(n); toast('Document inserted');
      }
    } catch (e) { m.className = 'msg'; m.textContent = msg(e); m.title = msg(e); save.disabled = false; }
  };
  cancel.onclick = close; save.onclick = submit;
  ta.addEventListener('keydown', e => {
    e.stopPropagation();
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') { e.preventDefault(); submit(); }
    else if (e.key === 'Escape') { e.preventDefault(); close(); }
    else if (e.key === 'Tab') { e.preventDefault(); document.execCommand('insertText', false, '  '); }
  });
  ta.focus();
}
$('dedit').onclick = async () => {
  const i = S.sel; if (i < 0) return;
  try { const res = await call('doc/get', { ...target(), id: S.ids[i] }); openEditor('edit', JSON.stringify(res.doc, null, 2), i); }
  catch (e) { toast(msg(e), true); }
};
$('ddup').onclick = async () => {
  const i = S.sel; if (i < 0) return;
  try { const res = await call('doc/get', { ...target(), id: S.ids[i] }); delete res.doc._id; openEditor('insert', JSON.stringify(res.doc, null, 2)); }
  catch (e) { toast(msg(e), true); }
};
$('insbtn').onclick = () => {
  const tpl = {}; S.cols.forEach(c => { if (c !== '_id' && !c.includes('.')) tpl[c] = null; });
  openEditor('insert', JSON.stringify(tpl, null, 2));
};
// Delete asks twice: the first click arms the button for a few seconds.
let delT = null;
function disarmDelete() { clearTimeout(delT); const b = $('ddel'); b.classList.remove('arm'); b.title = 'Delete document'; }
$('ddel').onclick = async () => {
  const b = $('ddel'), i = S.sel; if (i < 0) return;
  if (!b.classList.contains('arm')) { b.classList.add('arm'); b.title = 'Click again to delete'; toast('Click delete again to confirm'); delT = setTimeout(disarmDelete, 3000); return; }
  disarmDelete();
  try {
    await call('doc/delete', { ...target(), id: S.ids[i] });
    S.rows[i].deleted = true; closeDetail(); rerender(applyView); toast('Document deleted');
  } catch (e) { toast(msg(e), true); }
};

