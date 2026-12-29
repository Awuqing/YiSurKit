import { copyFileSync, mkdirSync, readdirSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { base, bySource, origin, output, pages, root } from './catalog.mjs';
import { render } from './markdown.mjs';
import { article } from './layout.mjs';
import { home, notFound } from './home.mjs';

function write(path, value) {
  const target = join(output, path);
  mkdirSync(dirname(target), { recursive: true });
  writeFileSync(target, value);
}

function asset(source, path = source) {
  const dest = join(output, path);
  mkdirSync(dirname(dest), { recursive: true });
  copyFileSync(join(root, source), dest);
}

for (const name of readdirSync(join(root, 'docs'))) {
  if (name.endsWith('.md') && !bySource.has('docs/' + name)) throw new Error('请将新文档登记到 catalog.mjs ' + name);
}
for (const name of ['site.css', 'site.js', 'stack.svg']) asset('site/assets/' + name, 'assets/' + name);
for (const name of ['menus.png', 'designer.png', 'yisurkit.svg']) asset('docs/images/' + name);
asset('site/assets/generator.png', 'docs/images/generator.png');

const index = [];
for (const page of pages) {
  const content = render(page);
  write(page.url.slice(base.length) + 'index.html', article(page, content));
  index.push(...content.search);
}
write('search.json', JSON.stringify(index));
write('index.html', home());
write('404.html', notFound());
write('.nojekyll', '');
write('sitemap.xml', `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
${[base, ...pages.map(p => p.url)].map(path => `  <url><loc>${origin + path}</loc></url>`).join('\n')}
</urlset>\n`);
process.stdout.write(`已生成首页、${pages.length} 篇文档和 ${index.length} 个搜索条目。\n`);
