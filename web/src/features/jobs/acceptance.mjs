// 由 TestOperationsBrowser 提供隔离服务、测试短信和只在回环可用的模拟商户。
import assert from 'node:assert/strict';
import { chromium, expect } from '@playwright/test';

const origin = process.argv[2];
assert.match(origin, /^http:\/\/(127\.0\.0\.1|\[::1\]):\d+$/);
const browser = await chromium.launch({ channel: process.env.PLAYWRIGHT_CHANNEL });
const context = await browser.newContext({
  locale: 'zh-CN', reducedMotion: 'reduce', serviceWorkers: 'block',
  viewport: { width: 1450, height: 980 },
});
await context.route('**/*', (route) =>
  new URL(route.request().url()).origin === origin ? route.continue() : route.abort()
);
const page = await context.newPage();
page.setDefaultTimeout(8500);
const errors = [];
let signedIn = false;
page.on('pageerror', (err) => errors.push(err.name));
page.on('response', (r) => {
  if (!signedIn && r.status() === 401 && new URL(r.url()).pathname === '/v1/session') return;
  if (r.status() >= 400) errors.push(r.status() + ' ' + new URL(r.url()).pathname);
});
const dialog = () => page.getByRole('dialog').last();
const button = (name, where = page) => where.getByRole('button', {
  name: typeof name === 'string' ? new RegExp('^' + name.split('').join('\\s*') + '$') : name,
});
const field = (name) => dialog().getByLabel(name, { exact: true });
const tab = (name) => page.getByRole('tab', { name, exact: true }).click();
const go = (path) => page.goto(origin + '/#/' + path);
const close = async () => {
  await page.keyboard.press('Escape');
  await expect(page.getByRole('dialog')).toHaveCount(0);
};
const endpoint = async (url) => {
  const res = await page.request.get(origin + '/v1/' + url);
  assert.equal(res.status(), 200, url);
  return res.json();
};
const step = async (path) => {
  const res = await page.request.post(origin + '/local-test/' + path, { headers: { 'X-Operations-Test': '1' } });
  assert.equal(res.status(), 204, path);
};
const confirm = () => page.locator('.ant-popconfirm-buttons button.ant-btn-primary').click();
const fits = () => expect.poll(() => page.evaluate(() =>
  document.documentElement.scrollWidth <= window.innerWidth
)).toBe(true);
let stage = '登录';
try {
  await page.goto(origin);
  await page.getByLabel('手机号', { exact: true }).fill('19900000001');
  await button('获取验证码').click();
  await expect(page.getByRole('status')).toHaveText('测试验证码已填入');
  await button('登录').click();
  await expect(page.locator('header')).toBeVisible();
  signedIn = true;

  stage = '事件绑定';
  await go('events');
  await tab('事件目录');
  await page.getByText('事件数据结构 · JSON').click();
  await expect(page.getByText('resourceId', { exact: true })).toBeVisible();
  await tab('外部订阅');
  await button('添加订阅').click();
  await field('事件').fill('SaveJobSchedule');
  await page.getByText(/SaveJobSchedule v1/).first().click();
  await field('接收方').click();
  await page.getByText('local_stats', { exact: true }).last().click();
  await button('保存', dialog()).click();
  await expect(page.getByRole('switch', { name: /local_stats/ })).toBeChecked();
  await tab('任务订阅');
  await button('绑定任务').click();
  await field('订阅标识').fill('record_schedule');
  await field('业务事件').fill('SaveJobSchedule');
  await page.getByText(/SaveJobSchedule v1/).first().click();
  await button('保存并启用', dialog()).click();
  await expect(page.getByText('record_schedule', { exact: true })).toBeVisible();

  stage = '计划预览和提交';
  await go('jobs');
  await tab('定时调度');
  await button('创建调度').click();
  await field('调度标识').fill('first_daily');
  await field('调度名称').fill('每日统计');
  await button('预览执行时间').click();
  await expect(dialog()).toContainText('预计触发时间');
  await button('保存', dialog()).click();
  await expect(page.getByText('每日统计', { exact: true })).toBeVisible();
  await button('立即执行').click();
  await expect(dialog()).toContainText('等待中');
  await close();
  await button('记录').click();
  await button('调整').click();
  await field('队列').fill('stats');
  await field('优先级（100 最高）').fill('69');
  await field('相同优先级内顺序').click();
  await page.getByText('置于队首', { exact: true }).click();
  await button('确定', dialog()).click();
  await expect(page.getByText('stats · 69')).toBeVisible();

  stage = '监控和告警规则';
  await go('observability');
  await button('系统自检').click();
  await button('逻辑处理器趋势').click();
  await expect(dialog().getByRole('img', { name: '逻辑处理器' })).toBeVisible();
  await close();
  const download = page.waitForEvent('download');
  await button('导出诊断').click();
  const body = await (await download).createReadStream();
  let raw = '';
  for await (const part of body) raw += part;
  assert.ok(JSON.parse(raw).metrics.length > 10);
  assert.ok(!raw.includes('19900000001'));
  await tab('规则与静默');
  await button('新建规则').click();
  await field('规则标识').fill('local_sample');
  await field('规则名称').fill('核心数超限');
  await field('监控指标').fill('cpu_cores');
  await page.getByText(/逻辑处理器.*cpu_cores/).first().click();
  await field('持续时间（秒）').fill('0');
  await field('通知渠道').click();
  await page.getByText('站内信', { exact: true }).last().click();
  await field('接收人').click();
  const owner = (await endpoint('session')).user;
  await page.getByText(owner.name + ' · ' + owner.id.slice(-6), { exact: true }).last().click();
  await button('保存规则', dialog()).click();
  await expect(page.getByText('核心数超限', { exact: true })).toBeVisible();

  stage = '后台运行、异步投递和追踪';
  await step('start');
  await expect.poll(async () => (await endpoint('jobs/queue?source=event')).items[0]?.state, { timeout: 15000 }).toBe('succeeded');
  const task = (await endpoint('jobs/queue?source=event')).items[0];
  assert.equal(task.event, 'SaveJobSchedule');
  await go('jobs?id=' + task.id);
  await expect(dialog()).toContainText('SaveJobSchedule');
  await dialog().getByRole('link', { name: task.eventId }).click();
  const eventRow = (consumer) => page.getByRole('row').filter({ hasText: consumer });
  await expect(eventRow('job/record_schedule')).toBeVisible();
  await button('详情', eventRow('webhook/local_stats')).click();
  await expect(dialog()).toContainText('HTTP 202');
  await close();
  await button('详情', eventRow('job/record_schedule')).click();
  await expect(dialog()).toContainText('处理成功');
  await dialog().getByRole('link', { name: '查看关联任务' }).click();
  await expect(dialog()).toContainText('执行记录');
  await dialog().getByRole('link', { name: task.traceId }).click();
  await expect(page.getByRole('cell', { name: /^jobs\.system_summary\s/ })).toBeVisible();
  await expect(page.getByRole('cell', { name: /^events\.SaveJobSchedule\s/ })).toHaveCount(2);
  await expect(page.getByRole('cell', { name: /^events\.webhook\.local_stats\s/ })).toBeVisible();
  await expect(page.getByRole('cell', { name: /^SaveJobSchedule\s/ })).toBeVisible();

  stage = '确认告警、登记故障并关闭';
  await tab('告警事件');
  await expect(page.getByText('已交消息中心', { exact: true })).toBeVisible();
  const incidentAlert = (await endpoint('observability/events?rule=local_sample')).items[0];
  const alerts = (await endpoint('inbox?kind=alert')).items;
  assert.equal(alerts.filter((m) => m.target === '/observability?alert=' + incidentAlert.id).length, 1);
  await button('确认告警').click();
  await field('处理说明').fill('reviewed');
  await button('提交处理', dialog()).click();
  await expect(page.getByText('已确认', { exact: true })).toBeVisible();
  await button('登记故障').click();
  await field('处理进度').fill('已复核');
  await button('保存故障', dialog()).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await button('关闭告警').click();
  await field('处理说明').fill('测试结束');
  await button('提交处理', dialog()).click();
  await expect(page.getByText('已关闭', { exact: true })).toBeVisible();
  const incident = (await endpoint('observability/incidents/search?state=open')).items[0];
  await go('observability?incident=' + incident.id);
  await expect(dialog()).toContainText('已复核');
  await dialog().getByRole('link', { name: '查看关联告警' }).click();
  await expect(dialog()).toContainText('测试结束');
  await expect(dialog()).toContainText('reviewed');
  await dialog().getByRole('link', { name: '查看关联故障' }).click();
  await page.getByText('我负责的', { exact: true }).click();
  const filter = page.getByLabel('按负责人编号筛选');
  await expect(filter).toHaveValue(owner.id);
  await button('更新故障').click();
  await field('处理状态').click();
  await page.getByText('已复盘', { exact: true }).last().click();
  await field('解决方案').fill('恢复配置');
  await field('故障复盘').fill('修正错误阈值');
  await button('保存故障', dialog()).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  const reviewed = (await endpoint('observability/incidents/search?ownerId=' + owner.id + '&state=reviewed')).items[0];
  assert.equal(reviewed.review, '修正错误阈值');
  assert.equal(reviewed.resolution, '恢复配置');
  await tab('规则与静默');
  await button('设置静默').click();
  await field('维护原因').fill('维护测试');
  await button('保存窗口', dialog()).click();
  await expect(page.getByText('维护测试')).toBeVisible();

  stage = '收款设置';
  await go('payments');
  const openChannels = () => button(/^支付渠道\s*\(/).click();
  await openChannels();
  const jd = dialog().locator('tr').filter({ hasText: '京东支付' });
  await jd.locator('summary').first().click();
  await expect(jd).toContainText('已签约的商户网关');
  await expect(jd).toContainText('/v1/payments/notify/jd_pay');
  await button('收款设置', jd).click();
  await field('单笔上限（最小货币单位）').fill('2000');
  await field('暂停新订单收款').click();
  await button('保存设置', dialog()).click();
  await expect(jd).toContainText('暂停收款');
  await button('收款设置', jd).click();
  await field('暂停新订单收款').click();
  await button('保存设置', dialog()).click();
  await expect(jd).toContainText('单笔上限 20.00');
  await close();
  const create = async (no) => {
    await button('创建订单').click();
    await field('业务单号').fill(no);
    await field('商品名称').fill('验收订单');
    await field('金额').fill('12.34');
    await button('创建订单', dialog()).click();
    await expect(dialog()).toContainText('待支付');
    return (await endpoint('payments/orders?orderNo=' + no)).items[0].id;
  };
  stage = '京东商户网关双向验签和回调';
  const id = await create('acceptance-one');
  await step('settle/' + id);
  await button('刷新记录', dialog()).click();
  await expect(dialog()).toContainText('已支付');
  await button('全额退款', dialog()).click();
  await button('确认退款').click();
  await expect(dialog()).toContainText('已退款');
  await dialog().locator('summary').filter({ hasText: '处理记录' }).click();
  await expect(dialog()).toContainText('渠道通知');
  const detail = await endpoint('payments/orders/' + id);
  assert.deepEqual(detail.entries.map((e) => e.amount), [1234, -1234]);
  assert.equal(detail.activity.filter((e) => e.source === 'notification').length, 1);
  await close();
  stage = '关单和移动端';
  await create('acceptance-two');
  await button('关闭订单', dialog()).click();
  await confirm();
  await expect(dialog()).toContainText('已关闭');
  await close();
  await page.setViewportSize({ width: 390, height: 844 });
  await go('payments?id=' + id);
  await expect(dialog()).toContainText('已退款');
  await fits();
  await close();
  for (const [path, title] of [['jobs', '任务中心'], ['events', '事件订阅'], ['observability', '运行监控与告警']]) {
    await go(path);
    await expect(page.getByRole('heading', { name: title, exact: true })).toBeVisible();
    await fits();
  }
  assert.deepEqual(errors, []);
} catch (error) {
  console.error('失败步骤', stage, errors);
  throw error;
} finally {
  await browser.close();
}
