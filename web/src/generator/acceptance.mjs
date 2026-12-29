import { expect } from '@playwright/test';
import { readFile } from 'node:fs/promises';

const button = (scope, name) => scope.getByRole('button', {
  name: /^[\u4e00-\u9fff]{2}$/.test(name) ? new RegExp('^' + name[0] + '\\s*' + name[1] + '$') : name,
  exact: true,
});
const input = (scope, name) => scope.getByLabel(name, { exact: true });

async function select(page, label, option) {
  await page.getByRole('combobox', { name: label, exact: true }).click();
  await page.locator('.ant-select-dropdown:visible').getByText(option, { exact: true }).click();
}

// 从已登录的中文生成器页面开始，在宿主的临时测试库使用。仅断言下载，不展开或执行代码。
/** @param {import('@playwright/test').Page} page */
export async function verifyGenerator(page, { table, snapshot = async () => {} } = {}) {
  const root = page.getByRole('region', { name: '代码生成' });
  await expect(root).toBeVisible();
  await expect(input(root, '模块名')).toHaveValue('sample_items');
  const preview = button(root, '预览代码');
  await input(root, '模块名').fill('bad/name');
  await preview.click();
  await expect(root.getByText(/模块名请用小写字母/)).toBeVisible();
  await expect(input(root, '模块名')).toBeFocused();
  await input(root, '模块名').fill('sample_items');
  await input(root, '字段名 2').fill('displayname');
  await preview.click();
  await expect(root.getByText(/字段名与第 1 行重复/)).toBeVisible();
  await expect(input(root, '字段名 2')).toBeFocused();
  await input(root, '字段名 2').fill('quantity');
  await button(root, '添加字段').click();
  await input(root, '字段名 3').fill('enabled');
  await input(root, '显示名称 3').fill('启用');
  await select(page, '类型 3', '是或否');
  await expect(input(root, '最多字数 3')).toHaveCount(0);
  await input(root, '必填 3').check();
  await select(page, '选择模板', '空白');
  const confirm = page.getByRole('dialog');
  await button(confirm, '取消').click();
  await expect(input(root, '显示名称 3')).toHaveValue('启用');
  await snapshot('generator');

  const response = (name) => page.waitForResponse((res) =>
    res.request().method() === 'POST' && new URL(res.url()).pathname.endsWith('/generator/' + name));
  const generated = response('preview');
  await preview.click();
  const result = await generated;
  expect(result.ok()).toBeTruthy();
  const model = result.request().postDataJSON();
  expect(model.fields[2]).toMatchObject({ kind: 'boolean', required: true });
  const view = await result.json();
  expect(view.route).toBe('/v1/generated/sample_items');
  expect(view.permissions).toEqual(['read', 'create', 'update', 'delete'].map((k) => 'generated.sample_items.' + k));
  for (const [file, marker] of [
    ['migration.sql', 'AUTOINCREMENT'],
    ['migration.mysql.sql', 'AUTO_INCREMENT'],
    ['migration.postgres.sql', 'GENERATED ALWAYS AS IDENTITY'],
  ]) {
    expect(view.files.find((f) => f.path === 'server/generated/sample_items/' + file)?.content).toContain(marker);
  }
  const path = 'web/src/generated/sample_items/index.tsx';
  await select(page, '预览文件', path);
  const code = page.locator('pre.ys-gen-code');
  await expect(code).toHaveText(view.files.find((f) => f.path === path).content);
  await expect(code).toContainText('启用');
  await snapshot('generator-code');
  const [download, zip] = await Promise.all([
    page.waitForEvent('download'), response('archive'), button(confirm, '下载 ZIP').click(),
  ]);
  expect(zip.ok()).toBeTruthy();
  expect(zip.request().postDataJSON()).toEqual(model);
  expect(download.suggestedFilename()).toBe('sample_items.zip');
  const bytes = await readFile(await download.path());
  expect(bytes.subarray(0, 4).toString('hex')).toBe('504b0304');
  expect(bytes.equals(Buffer.from((await zip.json()).data, 'base64'))).toBeTruthy();
  await page.keyboard.press('Escape');
  await expect(confirm).toHaveCount(0);
  await button(root, '移除字段 3').click();
  if (table) {
    await select(page, '选择模板', '数据表 · ' + table);
    await button(confirm, '替换').click();
    await expect(input(root, '模块名')).toHaveValue(table);
  }
  await select(page, '选择模板', '空白');
  if (!table) await button(confirm, '替换').click();
  await expect(input(root, '模块名')).toHaveValue('');
  await expect(button(root, '移除字段 1')).toBeDisabled();
  await select(page, '选择模板', '示例');
  await expect(input(root, '字段名 1')).toHaveValue('display_name');
}
