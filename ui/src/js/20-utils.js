/* ---------- utilities ---------- */
let toastT;
function toast(t, err) { const x = $('toast'); x.textContent = t; x.classList.toggle('err', !!err); x.classList.add('on'); clearTimeout(toastT); toastT = setTimeout(() => x.classList.remove('on'), err ? 5000 : 1400); }
async function copy(text, label = 'Copied') {
  try { await navigator.clipboard.writeText(text); }
  catch { const t = el('textarea'); t.value = text; t.style.cssText = 'position:fixed;opacity:0'; document.body.append(t); t.select(); document.execCommand('copy'); t.remove(); }
  toast(label);
}
const nf = n => n.toLocaleString();


/* ---------- links and images ---------- */
const URL_RE = /^https?:\/\/[^\s"<>]+$/i;
const IMG_EXT = /\.(png|jpe?g|gif|webp|svg|bmp|avif|ico)(\?|#|$)/i;
const IMG_KEY = /(image|img|photo|picture|avatar|logo|icon|thumb|banner)/i;
const isUrl = s => typeof s === 'string' && s.length < 2048 && URL_RE.test(s);
// An image when the path has an image extension, or the column name says so (a failed load just drops the preview).
const isImageUrl = (s, key) => isUrl(s) && (IMG_EXT.test(s) || (!!key && IMG_KEY.test(key)));
// Open outside the plugin frame: the host's bridge when it offers one, otherwise a new browser tab.
function openUrl(url) {
  try {
    if (bridge && typeof bridge.openExternal === 'function') { bridge.openExternal(url); return; }
    if (bridge && typeof bridge.openUrl === 'function') { bridge.openUrl(url); return; }
  } catch {}
  if (!window.open(url, '_blank', 'noopener,noreferrer')) copy(url, 'Popup blocked, link copied');
}
function linkEl(url, text) {
  const a = el('a', 'lnk', text || url); a.href = url; a.title = 'Open ' + url; a.dataset.open = url; a.rel = 'noopener noreferrer'; a.target = '_blank';
  return a;
}
function thumbEl(url, cls = 'thumb') {
  const i = el('img', cls); i.src = url; i.loading = 'lazy'; i.alt = ''; i.referrerPolicy = 'no-referrer'; i.dataset.open = url;
  return i;
}
// One handler for every link and image in the plugin: open outside, never navigate this frame.
document.addEventListener('click', e => {
  const a = e.target.closest('[data-open]'); if (!a) return;
  e.preventDefault(); e.stopPropagation(); openUrl(a.dataset.open);
}, true);

// The plugin frame may refuse to load remote images. On the first failure the backend downloads the
// image and hands it back as a data: URL; if that fails too the preview is dropped.
const IMG_CACHE = new Map();
const imgData = url => { if (!IMG_CACHE.has(url)) IMG_CACHE.set(url, call('image/fetch', { url }).then(r => r.dataUrl)); return IMG_CACHE.get(url); };
document.addEventListener('error', async e => {
  const i = e.target;
  if (!(i instanceof HTMLImageElement) || !/\b(cellimg|bigimg|docimg)\b/.test(i.className)) return;
  const giveUp = () => {
    if (i.classList.contains('cellimg')) { i.remove(); return; }
    const n = el('span', 'imgfail', 'Preview unavailable'); i.replaceWith(n);
  };
  if (i.dataset.fb) { giveUp(); return; }
  i.dataset.fb = '1';
  try { i.src = await imgData(i.dataset.open || i.getAttribute('data-src') || i.src); } catch { IMG_CACHE.delete(i.dataset.open); giveUp(); }
}, true);
