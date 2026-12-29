import { resolve } from 'node:path';

export const root = resolve(import.meta.dirname, '..');
export const output = resolve(import.meta.dirname, 'dist');
export const project = 'Awuqing/YiSurKit';
export const github = `https://github.com/${project}`;
export const origin = 'https://awuqing.github.io';
export const base = '/YiSurKit/';

// 站点只渲染显式登记的文档。导航、上一篇/下一篇和搜索使用相同的顺序。
export const groups = [
  ['开始使用', [
    ['start', '快速开始', 'README.md'],
    ['index', '文档目录', 'docs/README.md'],
    ['plugins', '项目与插件'],
    ['system', '部署、权限与菜单'],
  ]],
  ['开发指南', [
    ['generator', '代码生成器'],
    ['designer', '表单与报表'],
    ['services', 'HTTP 与服务调用'],
    ['infrastructure', '数据库与缓存'],
    ['datasources', '只读数据源'],
    ['gateway', '接口与访问控制'],
    ['outbox', '事务消息与队列'],
  ]],
  ['身份认证', [
    ['federation', '登录与会话'],
    ['providers', '第三方与企业登录'],
    ['sso', '为外部应用提供 SSO'],
  ]],
  ['功能模块', [
    ['governance', '组织与业务管理'],
    ['oxs', '存储与媒体库'],
    ['exchange', '导入与导出'],
    ['workflow', '工作流与审批'],
    ['messages', '消息通知'],
    ['payments', '支付管理'],
    ['jobs', '任务调度'],
    ['events', '事件订阅'],
  ]],
  ['运行维护', [
    ['observability', '监控与告警'],
    ['auditplus', '审计中心'],
    ['maintenance', '升级与备份'],
  ]],
  ['测试与验收', [
    ['acceptance', '测试指南'],
    ['checklist', '功能核对表'],
    ['checklist-identity', '账号与运维'],
    ['checklist-system', '权限与基础设施'],
    ['checklist-tools', '文件与开发工具'],
    ['checklist-operations', '任务、监控与支付'],
  ]],
  ['社区', [
    ['contributing', '贡献指南', 'CONTRIBUTING.md'],
    ['conduct', '行为准则', 'CODE_OF_CONDUCT.md'],
    ['security', '安全反馈', 'SECURITY.md'],
    ['en', 'English', 'README.en.md'],
  ]],
].map(([title, items]) => ({
  title,
  items: items.map(([key, label, source = `docs/${key}.md`]) => ({
    key, label, source, group: title, url: base + (key === 'index' ? 'docs/' : `docs/${key}/`),
  })),
}));
export const pages = groups.flatMap(group => group.items);
export const bySource = new Map(pages.map(page => [page.source, page]));
export const byKey = new Map(pages.map(page => [page.key, page]));
export function route(key) {
  const page = byKey.get(key);
  if (!page) throw new Error('未知页面 ' + key);
  return page.url;
}

export const escapeHTML = value => String(value)
  .replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;')
  .replaceAll('"', '&quot;').replaceAll("'", '&#39;');
