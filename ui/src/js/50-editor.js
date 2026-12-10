/* ---------- editor ---------- */
const sqlEl = $('sql');
const SQL_KW = new Set('select from where and or not in is like ilike regexp between order group by asc desc limit offset as distinct having join inner left right outer on union all case when then else end exists insert into values update set delete top cross using fetch next rows only'.split(' '));
const SQL_LIT = new Set(['null', 'true', 'false']);
const escHtml = s => s.replace(/[&<>]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;' }[c]));
const SQL_TOKEN = /(--[^\n]*|\/\*[\s\S]*?(?:\*\/|$))|('(?:[^'\\]|\\.|'')*'?|"(?:[^"\\]|\\.)*"?)|(`[^`]*`?)|(\b\d+(?:\.\d+)?\b)|([A-Za-z_$][\w$]*)(\s*\()?|([<>=!]=?|<>|[*,;()+\-/%])/g;
function highlightSql(src) {
  let out = '', last = 0, m;
  SQL_TOKEN.lastIndex = 0;
  while ((m = SQL_TOKEN.exec(src))) {
    out += escHtml(src.slice(last, m.index)); last = SQL_TOKEN.lastIndex;
    const [all, com, str, bq, num, word, paren, op] = m, wrap = (c, t) => `<span class="t-${c}">${escHtml(t)}</span>`;
    if (com) out += wrap('com', com);
    else if (str) out += wrap('str', str);
    else if (bq) out += wrap('id', bq);
    else if (num) out += wrap('num', num);
    else if (word) {
      const w = word.toLowerCase(), afterDot = src[m.index - 1] === '.';
      out += !afterDot && SQL_KW.has(w) ? wrap('kw', word) : !afterDot && SQL_LIT.has(w) ? wrap('lit', word) : paren ? wrap('fn', word) : escHtml(word);
      if (paren) out += escHtml(paren);
    } else if (op) out += wrap('op', op);
    else out += escHtml(all);
  }
  return out + escHtml(src.slice(last)) + '\n';
}
function syncGutter() {
  const n = sqlEl.value.split('\n').length;
  if ($('gutter').dataset.n != n) { $('gutter').textContent = Array.from({ length: n }, (_, i) => i + 1).join('\n'); $('gutter').dataset.n = n; }
  if ($('hl').dataset.v !== sqlEl.value) { $('hl').innerHTML = highlightSql(sqlEl.value); $('hl').dataset.v = sqlEl.value; }
  $('gutter').scrollTop = sqlEl.scrollTop; $('hl').scrollTop = sqlEl.scrollTop; $('hl').scrollLeft = sqlEl.scrollLeft;
}
// Clause keywords start a new line, AND/OR are indented, keywords upper-cased; strings/comments untouched.
function formatSql(src) {
  const saved = [];
  let s = src.replace(/--[^\n]*\n?|\/\*[\s\S]*?\*\/|'(?:[^'\\]|\\.|'')*'|"(?:[^"\\]|\\.)*"|`[^`]*`/g, x => `\u0000${saved.push(x) - 1}\u0000`);
  s = s.split(';').map(stmt => {
    let t = stmt.replace(/\s+/g, ' ').trim();
    if (!t) return '';
    t = t.replace(/(?<![.\w$])([A-Za-z_]+)(?![\w$])/g, w => SQL_KW.has(w.toLowerCase()) || SQL_LIT.has(w.toLowerCase()) ? w.toUpperCase() : w);
    t = t.replace(/ (FROM|WHERE|GROUP BY|ORDER BY|HAVING|LIMIT|OFFSET|SET|VALUES|(?:(?:INNER|LEFT|RIGHT)(?: OUTER)? )?JOIN)(?= |$)/g, '\n$1');
    t = t.replace(/ (AND|OR) /g, (x, w, i) => /BETWEEN \S+$/.test(t.slice(0, i)) ? x : `\n  ${w} `);
    return t;
  }).filter(Boolean).join(';\n\n') + (/;\s*$/.test(src) ? ';' : '');
  return s.replace(/\u0000(\d+)\u0000/g, (_, i) => saved[+i]);
}
function formatEditor() {
  const f = formatSql(sqlEl.value); if (f === sqlEl.value) return;
  sqlEl.focus(); sqlEl.select();
  if (!document.execCommand('insertText', false, f)) sqlEl.value = f;
  syncGutter(); saveSql();
}
$('fmt').onclick = formatEditor;
function setSql(q) { sqlEl.value = q; syncGutter(); saveSql(); }
function saveSql() { if (connectionId) store.set('sql:' + connectionId, sqlEl.value); }
sqlEl.addEventListener('input', e => {
  syncGutter(); saveSql();
  const typed = e.inputType === 'insertText' && e.data;
  if (typed && /[\w.$]$/.test(e.data)) acUpdate();
  else if (typed === ' ' && /\b(from|join|into|update)\s$/i.test(sqlEl.value.slice(0, sqlEl.selectionStart))) acUpdate();
  else if (AC.open && e.inputType && e.inputType.startsWith('delete')) acUpdate();
  else acClose();
});
sqlEl.addEventListener('scroll', () => { syncGutter(); acClose(); });
sqlEl.addEventListener('blur', () => setTimeout(acClose, 120));
sqlEl.addEventListener('click', acClose);
sqlEl.addEventListener('keydown', e => {
  if (AC.open) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); acMove(e.key === 'ArrowDown' ? 1 : -1); return; }
    if ((e.key === 'Enter' && !e.ctrlKey && !e.metaKey) || e.key === 'Tab') { e.preventDefault(); acAccept(AC.i); return; }
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); acClose(); return; }
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight' || e.key === 'Home' || e.key === 'End') acClose();
  }
  if (e.ctrlKey && (e.key === ' ' || e.code === 'Space')) { e.preventDefault(); acUpdate(true); return; }
  if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') { e.preventDefault(); run(); return; }
  if (e.shiftKey && e.altKey && e.code === 'KeyF') { e.preventDefault(); formatEditor(); return; }
  if (e.key === 'Tab' && !e.shiftKey) { e.preventDefault(); document.execCommand('insertText', false, '  '); }
});
function currentSql() {
  const { selectionStart: a, selectionEnd: b, value } = sqlEl;
  let s = a !== b ? value.slice(a, b) : value;
  if (a === b && s.includes(';')) { // run the statement under the cursor (or the last one before it)
    const blank = t => !t.replace(/--[^\n]*|\/\*[\s\S]*?\*\//g, '').trim();
    const parts = []; let from = 0;
    for (const seg of value.split(';')) { parts.push({ from, to: from + seg.length, seg }); from += seg.length + 1; }
    let k = parts.findIndex(p => a <= p.to);
    while (k > 0 && blank(parts[k].seg)) k--;
    s = parts[k].seg;
  }
  return s.trim().replace(/;\s*$/, '');
}

