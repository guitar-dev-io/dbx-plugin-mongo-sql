// Inlines src/styles.css and src/js/*.js (in filename order) into src/index.html -> dist/index.html.
// The host loads a single HTML entry, so the split sources are bundled into one file here.
import { readFileSync, writeFileSync, readdirSync, mkdirSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = dirname(fileURLToPath(import.meta.url));
const src = join(root, 'src');
const css = readFileSync(join(src, 'styles.css'), 'utf8');
const js = readdirSync(join(src, 'js')).filter(f => f.endsWith('.js')).sort()
  .map(f => `/* ===== ${f} ===== */\n` + readFileSync(join(src, 'js', f), 'utf8')).join('\n');
if (/<\/script/i.test(js)) throw new Error('a script file contains "</script"');
const html = readFileSync(join(src, 'index.html'), 'utf8')
  .replace('/*STYLES*/', () => css).replace('/*SCRIPTS*/', () => js);
mkdirSync(join(root, 'dist'), { recursive: true });
writeFileSync(join(root, 'dist', 'index.html'), html);
console.log(`ui/dist/index.html: ${html.length} bytes from ${readdirSync(join(src, 'js')).length} scripts`);
