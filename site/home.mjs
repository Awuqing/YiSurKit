import { base, github, route } from './catalog.mjs';
import { icon, layout } from './layout.mjs';

const presets = [
  ['minimal', '轻量接口', '只用 Go 标准库，处理请求、参数校验和健康检查。', route('plugins') + '#轻量接口'],
  ['service', '独立服务', '为服务间调用配置发现、超时、熔断和运行指标。', route('services')],
  ['system', '管理后台', '从账号和权限开始，按需启用文件、审批和消息。', route('system')],
];
const views = [
  ['menus', '多级菜单', '按角色配置目录、页面和操作权限。', route('system') + '#导航与权限'],
  ['generator', '代码生成', '选择数据表和字段，生成接口、页面和菜单。', route('generator')],
  ['designer', '表单设计', '配置字段和联动规则，预览后发布给指定角色。', route('designer')],
];

export function home() {
  const description = 'YiSurKit 是模块化 Go 开发框架，提供 HTTP 服务、React 管理后台、角色权限、多级菜单和可视化代码生成器。';
  return layout({
    title: 'YiSurKit · Go 开发框架与 React 管理后台', description, active: 'home',
    body: `<main id="main">
    <section class="hero">
      <div class="wrap">
        <div class="pitch">
          <p class="eyebrow">模块化 Go 开发框架</p>
          <h1>从一个接口<br><span>到完整管理后台</span></h1>
          <p class="intro">用 Go 编写服务，用 React 搭建后台。<span>复用账号和权限，从数据表直接生成页面。</span></p>
          <div class="actions">
            <a class="primary" href="${route('start')}">快速开始 ${icon('next')}</a>
            <a class="secondary" href="${github}">${icon('github')} GitHub</a>
          </div>
          <div class="install"><span aria-hidden="true">$</span><code>go get github.com/Awuqing/YiSurKit/server@main</code><button type="button" class="copy" title="复制安装命令" aria-label="复制安装命令">${icon('copy')}</button></div>
        </div>
        <img src="${base}assets/stack.svg" class="hero-art" width="612" height="458" alt="">
      </div>
    </section>
    <section class="wrap presets" aria-labelledby="presets-heading">
      <div class="section-head"><h2 id="presets-heading">选择项目起点</h2>
        <a href="${route('plugins')}#导出项目">导出独立项目 ${icon('next')}</a></div>
      <div class="preset-list">${presets.map(([id, name, detail, href]) =>
        `<a href="${href}"><span class="preset-icon">${icon(id)}</span><div><h3>${name}<code>${id}</code></h3><p>${detail}</p></div>${icon('external')}</a>`).join('')}
      </div>
    </section>
    <section id="preview" aria-labelledby="preview-heading">
      <div class="wrap">
        <div class="section-head"><h2 id="preview-heading">管理后台预览</h2><div class="choices" aria-label="选择预览页面">${views.map(([id, name], i) =>
          `<button type="button" aria-pressed="${i === 0}" aria-controls="view-${id}">${name}</button>`).join('')}</div></div>
        ${views.map(([id, name, desc, href], i) => `<figure id="view-${id}" ${i ? 'hidden' : ''}>
          <figcaption><span>${desc}</span><a href="${href}">查看指南 ${icon('next')}</a></figcaption>
          <a class="screen" href="${base}docs/images/${id}.png" aria-label="查看${name}原图"><img loading="lazy" src="${base}docs/images/${id}.png" alt="${name}" width="1504" height="980">${icon('expand')}</a>
        </figure>`).join('')}
      </div>
    </section>
    <section class="wrap more"><h2>继续探索</h2>
      <a href="${route('index')}">文档目录 ${icon('next')}</a>
      <a href="${github}/tree/main/examples">示例代码 ${icon('external')}</a>
      <a href="${route('contributing')}">参与贡献 ${icon('next')}</a>
    </section>
    </main>`,
  });
}

export function notFound() {
  return layout({
    title: '找不到页面 · YiSurKit', description: '从文档目录重新查找内容。', path: base + '404.html',
    body: `<main id="main" class="wrap missing"><p class="eyebrow">404</p><h1>找不到这个页面</h1><p>链接可能已更改，试试搜索或从目录查找。</p><a class="primary" href="${route('index')}">文档目录 ${icon('next')}</a></main>`,
  });
}
