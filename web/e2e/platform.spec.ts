import { expect, test, type Page, type Locator } from '@playwright/test';
import { withMode, login } from './isolated';

const press = (root: Page | Locator, name: string) =>
  root
    .getByRole('button', { name: new RegExp('(?:^| )' + name + '$') })
    .click();
async function gotoPage(page: Page, key: string, title: string) {
  await page.evaluate((v) => {
    location.hash = '/' + v;
  }, key);
  await expect(
    page.getByRole('heading', { name: title, exact: true }),
  ).toBeVisible();
}
async function narrow(page: Page) {
  await page.setViewportSize({ width: 390, height: 844 });
  await expect
    .poll(() =>
      page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    )
    .toBe(true);
}
test('单系统岗位、文章、工单、接口文档与访问记录', async ({ page }) =>
  withMode('single', async (origin) => {
    const external = new Set<string>(),
      failures: string[] = [];
    page.on('request', (r) => {
      if (/^https?:/.test(r.url()) && new URL(r.url()).origin !== origin)
        external.add(new URL(r.url()).origin);
    });
    page.on('pageerror', (e) => failures.push(e.message));
    await page.goto(origin);
    await login(page);
    await expect(
      page.getByRole('button', { name: /消息中心，未读/ }),
    ).toBeVisible();
    await gotoPage(page, 'organization', '岗位与用户组');
    await press(page, '新增岗位');
    const panel = page.getByRole('dialog').last();
    await panel.getByLabel('名称', { exact: true }).fill('售后服务专员');
    await press(panel, '保存');
    await expect(page.getByText('售后服务专员', { exact: true })).toBeVisible();
    await gotoPage(page, 'articles', '文章管理');
    await press(page, '写文章');
    await panel.getByLabel('标题', { exact: true }).fill('文件使用指南');
    await panel
      .getByLabel('正文', { exact: true })
      .fill('在文件管理中选择上传。');
    await press(panel, '保存');
    await expect(panel).toBeHidden();
    await page.getByRole('button', { name: /^删\s*除$/ }).click();
    await press(page.locator('.ant-popconfirm'), '移入回收站');
    await expect(page.getByText('文件使用指南', { exact: true })).toHaveCount(
      0,
    );
    await gotoPage(page, 'recycle', '回收站');
    await expect(page.getByText('文件使用指南', { exact: true })).toBeVisible();
    await narrow(page);
    await press(page, '恢复为草稿');
    await expect(page.getByText('文件使用指南', { exact: true })).toHaveCount(
      0,
    );
    await page.setViewportSize({ width: 1440, height: 920 });
    await gotoPage(page, 'articles', '文章管理');
    await press(page, '发布');
    const dialog = page.locator('.ant-modal:visible').last();
    await press(dialog, '确认发布');
    await expect(dialog).toBeHidden();
    await page.getByRole('tab', { name: '读者视图' }).click();
    await press(page, '文件使用指南');
    await expect(panel.locator('article')).toHaveText('在文件管理中选择上传。');
    await press(panel, '关闭');
    await expect(panel).toBeHidden();
    await gotoPage(page, 'tickets', '服务工单');
    await press(page, '提交工单');
    await dialog.getByLabel('标题', { exact: true }).fill('上传文件咨询');
    await dialog
      .getByLabel('问题描述', { exact: true })
      .fill('文件应当放在哪个目录？');
    await dialog.locator('input[type=file]').setInputFiles({
      name: 'detail.txt',
      mimeType: 'text/plain',
      buffer: Buffer.from('example'),
    });
    await press(dialog, '提交');
    await expect(panel.getByText('文件应当放在哪个目录？')).toBeVisible();
    await expect(panel.getByText('detail.txt')).toBeVisible();
    await press(panel, '回复');
    await dialog.getByLabel('说明').fill('已提供操作指南。');
    await press(dialog, '确认');
    await expect(panel.getByText('已提供操作指南。')).toBeVisible();
    await narrow(page);
    await press(panel, '关闭');
    await expect(panel).toBeHidden();
    await expect(page.getByText('上传文件咨询', { exact: true })).toBeVisible();
    await narrow(page);
    await page.setViewportSize({ width: 1440, height: 920 });
    await gotoPage(page, 'gateway', '接口管理');
    await page.getByRole('tab', { name: '功能模块' }).click();
    await press(page, '生成启动配置');
    await press(panel, '仅基础后台');
    await expect(panel).toContainText('YISURKIT_MODULES=core');
    await panel.getByRole('checkbox', { name: '文章内容' }).check();
    await expect(panel).toContainText('YISURKIT_MODULES=articles');
    await narrow(page);
    await press(panel, '关闭');
    await expect(panel).toBeHidden();
    await page.setViewportSize({ width: 1440, height: 920 });
    await page.getByRole('tab', { name: '接口文档' }).click();
    await expect(page.locator('.swagger-ui .info')).toBeVisible({
      timeout: 12000,
    });
    const doc = await (
      await page.request.get(origin + '/v1/docs/openapi.json')
    ).json();
    expect(doc.paths['/v1/tickets']).toHaveProperty('post');
    expect(doc.paths['/v1/articles']).toHaveProperty('get');
    await expect(page.locator('.swagger-ui .try-out__btn')).toHaveCount(0);
    await page.getByText('查询调试', { exact: true }).click();
    const units = page
      .locator('.swagger-ui .opblock')
      .filter({ hasText: '/v1/units' })
      .first();
    await units.locator('.opblock-summary-control').click();
    await expect(
      page.locator('.swagger-ui .opblock:not(.opblock-get)'),
    ).toHaveCount(0);
    await units.locator('.try-out__btn').click();
    const queried = page.waitForResponse(
      (r) => r.url() === origin + '/v1/units' && r.request().method() === 'GET',
    );
    await units.locator('.execute').click();
    expect((await queried).status()).toBe(200);
    await expect(units.locator('.live-responses-table')).toContainText('items');
    await page.getByText('完整文档', { exact: true }).click();
    await expect(page.locator('.swagger-ui .info')).toBeVisible();
    await gotoPage(page, 'traces', '访问日志');
    await expect(
      page.locator('table tbody tr[data-row-key]').first(),
    ).toBeVisible();
    expect([...external]).toEqual([]);
    expect(failures).toEqual([]);
  }));
test('精简模式只装载显式启用的基础模块', async ({ page }) =>
  withMode(
    'single',
    async (origin) => {
      await page.goto(origin);
      await login(page);
      await expect(
        page.getByRole('button', { name: /消息中心，未读/ }),
      ).toHaveCount(0);
      await press(page, '账号菜单');
      await page.getByRole('menuitem', { name: '启动模块' }).click();
      const panel = page.getByRole('dialog', { name: '启动模块' });
      await expect(panel).toContainText('YISURKIT_MODULES=core');
      await expect(
        panel.getByRole('button', { name: '保存为项目默认' }),
      ).toHaveCount(0);
      await panel.getByRole('checkbox', { name: '审计中心' }).check();
      await expect(panel).toContainText('YISURKIT_MODULES=auditplus,gateway');
      await narrow(page);
      await press(panel, '关闭');
      for (const path of [
        '/v1/inbox',
        '/v1/tickets',
        '/v1/articles',
        '/v1/events',
        '/v1/docs/openapi.json',
      ])
        expect((await page.request.get(origin + path)).status()).toBe(404);
    },
    { YISURKIT_MODULES: 'core' },
  ));
test('站点品牌、界面偏好、历史恢复与程序凭据', async ({ page, browser }) =>
  withMode('single', async (origin) => {
    const errors: string[] = [];
    page.on('pageerror', (e) => errors.push(e.message));
    await page.goto(origin);
    await login(page);
    const dialog = page.getByRole('dialog').last();
    await gotoPage(page, 'controls', '站点设置');
    await page.getByLabel('系统名称', { exact: true }).fill('联调管理站');
    await page.getByLabel('登录页说明', { exact: true }).fill('仅供本地验证');
    await press(page, '保存');
    await expect(page.locator('.kit-wordmark')).toContainText('联调管理站');
    const other = await browser.newPage({
      locale: 'zh-CN',
      viewport: { width: 390, height: 844 },
    });
    try {
      await other.goto(origin);
      await expect(other.locator('.kit-wordmark')).toContainText('联调管理站');
      await expect(other.getByText('仅供本地验证')).toBeVisible();
      await narrow(other);
    } finally {
      await other.close();
    }
    await page.getByRole('tab', { name: '变更历史' }).click();
    await press(page, '对比');
    await expect(dialog).toContainText('联调管理站');
    await dialog.getByRole('button', { name: '恢复此版' }).first().click();
    await page.locator('.ant-popconfirm').getByRole('button').last().click();
    await expect(page.locator('.kit-wordmark')).toContainText('YiSurKit');
    await press(page, '账号菜单');
    await page.getByText('界面偏好', { exact: true }).click();
    await dialog.getByLabel('主题', { exact: true }).click();
    await page
      .locator('.ant-select-dropdown:visible')
      .getByText('深色', { exact: true })
      .click();
    await press(dialog, '保存');
    await expect(page.locator('html')).toHaveAttribute(
      'data-appearance',
      'dark',
    );
    await page.reload();
    await expect(page.locator('html')).toHaveAttribute(
      'data-appearance',
      'dark',
    );
    await gotoPage(page, 'apikeys', '访问凭据');
    await page.getByRole('tab', { name: '服务账号' }).click();
    await press(page, '创建服务账号');
    await dialog.getByLabel('名称', { exact: true }).fill('本地同步服务');
    await press(dialog, '创建');
    await expect(page.getByText('本地同步服务', { exact: true })).toBeVisible();
    await page.getByRole('tab', { name: '访问凭据' }).click();
    await press(page, '签发凭据');
    await dialog.getByLabel('名称', { exact: true }).fill('同步调用');
    await dialog.getByLabel('使用账号', { exact: true }).click();
    await page
      .locator('.ant-select-dropdown:visible')
      .getByText('本地同步服务', { exact: true })
      .click();
    await dialog.getByLabel('允许的接口', { exact: true }).click();
    await page
      .locator('.ant-select-dropdown:visible')
      .getByText(/查看可见文件/)
      .click();
    await dialog.getByLabel('名称', { exact: true }).click();
    await press(dialog, '确认签发');
    await expect(
      dialog.getByText('保存访问凭据', { exact: true }),
    ).toBeVisible();
    await press(dialog, '已保存');
    await expect(
      page.getByRole('row', { name: /同步调用 本地同步服务/ }),
    ).toBeVisible();
    await press(page, '撤销');
    await page.locator('.ant-popconfirm').getByRole('button').last().click();
    await expect(
      page.getByText('已撤销', { exact: true }).first(),
    ).toBeVisible();
    await gotoPage(page, 'events', '事件订阅');
    await page.getByRole('tab', { name: '事件目录' }).click();
    await expect(page.getByText('OpenTicket', { exact: true })).toBeVisible();
    await narrow(page);
    expect(errors).toEqual([]);
  }));

test('工作交接会核对接收人、更新岗位负责人并保留记录', async ({ page }) =>
  withMode('single', async (origin) => {
    await page.goto(origin);
    await login(page);
    const { csrfToken } = await (
      await page.request.get(origin + '/v1/session')
    ).json();
    const headers = { 'X-CSRF-Token': csrfToken };
    async function person(name: string, id: string) {
      const res = await page.request.post(origin + '/v1/users', {
        headers: { ...headers, 'Idempotency-Key': 'handover-spec-case-' + id },
        data: { name, phone: '199000000' + id, unit: 'root', role: 'user' },
      });
      expect(res.status()).toBe(200);
      return (await res.json()).id;
    }
    const source = await person('赵一', '45');
    const target = await person('钱二', '46');
    const team = await page.request.put(origin + '/v1/teams/duty', {
      headers,
      data: {
        key: 'duty',
        kind: 'group',
        name: '值班组',
        leader: source,
        members: [target],
        enabled: true,
        revision: 0,
        unit: '',
        position: 1,
      },
    });
    expect(team.status()).toBe(200);
    await gotoPage(page, 'organization', '岗位与用户组');
    await page.getByRole('tab', { name: '工作交接' }).click();
    await press(page, '发起交接');
    const drawer = page.getByRole('dialog').last();
    for (const [label, name] of [
      ['交接人', '赵一'],
      ['接收人', '钱二'],
    ]) {
      await drawer.getByRole('combobox', { name: label }).click();
      await page
        .locator('.ant-select-dropdown:visible')
        .getByText(name, { exact: false })
        .first()
        .click();
    }
    await drawer.getByRole('checkbox', { name: /负责人安排/ }).check();
    await drawer.getByPlaceholder('交接原因').fill('调岗交接');
    await drawer.getByRole('checkbox', { name: /停用原账号/ }).check();
    await narrow(page);
    await press(drawer, '确认交接');
    await press(page.locator('.ant-popconfirm:visible'), '确认交接');
    await expect(drawer).toBeHidden();
    await expect(page.getByText(/赵一 → 钱二/)).toBeVisible();
    const groups = await (await page.request.get(origin + '/v1/teams')).json();
    expect(groups.items[0].leader).toBe(target);
    const result = await (
      await page.request.get(origin + '/v1/users?userId=' + source)
    ).json();
    expect(result.items[0].disabled).toBe(true);
    await gotoPage(page, 'users', '用户管理');
    await press(page, '注销账号');
    const closeDialog = page.getByRole('dialog');
    await closeDialog.getByLabel('注销原因').fill('工作交接已完成');
    await press(closeDialog, '确认注销');
    await expect(closeDialog).toBeHidden();
    await expect(page.getByText('已注销', { exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: '注销账号' })).toHaveCount(0);
    await narrow(page);
  }));
