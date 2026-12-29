import { readFileSync, statSync } from 'node:fs';
import { join, posix } from 'node:path';
import { Marked, Renderer } from 'marked';
import hljs from 'highlight.js/lib/core';
import bash from 'highlight.js/lib/languages/bash';
import go from 'highlight.js/lib/languages/go';
import json from 'highlight.js/lib/languages/json';
import sql from 'highlight.js/lib/languages/sql';
import typescript from 'highlight.js/lib/languages/typescript';
import { base, bySource, github, root, escapeHTML as esc } from './catalog.mjs';

for (const [name, language] of Object.entries({ bash, go, json, sql, typescript })) {
  hljs.registerLanguage(name, language);
}

const plain = html => html.replace(/<[^>]*>/g, ' ').replace(/&(?:lt|gt|amp|quot|#39);/g, entity => ({
  '&lt;': '<', '&gt;': '>', '&amp;': '&', '&quot;': '"', '&#39;': "'",
})[entity]).replace(/\s+/g, ' ').trim();

function linkTo(page, href) {
  if (/^https?:\/\//i.test(href) || href.startsWith('#')) return href;
  const [relative, anchor] = href.split('#');
  const dest = posix.normalize(posix.join(posix.dirname(page.source), relative)).replace(/\/$/, '');
  if (dest.startsWith('..') || href.includes(':/') || href.startsWith('/')) {
    throw new Error(`${page.source} 中的链接无效 ${href}`);
  }
  const target = bySource.get(dest);
  let url;
  if (target) {
    url = target.url;
    // README 的快速开始章节在站点中是页面标题。
    if ((target.key === 'start' && anchor === '快速开始') || (target.key === 'en' && anchor === 'quick-start')) return url;
  } else if (dest.startsWith('docs/images/')) {
    url = base + dest;
  } else {
    const kind = statSync(join(root, dest)).isDirectory() ? 'tree' : 'blob';
    url = `${github}/${kind}/main/${dest}`;
  }
  return url + (anchor ? '#' + anchor : '');
}

function markdown(page) {
  const source = readFileSync(join(root, page.source), 'utf8');
  if (page.key === 'start' || page.key === 'en') {
    // 复用仓库的启动命令与界面预览，站点页头和页脚由布局统一提供。
    const firstSection = source.indexOf('\n## ');
    if (firstSection < 0) throw new Error('README 缺少快速启动章节');
    const body = source.slice(firstSection).split('\n---\n')[0].trim();
    return '# ' + page.label + '\n\n' + body.replace(/^## .+/, page.key === 'en'
      ? '## Run the admin panel' : '## 运行管理后台');
  }
  // GitHub 阅读时的页首跳转条在站点里由侧栏与本页目录替代。
  return source.replace(/^(# [^\n]+\n\n)\[(?:文档目录|核对目录|本地启动|开发文档)\][^\n]*\n\n/, '$1');
}

export function render(page) {
  const outline = [];
  const ids = new Set();
  let title;
  class SiteRenderer extends Renderer {
    heading({ tokens, depth }) {
      const label = this.parser.parseInline(tokens);
      const text = plain(label);
      if (depth === 1) {
        if (title) throw new Error('重复的一级标题 ' + page.source);
        title = text;
        return '';
      }
      const slug = text.toLowerCase().replace(/[^\p{L}\p{N}_\s-]/gu, '').replace(/ /g, '-');
      let id = slug;
      for (let i = 1; ids.has(id); i++) id = slug + '-' + i;
      ids.add(id);
      outline.push({ id, depth, text });
      return `<h${depth} id="${id}">${label}<a class="permalink" href="#${id}" aria-label="链接到${esc(text)}">#</a></h${depth}>\n`;
    }

    link(token) {
      return super.link({ ...token, href: linkTo(page, token.href) });
    }

    image(token) {
      const src = linkTo(page, token.href);
      if (!src.startsWith(base + 'docs/images/')) throw new Error('请使用本地文档图片 ' + src);
      return `<img src="${esc(src)}" alt="${esc(token.text)}" loading="lazy">`;
    }

    code({ text, lang = '' }) {
      const name = lang.split(/\s/)[0];
      const code = hljs.getLanguage(name)
        ? hljs.highlight(text, { language: name, ignoreIllegals: true }).value
        : esc(text);
      return `<div class="code-block"><pre tabindex="0"><code>${code}</code></pre><button type="button" class="copy" aria-label="复制代码">复制</button></div>\n`;
    }

    table(token) {
      return '<div class="table-wrap">' + super.table(token) + '</div>\n';
    }

    html({ text }) {
      if (!/^(?:<\/?(?:details|summary)>|<br\s*\/?>|(?:<details>\s*)?<summary>[^<>]*<\/summary>)\s*$/i.test(text)) {
        throw new Error(`${page.source} 中不支持的 HTML ${text.slice(0, 100)}`);
      }
      return text;
    }
  }

  const html = new Marked().parse(markdown(page), { gfm: true, renderer: new SiteRenderer() });
  if (!title) throw new Error('缺少文档标题 ' + page.source);
  const pieces = html.split(/<h[2-6] id="[^"]+">[^]*?<\/h[2-6]>\n/);
  if (pieces.length !== outline.length + 1) throw new Error('章节索引生成失败 ' + page.source);
  const search = pieces.map((part, i) => ({
    url: page.url + (i ? '#' + outline[i - 1].id : ''),
    title, section: i ? outline[i - 1].text : page.label,
    text: plain(part.replaceAll(/<button[\s\S]*?<\/button>/g, '')),
  }));
  return { title, html, outline, search };
}
