import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { base, origin, output, pages } from './catalog.mjs';

const entries = readdirSync(output, { recursive: true, withFileTypes: true });
export const files = new Set();
for (const item of entries) {
  assert(!item.isSymbolicLink(), '不应发布符号链接 ' + item.name);
  if (item.isFile()) {
    files.add(join(item.parentPath, item.name).slice(output.length + 1).replaceAll('\\', '/'));
  }
}
const paths = ['index.html', '404.html', ...pages.map(p => p.url.slice(base.length) + 'index.html')];
assert.deepEqual(files, new Set([
  ...paths, '.nojekyll', 'sitemap.xml', 'search.json', 'assets/site.css', 'assets/site.js',
  'assets/stack.svg', 'docs/images/yisurkit.svg', 'docs/images/menus.png', 'docs/images/designer.png', 'docs/images/generator.png',
]), '发布目录与站点清单不一致');
const read = file => readFileSync(join(output, file), 'utf8');
const anchors = new Map();
const refs = [];
for (const path of paths) {
  const html = read(path);
  assert.equal(html.match(/<h1\b/g)?.length, 1, '请检查页面主标题 ' + path);
  const ids = [...html.matchAll(/\sid="([^"]+)"/g)].map(match => match[1]);
  assert.equal(new Set(ids).size, ids.length, '重复的页内标识 ' + path);
  anchors.set(path, new Set(ids));
  for (const match of html.matchAll(/\s(?:href|src)="([^"]+)"/g)) refs.push([path, match[1]]);
  for (const match of html.matchAll(/\saria-controls="([^"]+)"/g)) {
    assert(ids.includes(match[1]), path + ' 缺少控件目标 ' + match[1]);
  }
}
const search = JSON.parse(read('search.json'));
for (const row of search) refs.push(['search.json', row.url]);
for (const page of pages) {
  assert(search.some(row => row.url === page.url), '搜索缺少 ' + page.source);
  assert(read('sitemap.xml').includes(origin + page.url + '</loc>'), '站点地图缺少 ' + page.source);
}
let count = 0;
for (const [source, href] of refs) {
  const url = new URL(href, origin + base + source);
  assert(['http:', 'https:'].includes(url.protocol), '无效的 URL ' + href);
  if (url.origin !== origin) continue;
  assert(url.pathname.startsWith(base), '链接超出站点目录 ' + href);
  const file = decodeURIComponent(url.pathname.slice(base.length)) + (url.pathname.endsWith('/') ? 'index.html' : '');
  assert(files.has(file), source + ' 文件不存在 ' + href);
  if (url.hash) assert(anchors.get(file)?.has(decodeURIComponent(url.hash.slice(1))), source + ' 锚点不存在 ' + href);
  count++;
}
if (process.argv[2] === '--paths') {
  process.stdout.write([...files].sort().join('\n') + '\n');
} else {
  process.stdout.write(`已检查 ${files.size} 个文件、${count} 处站内链接和 ${search.length} 个搜索目标。\n`);
}
