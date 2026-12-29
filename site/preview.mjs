import { readFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { extname, join } from 'node:path';
import { base, output } from './catalog.mjs';
import { files } from './check.mjs';

const types = {
  '.html': 'text/html; charset=utf-8', '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8', '.json': 'application/json', '.xml': 'application/xml',
  '.svg': 'image/svg+xml', '.png': 'image/png',
};

// 预览只提供通过检查的文件，路径前缀与 Pages 一致。
const assets = new Map();
for (const file of files) {
  if (file === '.nojekyll') continue;
  const item = { body: readFileSync(join(output, file)), type: types[extname(file)] };
  assets.set(base + file, item);
  if (file.endsWith('index.html')) assets.set(base + file.slice(0, -'index.html'.length), item);
}
const server = createServer((req, res) => {
  const path = req.url.split('?')[0];
  if (path === '/' || assets.has(path + '/')) {
    res.writeHead(302, { Location: path === '/' ? base : path + '/' }).end();
    return;
  }
  const item = assets.get(path);
  const { body, type } = item || assets.get(base + '404.html');
  res.writeHead(item ? 200 : 404, { 'Content-Type': type, 'Cache-Control': 'no-store' });
  res.end(body);
});
server.listen(Number(process.env.PORT || 4173), '127.0.0.1', () => {
  console.log(`http://127.0.0.1:${server.address().port}${base}`);
});
