import { expect } from '@playwright/test';
import { readFile } from 'node:fs/promises';

const button = (scope, name) =>
  scope.getByRole('button', {
    name: /^[\u4e00-\u9fff]{2}$/.test(name) ? new RegExp('^' + name[0] + '\\s*' + name[1] + '$') : name,
    exact: true,
  });
const input = (scope, name) => scope.getByLabel(name, { exact: true });

// 仅在中文界面、独立的临时数据库和文件目录中使用。只删除本用例创建的临时记录。
// open(pageKey) 由宿主提供。除非显式传入专用测试任务名，否则不会变更或触发任务。
export async function verifyResources(
  page,
  open,
  {
    pages = ['dictionary', 'settings', 'files', 'monitor', 'tasks', 'logins'],
    snapshot = async () => {},
    taskKey,
  } = {},
) {
  const root = page.locator('.yk-resources');
  const dialog = page.getByRole('dialog');
  const id = 'check_' + Date.now().toString(36);
  const row = (text) => root.locator('tbody .ant-table-row, .yk-resource-entry').filter({ hasText: text });
  const response = (method, suffix) =>
    page.waitForResponse(
      (r) => r.request().method() === method && new URL(r.url()).pathname.endsWith(suffix),
    );
  async function select(label, option) {
    await dialog.getByRole('combobox', { name: label, exact: true }).click();
    await page.locator('.ant-select-dropdown:visible').getByText(option, { exact: true }).click();
  }
  async function confirm(label = '确认删除') {
    await button(dialog, label).click();
    await expect(dialog).toHaveCount(0);
  }
  async function remove(text) {
    await button(row(text), '删除').click();
    await confirm();
    await expect(row(text)).toHaveCount(0);
  }
  async function save(kind, checked) {
    const written = response('PUT', '/configs/' + kind + '/' + id);
    await button(dialog, '保存').click();
    const res = await written;
    expect(res.status()).toBe(200);
    expect((await res.json()).value).toEqual(checked);
    await expect(dialog).toHaveCount(0);
    await input(root, '按名称搜索').fill(id);
    await input(root, '按名称搜索').press('Enter');
    await expect(row(id)).toBeVisible();
  }
  if (pages.includes('dictionary')) {
    await open('dictionary');
    await button(root, '新增字典').click();
    await input(dialog, '名称').fill(id);
    await input(dialog, '选项值 1').fill('ready');
    await input(dialog, '显示名称 1').fill('就绪');
    await button(dialog, '添加字典项').click();
    await input(dialog, '选项值 2').fill('ready');
    await input(dialog, '显示名称 2').fill('暂停');
    await button(dialog, '保存').click();
    await expect(dialog.getByText(/选项值已使用/)).toBeVisible();
    await input(dialog, '选项值 2').fill('paused');
    await save('dictionary', { ready: '就绪', paused: '暂停' });
    await button(row(id), '编辑').click();
    const first = await input(dialog, '选项值 1').inputValue();
    await input(dialog, '显示名称 ' + (first === 'ready' ? 1 : 2)).fill('可用');
    await snapshot('dictionary-edit');
    await save('dictionary', { ready: '可用', paused: '暂停' });
    await expect(row(id)).toContainText('可用');
    await remove(id);
  }
  if (pages.includes('settings')) {
    await open('settings');
    await button(root, '新增配置').click();
    await input(dialog, '名称').fill(id);
    await select('值类型', '数字');
    await input(dialog, '配置值').fill('0');
    await save('parameter', 0);
    await button(row(id), '编辑').click();
    await select('值类型', '是或否');
    await save('parameter', false);
    await expect(row(id)).toContainText('否');
    await expect(row(id)).not.toContainText('false');
    await remove(id);
    await button(root, '新增配置').click();
    await dialog.getByText('设置', { exact: true }).click();
    await input(dialog, '名称').fill(id);
    await select('值类型', 'JSON');
    await input(dialog, '配置值').fill('{');
    await button(dialog, '保存').click();
    await expect(dialog.getByText(/检查 JSON 格式/)).toBeVisible();
    await input(dialog, '配置值').fill('{"enabled":true,"size":10}');
    await save('setting', { enabled: true, size: 10 });
    await snapshot('settings');
    await remove(id);
  }
  if (pages.includes('files')) {
    await open('files');
    const name = id + '.txt';
    const buffer = Buffer.from('临时文件验收\n');
    const file = root.locator('input[type="file"]');
    await file.setInputFiles({ name, mimeType: 'text/plain', buffer: Buffer.alloc(0) });
    await expect(root.getByText(/文件为空/)).toBeVisible();
    const uploaded = response('POST', '/files');
    await file.setInputFiles({ name, mimeType: 'text/plain', buffer });
    const res = await uploaded;
    expect(res.status()).toBe(200);
    const info = await res.json();
    expect(info.canDelete).toBe(true);
    await input(root, '文件名').fill(name);
    await input(root, '上传者 ID').fill(info.ownerId);
    await button(root, '查询').click();
    await expect(row(name)).toBeVisible();
    await expect(row(name).getByText(/SHA-256/)).toBeHidden();
    await snapshot('files');
    await row(name).locator('summary').filter({ hasText: name }).click();
    await expect(row(name).getByText(info.digest, { exact: true })).toBeVisible();
    const [download] = await Promise.all([
      page.waitForEvent('download'),
      button(row(name), '下载').click(),
    ]);
    expect(download.suggestedFilename()).toBe(name);
    expect((await readFile(await download.path())).equals(buffer)).toBe(true);
    await remove(name);
  }
  if (pages.includes('monitor')) {
    await open('monitor');
    await expect(root.getByText('服务概况', { exact: true })).toBeVisible();
    await expect(root.getByRole('region', { name: '接口请求' })).toContainText('近 5 分钟');
    await snapshot('monitor');
    await expect(root.getByText('协程数', { exact: true })).toHaveCount(0);
    await button(root, '更多指标').click();
    await expect(root.getByText('协程数', { exact: true })).toBeVisible();
    await button(root, '收起详情').click();
    await button(root, '刷新').click();
    await expect(root.getByText('堆内存占用', { exact: true })).toBeVisible();
  }
  if (pages.includes('tasks')) {
    await open('tasks');
    await expect(row('系统清理')).toBeVisible();
    if (taskKey) {
      if (taskKey === 'cleanup') throw new Error('请指定隔离的测试任务');
      await button(row(taskKey), '设置').click();
      await input(dialog, '执行间隔（秒）').fill('601');
      await button(dialog, '保存').click();
      await expect(row(taskKey)).toContainText('601 秒');
      await button(row(taskKey), '提前执行').click();
      await confirm('确认执行');
      await expect(root.getByText(/已安排提前执行/)).toBeVisible();
    }
    await snapshot('tasks');
    const runs = response('GET', '/runs');
    await root.getByText('执行记录', { exact: true }).click();
    expect((await runs).status()).toBe(200);
  }
  if (pages.includes('logins')) {
    await open('logins');
    await input(root, '开始日期').fill('2020-01-03');
    await input(root, '结束日期').fill('2020-01-02');
    await button(root, '查询').click();
    await expect(root.getByText(/结束日期不能早于/)).toBeVisible();
    await input(root, '开始日期').fill('2020-01-02');
    await expect(root.getByText(/结束日期不能早于/)).toHaveCount(0);
    await input(root, '请求编号').fill(id);
    const filtered = response('GET', '/logins');
    await button(root, '查询').click();
    const res = await filtered;
    expect(res.status()).toBe(200);
    const params = new URL(res.url()).searchParams;
    expect(params.get('requestId')).toBe(id);
    expect(Number(params.get('createdTo'))).toBeGreaterThan(Number(params.get('createdFrom')));
    await expect(root.getByText('暂无记录', { exact: true })).toBeVisible();
    await button(root, '重置').click();
    await expect(input(root, '请求编号')).toHaveValue('');
  }
}
