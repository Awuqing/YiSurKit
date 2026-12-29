import {
  test as base,
  expect,
  type Locator,
  type Page,
} from '@playwright/test';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { copyFile, mkdir, readFile } from 'node:fs/promises';
import { dirname, resolve } from 'node:path';
import { createInterface } from 'node:readline';
import type { Spec } from '../../sdk/typescript/src/generated';
import { testEnvironment } from './environment';

// 每条用例独占数据和可写源码副本。即使调用方启用了外部数据库，也不继承其设置。
const test = base.extend<{ site: string }>({
  site: async ({ page }, use, info) => {
    const root = info.outputPath('project');
    for (const relative of [
      'server/go.mod',
      'server/cmd/kit/serve.go',
      'web/src/Generated.tsx',
    ]) {
      const target = resolve(root, relative);
      await mkdir(dirname(target), { recursive: true });
      await copyFile(resolve('..', relative), target);
    }
    const server = spawn(
      process.env.YISURKIT_BIN || resolve('../server/bin/kit'),
      [
        'serve',
        '-local',
        '-addr',
        '127.0.0.1:0',
        '-data',
        info.outputPath('data'),
        '-web',
        process.env.YISURKIT_TEST_WEB || resolve('dist'),
        '-project',
        root,
      ],
      {
        stdio: ['ignore', 'pipe', 'inherit'],
        env: {
          ...testEnvironment(),
          YISURKIT_MODULES: 'all',
          YISURKIT_ADMIN_PHONE: '19900000001',
        },
      }
    );
    const errors: string[] = [];
    page.on('pageerror', (err) => errors.push(err.message));
    try {
      const lines = createInterface({ input: server.stdout! });
      const [line] = await Promise.race([
        once(lines, 'line'),
        once(server, 'exit').then(() => {
          throw new Error('工具验收站点启动失败');
        }),
      ]);
      const origin = line.split(' ')[1];
      expect(origin).toMatch(/^http:\/\/127\.0\.0\.1:\d+$/);
      await page.context().route('**/*', (route) => {
        const url = new URL(route.request().url());
        return /^https?:$/.test(url.protocol) && url.origin !== origin
          ? route.abort()
          : route.continue();
      });
      await page.goto(origin);
      await page.getByLabel('手机号', { exact: true }).fill('19900000001');
      await button(page, '获取验证码').click();
      await expect(page.getByRole('status')).toHaveText('测试验证码已填入');
      await button(page, '登录').click();
      await expect(page.locator('header')).toBeVisible();
      await use(origin);
      expect(errors).toEqual([]);
    } finally {
      if (
        server.pid &&
        server.exitCode === null &&
        server.signalCode === null
      ) {
        const closed = once(server, 'exit');
        server.kill('SIGTERM');
        await closed;
      }
    }
  },
});

const button = (scope: Locator | Page, name: string) =>
  scope.getByRole('button', {
    name: /^[\u4e00-\u9fff]{2}$/.test(name)
      ? new RegExp('^' + name[0] + '\\s*' + name[1] + '$')
      : name,
    exact: true,
  });
const dialog = (page: Page) => page.getByRole('dialog').last();
async function confirm(page: Page) {
  await page.locator('.ant-popconfirm:visible button.ant-btn-primary').click();
}
async function option(page: Page, trigger: Locator, value: string) {
  await trigger.click();
  await page
    .locator('.ant-select-dropdown:visible')
    .getByText(value, { exact: true })
    .click();
}
const choose = (page: Page, field: string, value: string) =>
  option(page, page.getByRole('combobox', { name: field, exact: true }), value);

test('生成器 · 离线脚本、模板参数与本机项目接入', async ({
  page,
  site,
}, info) => {
  await page.goto(site + '/#/generator');
  await button(page, '数据库脚本').click();
  for (const [label, driver, expected] of [
    ['Oracle 19c', 'oracle', 'NUMBER(19) GENERATED'],
    ['KingbaseES V8', 'kingbase', 'id BIGSERIAL PRIMARY KEY'],
  ]) {
    await choose(page, '目标数据库', label);
    await expect(dialog(page).locator('pre')).toContainText(expected);
    const download = page.waitForEvent('download');
    await button(dialog(page), '下载 SQL').click();
    const script = await download;
    expect(script.suggestedFilename()).toBe(`gen_sample_items.${driver}.sql`);
    const sql = await readFile(await script.path(), 'utf8');
    expect(sql).toContain('CREATE TABLE gen_sample_items');
    expect(sql).toContain(expected);
  }
  await page.keyboard.press('Escape');
  await button(page, '模板管理').click();
  await page.getByPlaceholder('模板标识').fill('stock');
  await button(dialog(page), '添加参数').click();
  await page.getByPlaceholder('参数名').fill('region');
  await page.getByPlaceholder('参数值').fill('东区');
  await dialog(page).getByText('生成为公开常量').click();
  await button(dialog(page), '保存模板版本').click();
  await page.getByPlaceholder('新模块标识').fill('test_assets');
  await page.getByPlaceholder('新页面标题').fill('资产查询');
  await button(dialog(page), '载入模板').click();
  await confirm(page);
  await expect(page.getByLabel('模块名', { exact: true })).toHaveValue(
    'test_assets'
  );
  await button(page, '生成并接入').click();
  await expect(page).toHaveURL(/#\/generated\/test_assets$/);
  await expect(button(page, '新增')).toBeVisible();
  const project = info.outputPath('project');
  for (const file of [
    'web/src/generated/test_assets/client.ts',
    'server/generated/test_assets/resource.go',
  ]) {
    expect(await readFile(resolve(project, file), 'utf8')).toMatch(
      /Kit_region\s*=\s*"东区"/
    );
  }
  await button(page, '新增').click();
  await dialog(page).getByLabel('物品名称').fill('存储设备');
  await dialog(page).getByLabel('数量').fill('3');
  await button(dialog(page), '保存').click();
  await expect(page.getByText('存储设备', { exact: true })).toBeVisible();
});

test('生成器 · 可编辑关联从主记录新增明细并选择联系人', async ({
  page,
  site,
}) => {
  const { csrfToken } = await (
    await page.request.get(site + '/v1/session')
  ).json();
  const post = async (path: string, data: object) => {
    const response = await page.request.post(site + '/v1/' + path, {
      headers: { 'X-CSRF-Token': csrfToken },
      data,
    });
    expect(response.status(), path).toBe(200);
  };
  const install = (spec: Spec) => post('generator/apply', { spec });
  const field = (name: string, label: string, kind = 'text') => ({
    name,
    label,
    kind,
    required: true,
    unique: false,
    searchable: kind === 'text',
  });
  const order = field('order_id', '所属订单', 'integer');
  await install({
    name: 'contacts',
    title: '联系人',
    fields: [field('name', '姓名')],
  });
  await install({
    name: 'order_lines',
    title: '订单明细',
    fields: [order, field('item', '商品名称')],
  });
  await install({
    name: 'order_contacts',
    title: '订单联系人',
    fields: [order, field('contact_id', '收货人', 'integer')],
  });
  await install({
    name: 'orders',
    title: '订单',
    fields: [
      field('title', '订单名称'),
      field('buyer_id', '采购员', 'integer'),
    ],
    relations: [
      {
        key: 'lines',
        label: '商品明细',
        kind: 'many',
        target: 'order_lines',
        field: 'order_id',
        editable: true,
      },
      {
        key: 'buyer',
        label: '采购信息',
        kind: 'parent',
        target: 'contacts',
        field: 'buyer_id',
        editable: true,
      },
      {
        key: 'receivers',
        label: '收货人员',
        kind: 'bridge',
        target: 'contacts',
        bridge: 'order_contacts',
        field: 'order_id',
        peer: 'contact_id',
        editable: true,
      },
    ],
  });
  await post('generated/contacts', { name: '林悦' });
  await post('generated/contacts', { name: '赵晨' });
  await post('generated/orders', { title: '已有订单', buyerId: 1 });
  await page.reload();
  await expect(page.locator('header')).toBeVisible();
  await page.goto(site + '/#/generated/orders');
  await button(page, '新增').click();
  await dialog(page).getByLabel('订单名称').fill('设备采购');
  await choose(page, '采购员', '赵晨 · #2');
  await button(dialog(page), '保存').click();
  const row = page.getByRole('row').filter({ hasText: '设备采购' });
  await button(row, '详情').click();
  await button(dialog(page), '新增明细').click();
  await dialog(page).getByLabel('商品名称').fill('便携投影仪');
  await expect(dialog(page).getByText('所属订单')).toHaveCount(0);
  await button(dialog(page), '保存').click();
  await expect(
    dialog(page).getByRole('row').filter({ hasText: '便携投影仪' })
  ).toBeVisible();
  await button(dialog(page), '采购信息').click();
  await expect(
    dialog(page).getByRole('row').filter({ hasText: '赵晨' })
  ).toBeVisible();
  await button(dialog(page), '收货人员').click();
  await button(dialog(page), '添加关联').click();
  await choose(page, '收货人', '林悦 · #1');
  await button(dialog(page), '保存').click();
  await expect(
    dialog(page).getByRole('row').filter({ hasText: '林悦' })
  ).toBeVisible();
  const read = async (path: string) =>
    (await page.request.get(site + '/v1/generated/' + path)).json();
  expect(await read('order_lines/1')).toMatchObject({
    orderId: 2,
    item: '便携投影仪',
  });
  expect(await read('order_contacts/1')).toMatchObject({
    orderId: 2,
    contactId: 1,
  });
  expect(await read('orders/1/related/lines')).toMatchObject({ rows: [] });

  await page.keyboard.press('Escape');
  await page.goto(site + '/#/generated/order_lines');
  await expect(
    page.getByRole('row').filter({ hasText: '便携投影仪' })
  ).toBeVisible();
  await button(page, '新增').click();
  await choose(page, '所属订单', '已有订单 · #1');
  await dialog(page).getByLabel('商品名称').fill('无线键盘');
  await button(dialog(page), '保存').click();
  await expect(
    page.getByRole('row').filter({ hasText: '无线键盘' })
  ).toBeVisible();
  expect(await read('order_lines/2')).toMatchObject({
    orderId: 1,
    item: '无线键盘',
  });
});

test('数据交换 · 修正单行、重新导入、预览与下载', async ({ page, site }) => {
  await page.goto(site + '/#/exchange');
  await button(page, '导入资料').click();
  await choose(page, '导入对象', '部门资料');
  await choose(page, '源文件格式', 'CSV');
  await dialog(page)
    .getByLabel('选择源文件')
    .setInputFiles({
      name: 'units.csv',
      mimeType: 'text/csv',
      buffer: Buffer.from(
        'key,name,parent\nstock,仓储部,root\nservice,售后部,missing\n'
      ),
    });
  await button(dialog(page), '识别字段').click();
  await button(dialog(page), '开始导入').click();
  await confirm(page);
  await expect(button(page, '修正错误')).toBeVisible({ timeout: 15000 });
  await button(page, '修正错误').click();
  await expect(dialog(page).getByLabel('上级部门编号 3')).toHaveValue(
    'missing'
  );
  await dialog(page).getByLabel('上级部门编号 3').fill('stock');
  await dialog(page)
    .getByRole('button', { name: /重新导入所选行/ })
    .click();
  await confirm(page);
  await expect(page.getByRole('row').filter({ hasText: '已完成' })).toHaveCount(
    1,
    { timeout: 15000 }
  );
  await button(page, '新建导出').click();
  await choose(page, '导出对象', '部门资料');
  await choose(page, '导出格式', 'CSV');
  await page.getByPlaceholder('名称或编号').fill('售后部');
  await button(dialog(page), '预览查询').click();
  await expect(dialog(page).locator('code')).toContainText('SELECT');
  await expect(dialog(page).locator('code')).not.toContainText('售后部');
  await button(dialog(page), '提交导出').click();
  const save = button(page, '下载结果');
  await expect(save).toBeVisible({ timeout: 15000 });
  const downloading = page.waitForEvent('download');
  await save.click();
  const body = await readFile(await (await downloading).path(), 'utf8');
  expect(body).toContain('售后部');
  expect(body).not.toContain('仓储部');
});

test('媒体库 · 目录批量操作、业务引用、公开与撤销', async ({
  page,
  site,
  request,
}) => {
  await page.goto(site + '/#/media');
  for (const path of ['样例/文档', '样例/附件']) {
    await button(page, '我的目录').click();
    await dialog(page).getByPlaceholder('project/2026').fill(path);
    await button(dialog(page), '应用').click();
    await expect(page.getByRole('dialog')).toHaveCount(0);
  }
  await button(page, '我的目录').click();
  await dialog(page).getByText('批量处理目录').click();
  const combo = dialog(page).getByRole('combobox', { name: '批量选择目录' });
  await combo.click();
  for (const v of ['样例/文档', '样例/附件'])
    await page
      .locator('.ant-select-dropdown:visible .ant-select-item-option-content')
      .filter({ hasText: v })
      .click();
  await page.keyboard.press('Escape');
  await option(
    page,
    dialog(page).getByText('设置权限', { exact: true }),
    '移动整个目录'
  );
  await dialog(page).getByRole('textbox').fill('归档');
  await button(dialog(page), '应用').click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await button(page, '上传文件').click();
  await dialog(page)
    .getByLabel('选择本地文件')
    .setInputFiles({
      name: 'memo.txt',
      mimeType: 'text/plain',
      buffer: Buffer.from('local file verification'),
    });
  await dialog(page).getByPlaceholder('目录，例如 项目/合同').fill('归档/文档');
  await button(dialog(page), '开始上传').click();
  const item = page.getByRole('row').filter({ hasText: 'memo.txt' });
  await expect(item).toContainText('归档/文档');
  async function manage(action: string) {
    await button(item, '管理').click();
    await page.getByRole('menuitem', { name: action, exact: true }).click();
  }
  await manage('业务引用');
  await expect(dialog(page)).toContainText('未发现已登记的业务关联');
  await dialog(page).getByPlaceholder('留空可解除设置').fill('sample/42');
  await button(dialog(page), '确认').click();
  await manage('业务引用');
  await expect(
    dialog(page).getByText('sample/42', { exact: true })
  ).toBeVisible();
  await page.keyboard.press('Escape');
  await manage('分享链接');
  await dialog(page)
    .getByText(/长期公开，不限制次数/)
    .click();
  await button(dialog(page), '确认公开').click();
  const anchor = dialog(page).getByText(/^http:\/\/127\.0\.0\.1:/);
  const href = (await anchor.innerText()).trim();
  if (!href.startsWith(site + '/')) throw new Error('分享地址错误');
  expect(await (await request.get(href)).text()).toBe(
    'local file verification'
  );
  await button(dialog(page), '完成').click();
  await manage('分享链接');
  await button(dialog(page), '撤销该文件全部链接').click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  expect((await request.get(href)).status()).toBe(404);
  await page.goto(site + '/#/oxs');
  await page.getByRole('tab', { name: '迁移与流量' }).click();
  await expect(
    page.getByRole('img', { name: '每日收发字节（UTC）' })
  ).toBeVisible();
});

test('媒体库 · 上传码、移动端图片处理与批量 ZIP', async ({ page, site }) => {
  await page.goto(site + '/#/media');
  await button(page, '扫码上传').click();
  const inputs = dialog(page).getByRole('textbox');
  await inputs.nth(0).fill('活动/照片');
  await inputs.nth(1).fill('events/49');
  const issued = page.waitForResponse(
    (r) => new URL(r.url()).pathname === '/v1/oxs/ticket'
  );
  await button(dialog(page), '生成上传码').click();
  await expect(
    dialog(page).locator('canvas, .ant-qrcode > svg').first()
  ).toBeVisible();
  const code = (await (await issued).json()).path;
  if (typeof code !== 'string' || !code.startsWith('/?oxs_ticket='))
    throw new Error('上传码路径无效');
  await button(dialog(page), '完成').click();

  const mobile = await page.context().newPage();
  await mobile.setViewportSize({ width: 390, height: 844 });
  await mobile.goto(site + code);
  const form = dialog(mobile);
  await expect(form).toContainText('活动/照片');
  await expect(form).toContainText('events/49');
  expect(new URL(mobile.url()).searchParams.has('oxs_ticket')).toBe(false);
  const png = await mobile.evaluate(() => {
    const image = document.createElement('canvas');
    image.width = 480;
    image.height = 240;
    const ctx = image.getContext('2d')!;
    ctx.fillStyle = '#168';
    ctx.fillRect(0, 0, 480, 240);
    return image.toDataURL('image/png').split(',')[1];
  });
  await form.getByLabel('选择本地文件').setInputFiles({
    name: 'photo.png',
    mimeType: 'image/png',
    buffer: Buffer.from(png, 'base64'),
  });
  await button(form, '处理图片').click();
  await form.getByText('居中裁为正方形').click();
  await button(form, '缩略图').click();
  await form.getByPlaceholder('右下角水印（可选）').fill('CHECK');
  await expect(form.locator('canvas')).toHaveAttribute('width', '180');
  await expect(form.locator('canvas')).toHaveAttribute('height', '180');
  await button(form, '使用处理结果').click();
  await button(form, '开始上传').click();
  await expect(
    mobile.getByRole('row').filter({ hasText: 'photo.webp' })
  ).toContainText('活动/照片');
  await mobile.goto(site + code);
  await expect(
    mobile.getByText('上传码过期、已使用或账号不符。')
  ).toBeVisible();
  await mobile.close();

  await page.bringToFront();
  await button(page, '上传文件').click();
  await dialog(page)
    .getByLabel('选择本地文件')
    .setInputFiles(
      ['one.txt', 'two.txt'].map((name) => ({
        name,
        mimeType: 'text/plain',
        buffer: Buffer.from(name.repeat(800)),
      }))
    );
  await button(dialog(page), '开始上传').click();
  for (const name of ['photo.webp', 'one.txt', 'two.txt']) {
    await page
      .getByRole('row')
      .filter({ hasText: name })
      .getByRole('checkbox')
      .check();
  }
  const downloading = page.waitForEvent('download');
  await button(page, '打包 ZIP（最多 128 MiB）').click();
  const zip = await readFile(await (await downloading).path());
  expect(zip.readUInt32LE(0)).toBe(0x04034b50);
  expect(zip.readUInt16LE(zip.length - 12)).toBe(3);
  expect(zip.length).toBeLessThan(9000);
  for (const name of ['photo.webp', 'one.txt', 'two.txt'])
    expect(zip.includes(name)).toBe(true);
});

test('设计器 · 填表、区间指标、仪表盘事件刷新与个人首页', async ({
  page,
  site,
}) => {
  await page.goto(site + '/#/designer');
  const create = async (kind: string, key: string, title: string) => {
    await button(page, '新建' + kind).click();
    await page.getByPlaceholder(kind + '名称').fill(title);
    await page.getByPlaceholder('英文标识，如 request_form').fill(key);
  };
  const publish = async () => {
    await button(page, '发布版本').click();
    await confirm(page);
    await expect(button(page, '新建报表')).toBeVisible();
  };
  await create('表单', 'stock_check', '仓库盘点');
  await button(page, '数字').click();
  await publish();
  await button(page, '填写与记录').click();
  await page.getByLabel('数字', { exact: true }).fill('7');
  await button(page, '提交表单').click();
  await expect(page.getByText('已提交表单')).toBeVisible();
  await button(page, '返回列表').click();
  await create('报表', 'stock_report', '盘点分析');
  await button(page, '指标卡').click();
  await choose(page, '数据源', '仓库盘点 · form:stock_check');
  const prop = (text: string) =>
    page
      .locator('.ds-props label')
      .filter({ hasText: text })
      .getByRole('combobox');
  await option(page, prop('筛选条件'), '数字');
  await choose(page, '比较方式', '区间（含边界）');
  await page.getByPlaceholder('下限').fill('5');
  await page.getByPlaceholder('上限').fill('9');
  await button(page, '说明卡').click();
  await page.getByLabel('说明文字').fill('统计 5 到 9 件的记录');
  await publish();
  await button(page, '查看').click();
  await expect(page.locator('.ds-metric')).toHaveText('1');
  await expect(page.getByText('统计 5 到 9 件的记录')).toBeVisible();
  await page.goto(site + '/#/workbench');
  await button(page, '配置布局').click();
  const add = page.getByRole('combobox', { name: '添加组件' });
  await add.fill('盘点分析');
  await page
    .locator('.ant-select-dropdown:visible')
    .getByText('图表 · 盘点分析 · 指标卡', { exact: true })
    .click();
  await button(page, '添加便签').click();
  await page.getByLabel('便签内容').fill('复核盘点差异');
  const listening = page.waitForResponse(
    (r) =>
      new URL(r.url()).pathname === '/v1/designer/events' && r.status() === 200
  );
  await button(page, '保存布局').click();
  expect((await listening).headers()['content-type']).toContain(
    'text/event-stream'
  );
  await expect(page.locator('.ds-metric')).toHaveText('1');
  await page.reload();
  await expect(page.getByText('复核盘点差异')).toBeVisible();
  await expect(page.locator('.ds-metric')).toHaveText('1');
  const second = await page.context().newPage();
  await second.goto(site + '/#/designer?doc=stock_check');
  await second.getByLabel('数字', { exact: true }).fill('8');
  await second.getByRole('button', { name: '提交表单' }).click();
  await expect(second.getByText('已提交表单')).toBeVisible();
  await second.close();
  await page.bringToFront();
  await expect(page.locator('.ds-metric')).toHaveText('2');
  await page.getByRole('link', { name: '盘点分析 · 指标卡' }).click();
  await expect(page).toHaveURL(/#\/designer\?doc=stock_report/);
  await expect(page.locator('.ds-metric')).toHaveText('2');
  await button(page, '订阅报表').click();
  await choose(page, '发送频率', '每天');
  const at = dialog(page).getByLabel('时间', { exact: true });
  await at.fill('14:35');
  await button(dialog(page), '保存').click();
  await expect(button(page, '管理订阅')).toBeVisible();
  await page.reload();
  await button(page, '管理订阅').click();
  await expect(dialog(page)).toContainText('每天');
  await expect(at).toHaveValue('14:35');
  await expect(dialog(page)).toContainText('下次生成');
  await button(dialog(page), '取消订阅').click();
  await expect(button(page, '订阅报表')).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await expect
    .poll(() =>
      page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth
      )
    )
    .toBe(true);
});

test('设计器 · 生成模块动态级联与真实填报', async ({ page, site }) => {
  await page.goto(site + '/#/generator');
  const generate = button(page, '生成并接入');
  await expect(generate).toBeEnabled();
  for (const [label, value] of [
    ['模块名', 'part_catalog'],
    ['页面标题', '配件目录'],
    ['字段名 2', 'category_id'],
    ['显示名称 2', '分类编号'],
  ]) {
    const input = page.getByLabel(label, { exact: true });
    await input.fill(value);
    await expect(input).toHaveValue(value);
  }
  await generate.click();
  await expect(page).toHaveURL(/#\/generated\/part_catalog$/);
  await expect(page.locator('thead th')).toHaveText([
    'ID',
    '物品名称',
    '分类编号',
    '操作',
  ]);
  for (const [name, id] of [
    ['显示屏', '1'],
    ['电池', '2'],
  ]) {
    await button(page, '新增').click();
    await dialog(page).getByLabel('物品名称').fill(name);
    if (id === '1') {
      // 切回窗口会刷新会话。权限未变时，应保留已填写的内容。
      const refreshed = page.waitForResponse(
        (r) => r.url() === site + '/v1/session' && r.request().method() === 'GET'
      );
      await page.evaluate(() => window.dispatchEvent(new Event('focus')));
      const session = await refreshed;
      expect(session.status()).toBe(200);
      await session.finished();
      await expect(dialog(page).getByLabel('物品名称')).toHaveValue(name);
    }
    await dialog(page).getByLabel('分类编号').fill(id);
    await button(dialog(page), '保存').click();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    const row = page.getByRole('row').filter({ hasText: name });
    await expect(row.getByRole('cell', { name, exact: true })).toBeVisible();
    await expect(row.getByRole('cell').nth(2)).toHaveText(id);
  }

  await page.goto(site + '/#/designer');
  await button(page, '新建表单').click();
  await page.getByPlaceholder('表单名称').fill('配件领取');
  await page.getByPlaceholder('英文标识，如 request_form').fill('part_pick');
  await button(page, '选择器').click();
  await page.getByLabel('字段标题').fill('类别');
  for (const [id, title] of [
    ['1', '显示配件'],
    ['2', '供电配件'],
  ]) {
    await button(page, '增加选项').click();
    await page.getByPlaceholder('选项值').last().fill(id);
    await page.getByPlaceholder('显示名称').last().fill(title);
  }
  await button(page, '选择器').click();
  await page.getByLabel('字段标题').fill('配件');
  await choose(page, '数据源', '配件目录 · generated:part_catalog');
  await choose(page, '显示字段', '物品名称');
  await choose(page, '级联上级字段', '类别');
  await choose(page, '上级关联列', '分类编号');
  await button(page, '发布版本').click();
  await confirm(page);
  await button(page, '填写与记录').click();
  await choose(page, '类别', '显示配件');
  await choose(page, '配件', '显示屏');
  await choose(page, '类别', '供电配件');
  await expect(page.locator('.ds-grid')).not.toContainText('显示屏');
  await page.getByRole('combobox', { name: '配件', exact: true }).click();
  const menu = page.locator('.ant-select-dropdown:visible');
  await expect(menu.getByText('显示屏', { exact: true })).toHaveCount(0);
  await menu.getByText('电池', { exact: true }).click();
  await button(page, '提交表单').click();
  await expect(page.getByText('已提交表单')).toBeVisible();
  await page.getByRole('tab', { name: '提交记录' }).click();
  await expect(
    page.getByRole('row').filter({ hasText: '供电配件' })
  ).toContainText('电池');
});
