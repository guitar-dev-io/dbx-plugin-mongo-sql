/* ---------- autocomplete ---------- */
// Identifiers as the backend's MySQL-grammar parser reads them: odd names and keywords go in
// backticks, and a backtick inside the name is doubled, so no character is lost.
const qid = n => /^[A-Za-z_]\w*$/.test(n) && !SQL_KW.has(n.toLowerCase()) && !SQL_LIT.has(n.toLowerCase()) ? n : '`' + n.replace(/`/g, '``') + '`';
const qpath = p => p.split('.').map(qid).join('.');
// `FROM name` / `FROM \`odd``name\`` → the collection name.
const FROM_RE = /\b(?:from|into|update)\s+(?:dbo\.)?(?:`((?:[^`]|``)+)`|\[([^\]]+)\]|([\w.\-]+))/i;
const fromCollection = sql => { const m = sql.match(FROM_RE); return m ? (m[1] !== undefined ? m[1].replace(/``/g, '`') : m[2] !== undefined ? m[2] : m[3]) : undefined; };
// Table aliases in FROM/JOIN: `orders o`, `customers AS c`, `[order details] d` → {alias: collection}.
const NOT_ALIAS = new Set('on where join inner left right cross outer group order limit with using having set values'.split(' '));
function tableAliases(sql) {
  const out = {};
  const re = /\b(?:from|join)\s+(?:dbo\.)?(?:`((?:[^`]|``)+)`|\[([^\]]+)\]|([\w.\-]+))(?:\s+(?:as\s+)?([A-Za-z_]\w*))?/gi;
  for (const m of sql.matchAll(re)) {
    const coll = m[1] !== undefined ? m[1].replace(/``/g, '`') : m[2] !== undefined ? m[2] : m[3];
    out[coll] = coll;
    if (m[4] && !NOT_ALIAS.has(m[4].toLowerCase())) out[m[4]] = coll;
  }
  return out;
}
const FN_LIST = ['COUNT', 'SUM', 'AVG', 'MIN', 'MAX', 'ObjectId', 'ISODate', 'DATE', 'NOW', 'GETDATE', 'UUID', 'JSON', 'LOWER', 'UPPER', 'LENGTH', 'LEN',
  'CONCAT', 'SUBSTRING', 'LEFT', 'RIGHT', 'CHARINDEX', 'REPLACE', 'TRIM', 'COALESCE', 'IFNULL', 'ISNULL', 'IIF', 'ROUND', 'ABS',
  'YEAR', 'MONTH', 'DAY', 'HOUR', 'DATEADD', 'DATEDIFF', 'DATEPART', 'SIZE', 'CAST', 'CONVERT'];
const KW = ['SELECT', 'FROM', 'WHERE', 'AND', 'OR', 'NOT', 'IN', 'LIKE', 'REGEXP', 'IS NULL', 'IS NOT NULL', 'NULL', 'BETWEEN',
  'ORDER BY', 'GROUP BY', 'HAVING', 'DISTINCT', 'ASC', 'DESC', 'LIMIT', 'OFFSET', 'AS', 'TRUE', 'FALSE', 'CASE', 'WHEN', 'THEN', 'ELSE', 'END',
  'JOIN', 'INNER JOIN', 'LEFT JOIN', 'ON', 'EXISTS', 'TOP', 'OFFSET', 'FETCH NEXT',
  'INSERT INTO', 'VALUES', 'UPDATE', 'SET', 'DELETE FROM', 'COUNT(*)', ...FN_LIST];
const FN = new Set(FN_LIST);
const KIND = { field: ['F', 'field'], alias: ['A', 'alias'], coll: ['C', 'collection'], kw: ['K', 'keyword'], fn: ['ƒ', 'function'] };
const AGG_CALL = /\b(count|sum|avg|min|max)\s*\(/i;
/** Clause of the cursor: the last clause keyword before it in the statement. */
function clauseOf(head) {
  const m = [...head.matchAll(/\b(select|from|where|group\s+by|order\s+by|having|set|values|limit|offset)\b/gi)].pop();
  return m ? m[1].toLowerCase().replace(/\s+/, ' ') : null;
}
/** True when the cursor is inside COUNT( / SUM( / AVG( / MIN( / MAX(. */
function insideAggregate(head) {
  const open = [];
  for (let i = 0; i < head.length; i++) {
    if (head[i] === '(') open.push(/\b(count|sum|avg|min|max)\s*$/i.test(head.slice(0, i)));
    else if (head[i] === ')') open.pop();
  }
  return open.includes(true);
}
/**
 * Columns a grouped query outputs (the backend projects only these and the aggregates):
 * GROUP BY's columns, or none for an aggregate without GROUP BY. Undefined when not grouped.
 */
function groupColumns(stmt) {
  const g = stmt.match(/\bgroup\s+by\s+([\s\S]*?)(?=\b(?:order\s+by|having|limit|offset)\b|$)/i);
  if (g) return g[1].split(',').map(c => c.trim().replace(/`((?:[^`]|``)*)`/g, (_, x) => x.replace(/``/g, '`'))).filter(Boolean);
  const list = (stmt.match(/\bselect\s+([\s\S]*?)\bfrom\b/i) || [])[1] || '';
  return AGG_CALL.test(list) ? [] : undefined;
}
const selectAliases = stmt => [...(((stmt.match(/\bselect\s+([\s\S]*?)\bfrom\b/i) || [])[1] || '').matchAll(/\bas\s+([A-Za-z_]\w*)/gi))].map(m => m[1]);
const AC = { open: false, items: [], i: 0, ctx: null, mirror: null };
const fieldCache = {};
const fcKey = coll => connectionId + '/' + $('db').value + '/' + coll;
function walkFields(o, prefix, set, depth) {
  for (const k in o) {
    const p = prefix + k, v = o[k]; set.add(p);
    if (v && typeof v === 'object' && !Array.isArray(v) && depth < 3) { const ks = Object.keys(v); if (ks.length && ks[0][0] !== '$') walkFields(v, p + '.', set, depth + 1); }
  }
}
// Mongo has no schema: sample documents to learn field names (cached per db/collection).
function fieldsFor(coll) {
  const key = fcKey(coll);
  if (Array.isArray(fieldCache[key])) return fieldCache[key];
  if (!fieldCache[key] && connectionId) {
    fieldCache[key] = call('sql/execute', { sql: `SELECT * FROM ${qid(coll)} LIMIT 100`, database: $('db').value })
      .then(r => { const set = new Set(); r.rows.forEach(row => walkFields(row, '', set, 0)); fieldCache[key] = [...set]; if (AC.open) acUpdate(AC.force); })
      .catch(() => { fieldCache[key] = []; });
  }
  return [];
}
function acContext() {
  const v = sqlEl.value, pos = sqlEl.selectionStart;
  const tok = v.slice(0, pos).match(/[\w.$]*$/)[0], start = pos - tok.length;
  const stStart = v.lastIndexOf(';', start - 1) + 1; let stEnd = v.indexOf(';', pos); if (stEnd < 0) stEnd = v.length;
  const head = v.slice(stStart, start);
  const prev = ((head.match(/(\w+)\s+$/) || [])[1] || '').toUpperCase();
  const stmt = v.slice(stStart, start) + v.slice(pos, stEnd);
  const coll = fromCollection(stmt);
  return { tok, start, pos, prev, coll, tables: tableAliases(stmt), clause: clauseOf(head), groupCols: groupColumns(stmt), inAgg: insideAggregate(head), aliases: selectAliases(stmt) };
}
function acItems(ctx) {
  const t = ctx.tok.toLowerCase(); let items = [];
  if (ctx.prev === 'FROM' || ctx.prev === 'JOIN' || ctx.prev === 'INTO' || ctx.prev === 'UPDATE') items = S.allColls.map(n => ({ t: n, ins: qid(n), k: 'coll' }));
  else {
    // A grouped query outputs only its group columns and aggregates: in SELECT and ORDER BY
    // (outside an aggregate call) any other field would come back empty or sort on nothing.
    const restricted = ctx.groupCols && !ctx.inAgg && (ctx.clause === 'select' || ctx.clause === 'order by');
    const dot = ctx.tok.indexOf('.'), alias = dot > 0 ? ctx.tok.slice(0, dot) : null;
    if (alias && ctx.tables[alias]) {
      // `o.` → fields of the table aliased o
      fieldsFor(ctx.tables[alias]).forEach(f => { const t = alias + '.' + f; if (!restricted || ctx.groupCols.includes(t)) items.push({ t, ins: alias + '.' + qpath(f), k: 'field' }); });
    } else {
      if (ctx.coll) fieldsFor(ctx.coll).forEach(f => { if (!restricted || ctx.groupCols.includes(f)) items.push({ t: f, ins: qpath(f), k: 'field' }); });
      Object.keys(ctx.tables).forEach(a => { if (a !== ctx.tables[a] || Object.keys(ctx.tables).length > 1) items.push({ t: a, ins: a + '.', k: 'alias' }); });
    }
    if (ctx.groupCols && ctx.clause === 'order by') ctx.aliases.forEach(a => items.push({ t: a, ins: a, k: 'alias' }));
    const lower = ctx.tok && ctx.tok === ctx.tok.toLowerCase();
    KW.forEach(w => { const s = lower ? w.toLowerCase() : w; items.push(FN.has(w) ? { t: s, ins: s + '(', k: 'fn' } : { t: s, ins: s + ' ', k: 'kw' }); });
  }
  if (!t) return items.slice(0, 80);
  const pre = [], sub = [];
  items.forEach(i => { const x = i.t.toLowerCase(); if (x === t) return; if (x.startsWith(t)) pre.push(i); else if (x.includes(t)) sub.push(i); });
  return pre.concat(sub).slice(0, 80);
}
function caretXY() {
  const m = AC.mirror || (AC.mirror = document.body.appendChild(el('div'))), cs = getComputedStyle(sqlEl);
  m.style.cssText = 'position:absolute;visibility:hidden;top:0;left:-9999px;white-space:pre;overflow:hidden';
  ['fontFamily', 'fontSize', 'fontWeight', 'lineHeight', 'letterSpacing', 'tabSize', 'paddingTop', 'paddingLeft', 'paddingRight', 'boxSizing'].forEach(p => m.style[p] = cs[p]);
  m.style.width = sqlEl.clientWidth + 'px';
  m.textContent = sqlEl.value.slice(0, AC.ctx.start);
  const s = el('span', null, '​'); m.append(s);
  const a = sqlEl.getBoundingClientRect(), b = sqlEl.closest('.editor').getBoundingClientRect();
  return { x: s.offsetLeft - sqlEl.scrollLeft + a.left - b.left, y: s.offsetTop - sqlEl.scrollTop + a.top - b.top + s.offsetHeight };
}
function acUpdate(force) {
  const ctx = acContext();
  AC.force = force;
  if (!ctx.tok && !force && !['FROM', 'JOIN', 'INTO', 'UPDATE'].includes(ctx.prev)) return acClose();
  const items = acItems(ctx);
  if (!items.length) return acClose();
  AC.items = items; AC.ctx = ctx; AC.i = 0; AC.open = true;
  const box = $('ac'); box.textContent = '';
  const t = ctx.tok.toLowerCase();
  items.forEach((it, i) => {
    const row = el('div', 'ai' + (i === 0 ? ' on' : ''));
    const [ic, kd] = KIND[it.k];
    row.append(el('span', 'ic ' + it.k, ic));
    const nm = el('span', 'nm'), at = t ? it.t.toLowerCase().indexOf(t) : -1;
    if (at >= 0) { nm.append(it.t.slice(0, at), el('b', null, it.t.slice(at, at + t.length)), it.t.slice(at + t.length)); } else nm.textContent = it.t;
    nm.title = it.t; row.append(nm, el('span', 'kd', kd));
    row.onmousedown = e => { e.preventDefault(); acAccept(i); };
    box.append(row);
  });
  if (ctx.coll && ctx.prev !== 'FROM' && !Array.isArray(fieldCache[fcKey(ctx.coll)])) box.append(el('div', 'hint', `Loading fields of ${ctx.coll}…`));
  box.hidden = false;
  const { x, y } = caretXY(), ed = sqlEl.closest('.editor');
  box.style.left = Math.max(0, Math.min(x - 8, ed.clientWidth - box.offsetWidth - 4)) + 'px';
  box.style.top = y + 4 + 'px';
}
function acMove(d) {
  const rows = $('ac').querySelectorAll('.ai');
  rows[AC.i].classList.remove('on'); AC.i = (AC.i + d + rows.length) % rows.length;
  rows[AC.i].classList.add('on'); rows[AC.i].scrollIntoView({ block: 'nearest' });
}
function acAccept(i) {
  const it = AC.items[i], { start, pos } = acContext(); acClose(); if (!it) return;
  sqlEl.focus(); sqlEl.setSelectionRange(start, pos);
  if (!document.execCommand('insertText', false, it.ins)) sqlEl.setRangeText(it.ins, start, pos, 'end');
  syncGutter(); saveSql();
}
function acClose() { AC.open = false; AC.force = false; $('ac').hidden = true; }

