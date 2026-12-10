/* ---------- value dialog: edit one field as JSON, and change its data type ---------- */
const VTYPES = [
  ['auto', 'Keep stored type'], ['json', 'Object / Array (JSON)'], ['string', 'String'], ['int32', 'Int32'], ['int64', 'Int64 (Long)'],
  ['double', 'Double'], ['decimal', 'Decimal128'], ['bool', 'Boolean'], ['date', 'Date'], ['oid', 'ObjectId'], ['null', 'Null'],
];
const KIND_TYPE = { str: 'string', num: 'auto', true: 'bool', false: 'bool', date: 'date', oid: 'oid', null: 'null', miss: 'null', json: 'json' };
// The text typed for a type, as Extended JSON for the backend (which stores it as that BSON type).
function typedValue(type, c, text) {
  const t = text.trim();
  const whole = /^-?\d+$/;
  switch (type) {
    case 'auto': return editValue(c, text);
    case 'json': JSON.parse(t); return t;
    case 'string': return JSON.stringify(text);
    case 'int32': if (!whole.test(t) || Math.abs(+t) > 2147483647) throw new Error('Not an Int32 (whole number within ±2147483647)'); return JSON.stringify({ $numberInt: t });
    case 'int64': if (!whole.test(t)) throw new Error('Not a whole number'); return JSON.stringify({ $numberLong: t });
    case 'double': if (t === '' || !isFinite(+t)) throw new Error('Not a number'); return JSON.stringify({ $numberDouble: String(+t) });
    case 'decimal': if (!/^-?\d+(\.\d+)?([eE][+-]?\d+)?$/.test(t)) throw new Error('Not a decimal number'); return JSON.stringify({ $numberDecimal: t });
    case 'bool': if (t !== 'true' && t !== 'false') throw new Error('Type true or false'); return t;
    case 'date': { const d = parseWhen(t); if (!d) throw new Error('Not a date: use 2024-03-01 17:00:00 (local) or an ISO time with Z'); return JSON.stringify({ $date: d.toISOString() }); }
    case 'oid': if (!/^[0-9a-fA-F]{24}$/.test(t)) throw new Error('An ObjectId is 24 hex characters'); return JSON.stringify({ $oid: t });
    case 'null': return 'null';
  }
}
function openValueDialog(td) {
  if (S.editing || document.getElementById('vdlg')) return;
  const i = +td.parentNode.dataset.i, j = td.cellIndex - 1, r = S.rows[i], c = r.cells[j], col = S.cols[j];
  const raw = r.row[col];
  const init = c.k === 'json' ? JSON.stringify(raw, null, 2) : editText(c, raw);
  const back = el('div', 'modal'), box = el('div', 'mbox'), head = el('div', 'mhead');
  back.id = 'vdlg';
  const idc = r.row._id !== undefined ? norm(r.row._id) : null;
  const closeX = el('button', 'ghost icon', '✕'); closeX.title = 'Close (Esc)';
  head.append(el('b', null, 'Edit Value' + (idc ? ` - _id: ${idc.k === 'str' ? JSON.stringify(idc.t) : idc.t}` : '')), el('span', 'sp'), closeX);
  const sel = el('select'); VTYPES.forEach(([v, l]) => { const o = el('option', null, l); o.value = v; sel.append(o); });
  sel.value = KIND_TYPE[c.k] || 'auto'; sel.title = 'Data type to store';
  const field = el('input'); field.value = col; field.readOnly = true;
  const form = el('div', 'mform');
  const line = (label, node) => { form.append(el('label', null, label), node); };
  line('Parent', el('b', 'parent', col.includes('.') ? '{' + col.split('.').slice(0, -1).join('.') + '}' : '{document}'));
  line('Field', field);
  line('Type', sel);
  const ta = el('textarea'); ta.value = init; ta.spellcheck = false;
  line('Value', ta); form.lastChild.classList.add('grow'); form.children[form.children.length - 2].classList.add('vtop');
  const scope = el('select');
  [['one', 'Current document only'], ['all', 'All documents in collection'], ['has', 'All documents in collection that have this field'], ['missing', 'All documents in collection that do not have this field']]
    .forEach(([v, l]) => { const o = el('option', null, l); o.value = v; scope.append(o); });
  line('Apply to', scope);
  const hint = el('div', 'hint'), foot = el('div', 'dfoot'), m = el('span', 'msg');
  const cancel = el('button', 'ghost', 'Cancel'), save = el('button', 'acc', 'Save');
  foot.append(m, cancel, save); box.append(head, form, hint, foot); back.append(box); document.body.append(back);
  closeX.onclick = () => back.remove();
  const hints = {
    auto: 'Keeps the type already stored (numbers stay numbers, dates stay dates).', json: 'Extended JSON, e.g. {"at": {"$date": "2024-03-01T00:00:00Z"}, "n": {"$numberLong": "5"}}.',
    string: 'Stored exactly as typed.', bool: 'true or false.', date: 'Local time (2024-03-01 17:00:00) or ISO with Z.', oid: '24 hex characters.', null: 'Stores null.',
  };
  const sync = () => { ta.disabled = sel.value === 'null'; hint.textContent = (hints[sel.value] || 'Stored as ' + sel.options[sel.selectedIndex].text + '.') + '  ⌘↵ to save, Esc to cancel.'; };
  let prev = sel.value;
  sel.onchange = () => {
    disarm();
    // carry the text across where it has an obvious meaning
    if (sel.value === 'bool') ta.value = /^(false|0|)$/i.test(ta.value.trim()) ? 'false' : 'true';
    else if (sel.value === 'json' && prev !== 'json' && ta.value.trim() && !/^[\[{]/.test(ta.value.trim())) { try { JSON.parse(ta.value); } catch { ta.value = JSON.stringify(ta.value); } }
    else if (prev === 'json' && sel.value !== 'json') { try { const v = JSON.parse(ta.value); if (typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean') ta.value = String(v); } catch {} }
    prev = sel.value; m.textContent = ''; sync();
  };
  const close = () => back.remove();
  const submit = async () => {
    let value;
    if (scope.value !== 'one' && sel.value === 'auto') { m.className = 'msg'; m.textContent = 'Pick an explicit type to apply to several documents'; return; }
    try { value = typedValue(sel.value, c, ta.value); } catch (e) { m.className = 'msg'; m.textContent = msg(e); return; }
    if (scope.value !== 'one') return submitMany(value);
    save.disabled = true; m.className = 'msg ok'; m.textContent = 'Saving…';
    try {
      const res = await call('doc/set', { ...target(), id: S.ids[i], path: col, value, keepType: sel.value === 'auto' });
      close(); replaceRow(i, res.doc); toast(`Saved ${col}`); if (S.sel === i) openDetail(i);
    } catch (e) { m.className = 'msg'; m.textContent = 'Not saved: ' + msg(e); m.title = msg(e); save.disabled = false; }
  };
  // Several documents: count first, ask for a second click, then update and reload the query.
  let armed = null;
  const disarm = () => { armed = null; save.textContent = 'Save'; save.classList.remove('danger'); };
  scope.onchange = () => { disarm(); m.textContent = ''; };
  const submitMany = async value => {
    const base = { ...target(), id: S.ids[i], path: col, value, scope: scope.value };
    try {
      if (armed !== value + scope.value) {
        save.disabled = true; m.className = 'msg ok'; m.textContent = 'Counting…';
        const n = (await call('doc/set', { ...base, dryRun: true })).matched;
        save.disabled = false;
        if (!n) { m.className = 'msg'; m.textContent = 'No document matches'; return; }
        armed = value + scope.value; save.textContent = `Update ${nf(n)} document${n === 1 ? '' : 's'}`; save.classList.add('danger');
        m.className = 'msg'; m.textContent = `This changes “${col}” in ${nf(n)} document${n === 1 ? '' : 's'}. Click again to confirm.`;
        return;
      }
      save.disabled = true; m.className = 'msg ok'; m.textContent = 'Updating…';
      const r = await call('doc/set', base);
      close(); toast(`Updated ${nf(r.modified)} of ${nf(r.matched)} documents`);
      S.editing = null; await run();
    } catch (e) { m.className = 'msg'; m.textContent = 'Not saved: ' + msg(e); save.disabled = false; disarm(); }
  };
  cancel.onclick = close; save.onclick = submit;
  back.addEventListener('keydown', e => {
    e.stopPropagation();
    if ((e.metaKey || e.ctrlKey) && (e.key === 'Enter' || e.key.toLowerCase() === 's')) { e.preventDefault(); submit(); }
    else if (e.key === 'Escape') { e.preventDefault(); close(); }
    else if (e.key === 'Tab' && e.target === ta) { e.preventDefault(); document.execCommand('insertText', false, '  '); }
  });
  sync(); ta.focus();
}
