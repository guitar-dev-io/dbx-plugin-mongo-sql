/* ---------- run ---------- */
async function run() {
  const q = currentSql();
  if (!q || S.running) return;
  S.running = true; $('run').disabled = true; $('runlbl').textContent = 'Running';
  $('runic').style.display = 'none';
  const sp = el('span', 'spin'); $('run').prepend(sp);
  setStat(['Running…']);
  const t0 = performance.now();
  try {
    const r = await call('sql/execute', { sql: q, database: $('db').value });
    S.lastSql = q; S.lastDb = $('db').value;
    pushHistory(q);
    if (r.message !== undefined && r.affected !== undefined) { delete fieldCache[fcKey(r.plan.collection)]; showWrite(r, performance.now() - t0); }
    else load(r, performance.now() - t0);
    markActive(fromCollection(q) || null);
  } catch (e) { setStat([fmtMs(performance.now() - t0) + ' · failed']); S.plan = null; showError(e); }
  finally { S.running = false; $('run').disabled = false; $('runlbl').textContent = 'Run'; sp.remove(); $('runic').style.display = ''; }
}
$('run').onclick = run;

