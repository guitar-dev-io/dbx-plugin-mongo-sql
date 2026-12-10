/* ---------- history ---------- */
function pushHistory(q) { const h = store.get('history', []).filter(x => x !== q); h.unshift(q); store.set('history', h.slice(0, 40)); }
$('histbtn').onclick = e => {
  e.stopPropagation();
  const p = $('hist'); if (!p.hidden) { p.hidden = true; return; }
  p.textContent = '';
  const h = store.get('history', []);
  p.append(el('div', 'ph', 'Recent queries'));
  if (!h.length) p.append(el('div', 'none', 'No queries yet'));
  h.forEach(q => { const it = el('div', 'it', q.replace(/\s+/g, ' ')); it.title = q; it.onclick = () => { setSql(q); p.hidden = true; sqlEl.focus(); }; p.append(it); });
  p.hidden = false;
};
document.addEventListener('click', e => { if (!e.target.closest('#hist')) $('hist').hidden = true; });
document.addEventListener('keydown', e => { if (e.key === 'Escape') { $('hist').hidden = true; closeDetail(); } });

/* ---------- splitter ---------- */
let applyEditorH = () => {};
(() => {
  const ed = document.querySelector('.editor'), sp = $('split');
  applyEditorH = () => { ed.style.height = store.get('editorH', 160) + 'px'; }; applyEditorH();
  sp.onmousedown = e => {
    e.preventDefault(); sp.classList.add('drag');
    const y0 = e.clientY, h0 = ed.offsetHeight;
    const mv = ev => { ed.style.height = Math.max(70, Math.min(window.innerHeight - 160, h0 + ev.clientY - y0)) + 'px'; };
    const up = () => { sp.classList.remove('drag'); removeEventListener('mousemove', mv); removeEventListener('mouseup', up); store.set('editorH', ed.offsetHeight); };
    addEventListener('mousemove', mv); addEventListener('mouseup', up);
  };
})();

