/* ---------- sidebar ---------- */
const collIcon = '<svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 10h18M9 10v10"/></svg>';
let active = null;
const CHEV = '<svg width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.6"><path d="m9 6 6 6-6 6"/></svg>';
const DBIC = '<svg class="db" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><ellipse cx="12" cy="5" rx="8" ry="3"/><path d="M4 5v14c0 1.7 3.6 3 8 3s8-1.3 8-3V5M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3"/></svg>';
function renderCrumb() {
  const c = $('crumb'); c.innerHTML = DBIC; c.append(el('b', null, $('db').value || '—'));
  if (active) { c.insertAdjacentHTML('beforeend', CHEV + collIcon); c.append(el('b', null, active)); }
}
function markActive(n) { active = n; document.querySelectorAll('.coll').forEach(x => x.classList.toggle('active', x.dataset.n === n)); renderCrumb(); }
function renderColls() {
  const f = $('cfilter').value.trim().toLowerCase(), box = $('colls'); box.textContent = '';
  const list = S.allColls.filter(n => n.toLowerCase().includes(f));
  $('ccount').textContent = f ? `${list.length} / ${S.allColls.length}` : String(S.allColls.length || 0);
  if (!list.length) { box.append(el('div', 'side-empty', S.allColls.length ? `No collection matches “${f}”` : 'This database has no collections')); return; }
  list.forEach(n => {
    const d = el('div', 'coll' + (n === active ? ' active' : '')); d.dataset.n = n; d.title = n;
    d.innerHTML = collIcon;
    const label = el('span'), at = f ? n.toLowerCase().indexOf(f) : -1;
    if (at >= 0) label.append(n.slice(0, at), el('mark', null, n.slice(at, at + f.length)), n.slice(at + f.length)); else label.textContent = n;
    d.append(label);
    d.onclick = () => { setSql(`SELECT * FROM ${qid(n)} LIMIT 100`); run(); };
    box.append(d);
  });
}
$('cfilter').oninput = renderColls;
async function loadCollections() {
  store.set('db', $('db').value);
  $('colls').textContent = ''; for (let i = 0; i < 6; i++) $('colls').append(el('div', 'skel'));
  renderCrumb();
  try { S.allColls = (await call('mongo/collections', { database: $('db').value })).collections || []; renderColls(); if (!S.plan) showEmpty(); }
  catch (e) { S.allColls = []; renderColls(); showError(e); }
}
$('refresh').onclick = () => { for (const k in fieldCache) delete fieldCache[k]; loadCollections(); };
// Restores what the user had last time: result tab, display options, editor height.
function applyPrefs() {
  S.tab = store.get('tab', 'table'); Object.assign(DISP, store.get('disp', {})); applyEditorH();
}
async function init() {
  setConn('', 'Connecting…');
  let r;
  try { r = await call('mongo/databases'); } catch (e) { setConn('err', 'Not connected'); throw e; }
  setConn('ok', 'Connected');
  const sel = $('db'); sel.textContent = '';
  r.databases.forEach(n => { const o = el('option', null, n); o.value = n; sel.append(o); });
  const saved = store.get('db', null);
  sel.value = saved && r.databases.includes(saved) ? saved : (r.current || r.databases[0] || '');
  sel.onchange = () => { active = null; loadCollections(); };
  const s = store.get('sql', ''); if (s) setSql(s);
  await loadCollections();
}

syncGutter(); renderCrumb(); showEmpty();
if (!bridge) { setConn('err', 'Host bridge unavailable'); showError('DBX Host Bridge unavailable'); }
else {
  const start = () => { connectionId = bridge.context && bridge.context.connectionId; if (connectionId) store.load().catch(() => {}).then(() => { applyPrefs(); return init(); }).catch(showError); };
  bridge.ready.then(start, showError); bridge.onContext && bridge.onContext(start);
}
