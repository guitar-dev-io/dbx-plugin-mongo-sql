/* ---------- plan -> mongosh command ---------- */
const IDENT = /^[A-Za-z_$][\w$]*$/;
// Extended JSON value -> mongosh source. Short values stay on one line.
function shVal(v, ind = '') {
  if (v === null || v === undefined) return 'null';
  if (typeof v === 'string') return JSON.stringify(v);
  if (typeof v !== 'object') return String(v);
  if (Array.isArray(v)) {
    if (!v.length) return '[]';
    const items = v.map(x => shVal(x, ind + '  ')), flat = '[' + items.join(', ') + ']';
    return flat.length <= 76 && !flat.includes('\n') ? flat : '[\n' + items.map(x => ind + '  ' + x).join(',\n') + '\n' + ind + ']';
  }
  const ks = Object.keys(v);
  if (ks.length === 1 || (ks.length && ks[0][0] === '$')) {
    if ('$oid' in v) return `ObjectId("${v.$oid}")`;
    if ('$date' in v) { const d = new Date(typeof v.$date === 'object' ? Number(v.$date.$numberLong) : v.$date); return isNaN(d) ? JSON.stringify(v.$date) : `ISODate("${d.toISOString()}")`; }
    if ('$numberLong' in v) return `NumberLong("${v.$numberLong}")`;
    if ('$numberInt' in v) return `NumberInt(${v.$numberInt})`;
    if ('$numberDouble' in v) return String(v.$numberDouble);
    if ('$numberDecimal' in v) return `NumberDecimal("${v.$numberDecimal}")`;
    if ('$uuid' in v) return `UUID("${v.$uuid}")`;
    if ('$binary' in v) return v.$binary.subType === '04' ? `UUID("${uuid(v.$binary.base64)}")` : `BinData(${parseInt(v.$binary.subType, 16)}, "${v.$binary.base64}")`;
    if ('$regularExpression' in v) return `/${v.$regularExpression.pattern}/${v.$regularExpression.options}`;
    if ('$timestamp' in v) return `Timestamp(${v.$timestamp.t}, ${v.$timestamp.i})`;
    if ('$minKey' in v) return 'MinKey()';
    if ('$maxKey' in v) return 'MaxKey()';
  }
  if (!ks.length) return '{}';
  const items = ks.map(k => (IDENT.test(k) ? k : JSON.stringify(k)) + ': ' + shVal(v[k], ind + '  ')), flat = '{ ' + items.join(', ') + ' }';
  return flat.length <= 76 && !flat.includes('\n') ? flat : '{\n' + items.map(x => ind + '  ' + x).join(',\n') + '\n' + ind + '}';
}
function shCommand(p) {
  const db = p.database ? `db.getSiblingDB(${JSON.stringify(p.database)})` : 'db';
  const coll = IDENT.test(p.collection) ? `${db}.${p.collection}` : `${db}.getCollection(${JSON.stringify(p.collection)})`;
  const one = p.multi === false;
  switch (p.kind) {
    case 'find': {
      let s = `${coll}.find(${shVal(p.filter || {})}${p.projection ? ', ' + shVal(p.projection) : ''})`;
      if (p.sort) s += `\n  .sort(${shVal(p.sort, '  ')})`;
      if (p.skip) s += `\n  .skip(${p.skip})`;
      if (p.limit) s += `\n  .limit(${p.limit})`;
      return s;
    }
    case 'aggregate': return `${coll}.aggregate(${shVal(p.pipeline || [], '')})`;
    case 'insert': return p.documents.length === 1 ? `${coll}.insertOne(${shVal(p.documents[0])})` : `${coll}.insertMany(${shVal(p.documents)})`;
    case 'update': return `${coll}.${one ? 'updateOne' : 'updateMany'}(\n  ${shVal(p.filter || {}, '  ')},\n  ${shVal(p.update, '  ')}\n)`;
    case 'delete': return `${coll}.${one ? 'deleteOne' : 'deleteMany'}(${shVal(p.filter || {})})`;
    default: return `// unsupported: ${p.kind}`;
  }
}
function shellText(p) {
  const parts = [];
  (p.subqueries || []).forEach((q, i) => parts.push(`// subquery ${i + 1}: runs first, its values feed the main query\n` + shellText(q)));
  parts.push(shCommand(p));
  return parts.join('\n\n');
}
function shHtml(text) {
  const esc = x => x.replace(/[&<>]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;' }[c]));
  return esc(text).replace(/(\/\/[^\n]*)|("(?:[^"\\\n]|\\.)*")(\s*:)?|\b(ObjectId|ISODate|NumberLong|NumberInt|NumberDecimal|UUID|BinData|Timestamp|MinKey|MaxKey)\b|\b(db)\b|(-?\b\d+(?:\.\d+)?\b)|\b(true|false|null)\b|(?<=[{,]\s*)([A-Za-z_$][\w$]*)(?=\s*:)/g,
    (m, cm, str, colon, fn, dbw, num, kw, key) =>
      cm ? `<span class="j-c">${cm}</span>` : str ? (colon ? `<span class="j-k">${str}</span>${colon}` : `<span class="j-s">${str}</span>`) :
      fn ? `<span class="j-o">${fn}</span>` : dbw ? `<span class="j-k">${dbw}</span>` : num ? `<span class="j-n">${num}</span>` :
      kw ? `<span class="j-b">${kw}</span>` : `<span class="j-k">${key}</span>`);
}
function renderShell(plan) {
  const d = $('res'); d.textContent = '';
  const text = shellText(plan), wrap = el('div', 'shell'), bar = el('div', 'shbar');
  const b = el('button', 'ghost', 'Copy command'); b.onclick = () => copy(text, 'Command copied');
  bar.append(el('span', 'mut', 'Run in mongosh or Compass'), el('span', 'sp'), b);
  const pre = el('pre', 'json'); pre.innerHTML = shHtml(text);
  wrap.append(bar, pre); d.append(wrap);
}
