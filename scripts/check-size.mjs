/**
 * 体积守卫：压缩 WebUI 主包，防止首屏代码/样式超出 gzip 预算。
 * 依赖：先运行 `pnpm run build` 生成 webroot/。
 * 退出码：0 = 在预算内；1 = webroot/ 缺失、运行资源缺失或总体积超限。
 */
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { extname, join, relative } from 'node:path';
import { gzipSync } from 'node:zlib';
import { ROOT } from './lib/root.mjs';

const OUT = join(ROOT, 'webroot');
const LIMIT = 192 * 1024;
const RUNTIME_EXT = new Set(['.js', '.mjs', '.css', '.wasm', '.ttf', '.otf', '.woff', '.woff2']);
const EXPECTED = ['index.html'];

function walk(dir) {
  const files = [];
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    const st = statSync(p);
    if (st.isDirectory()) files.push(...walk(p));
    else files.push(p);
  }
  return files;
}

if (
  !(() => {
    try {
      return statSync(OUT).isDirectory();
    } catch {
      return false;
    }
  })()
) {
  console.error('webroot/ 不存在，请先运行 pnpm build');
  process.exit(1);
}

const found = new Set(walk(OUT).map((p) => relative(OUT, p).replaceAll('\\', '/')));
const missing = EXPECTED.filter((name) => !found.has(name));
if (missing.length) {
  console.error(`::error::WebUI 产物缺失 ${missing.join(', ')}`);
  process.exitCode = 1;
}

const rows = [];
let total = 0;
for (const path of walk(OUT)) {
  if (!RUNTIME_EXT.has(extname(path))) continue;
  const file = relative(OUT, path).replaceAll('\\', '/');
  const raw = readFileSync(path);
  const gzip = gzipSync(raw, { level: 9 }).length;
  rows.push({ file, raw: raw.length, gzip });
  total += gzip;
}

rows.sort((a, b) => b.gzip - a.gzip);
console.log('WebUI 代码资源体积（gzip）:');
for (const r of rows) {
  console.log(
    `  ${r.file.padEnd(38)} ${String(r.raw).padStart(8)} B raw  ${String(r.gzip).padStart(7)} B gz`
  );
}
console.log(`  shell: ${total} / ${LIMIT} B gzip`);
if (total > LIMIT) {
  console.error(`::error::WebUI shell gzip ${total} B 超过上限 ${LIMIT} B`);
  process.exitCode = 1;
}
