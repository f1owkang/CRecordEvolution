/**
 * 体积守卫：逐文件压缩 WebUI 的全部交付资源。
 * 依赖：先运行 `pnpm run build` 生成 webroot/。
 * 退出码：0 = 在预算内；1 = webroot/ 缺失、运行资源缺失或总体积超限。
 */
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join, relative } from 'node:path';
import { gzipSync } from 'node:zlib';
import { ROOT } from './lib/root.mjs';

const OUT = join(ROOT, 'webroot');
const LIMIT = 192 * 1024;
const EXPECTED = ['index.html', 'boot.js'];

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

const files = walk(OUT);
const found = new Set(files.map((p) => relative(OUT, p).replaceAll('\\', '/')));
const missing = EXPECTED.filter((name) => !found.has(name));
if (missing.length) {
  console.error(`::error::WebUI 产物缺失 ${missing.join(', ')}`);
  process.exitCode = 1;
}
if (![...found].some((name) => /^assets\/[^/]+\.js$/.test(name))) {
  console.error('::error::WebUI 产物缺失 assets/*.js 入口脚本');
  process.exitCode = 1;
}

const rows = [];
let total = 0;
for (const path of files) {
  const file = relative(OUT, path).replaceAll('\\', '/');
  const raw = readFileSync(path);
  const gzip = gzipSync(raw, { level: 9 }).length;
  rows.push({ file, raw: raw.length, gzip });
  total += gzip;
}

rows.sort((a, b) => b.gzip - a.gzip);
console.log(`WebUI 全部资源体积（${rows.length} 个文件，gzip）`);
for (const r of rows) {
  console.log(
    `  ${r.file.padEnd(38)} ${String(r.raw).padStart(8)} B raw  ${String(r.gzip).padStart(7)} B gz`
  );
}
console.log(`  合计 ${total} / ${LIMIT} B gzip`);
if (total > LIMIT) {
  console.error(`::error::WebUI gzip ${total} B 超过上限 ${LIMIT} B`);
  process.exitCode = 1;
}
