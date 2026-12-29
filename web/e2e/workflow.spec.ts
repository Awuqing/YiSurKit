import { expect, test, type Page } from '@playwright/test';
import { spawn, type ChildProcess } from 'node:child_process';
import { once } from 'node:events';
import { createInterface } from 'node:readline';
import { mkdir } from 'node:fs/promises';
import { resolve } from 'node:path';
import { verifyGenerator } from '../src/generator/acceptance.mjs';
import { verifyResources } from '../src/resources/acceptance.mjs';
import { testEnvironment } from './environment';

let server: ChildProcess;
let origin: string;
const button = (page: Page, name: string) =>
  page.getByRole('button', { name: new RegExp('(^| )' + name + '($| )') });
const input = (page: Page, name: string) =>
  page.getByLabel(name, { exact: true });
const dialog = (page: Page) => page.getByRole('dialog').last();

async function capture(page: Page, name: string) {
  await expect(page.locator('.ant-message-notice')).toHaveCount(0);
  await expect
    .poll(() =>
      page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
    )
    .toBe(true);
  const dir = process.env.YISURKIT_SCREENS;
  if (!dir) return;
  await mkdir(dir, { recursive: true });
  await page.screenshot({
    path: resolve(dir, name + '.png'),
    animations: 'disabled',
  });
}
async function login(page: Page, phone: string) {
  await page.goto(origin);
  await input(page, '手机号').fill(phone);
  await button(page, '获取验证码').click();
  await expect(page.getByRole('status')).toHaveText('测试验证码已填入');
  await button(page, '登录').click();
  await expect(page.locator('header')).toBeVisible();
}
async function open(page: Page, name: string) {
  if ((page.viewportSize()?.width ?? 0) < 861)
    await button(page, '打开菜单').click();
  const scope =
    (page.viewportSize()?.width ?? 0) < 861
      ? page.locator('.ant-drawer:visible')
      : page.locator('aside');
  const groups: Record<string, string[]> = {
    组织与权限: ['用户管理', '角色与权限', '部门管理', '菜单管理'],
    配置与资源: ['参数设置', '数据字典', '文件管理'],
    监控与日志: ['运行监控', '定时任务', '操作日志', '登录日志'],
    内部协作: ['共享资料'],
  };
  for (const [label, links] of Object.entries(groups)) {
    if (!links.includes(name)) continue;
    const group = scope.getByRole('button', { name: label, exact: true });
    if ((await group.getAttribute('aria-expanded')) !== 'true')
      await group.click();
  }
  await scope.getByRole('link', { name, exact: true }).click();
  await expect(page.getByRole('heading', { name, exact: true })).toBeVisible();
}
async function start(page: Page, dir: string, site: number) {
  const driver = process.env.YISURKIT_E2E_SQL_DRIVER || 'sqlite';
  const dsn = process.env.YISURKIT_E2E_SQL_DSN || '';
  if (
    !['sqlite', 'mysql', 'postgres'].includes(driver) ||
    (driver === 'sqlite' ? dsn !== '' : dsn.split('{n}').length !== 2)
  ) {
    throw new Error('外部测试库须用 {n} 为各用例分配独立空库');
  }
  server = spawn(
    process.env.YISURKIT_BIN || resolve('../server/bin/kit'),
    [
      'serve',
      '-local',
      '-addr',
      '127.0.0.1:0',
      '-data',
      dir,
      '-web',
      process.env.YISURKIT_TEST_WEB || resolve('dist'),
    ],
    {
      stdio: ['ignore', 'pipe', 'inherit'],
      env: {
        ...testEnvironment(),
        // 核心角色用例核对精确菜单列表。目录和资源用例同时覆盖完整站点。
        YISURKIT_MODULES: site === 1 ? 'core' : 'all',
        YISURKIT_ADMIN_PHONE: '19900000001',
        YISURKIT_SQL_DRIVER: driver,
        YISURKIT_SQL_DSN: dsn.replace('{n}', String(site)),
        YISURKIT_SQL_REQUIRE_EMPTY: driver === 'sqlite' ? '0' : '1',
      },
    },
  );
  const lines = createInterface({ input: server.stdout! });
  const [line] = await Promise.race([
    once(lines, 'line'),
    once(server, 'exit').then(() => {
      throw new Error('本地服务启动失败');
    }),
  ]);
  origin = line.split(' ')[1];
  expect(origin).toMatch(/^http:\/\/127\.0\.0\.1:\d+$/);
  await login(page, '19900000001');
}
test.afterEach(async () => {
  if (server?.pid && server.exitCode === null) {
    const closed = once(server, 'exit');
    server.kill('SIGTERM');
    await closed;
  }
});

async function choose(page: Page, field: string, label: string | RegExp) {
  await dialog(page)
    .getByRole('combobox', { name: new RegExp('(?:^| )' + field + '$') })
    .click();
  await page
    .locator('.ant-select-dropdown:visible')
    .getByText(label, { exact: true })
    .click();
}
test('部门、角色、资料授权与会话撤销', async ({ page, browser }, info) => {
  const errors: string[] = [];
  page.on('pageerror', (err) => errors.push(err.message));
  await page.setViewportSize({ width: 1360, height: 900 });
  await start(page, info.outputPath('data'), 1);
  await open(page, '部门管理');
  await button(page, '新建部门').click();
  await input(page, '部门名称').fill('平台一部');
  await expect(input(page, '部门编号')).toBeHidden();
  await button(page, '保存').click();
  await expect(page.locator('tbody')).toContainText('平台一部');
  await open(page, '角色与权限');
  await button(page, '新建角色').click();
  await input(page, '角色名称').fill('资料协作');
  await expect(input(page, '角色编号')).toBeHidden();
  await choose(page, '数据范围', '本部门');
  await dialog(page).getByText('使用文件管理', { exact: true }).click();
  await dialog(page).getByText('查看用户', { exact: true }).click();
  await capture(page, 'role-edit');
  await button(page, '保存角色').click();
  await expect(page.locator('tbody')).toContainText('资料协作');
  await open(page, '用户管理');
  await button(page, '新建用户').click();
  await input(page, '用户名称').fill('王辰');
  await input(page, '手机号').fill('19900000002');
  await choose(page, '角色', '资料协作');
  await choose(page, '所属部门', /平台一部/);
  await dialog(page).getByRole('button', { name: '新建用户' }).click();
  const row = page.locator('tbody tr').filter({ hasText: '王辰' });
  await expect(row).toBeVisible();
  await expect(row).toContainText('资料协作');
  await expect(row).toContainText('平台一部');
  await page.getByRole('searchbox', { name: '搜索用户' }).fill('王辰');
  await page.getByRole('searchbox', { name: '搜索用户' }).press('Enter');
  await expect(page.locator('tbody')).not.toContainText('初始管理员');
  await expect(row).toBeVisible();
  await capture(page, 'users');
  const employee = await browser.newPage();
  try {
    await login(employee, '19900000002');
    await expect(employee.locator('tbody')).toContainText('王辰');
    await expect(employee.locator('tbody')).not.toContainText('初始管理员');
    await expect(employee.locator('aside a')).toHaveText([
      '用户管理',
      '文件管理',
    ]);
    await row.getByRole('button', { name: '编辑权限' }).click();
    await dialog(page).getByRole('switch').click();
    await expect(dialog(page)).toContainText('停用后，该用户会立即退出');
    await button(page, '保存修改').click();
    await expect(row).toContainText('已停用');
    await employee.reload();
    await expect(input(employee, '手机号')).toBeVisible();
  } finally {
    await employee.close();
  }
  await open(page, '操作日志');
  await expect(page.locator('tbody')).toContainText('修改用户权限');
  await expect(page.locator('tbody')).not.toContainText('ChangeAccess');
  const actor = page.getByPlaceholder('操作人姓名或编号');
  await actor.fill('王辰');
  await button(page, '查询').click();
  await expect(page.locator('tbody')).not.toContainText('修改用户权限');
  await actor.fill('初始管理员');
  await button(page, '查询').click();
  await expect(page.locator('tbody')).toContainText('修改用户权限');
  const change = page.locator('tbody tr').filter({ hasText: '修改用户权限' });
  await expect(change).toContainText('王辰');
  await expect(page.locator('tbody')).toContainText('资料协作');
  await expect(page.locator('tbody')).toContainText('平台一部');
  await capture(page, 'audit');
  await change.getByRole('button', { name: '查看详情' }).click();
  await expect(dialog(page)).toContainText('请求编号');
  await expect(dialog(page).locator('.yk-id-full')).toHaveCount(3);
  await page.keyboard.press('Escape');
  await expect(dialog(page)).toBeHidden();
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, '用户管理');
  await expect(page.getByText('王辰')).toBeVisible();
  await capture(page, 'users-mobile');
  expect(errors).toEqual([]);
});
test('自定义目录、组件白名单与动态路由', async ({ page }, info) => {
  await start(page, info.outputPath('data'), 2);
  await open(page, '菜单管理');
  await button(page, '新建菜单').click();
  await dialog(page).getByText('目录', { exact: true }).click();
  await input(page, '菜单名称').fill('内部协作');
  await expect(input(page, '菜单编号')).toBeHidden();
  await button(page, '保存').click();
  await expect(page.locator('tbody')).toContainText('内部协作');
  const folder = page.locator('tbody tr').filter({ hasText: '内部协作' });
  await folder.getByRole('button', { name: '添加子菜单' }).click();
  await input(page, '菜单名称').fill('共享资料');
  await choose(page, '打开页面', /文件管理/);
  await expect(input(page, '页面地址')).toBeHidden();
  await capture(page, 'menu-editor');
  await dialog(page).getByText('更多设置').click();
  await input(page, '英文名称').fill('Shared');
  await input(page, '菜单编号').fill('team_docs');
  await input(page, '页面地址').fill('/pages/docs');
  await button(page, '保存').click();
  await open(page, '共享资料');
  await expect(page).toHaveURL(/#\/pages\/docs$/);
  await expect(page.locator('.yk-resources')).toBeVisible();
  await button(page, 'English').click();
  await expect(page.getByRole('heading', { name: 'Shared' })).toBeVisible();
  await capture(page, 'menu-en');
  await button(page, '简体中文').click();
  await open(page, '菜单管理');
  await page.getByPlaceholder('搜索菜单或地址').fill('共享资料');
  await page
    .locator('tbody tr')
    .filter({ hasText: '共享资料' })
    .getByRole('button', { name: '编辑' })
    .click();
  await dialog(page).getByRole('switch').click();
  await button(page, '保存').click();
  await expect(page.locator('aside')).not.toContainText('共享资料');
  await expect(page.locator('aside')).not.toContainText('内部协作');
  await page.reload();
  await page.getByPlaceholder('搜索菜单或地址').fill('共享资料');
  await expect(page.locator('tbody')).toContainText('共享资料');
  await page.getByPlaceholder('搜索菜单或地址').clear();
  await expect(page.locator('aside')).not.toContainText('共享资料');
  await button(page, '新建菜单').click();
  await input(page, '菜单名称').fill('我的文档');
  await choose(page, '打开页面', /文件管理/);
  await button(page, '保存').click();
  await open(page, '我的文档');
  await expect(page).toHaveURL(/#\/pages\/menu_[a-f0-9]{20}$/);
  await expect(page.locator('.yk-resources')).toBeVisible();
});
test('系统资源和代码生成器', async ({ page }, info) => {
  test.setTimeout(100000);
  await start(page, info.outputPath('data'), 3);
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  const labels: Record<string, string> = {
    dictionary: '数据字典',
    settings: '参数设置',
    files: '文件管理',
    monitor: '运行监控',
    tasks: '定时任务',
    logins: '登录日志',
  };
  await verifyResources(page, async (key: string) => open(page, labels[key]), {
    snapshot: async (k: string) => capture(page, k),
  });
  await open(page, '代码生成');
  await verifyGenerator(page, {
    snapshot: async (k: string) => capture(page, k),
  });
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, '运行监控');
  await expect(page.locator('.yk-resources')).toBeVisible();
  await capture(page, 'monitor-mobile');
  expect(errors).toEqual([]);
});
