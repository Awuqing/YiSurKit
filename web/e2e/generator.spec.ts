import { expect, test, type Locator, type Page } from '@playwright/test';
import { execFile, spawn, type ChildProcess } from 'node:child_process';
import { once } from 'node:events';
import { mkdir, mkdtemp, readFile, rm, symlink } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { resolve } from 'node:path';
import { createInterface } from 'node:readline';
import { promisify } from 'node:util';
import { testEnvironment } from './environment';

const command = promisify(execFile);
const field = (page: Page | Locator, name: string) => page.getByLabel(name, { exact: true });
const button = (page: Page | Locator, name: string) =>
  page.getByRole('button', {
    name: /^[\u4e00-\u9fff]{2}$/.test(name) ? new RegExp('^' + name[0] + '\\s*' + name[1] + '$') : name,
    exact: true,
  });

async function select(page: Page, label: string, option: string) {
  await page.getByRole('combobox', { name: label, exact: true }).click();
  await page.locator('.ant-select-dropdown:visible').getByText(option, { exact: true }).click();
}

async function login(page: Page, origin: string, phone: string) {
  await page.goto(origin);
  await field(page, '手机号').fill(phone);
  await button(page, '获取验证码').click();
  await expect(page.getByRole('status')).toHaveText('测试验证码已填入');
  await button(page, '登录').click();
  await expect(page.locator('header')).toBeVisible();
}

async function capture(page: Page, name: string) {
  await expect
    .poll(() =>
      page.evaluate(
        () =>
          document.documentElement.scrollWidth <= innerWidth &&
          [...document.querySelectorAll('main, .ys-generator')].every(
            (el) => el.scrollWidth <= el.clientWidth + 1,
          ),
      ),
    )
    .toBe(true);
  const root = process.env.YISURKIT_SCREENS;
  if (!root) return;
  await mkdir(root, { recursive: true });
  await page.screenshot({ path: resolve(root, name + '.png'), fullPage: false, animations: 'disabled' });
}

// 只在独占临时项目中生成固定的验收样例，不改开发者源码或已有数据库。
test('选表、授权、即时接入与重新构建', async ({ page, browser }) => {
  test.setTimeout(150_000);
  const bin = process.env.YISURKIT_BIN || resolve('../server/bin/kit');
  const name = (await readFile('../server/go.mod', 'utf8')).split(/\s+/)[1];
  const driver = process.env.YISURKIT_E2E_SQL_DRIVER || 'sqlite';
  const dsn = process.env.YISURKIT_E2E_SQL_DSN || '';
  if (
    !['sqlite', 'mysql', 'postgres'].includes(driver) ||
    (driver === 'sqlite' ? dsn !== '' : dsn.split('{n}').length !== 2)
  )
    throw new Error('请配置独立的空测试库');
  const env = {
    ...testEnvironment(),
    YISURKIT_SQL_DRIVER: driver,
    YISURKIT_SQL_DSN: dsn.replace('{n}', '4'),
    YISURKIT_SQL_REQUIRE_EMPTY: '0',
    YISURKIT_MODULES: 'all',
    YISURKIT_ADMIN_PHONE: '19900000001',
    YISURKIT_INSPECT_TABLES: '',
    GOWORK: 'off',
    GOPROXY: 'off',
  };
  const root = await mkdtemp(resolve(tmpdir(), 'kit-generator-'));
  const project = resolve(root, 'project');
  const serverDir = resolve(project, 'server');
  const web = resolve(project, 'web');
  const data = resolve(root, 'data');
  const built = resolve(root, process.platform === 'win32' ? 'site.exe' : 'site');
  const errors: string[] = [];
  page.on('pageerror', (err) => errors.push(err.message));
  let server: ChildProcess | undefined;
  async function stop() {
    if (server && server.exitCode === null && server.signalCode === null) {
      const done = once(server, 'exit');
      server.kill('SIGTERM');
      await done;
    }
  }
  async function start(compiled: boolean) {
    const running = spawn(
      compiled ? built : bin,
      [
        'serve',
        '-local',
        '-addr',
        '127.0.0.1:0',
        '-data',
        data,
        '-web',
        compiled ? resolve(web, 'dist') : process.env.YISURKIT_TEST_WEB || resolve('dist'),
        ...(compiled ? [] : ['-project', project]),
      ],
      { stdio: ['ignore', 'pipe', 'inherit'], env },
    );
    server = running;
    const lines = createInterface({ input: running.stdout });
    const [line] = await Promise.race([
      once(lines, 'line'),
      once(running, 'exit').then(() => {
        throw new Error('生成器验收服务未启动');
      }),
    ]);
    const origin = line.split(' ')[1] as string;
    expect(origin).toMatch(/^http:\/\/127\.0\.0\.1:\d+$/);
    return origin;
  }
  try {
    await command(
      bin,
      ['export', '-source', resolve('..'), '-out', project, '-preset', 'system', '-module', name, '-modules', 'all'],
      { env },
    );
    await command('go', ['run', '-mod=readonly', '../web/e2e/seed.go', data], {
      cwd: serverDir,
      env: { ...env, YISURKIT_GENERATOR_FIXTURE: '1' },
    });
    const origin = await start(false);
    await login(page, origin, '19900000001');
    const { csrfToken } = await (await page.request.get(origin + '/v1/session')).json();
    const headers = { 'X-CSRF-Token': csrfToken };
    expect(
      (
        await page.request.put(origin + '/v1/roles/librarian', {
          headers,
          data: { name: '图书查阅', permissions: [], scope: 'all', revision: 0 },
        })
      ).ok(),
    ).toBeTruthy();
    expect(
      (
        await page.request.post(origin + '/v1/users', {
          headers: { ...headers, 'Idempotency-Key': 'generator-e2e-0001' },
          data: { name: '小李', phone: '19900000004', role: 'librarian', unit: 'root' },
        })
      ).ok(),
    ).toBeTruthy();
    expect(
      (
        await page.request.post(origin + '/v1/users', {
          headers: { ...headers, 'Idempotency-Key': 'generator-e2e-0002' },
          data: { name: '小王', phone: '19900000005', role: 'librarian', unit: 'root' },
        })
      ).ok(),
    ).toBeTruthy();
    await page.getByRole('link', { name: '代码生成' }).click();
    const rootForm = page.getByRole('region', { name: '代码生成' });
    await expect(button(rootForm, '生成并接入')).toBeEnabled();
    const search = page.getByRole('combobox', { name: '数据来源', exact: true });
    await search.click();
    await search.fill('goods33');
    await page.locator('.ant-select-dropdown:visible').getByText('数据表 · goods33', { exact: true }).click();
    await expect(field(page, '模块名')).toHaveValue('goods33');
    await button(rootForm, '刷新数据表和角色').click();
    await expect(search).toBeEnabled();
    await expect(page.getByRole('radio', { name: '复制结构' })).toBeChecked();
    await select(page, '数据来源', '数据表 · draft');
    await expect(page.getByRole('radio', { name: '读写原表' })).toBeDisabled();
    await select(page, '数据来源', '数据表 · books');
    await expect(field(page, '页面标题')).toHaveValue(driver === 'sqlite' ? 'books' : '图书管理');
    await expect(field(page, '显示名称 1')).toHaveValue(driver === 'sqlite' ? 'book_name' : '图书名称');
    await page.getByRole('radio', { name: '读写原表' }).check();
    await expect(field(page, '字段名 1')).toBeDisabled();
    await button(page, '移除字段 3').click();
    await select(page, '恢复字段', 'notes');
    await expect(field(page, '最多字数 3')).toHaveValue('4096');
    await page.getByRole('radio', { name: '复制结构' }).check();
    await page.getByRole('radio', { name: '读写原表' }).check();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await field(page, '页面标题').fill('图书目录');
    await field(page, '显示名称 1').fill('书名');
    await field(page, '显示名称 2').fill('库存');
    await field(page, '显示名称 3').fill('备注');
    await select(page, '类型 3', '多行文本');
    await field(page, '列表显示 3').uncheck();
    await button(page, '上移字段 2').click();
    await expect(field(page, '显示名称 1')).toHaveValue('库存');
    await select(page, '菜单目录', '配置与资源');
    await select(page, '授权角色', '图书查阅');
    await page.keyboard.press('Escape');
    await expect(page.locator('.ant-select-dropdown:visible')).toHaveCount(0);
    await expect(field(page, '图书查阅 编辑')).not.toBeChecked();
    await capture(page, 'module-editor');
    await page.setViewportSize({ width: 390, height: 844 });
    await page.evaluate(() => window.scrollTo(0, 0));
    await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(0);
    await expect(page.locator('header')).toHaveCount(1);
    await expect(page.locator('header')).toHaveCSS('height', '54px');
    await expect(page.locator('main h1')).toBeInViewport();
    await capture(page, 'module-mobile');
    await button(rootForm, '生成并接入').scrollIntoViewIfNeeded();
    await capture(page, 'module-mobile-actions');
    await page.setViewportSize({ width: 1280, height: 820 });
    await button(rootForm, '预览代码').click();
    const preview = page.getByRole('dialog');
    await expect(preview.locator('pre')).toContainText('codegen.Register');
    await expect(preview).toContainText('/v1/generated/books');
    const response = page.waitForResponse((r) => r.url().endsWith('/v1/generator/apply'));
    await button(preview, '生成并接入').click();
    const applied = await response;
    expect(applied.status()).toBe(200);
    await expect(page).toHaveURL(origin + '/#/generated/books');
    await expect(page.getByRole('link', { name: '图书目录' })).toHaveAttribute('aria-current', 'page');
    await expect(page.locator('thead th')).toHaveText(['ID', '库存', '书名', '操作']);
    await expect(page.locator('tbody')).toContainText('旧书');
    await expect(page.locator('tbody')).not.toContainText('原表有记录');
    await button(page, '详情').click();
    await expect(page.getByRole('dialog')).toContainText('原表有记录');
    await page.keyboard.press('Escape');
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await button(page, '编辑').click();
    await field(page, '书名').fill('新书');
    await field(page, '库存').fill('15');
    await page.getByRole('dialog').locator('textarea').first().fill('一行\n两行');
    await button(page, '保存').click();
    await expect(page.locator('tbody')).toContainText('新书');
    await capture(page, 'module-records');
    await button(page, '新增').click();
    await field(page, '书名').fill('第二册');
    await field(page, '库存').fill('0');
    await button(page, '保存').click();
    await expect(page.locator('tbody tr[data-row-key]')).toHaveCount(2);
    await expect(
      page
        .locator('tbody tr[data-row-key]')
        .filter({ hasText: '第二册' })
        .getByRole('cell', { name: '0', exact: true }),
    ).toBeVisible();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    const keyword = field(page, '搜索');
    await keyword.click();
    await keyword.fill('第二');
    await expect(keyword).toHaveValue('第二');
    const [filtered] = await Promise.all([
      page.waitForResponse(
        (r) => {
          const url = new URL(r.url());
          return r.request().method() === 'GET' && url.pathname === '/v1/generated/books' && url.searchParams.has('q');
        },
        { timeout: 6000 },
      ),
      keyword.press('Enter'),
    ]);
    expect(new URL(filtered.url()).searchParams.get('q')).toBe('第二');
    expect(filtered.status()).toBe(200);
    await expect(page.locator('tbody tr[data-row-key]')).toHaveCount(1);
    await expect(page.locator('tbody tr[data-row-key]')).toContainText('第二册');
    await button(page, '删除').click();
    await button(page.locator('.ant-popconfirm'), '删除').click();
    await expect(page.locator('tbody')).not.toContainText('第二册');

    const reader = await browser.newPage();
    try {
      await login(reader, origin, '19900000004');
      await expect(reader.getByRole('heading', { name: '图书目录' })).toBeVisible();
      await expect(reader.locator('tbody')).toContainText('新书');
      for (const name of ['新增', '编辑', '删除']) await expect(button(reader, name)).toHaveCount(0);
      const session = await (await reader.request.get(origin + '/v1/session')).json();
      const denied = await reader.request.post(origin + '/v1/generated/books', {
        headers: { 'X-CSRF-Token': session.csrfToken },
        data: { bookName: '未授权', stock: 1 },
      });
      expect(denied.status()).toBe(403);
      await expect(reader.getByRole('link', { name: '代码生成' })).toHaveCount(0);
      await capture(reader, 'module-reader');
      await page.getByRole('link', { name: '代码生成' }).click();
      await expect(button(rootForm, '生成并接入')).toBeEnabled();
      await select(page, '数据来源', '数据表 · books');
      await expect(button(rootForm, '生成并接入')).toBeDisabled();
      await field(page, '模块名').fill('warehouse');
      await field(page, '页面标题').fill('新书入库');
      await field(page, '显示名称 1').fill('书名');
      await field(page, '显示名称 2').fill('库存');
      await button(page, '移除字段 3').click();
      await field(page, '列表显示 1').uncheck();
      await field(page, '列表显示 2').uncheck();
      await button(rootForm, '生成并接入').click();
      await expect(field(page, '列表显示 1')).toBeFocused();
      await field(page, '列表显示 1').check();
      await field(page, '列表显示 2').check();
      await select(page, '授权角色', '图书查阅');
      await page.keyboard.press('Escape');
      await field(page, '图书查阅 新增').check();
      await button(rootForm, '刷新数据表和角色').click();
      await expect(field(page, '图书查阅 新增')).toBeEnabled();
      await expect(field(page, '图书查阅 新增')).toBeChecked();
      await button(rootForm, '生成并接入').click();
      await expect(page.getByRole('heading', { name: '新书入库' })).toBeVisible();
      await expect(page.locator('tbody')).not.toContainText('新书');
      await button(page, '新增').click();
      await field(page, '书名').fill('独立记录');
      await field(page, '库存').fill('2');
      await button(page, '保存').click();
      await expect(page.locator('tbody')).toContainText('独立记录');
      expect((await reader.request.get(origin + '/v1/session')).status()).toBe(401);
      await login(reader, origin, '19900000005');
      await reader.getByRole('link', { name: '新书入库' }).click();
      await expect(reader.locator('tbody')).toContainText('独立记录');
      await button(reader, '新增').click();
      await field(reader, '书名').fill('查阅员登记');
      await field(reader, '库存').fill('4');
      await button(reader, '保存').click();
      await expect(reader.locator('tbody')).toContainText('查阅员登记');
      for (const action of ['编辑', '删除']) await expect(button(reader, action)).toHaveCount(0);
      const updated = await (await reader.request.get(origin + '/v1/session')).json();
      expect(
        (
          await reader.request.delete(origin + '/v1/generated/warehouse/1?revision=1', {
            headers: { 'X-CSRF-Token': updated.csrfToken },
          })
        ).status(),
      ).toBe(403);
    } finally {
      await reader.close();
    }
    await stop();
    await symlink(resolve('node_modules'), resolve(web, 'node_modules'), 'junction');
    await Promise.all([
      command('go', ['test', '-mod=readonly', '-count=1', './generated/...'], { cwd: serverDir, env }),
      command('go', ['build', '-mod=readonly', '-o', built, './cmd/kit'], { cwd: serverDir, env }),
      command(process.execPath, [resolve('node_modules/typescript/bin/tsc'), '--noEmit'], { cwd: web, env }),
      command(process.execPath, [resolve('node_modules/vite/bin/vite.js'), 'build'], { cwd: web, env }),
    ]);
    const next = await start(true);
    const schemas: string[] = [];
    page.on('request', (r) => {
      if (r.url().endsWith('/schema')) schemas.push(r.url());
    });
    await page.goto(next + '/#/generated/books');
    await expect(page.locator('tbody')).toContainText('新书');
    await expect(page.locator('tbody')).not.toContainText('独立记录');
    await expect(page.locator('thead th')).toHaveText(['ID', '库存', '书名', '操作']);
    await page.getByRole('link', { name: '新书入库' }).click();
    await expect(page.locator('tbody')).toContainText('独立记录');
    await expect(page.locator('tbody')).not.toContainText('新书');
    expect(schemas).toEqual([]);
    expect(errors).toEqual([]);
  } finally {
    await stop();
    await rm(root, { recursive: true, force: true });
  }
});
