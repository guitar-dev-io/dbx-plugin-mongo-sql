/* ---------- saved queries ---------- */
// [{ name, sql }], kept per connection. Saving under an existing name replaces that query.
const savedList = () => store.get('saved', []);
function askName(initial, title = 'Save query') {
  return new Promise(resolve => {
    const back = el('div', 'modal'), box = el('div', 'mbox small'), head = el('div', 'mhead');
    head.append(el('b', null, title));
    const row = el('div', 'mrow'), inp = el('input'); inp.value = initial; inp.placeholder = 'Name'; inp.spellcheck = false;
    row.append(el('label', null, 'Name'), inp);
    const foot = el('div', 'dfoot'), cancel = el('button', 'ghost', 'Cancel'), ok = el('button', 'acc', 'Save');
    foot.append(el('span', 'msg'), cancel, ok); box.append(head, row, foot); back.append(box); document.body.append(back);
    const done = v => { back.remove(); resolve(v); };
    cancel.onclick = () => done(null); ok.onclick = () => done(inp.value.trim() || null);
    back.addEventListener('keydown', e => { e.stopPropagation(); if (e.key === 'Enter') { e.preventDefault(); ok.click(); } else if (e.key === 'Escape') cancel.click(); });
    inp.focus(); inp.select();
  });
}
async function saveCurrentQuery() {
  const q = sqlEl.value.trim(); if (!q) { toast('Nothing to save', true); return; }
  const list = savedList(), same = list.find(x => x.sql === q);
  const guess = same ? same.name : (fromCollection(q) ? fromCollection(q) + ' · ' : '') + q.replace(/\s+/g, ' ').slice(0, 30);
  const name = await askName(guess); if (!name) return;
  const next = list.filter(x => x.name !== name); next.unshift({ name, sql: q });
  store.set('saved', next); toast(`Saved “${name}”`);
}
$('savebtn').onclick = saveCurrentQuery;
$('savedbtn').onclick = e => {
  e.stopPropagation(); $('hist').hidden = true;
  const p = $('saved'); if (!p.hidden) { p.hidden = true; return; }
  const draw = () => {
    p.textContent = ''; p.append(el('div', 'ph', 'Saved queries'));
    const list = savedList();
    if (!list.length) p.append(el('div', 'none', 'Nothing saved yet. Use Save in the toolbar.'));
    list.forEach(q => {
      const it = el('div', 'it sv'), name = el('b', null, q.name), prev = el('span', 'mut', q.sql.replace(/\s+/g, ' ')), del = el('button', 'ghost icon', '✕');
      it.title = q.sql; del.title = 'Delete';
      it.append(name, prev, del);
      it.onclick = () => { setSql(q.sql); p.hidden = true; sqlEl.focus(); };
      del.onclick = ev => { ev.stopPropagation(); store.set('saved', savedList().filter(x => x.name !== q.name)); draw(); };
      p.append(it);
    });
  };
  draw(); p.hidden = false;
};
document.addEventListener('click', e => { if (!e.target.closest('#saved')) $('saved').hidden = true; });
document.addEventListener('keydown', e => { if (e.key === 'Escape') $('saved').hidden = true; });
document.addEventListener('keydown', e => { if ((e.metaKey || e.ctrlKey) && !e.shiftKey && e.key.toLowerCase() === 's' && e.target === sqlEl) { e.preventDefault(); saveCurrentQuery(); } });
