import { base, github, groups, origin, pages, route, escapeHTML as esc } from './catalog.mjs';

const icons = {
  search: '<circle cx="10.5" cy="10.5" r="7.5"/><path d="m16 16 5 5"/>',
  next: '<path d="M4 12h16m-6-6 6 6-6 6"/>',
  prev: '<path d="M20 12H4m6-6-6 6 6 6"/>',
  down: '<path d="m7 10 5 5 5-5"/>',
  expand: '<path d="M4 9V4h5M15 4h5v5m0 6v5h-5M9 20H4v-5"/>',
  external: '<path d="M7 17 18 6M7 6h11v11"/>',
  day: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.5 1.5M17.5 17.5 19 19M5 19l1.5-1.5M17.5 6.5 19 5"/>',
  night: '<path d="M21 14A9 9 0 0 1 10 3a9.1 9.1 0 1 0 11 11Z"/>',
  burger: '<path d="M3 6h18M3 12h18M3 18h18"/>',
  close: '<path d="m5 5 14 14M19 5 5 19"/>',
  github: '<path fill="currentColor" stroke="none" d="M12 1a11.1 11.1 0 0 0-3.51 21.62c.56.11.76-.23.76-.53v-2.13c-3.11.68-3.76-1.32-3.76-1.32-.51-1.3-1.24-1.65-1.24-1.65-1.01-.69.08-.68.08-.68 1.13.08 1.72 1.16 1.72 1.16 1 1.72 2.63 1.22 3.27.93.1-.72.4-1.22.72-1.5-2.48-.28-5.09-1.23-5.09-5.49 0-1.22.43-2.21 1.14-2.99-.11-.28-.49-1.42.12-2.96 0 0 .94-.3 3.06 1.14a10.66 10.66 0 0 1 5.55 0c2.13-1.44 3.06-1.14 3.06-1.14.61 1.54.23 2.68.11 2.96.72.78 1.15 1.77 1.15 2.99 0 4.27-2.62 5.2-5.11 5.48.41.35.76 1.03.76 2.08v3.12c0 .3.2.65.77.53A11.1 11.1 0 0 0 12 1Z"/>',
  copy: '<path d="M8 8h12v13H8zM4 16V3h11"/>',
  minimal: '<path d="m8 6-6 6 6 6M16 6l6 6-6 6M14 3l-4 18"/>',
  service: '<path d="M8 2h8v6H8zM2 16h7v6H2zm13 0h7v6h-7zM12 8v4M5.5 16v-4h13v4"/>',
  system: '<path d="M3 3h7v7H3zm11 0h7v7h-7zM3 14h7v7H3zm11 0h7v7h-7z"/>',
  edit: '<path d="M12 4H4v16h16v-8M19 2l3 3-11 11-4 1 1-4z"/>',
};
export const icon = name => `<svg class="icon" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round" stroke-linecap="round" aria-hidden="true">${icons[name]}</svg>`;
const brand = `<a class="brand" href="${base}" aria-label="YiSurKit 首页"><img src="${base}docs/images/yisurkit.svg" width="30" height="30" alt="">YiSurKit</a>`;
const ga = (url, name, active = false) => `<a href="${url}"${active ? ' aria-current="page"' : ''}>${name}</a>`;

function header(active) {
  return `<a class="skip" href="#main">跳到正文</a>
  <header class="top"><div class="bar">
    ${brand}
    <nav id="main-nav" aria-label="主导航">
      ${ga(base, '首页', active === 'home')}
      ${ga(route('start'), '文档', active === 'guide')}
      ${ga(base + '#preview', '界面预览')}
      ${ga(route('contributing'), '参与贡献', active === 'community')}
    </nav>
    <div class="tools">
      <button type="button" class="search-open" aria-label="搜索文档" aria-haspopup="dialog">${icon('search')}<span>搜索文档</span><kbd>⌘ K</kbd></button>
      <a class="locale" href="${route('en')}" aria-label="English guide"${active === 'english' ? ' aria-current="page"' : ''}>EN</a>
      <button type="button" class="theme" aria-label="切换明暗主题" title="切换明暗主题">${icon('night')}${icon('day')}</button>
      <a class="repository" href="${github}" aria-label="GitHub 仓库" title="GitHub">${icon('github')}</a>
      <button type="button" id="toggle-nav" aria-label="主导航" aria-expanded="false" aria-controls="main-nav">${icon('burger')}</button>
    </div>
  </div></header>`;
}

const search = `<dialog id="search" aria-label="搜索文档">
  <form method="dialog">${icon('search')}<input id="query" type="search" aria-label="搜索关键词" placeholder="搜索功能、命令或配置项" autocomplete="off" autofocus><button aria-label="关闭搜索">${icon('close')}</button></form>
  <div class="results" id="results"></div><div id="search-info" role="status"></div>
</dialog>`;

export function layout({ title, description, body, path = base, active = 'guide', lang = 'zh-CN' }) {
  return `<!doctype html>
<html lang="${lang}" data-base="${base}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>${esc(title)}</title>
<meta name="description" content="${esc(description)}">
<meta property="og:title" content="${esc(title)}">
<meta property="og:description" content="${esc(description)}">
<meta property="og:image" content="${origin}${base}docs/images/designer.png">
<link rel="canonical" href="${origin}${path}">
<link rel="icon" href="${base}docs/images/yisurkit.svg" type="image/svg+xml">
<script>try {document.documentElement.dataset.theme=localStorage.getItem('yisurkit.theme') || (matchMedia('(prefers-color-scheme: dark)').matches?'dark':'light')} catch {}</script>
<link rel="stylesheet" href="${base}assets/site.css">
<script src="${base}assets/site.js" defer></script>
</head>
<body class="${active === 'home' ? 'home' : 'guide'}">
${header(active)}
${body}
<footer><div class="wrap"><span>© 2026 <a href="https://github.com/Awuqing">Awuqing</a> · <a href="${github}/blob/main/LICENSE">Apache-2.0</a></span>
<nav aria-label="社区"><a href="${github}/discussions">讨论区</a><a href="${github}/issues/new/choose">反馈问题</a><a href="${route('security')}">安全反馈</a></nav></div></footer>
${search}
</body></html>`;
}

function sidebar(page) {
  return groups.map(({ title, items }) => `<details open><summary>${title}${icon('down')}</summary>
    ${items.map(item => ga(item.url, item.label, item === page)).join('')}</details>`).join('\n');
}

export function article(page, content) {
  const { html, title, outline, search } = content;
  const position = pages.indexOf(page);
  const prev = pages[position - 1];
  const next = pages[position + 1];
  const toc = outline.map(h => `<a href="#${h.id}" class="level-${h.depth}">${esc(h.text)}</a>`).join('');
  const edit = `<a class="edit" href="${github}/edit/main/${page.source}">${icon('edit')}编辑此页</a>`;
  const body = `<div class="mobile-bar"><button type="button" id="toggle-docs" aria-controls="doc-tree" aria-expanded="false">${icon('burger')}文档目录</button>
    <a href="#main">返回顶部 ↑</a></div>
  <div class="docs-grid">
    <nav class="tree" id="doc-tree" aria-label="文档导航">${sidebar(page)}</nav>
    <main id="main">
      <div class="crumb">${page.group}</div>
      <article><h1>${esc(title)}</h1>${html}</article>
      <div class="doc-links">${edit}<a href="${github}/issues/new?template=03-docs.yml">反馈文档问题</a></div>
      <nav class="pager" aria-label="前后章节">
        ${prev ? ga(prev.url, icon('prev') + prev.label) : '<span></span>'}
        ${next ? ga(next.url, next.label + icon('next')) : ''}
      </nav>
    </main>
    <aside class="toc">${toc && '<div>本页内容</div>'}<nav aria-label="本页章节">${toc}</nav></aside>
  </div>`;
  return layout({
    title: title + ' · YiSurKit',
    description: search.find(item => item.text)?.text.slice(0, 140) || page.label,
    lang: page.key === 'en' ? 'en' : 'zh-CN', body, path: page.url,
    active: page.key === 'en' ? 'english' : page.group === '社区' ? 'community' : 'guide',
  });
}
