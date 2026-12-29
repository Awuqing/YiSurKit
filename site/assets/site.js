const $ = selector => document.querySelector(selector);
const $$ = selector => [...document.querySelectorAll(selector)];
const root = document.documentElement;
const theme = $('.theme');
function updateTheme(next) {
  root.dataset.theme = next;
  theme.setAttribute('aria-label', next === 'dark' ? '切换到浅色主题' : '切换到深色主题');
}
updateTheme(root.dataset.theme || 'light');
theme.addEventListener('click', () => {
  updateTheme(root.dataset.theme === 'dark' ? 'light' : 'dark');
  try { localStorage.setItem('yisurkit.theme', root.dataset.theme); } catch {}
});

const toggles = [$('#toggle-nav'), $('#toggle-docs')].filter(Boolean);
function setMenu(button, open) {
  const nav = document.getElementById(button.getAttribute('aria-controls'));
  button.setAttribute('aria-expanded', String(open));
  nav.classList.toggle('open', open);
  if (open) {
    const link = nav.querySelector('a[aria-current]') || nav.querySelector('a');
    link?.focus({ preventScroll: true });
    if (link) nav.scrollTop = link.offsetTop - nav.clientHeight / 3;
  }
}
function closeMenus(focus = false) {
  for (const button of toggles) {
    if (button.getAttribute('aria-expanded') !== 'true') continue;
    setMenu(button, false);
    if (focus) button.focus({ preventScroll: true });
  }
}
for (const button of toggles) {
  button.addEventListener('click', () => {
    const opening = button.getAttribute('aria-expanded') !== 'true';
    closeMenus();
    if (opening) setMenu(button, true);
  });
}
document.addEventListener('click', event => {
  if (!event.target.closest('#toggle-nav, #toggle-docs, .tree summary')) closeMenus();
});
matchMedia('(max-width: 800px)').addEventListener('change', () => closeMenus());

for (const button of $$('.choices button')) {
  button.addEventListener('click', () => {
    for (const item of $$('.choices button')) {
      item.setAttribute('aria-pressed', String(button === item));
      document.getElementById(item.getAttribute('aria-controls')).hidden = button !== item;
    }
  });
}

for (const button of $$('.copy')) {
  const idle = button.innerHTML;
  let timer;
  button.addEventListener('click', async () => {
    const source = button.parentElement.querySelector('code');
    try {
      await navigator.clipboard.writeText(source.textContent);
      button.textContent = '已复制';
    } catch {
      const range = document.createRange();
      range.selectNodeContents(source);
      const selection = getSelection();
      selection.removeAllRanges();
      selection.addRange(range);
      button.textContent = '请手动复制';
    }
    button.classList.add('done');
    clearTimeout(timer);
    timer = setTimeout(() => {
      button.innerHTML = idle;
      button.classList.remove('done');
    }, 1800);
  });
}

const tree = $('.tree');
const activeLink = $('.tree a[aria-current]');
if (activeLink) tree.scrollTop = activeLink.offsetTop - tree.clientHeight / 2;
const sections = $$('article :is(h2,h3,h4,h5,h6)[id]');
const toc = $$('.toc nav a');
if (sections.length) {
  let previous;
  function followSection() {
    let index = sections.findLastIndex(node => node.getBoundingClientRect().top < 130);
    if (scrollY + innerHeight >= root.scrollHeight - 4) index = sections.length - 1;
    const link = toc[Math.max(0, index)];
    if (!link || previous === link) return;
    previous?.removeAttribute('aria-current');
    link.setAttribute('aria-current', 'location');
    previous = link;
    const box = link.getBoundingClientRect();
    if (box.bottom > innerHeight || box.top < 88) $('.toc').scrollTop += box.top - innerHeight / 2;
  }
  followSection();
  document.addEventListener('scroll', followSection, { passive: true });
  window.addEventListener('load', followSection);
}

const dialog = $('#search');
const query = $('#query');
const results = $('#results');
const info = $('#search-info');
let entries;
let cursor = 0;
if (!/Mac|iPhone|iPad/.test(navigator.platform)) $('.search-open kbd').textContent = 'Ctrl K';

function setCursor(index) {
  const items = [...results.children];
  if (!items.length) return;
  items[cursor]?.removeAttribute('aria-current');
  cursor = (index + items.length) % items.length;
  items[cursor].setAttribute('aria-current', 'true');
  items[cursor].scrollIntoView({ block: 'nearest' });
}

function highlight(parent, text, term) {
  const offset = text.toLowerCase().indexOf(term);
  if (!term || offset < 0) { parent.textContent = text; return; }
  const match = document.createElement('mark');
  match.textContent = text.slice(offset, offset + term.length);
  parent.append(text.slice(0, offset), match, text.slice(offset + term.length));
}

function search() {
  if (!entries) return;
  const terms = query.value.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const hits = [];
  for (const item of entries) {
    const section = item.section.toLowerCase();
    const title = item.title.toLowerCase();
    const text = item.text.toLowerCase();
    const scores = terms.map(term => section === term ? 10 : section.includes(term) ? 6
      : title.includes(term) ? 4 : text.includes(term) ? 1 : 0);
    if (scores.includes(0)) continue;
    if (terms.length || item.url === root.dataset.base + 'docs/start/' ||
        ['导出项目', '导航与权限', '在本机生成', '正式部署'].includes(item.section)) {
      hits.push({ ...item, score: scores.reduce((a, b) => a + b, 0) });
    }
  }
  hits.sort((a, b) => b.score - a.score);
  results.replaceChildren();
  for (const hit of hits.slice(0, 24)) {
    const link = document.createElement('a');
    link.href = hit.url;
    const heading = hit.section === hit.title ? hit.title : hit.title + ' / ' + hit.section;
    highlight(link, heading, terms[0]);
    const part = terms.find(t => hit.text.toLowerCase().includes(t));
    const offset = part ? Math.max(0, hit.text.toLowerCase().indexOf(part) - 25) : 0;
    const snippet = hit.text.slice(offset, offset + 88);
    if (snippet) {
      const preview = document.createElement('small');
      highlight(preview, (offset ? '…' : '') + snippet + (offset + 88 < hit.text.length ? '…' : ''), part);
      link.append(preview);
    }
    link.addEventListener('click', () => dialog.close());
    results.append(link);
  }
  info.textContent = !hits.length ? '没有找到相关内容，试试更短的关键词。' :
    (terms.length ? `${hits.length} 个匹配章节${hits.length > 24 ? '，显示前 24 个' : ''}` : '常用入口') + ' · ↑ ↓ 选择，Enter 打开';
  setCursor(0);
}

async function openSearch() {
  closeMenus();
  dialog.showModal();
  query.focus();
  query.select();
  if (!entries) {
    info.textContent = '正在读取文档目录…';
    try {
      const response = await fetch(root.dataset.base + 'search.json');
      if (!response.ok) throw new Error();
      entries = await response.json();
    } catch {
      info.textContent = '文档目录读取失败，请检查网络后重新打开搜索。';
      return;
    }
  }
  if (dialog.open) search();
}
$('.search-open').addEventListener('click', openSearch);
query.addEventListener('input', search);
query.addEventListener('keydown', event => {
  if (event.isComposing || !['ArrowDown', 'ArrowUp', 'Enter'].includes(event.key)) return;
  event.preventDefault();
  if (event.key === 'Enter') results.children[cursor]?.click();
  else setCursor(cursor + (event.key === 'ArrowUp' ? -1 : 1));
});
dialog.addEventListener('click', event => {
  if (event.target !== dialog) return;
  const rect = dialog.getBoundingClientRect();
  if (event.clientY < rect.top || event.clientY > rect.bottom ||
      event.clientX < rect.left || event.clientX > rect.right) dialog.close();
});
document.addEventListener('keydown', event => {
  if (event.isComposing) return;
  if (event.key === 'Escape') closeMenus(true);
  if (((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') ||
      (event.key === '/' && !dialog.open && !event.metaKey && !event.ctrlKey)) {
    event.preventDefault();
    if (!dialog.open) openSearch();
    else query.focus();
  }
});
