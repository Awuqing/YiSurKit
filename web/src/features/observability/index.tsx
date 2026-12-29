import { useEffect, useState } from 'react';
import {
  Alert, Button, Checkbox, Descriptions, Flex, Form, Input, InputNumber,
  Modal, Popconfirm, Select, Space, Spin, Tabs, Tag,
} from 'antd';
import {
  newKey, type AlertEvent, type AlertEvents, type AlertHistory, type AlertIncident,
  type AlertIncidents, type AlertMute, type AlertRecipients, type AlertRule,
  type AlertSettings, type ConnectionStats, type Diagnostics, type MonitorMetric,
  type MetricHistory, type MonitorNode, type MonitorOverview, type MonitorSnapshot, type RankedAPI,
  type TraceEntries, type TraceEntry,
} from '../../../../sdk/typescript/src';
import type { FeatureProps } from '../shared';
import {
  date, Identifier, keyRules, type Lang, LoadError, pageSize, Rows,
  tr, useAction, useLoad,
} from '../../system/shared';

const base = '/v1/observability';
const stack = { gridTemplateColumns: 'minmax(0, 1fr)' };
const required = [{ required: true }];
const kinds: Record<string, [string, string]> = {
  host: ['服务器', 'Host'], app: ['应用运行时', 'Runtime'], api: ['接口性能', 'API'],
  database: ['数据库', 'Database'], cache: ['缓存', 'Cache'], jobs: ['任务队列', 'Jobs'],
  streams: ['长连接', 'Connections'], events: ['事件投递', 'Event deliveries'],
};
const labels: Record<string, [string, string, string]> = {
  healthy: ['正常', 'Healthy', 'green'], unhealthy: ['异常', 'Unhealthy', 'red'],
  unavailable: ['不可用', 'Unavailable', 'default'], disabled: ['未配置', 'Disabled', 'default'],
  queued: ['已交消息中心', 'Queued for delivery', 'blue'], muted: ['已静默', 'Muted', 'default'],
  info: ['提示', 'Info', 'blue'], warning: ['警告', 'Warning', 'orange'],
  critical: ['严重', 'Critical', 'red'], firing: ['告警中', 'Firing', 'red'],
  acknowledged: ['已确认', 'Acknowledged', 'orange'], recovered: ['已恢复', 'Recovered', 'green'],
  closed: ['已关闭', 'Closed', 'default'], open: ['待处理', 'Open', 'orange'],
  investigating: ['处理中', 'Investigating', 'blue'], resolved: ['已解决', 'Resolved', 'green'],
  reviewed: ['已复盘', 'Reviewed', 'default'], rule_changed: ['规则已调整', 'Rule changed', 'default'],
  rule_deleted: ['规则已删除', 'Rule deleted', 'default'], delivery: ['通知', 'Delivery', 'blue'],
};
const operators: Record<string, string> = { gt: '>', gte: '≥', lt: '<', lte: '≤' };
const ruleStates = ['firing', 'acknowledged', 'recovered', 'closed'];
const names: Record<string, [string, string]> = {
  application: ['应用', 'App'], database: ['数据库', 'Database'], configuration: ['运行配置', 'Configuration'],
  'cache.local': ['本地缓存', 'Local cache'], 'cache.redis': ['Redis', 'Redis'], storage: ['本地存储读写', 'Local storage'],
  inbox: ['站内信', 'Inbox'], email: ['邮件', 'Email'], sms: ['短信', 'SMS'], webhook: ['Webhook', 'Webhook'],
  push: ['推送', 'Push'], dingtalk: ['钉钉', 'DingTalk'], wecom: ['企业微信', 'WeCom'], feishu: ['飞书', 'Feishu'],
};
const named = (key: string, lang: Lang) => names[key] ? tr(lang)(...names[key]) : key;
const options = (keys: string[], lang: Lang) => keys.map((value) => ({
  value, label: labels[value] ? tr(lang)(labels[value][0], labels[value][1]) : value,
}));
function status(key: string, lang: Lang) {
  const item = labels[key];
  return item ? <Tag color={item[2]}>{tr(lang)(item[0], item[1])}</Tag> : key;
}
function metricName(item: MonitorMetric, lang: Lang) {
  return lang === 'zh-CN' ? item.label : item.key.replaceAll('_', ' ');
}
function display(item: MonitorMetric, lang: Lang) {
  if (!item.available) return '—';
  const n = item.value;
  if (item.unit === 'bool') return n ? tr(lang)('正常', 'Online') : tr(lang)('异常', 'Offline');
  if (item.unit.startsWith('bytes')) {
    const power = Math.min(4, Math.max(0, Math.floor(Math.log(Math.max(n, 1)) / Math.log(1024))));
    return Number((n / 1024 ** power).toFixed(2)) + ' ' + ['B', 'KiB', 'MiB', 'GiB', 'TiB'][power]
      + (item.unit === 'bytes/s' ? '/s' : '');
  }
  const unit = item.unit === 'count' ? '' : ' ' + item.unit;
  return n.toLocaleString(lang, { maximumFractionDigits: 2 }) + unit;
}
type View = FeatureProps & { overview: MonitorOverview; refresh(): void };
function Trend({ metric, lang, at, call, close }: Pick<View, 'lang' | 'call'> & {
  metric: MonitorMetric; at: number; close(): void;
}) {
  const t = tr(lang);
  const name = metricName(metric, lang);
  const trend = useLoad(() => call<MetricHistory>(base + '/series?metric=' + metric.key), metric.key + '/' + at, lang);
  const points = trend.data?.items ?? [];
  const valid = points.filter((p) => p.available);
  const high = Math.max(...valid.map((p) => p.value));
  const low = Math.min(...valid.map((p) => p.value));
  const start = points[0]?.at ?? 0;
  const end = points.at(-1)?.at ?? 0;
  const x = (time: number) => 8 + 522 * (time - start) / Math.max(1, end - start);
  const y = (value: number) => high === low ? 75 : 140 - 130 * (value - low) / (high - low);
  const format = (value: number) => display({ ...metric, value, available: true }, lang);
  return (
    <Modal open onCancel={close} title={name + t(' · 最近十五分钟', ' · Last 15 minutes')} footer={null} width={620}>
      <LoadError request={trend} lang={lang} />
      {trend.loading ? <Spin /> : !valid.length ? <span>{t('暂无有效采样', 'No samples yet')}</span> : (
        <div className="yk-stack">
          <div className="yk-split">
            <span>{t('最高 ', 'Max ') + format(high)}</span>
            <span>{t('最低 ', 'Min ') + format(low)}</span>
            <span>{t('最近有效值 ', 'Latest reading ') + format(valid.at(-1)!.value)}</span>
          </div>
          <svg viewBox="0 0 538 150" role="img" aria-label={name}>
            {[10, 75, 140].map((top) => <line key={top} x1="8" x2="530" y1={top} y2={top} stroke="currentColor" opacity="0.14" />)}
            {points.map((p, i) => {
              if (!p.available) return null;
              const prev = points[i - 1];
              return <g key={p.at} style={{ color: 'var(--ant-color-primary, currentColor)' }}>
                {prev?.available && p.at - prev.at <= 25 && (
                  <line x1={x(prev.at)} y1={y(prev.value)} x2={x(p.at)} y2={y(p.value)} stroke="currentColor" strokeWidth="2" />
                )}
                <circle cx={x(p.at)} cy={y(p.value)} r="2.5" fill="currentColor"><title>{date(p.at, lang) + ' · ' + format(p.value)}</title></circle>
              </g>;
            })}
          </svg>
          <div className="yk-split yk-muted"><span>{date(start, lang)}</span><span>{date(end, lang)}</span></div>
          <details>
            <summary>{t('查看采样值', 'Readings')} · {trend.data?.node}</summary>
            <div style={{ maxHeight: 230, overflowY: 'auto' }}>
              {points.slice().reverse().map((p) => <div className="yk-split" key={p.at}>
                <span>{date(p.at, lang)}</span><span>{p.available ? format(p.value) : '—'}</span>
              </div>)}
            </div>
          </details>
        </div>
      )}
    </Modal>
  );
}
function Health({ overview: { snapshot: data, nodes, metricsEnabled, traceExport }, lang, call }: View) {
  const t = tr(lang);
  const [group, setGroup] = useState('host');
  const [metric, setMetric] = useState<MonitorMetric>();
  const metrics = data.metrics.filter((m) => m.group === group);
  const nodeStatus = (v: MonitorNode) => <>
    <Tag color={v.online ? 'green' : 'default'}>{v.online ? t('在线', 'Online') : t('离线', 'Offline')}</Tag>
    {v.current && <Tag>{t('本机', 'Current')}</Tag>}
    {v.drift && <Tag color="orange">{t('版本或配置不同', 'Version or config differs')}</Tag>}
  </>;
  return (
    <div className="yk-stack" style={stack}>
      <Flex wrap gap={10}>
        {data.checks.map((v) => (
          <Space key={v.key} size={6}>
            <span>{named(v.key, lang)}</span>{status(v.state, lang)}
            {v.state !== 'unavailable' && <span className="yk-muted">{v.latencyMs} ms</span>}
          </Space>
        ))}
      </Flex>
      <div>
        <div className="yk-toolbar">
          <Select value={group} onChange={setGroup} style={{ width: 175 }}
            aria-label={t('指标分类', 'Metric category')}
            options={Object.entries(kinds).map(([value, labels]) => ({ value, label: t(...labels) }))} />
          <span className="yk-muted">{t('未配置、受限或等待下一次采样的指标显示为 —。', 'Unavailable or pending metrics show a dash.')}</span>
        </div>
        <Descriptions bordered size="small" column={{ xs: 1, sm: 1, md: 2, lg: 2, xl: 3, xxl: 3 }}
          items={metrics.map((m) => ({ key: m.key, label: metricName(m, lang), children: (
            <Button size="small" type="link" aria-label={metricName(m, lang) + t('趋势', ' trend')} onClick={() => setMetric(m)}>
              {display(m, lang)}
            </Button>
          ) }))} />
        {metric && <Trend metric={metric} lang={lang} at={data.at} call={call} close={() => setMetric(undefined)} />}
      </div>
      <div>
        <h3 className="yk-section-title">{t('服务实例', 'Instances')}</h3>
        <Rows<MonitorNode> lang={lang} loading={false} rows={nodes} rowKey={(v) => v.id}
          columns={[
            { title: t('实例', 'Instance'), dataIndex: 'id' },
            { title: t('运行状态', 'Status'), render: (_, v) => nodeStatus(v) },
            { title: t('版本', 'Version'), dataIndex: 'version' },
            { title: t('配置摘要', 'Configuration'), dataIndex: 'config' },
            { title: t('启动时间', 'Started'), render: (_, v) => date(v.startedAt, lang) },
            { title: t('最近心跳', 'Heartbeat'), render: (_, v) => date(v.lastSeen, lang) },
          ]}
          compact={(v) => <><div>{v.id} · {v.version}</div><div>{nodeStatus(v)}</div>
            <div>{v.config} · {date(v.lastSeen, lang)}</div></>} />
      </div>
      <div className="yk-muted">
        Prometheus · {metricsEnabled ? '/v1/observability/metrics' : t('未启用', 'Off')}
        {' / '}OpenTelemetry · {traceExport ? t('已启用', 'Enabled') : t('未启用导出', 'Export off')}
      </div>
    </div>
  );
}
function Traffic({ overview: { snapshot: data }, lang }: View) {
  const t = tr(lang);
  const count = (v: ConnectionStats) => [v.completed, v.interrupted, v.timedOut, v.failed].join(' / ');
  return (
    <div className="yk-stack" style={stack}>
      <h3 className="yk-section-title">{t('近五分钟调用排行 · 前 20 项', 'Top 20 calls in the last five minutes')}</h3>
      <Rows<RankedAPI> lang={lang} loading={false} rows={data.routes} rowKey={(v) => v.operation}
        columns={[
          { title: t('操作名', 'Operation'), dataIndex: 'operation', width: 240 },
          { title: t('请求', 'Calls'), render: (_, v) => v.traffic.requests },
          { title: 'QPS', render: (_, v) => v.traffic.rate },
          { title: t('平均耗时', 'Mean'), render: (_, v) => v.traffic.averageMs + ' ms' },
          { title: 'P95', render: (_, v) => v.traffic.p95 + ' ms' },
          { title: 'P99', render: (_, v) => v.traffic.p99 + ' ms' },
          { title: '4xx / 5xx', render: (_, v) => v.traffic.rejections + ' / ' + v.traffic.failures },
        ]}
        compact={({ operation, traffic: v }) => <><div>{operation}</div>
          <div>{v.requests} · {v.rate} QPS · 4xx / 5xx {v.rejections} / {v.failures}</div>
          <div>{v.averageMs} ms · P95 {v.p95} ms · P99 {v.p99} ms</div></>} />
      <h3 className="yk-section-title">{t('长连接', 'Long-lived connections')}</h3>
      <Rows<ConnectionStats> lang={lang} loading={false} rows={data.streams} rowKey={(v) => v.kind}
        columns={[
          { title: t('协议', 'Protocol'), render: (_, v) => v.kind.toUpperCase() },
          { title: t('在线 / 累计', 'Active / total'), render: (_, v) => v.open + ' / ' + v.accepted },
          { title: t('重连', 'Reconnects'), dataIndex: 'reconnected' },
          { title: t('当前最长 / 已结束平均', 'Longest open / mean closed'), render: (_, v) => v.longestSeconds + 's / ' + v.averageSeconds + 's' },
          { title: t('正常 / 客户端 / 超时 / 异常', 'Normal / client / timeout / error'), render: (_, v) => count(v) },
        ]}
        compact={(v) => <><div>{v.kind.toUpperCase()} · {t('在线', 'Online')} {v.open} · {t('重连', 'Reconnects')} {v.reconnected}</div>
          <div>{t('当前最长', 'Longest active')} {v.longestSeconds}s · {t('平均', 'Mean')} {v.averageSeconds}s</div>
          <div>{t('正常 / 客户端 / 超时 / 异常', 'Normal / client / timeout / error')} {count(v)}</div></>} />
    </div>
  );
}
function Traces({ lang, call, params }: View) {
  const t = tr(lang);
  const linked = params?.get('trace') || '';
  const [trace, setTrace] = useState(linked);
  useEffect(() => { setTrace(linked); }, [linked]);
  const query = useLoad(() => call<TraceEntries>(base + '/traces?traceId=' + encodeURIComponent(trace)), trace, lang);
  return (
    <div className="yk-stack" style={stack}>
      <div className="yk-toolbar">
        <Input.Search key={trace} defaultValue={trace} placeholder="Trace ID" maxLength={32} allowClear onSearch={(v) => setTrace(v.trim())} />
        <Button onClick={query.reload}>{t('刷新链路', 'Reload traces')}</Button>
        <span className="yk-muted">{t('本实例最近 100 条匹配的链路记录', 'Latest 100 matching spans from this instance')}</span>
      </div>
      <LoadError request={query} lang={lang} />
      <Rows<TraceEntry> lang={lang} rowKey={(v) => v.spanId} loading={query.loading} rows={query.data?.items}
        columns={[
          { title: t('操作名', 'Operation'), render: (_, v) => <div>{v.operation}<div className="yk-muted">{v.instance}</div></div> },
          { title: t('类型', 'Kind'), dataIndex: 'kind' },
          { title: 'Trace ID', render: (_, v) => <Space><Identifier value={v.traceId} lang={lang} />
            <Button type="link" onClick={() => setTrace(v.traceId)}>{t('关联', 'Filter')}</Button></Space> },
          { title: 'Span ID', render: (_, v) => <Identifier value={v.spanId} lang={lang} /> },
          { title: t('上游 Span', 'Parent span'), render: (_, v) => <Identifier value={v.parentId} lang={lang} /> },
          { title: t('结果', 'Result'), render: (_, v) => v.kind === 'server' ? v.status : v.status >= 400 ? t('失败', 'Failed') : t('成功', 'OK'), width: 80 }, { title: 'ms', dataIndex: 'durationMs', width: 80 },
          { title: t('开始时间', 'Started'), render: (_, v) => new Date(v.startedMs).toLocaleTimeString(lang) },
        ]}
        compact={(v) => <><div>{v.operation} · {v.status} · {v.durationMs} ms</div>
          <div>{v.kind} · {v.instance}</div><div>Trace <Identifier value={v.traceId} lang={lang} />
            <Button type="link" onClick={() => setTrace(v.traceId)}>{t('关联', 'Filter')}</Button></div>
          <div>Span <Identifier value={v.spanId} lang={lang} /></div>
          <div>{t('上游', 'Parent')} <Identifier value={v.parentId} lang={lang} /></div></>} />
    </div>
  );
}

type Context = View & { done(): void; close(): void };
function useDirectory({ call, lang, can }: View, search: string) {
  const users = useLoad<AlertRecipients>(() => can('observability.respond') || can('messages.send')
    ? call<AlertRecipients>(base + '/recipients?limit=200&name=' + encodeURIComponent(search))
    : Promise.resolve({ items: [], total: 0 }), search, lang);
  const list = (users.data?.items ?? []).map((v) => ({ value: v.id, label: v.name + ' · ' + v.id.slice(-6) }));
  return { users, list };
}
function RuleEditor(props: Context & { initial?: AlertRule }) {
  const { lang, close, done, overview, initial, call } = props;
  const t = tr(lang);
  const { run, busy } = useAction(lang);
  const [form] = Form.useForm<AlertRule>();
  const [search, setSearch] = useState('');
  const { users, list } = useDirectory(props, search);
  const metric = Form.useWatch('metric', form);
  const unit = overview.snapshot.metrics.find((v) => v.key === metric)?.unit;
  const channels = Form.useWatch('channels', form) ?? [];
  const selected = initial?.channels ?? [];
  const available = [...new Set([...overview.channels, ...selected])];
  const draft = initial ?? { metric: 'unhealthy', compare: 'gt', threshold: 0, level: 'warning', seconds: 30, enabled: true, channels: [] };
  return (
    <Modal open width={680} onCancel={close} confirmLoading={busy} title={initial ? t('编辑规则', 'Edit rule') : t('新建规则', 'Create rule')}
      onOk={() => form.submit()} okText={t('保存规则', 'Save rule')}>
      <Form layout="vertical" form={form} initialValues={draft} className="yk-fields" onFinish={(v) => void run(async () => {
        await call(base + '/rules/' + v.key, {
          ...v, revision: initial?.revision ?? 0, channels: v.channels ?? [],
          recipients: v.channels?.length ? v.recipients : [],
        }, 'PUT');
        done();
      })}>
        <Form.Item name="key" label={t('规则标识', 'Rule key')} rules={[...required, ...keyRules(lang)]}><Input disabled={!!initial} /></Form.Item>
        <Form.Item name="name" label={t('规则名称', 'Name')} rules={required}><Input maxLength={80} /></Form.Item>
        <Form.Item name="metric" className="yk-wide" label={t('监控指标', 'Metric')} rules={required}>
          <Select showSearch={{ optionFilterProp: 'label' }} options={overview.snapshot.metrics.map((v) => ({
            value: v.key, label: t(...kinds[v.group]) + ' · ' + metricName(v, lang) + ' (' + v.key + ')',
          }))} />
        </Form.Item>
        <Form.Item name="compare" label={t('触发条件', 'Operator')} rules={required}>
          <Select options={Object.entries(operators).map(([value, label]) => ({ value, label }))} />
        </Form.Item>
        <Form.Item name="threshold" label={t('阈值', 'Threshold') + (unit && unit !== 'count' ? ' · ' + unit : '')} rules={required}>
          <InputNumber min={0} max={Number.MAX_SAFE_INTEGER} />
        </Form.Item>
        <Form.Item name="seconds" label={t('持续时间（秒）', 'Duration in seconds')} rules={required}>
          <InputNumber min={0} max={86400} precision={0} />
        </Form.Item>
        <Form.Item name="level" label={t('告警等级', 'Severity')} rules={required}>
          <Select options={options(['info', 'warning', 'critical'], lang)} />
        </Form.Item>
        <Form.Item name="channels" label={t('通知渠道', 'Channels')} className="yk-wide"
          extra={available.length ? t('留空只记录事件。实际投递遵循接收人的订阅偏好。', 'Leave blank to log only. Recipient preferences apply.')
            : t('当前未启用消息中心或没有通知发送权限。', 'Notifications unavailable or permission missing.')}>
          <Select mode="multiple" disabled={!available.length}
            options={available.map((value) => ({ value, label: named(value, lang), disabled: !overview.channels.includes(value) }))} />
        </Form.Item>
        {channels.length > 0 && (
          <div className="yk-wide">
            <LoadError request={users} lang={lang} />
            <Form.Item name="recipients" label={t('接收人', 'Recipients')} rules={required}>
              <Select mode="multiple" maxCount={20} options={list} loading={users.loading}
                showSearch={{ filterOption: false, onSearch: setSearch }} placeholder={t('输入用户名或用户编号', 'Search by name or ID')} />
            </Form.Item>
          </div>
        )}
        <Form.Item name="enabled" valuePropName="checked" className="yk-wide">
          <Checkbox>{t('启用规则', 'Enable rule')}</Checkbox>
        </Form.Item>
        {initial && <Alert className="yk-wide" type="info" showIcon title={t('保存后将关闭此规则当前的告警，重新计算持续时间。', 'Saving closes current alerts for this rule and restarts evaluation.')} />}
      </Form>
    </Modal>
  );
}
function localDate(value: number) {
  const date = new Date(value * 1000);
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
}
function MuteEditor({ lang, close, done, call, initial, rules }: Context & { initial?: AlertMute; rules: AlertRule[] }) {
  const t = tr(lang);
  const { run, busy } = useAction(lang);
  const [form] = Form.useForm<{ rule: string; from: string; until: string; reason: string }>();
  const now = Date.now() / 1000;
  const [key] = useState(() => initial?.key ?? 'mute_' + newKey().replaceAll('-', '').slice(0, 20).toLowerCase());
  return (
    <Modal open onCancel={close} onOk={() => form.submit()} confirmLoading={busy}
      title={t('维护窗口', 'Maintenance window')} okText={t('保存窗口', 'Save window')}>
      <Form layout="vertical" className="yk-fields" form={form}
        initialValues={{ rule: initial?.rule ?? '', reason: initial?.reason, from: localDate(initial?.from ?? now), until: localDate(initial?.until ?? now + 3600) }}
        onFinish={(v) => void run(async () => {
          await call(base + '/mutes/' + key, { ...v, key, from: Date.parse(v.from) / 1000, until: Date.parse(v.until) / 1000, revision: initial?.revision ?? 0 }, 'PUT');
          done();
        })}>
        <Form.Item label={t('静默范围', 'Scope')} name="rule" className="yk-wide"
          extra={t('窗口内记录事件并暂停通知。到期后仍在告警的事件可重新通知。', 'Record events without notifying until maintenance ends.')}>
          <Select options={[{ value: '', label: t('所有规则', 'All rules') }, ...rules.map((v) => ({ value: v.key, label: v.name }))]} />
        </Form.Item>
        <Form.Item name="from" className="yk-wide" label={t('开始时间（本地）', 'Start (local)')} rules={required}><Input type="datetime-local" /></Form.Item>
        <Form.Item name="until" className="yk-wide" label={t('结束时间（本地）', 'End (local)')} rules={required}><Input type="datetime-local" /></Form.Item>
        <Form.Item name="reason" className="yk-wide" label={t('维护原因', 'Reason')} rules={required}><Input maxLength={160} /></Form.Item>
      </Form>
    </Modal>
  );
}
function Settings(props: View) {
  const { lang, call, overview } = props;
  const t = tr(lang);
  const settings = useLoad(() => call<AlertSettings>(base + '/settings'), 'settings', lang);
  const [rule, edit] = useState<AlertRule | 'new'>();
  const [mute, setMute] = useState<AlertMute | 'new'>();
  const { run, busy } = useAction(lang);
  const close = () => { edit(undefined); setMute(undefined); };
  const done = () => { close(); settings.reload(); };
  const remove = (section: string, item: AlertMute | AlertRule) => run(async () => {
    await call(base + '/' + section + '/' + item.key, { revision: item.revision }, 'DELETE');
    done();
  });
  const metric = (key: string) => {
    const v = overview.snapshot.metrics.find((entry) => entry.key === key);
    return v ? metricName(v, lang) : key;
  };
  const rules = settings.data?.rules ?? [];
  const ruleName = (key: string) => key ? rules.find((v) => v.key === key)?.name ?? key : t('所有规则', 'All rules');
  const controls = (v: AlertMute | AlertRule) => (
    <div className="yk-actions">
      {'level' in v && <a href={'#/observability?rule=' + v.key}>{t('告警', 'Alerts')}</a>}
      <Button type="link" onClick={() => 'level' in v ? edit(v) : setMute(v)}>{t('编辑', 'Edit')}</Button>
      <Popconfirm title={t('移除此配置？历史记录会保留。', 'Remove configuration and keep history?')}
        onConfirm={() => remove('level' in v ? 'rules' : 'mutes', v)}>
        <Button type="link" danger disabled={busy}>{t('移除', 'Remove')}</Button>
      </Popconfirm>
    </div>
  );
  const condition = (v: AlertRule) => metric(v.metric) + ' ' + operators[v.compare] + ' ' + v.threshold + ' · ' + v.seconds + 's';
  const notify = (v: AlertRule) => v.channels.map((k) => named(k, lang)).join(' / ') || t('仅记录', 'Log only');
  return (
    <div className="yk-stack" style={stack}>
      <LoadError request={settings} lang={lang} />
      <div className="yk-split">
        <span>{t('告警规则', 'Rules')}</span>
        <Button type="primary" onClick={() => edit('new')}>{t('新建规则', 'Create rule')}</Button>
      </div>
      <Rows<AlertRule> lang={lang} loading={settings.loading} rows={rules} rowKey={(v) => v.key}
        columns={[
          { title: t('名称', 'Name'), render: (_, v) => <>{v.name} {!v.enabled && <Tag>{t('停用', 'Off')}</Tag>}</> },
          { title: t('触发条件', 'Condition'), render: (_, v) => condition(v) },
          { title: t('等级', 'Severity'), render: (_, v) => status(v.level, lang) },
          { title: t('通知', 'Channels'), render: (_, v) => notify(v) },
          { title: t('操作', 'Actions'), render: (_, v) => controls(v), width: 164 },
        ]}
        compact={(v) => <><div>{status(v.level, lang)} {v.name} · {v.enabled ? t('启用', 'On') : t('停用', 'Off')}</div>
          <div>{condition(v)}</div><div>{notify(v)}</div>{controls(v)}</>} />
      <div className="yk-split">
        <span>{t('维护窗口', 'Maintenance windows')}</span>
        <Button onClick={() => setMute('new')}>{t('设置静默', 'Mute alerts')}</Button>
      </div>
      <Rows<AlertMute> lang={lang} loading={settings.loading} rows={settings.data?.mutes} rowKey={(v) => v.key}
        columns={[
          { title: t('范围', 'Scope'), render: (_, v) => ruleName(v.rule) },
          { title: t('开始', 'Start'), render: (_, v) => date(v.from, lang) },
          { title: t('结束', 'End'), render: (_, v) => date(v.until, lang) },
          { title: t('原因', 'Reason'), dataIndex: 'reason' },
          { title: t('操作', 'Actions'), render: (_, v) => controls(v), width: 164 },
        ]}
        compact={(v) => <><div>{ruleName(v.rule)} · {v.reason}</div>
          <div>{date(v.from, lang)} – {date(v.until, lang)}</div>{controls(v)}</>} />
      {rule && <RuleEditor {...props} close={close} done={done} initial={rule === 'new' ? undefined : rule} />}
      {mute && <MuteEditor {...props} close={close} done={done} initial={mute === 'new' ? undefined : mute} rules={rules} />}
    </div>
  );
}

function History({ id, call, lang, close, alert, incident }: View & {
  id: string; close(): void; alert?: AlertEvent; incident?: AlertIncident;
}) {
  const log = useLoad(() => call<AlertHistory>(base + '/history/' + id), id, lang);
  const t = tr(lang);
  return (
    <Modal open title={t('处理历史', 'History')} onCancel={close} footer={null}>
      <div className="yk-stack" style={{ overflowWrap: 'anywhere', marginBottom: 12 }}>
        <Identifier value={id} lang={lang} full />
        {incident && <>
          <span>{status(incident.state, lang)} {incident.title}</span>
          <div>{t('负责人 ', 'Assignee ')} <Identifier value={incident.ownerId} lang={lang} full /></div>
          {incident.eventId && <a href={'#/observability?alert=' + incident.eventId}>{t('查看关联告警', 'View related alert')}</a>}
          {[[t('处理进度', 'Progress'), incident.progress], [t('解决方案', 'Resolution'), incident.resolution],
            [t('故障复盘', 'Review'), incident.review]].map(([label, value]) => <div key={label}>
            <div className="yk-muted">{label}</div><div style={{ whiteSpace: 'pre-wrap' }}>{value || '—'}</div>
          </div>)}
        </>}
        {alert && <>
          <span>{status(alert.state, lang)} {alert.name} · {alert.node}</span>
          <div>{alert.metric} · {alert.value} {operators[alert.compare]} {alert.threshold}</div>
          <div>{t('首次超限 ', 'First breach ')} {date(alert.startedAt, lang)}</div>
          <div>{t('触发通知 ', 'Trigger notification ')} {status(alert.delivery, lang)}</div>
          {alert.recoveredAt > 0 && <div>{t('恢复时 ', 'On recovery ')}
            {date(alert.recoveredAt, lang)} · {alert.recoveryValue ?? (alert.recoveryDelivery ? 0 : '—')}
            {alert.recoveryDelivery && status(alert.recoveryDelivery, lang)}</div>}
          <a href={'#/observability?related=' + alert.id}>{t('查看关联故障', 'View related incidents')}</a>
        </>}
      </div>
      <LoadError request={log} lang={lang} />
      <Spin spinning={log.loading}>
        <div className="yk-stack">
          {log.data?.items.map((v, i) => <div key={i}>
            <div>{status(v.action, lang)} {date(v.at, lang)} · {v.actor ? <Identifier value={v.actor} lang={lang} /> : t('系统', 'System')}</div>
            {v.note && <div style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{v.actor ? v.note : status(v.note, lang)}</div>}
          </div>)}
        </div>
      </Spin>
    </Modal>
  );
}

function IncidentEditor(props: Context & { initial?: AlertIncident; event?: AlertEvent }) {
  const { lang, session, call, close, done, initial, event } = props;
  const t = tr(lang);
  const [form] = Form.useForm<AlertIncident>();
  const [search, setSearch] = useState('');
  const { users, list } = useDirectory(props, search);
  const state = Form.useWatch('state', form);
  const { run, busy } = useAction(lang);
  return (
    <Modal open title={initial ? t('更新故障', 'Update incident') : t('登记故障', 'Report incident')}
      onCancel={close} onOk={() => form.submit()} okText={t('保存故障', 'Save incident')} confirmLoading={busy}>
      <LoadError request={users} lang={lang} />
      <Form layout="vertical" form={form} initialValues={initial ?? { title: event?.name, ownerId: session.user.id, state: 'open' }}
        onFinish={(v) => void run(async () => {
          await call(base + '/incidents', { ...v, eventId: initial?.eventId ?? event?.id ?? '', id: initial?.id ?? '', revision: initial?.revision ?? 0 });
          done();
        })}>
        <Form.Item name="title" label={t('故障标题', 'Title')} rules={required}><Input maxLength={160} /></Form.Item>
        <Form.Item name="ownerId" label={t('负责人', 'Assignee')} rules={required} extra={t('负责人需要故障处理权限。', 'A responder permission is required.')}>
          <Select loading={users.loading} options={list} showSearch={{ filterOption: false, onSearch: setSearch }} />
        </Form.Item>
        <Form.Item name="state" label={t('处理状态', 'Status')} rules={required}>
          <Select options={options(['open', 'investigating', 'resolved', 'reviewed'], lang)} />
        </Form.Item>
        <Form.Item name="progress" label={t('处理进度', 'Progress')}><Input.TextArea maxLength={1024} rows={2} /></Form.Item>
        <Form.Item name="resolution" label={t('解决方案', 'Resolution')} rules={['resolved', 'reviewed'].includes(state) ? required : []}>
          <Input.TextArea maxLength={1024} rows={2} />
        </Form.Item>
        <Form.Item name="review" label={t('故障复盘', 'Review')} rules={state === 'reviewed' ? required : []}>
          <Input.TextArea maxLength={1024} rows={2} />
        </Form.Item>
      </Form>
    </Modal>
  );
}

function Incidents(props: View) {
  const { call, lang, can } = props;
  const t = tr(lang);
  const [page, setPage] = useState(1);
  const id = props.params?.get('incident') || '';
  const related = props.params?.get('related') || '';
  const [filters, setFilters] = useState({ id, eventId: related, state: '', ownerId: '' });
  const [edit, setEdit] = useState<AlertIncident | 'new'>();
  const [history, setHistory] = useState('');
  useEffect(() => {
    setFilters({ id, eventId: related, state: '', ownerId: '' });
    setPage(1); setHistory(id && /^[A-Za-z0-9_-]{1,64}$/.test(id) ? id : '');
  }, [id, related]);
  const change = (next: Partial<typeof filters>) => { setPage(1); setFilters({ ...filters, ...next }); };
  const path = base + '/incidents/search?' + new URLSearchParams({ ...filters, offset: String((page - 1) * pageSize), limit: String(pageSize) });
  const data = useLoad(() => call<AlertIncidents>(path), path, lang);
  const respond = can('observability.respond');
  const actions = (v: AlertIncident) => <div className="yk-actions">
    {respond && <Button type="link" onClick={() => setEdit(v)}>{t('更新故障', 'Update')}</Button>}
    <Button type="link" onClick={() => setHistory(v.id)}>{t('处理历史', 'History')}</Button>
  </div>;
  return (
    <div className="yk-stack" style={stack}>
      <div className="yk-toolbar">
        <Select style={{ minWidth: 148 }} value={filters.state}
          options={[{ value: '', label: t('全部状态', 'All states') }, ...options(['open', 'investigating', 'resolved', 'reviewed'], lang)]}
          onChange={(state) => change({ state })} />
        <Input.Search key={filters.ownerId} defaultValue={filters.ownerId} style={{ width: 212 }} allowClear
          aria-label={t('按负责人编号筛选', 'Filter by assignee ID')} placeholder={t('负责人编号', 'Assignee ID')}
          maxLength={128} onSearch={(v) => change({ ownerId: v.trim() })} />
        <Checkbox checked={filters.ownerId === props.session.user.id} onChange={(e) => change({ ownerId: e.target.checked ? props.session.user.id : '' })}>
          {t('我负责的', 'Assigned to me')}
        </Checkbox>
        {filters.id && <Tag closable onClose={() => change({ id: '' })}>{filters.id}</Tag>}
        {filters.eventId && <Tag closable onClose={() => change({ eventId: '' })}>{t('关联告警 ', 'Alert ') + filters.eventId}</Tag>}
        <Button onClick={data.reload}>{t('刷新故障', 'Refresh incidents')}</Button>
        {respond && <Button type="primary" className="yk-end" onClick={() => setEdit('new')}>{t('登记故障', 'Report incident')}</Button>}
      </div>
      <LoadError request={data} lang={lang} />
      <Rows<AlertIncident> lang={lang} rowKey={(v) => v.id} loading={data.loading} rows={data.data?.items}
        page={page} total={data.data?.total} onChange={setPage}
        columns={[
          { title: t('故障 / 关联告警', 'Incident / alert'), render: (_, v) => <div>{v.title}<div>{v.eventId && <a href={'#/observability?alert=' + v.eventId}>{t('查看关联告警', 'Open alert')}</a>}</div></div> },
          { title: t('负责人', 'Assignee'), render: (_, v) => <Identifier value={v.ownerId} lang={lang} /> },
          { title: t('状态', 'Status'), render: (_, v) => status(v.state, lang) },
          { title: t('进度', 'Progress'), dataIndex: 'progress', ellipsis: true },
          { title: t('更新于', 'Updated'), render: (_, v) => date(v.updatedAt, lang) },
          { title: t('操作', 'Actions'), width: 186, render: (_, v) => actions(v) },
        ]}
        compact={(v) => <><div>{status(v.state, lang)} {v.title}</div><div><Identifier value={v.ownerId} lang={lang} /> · {date(v.updatedAt, lang)}</div>
          <div>{v.progress}</div>{actions(v)}</>} />
      {history && <History {...props} id={history} incident={data.data?.items.find((v) => v.id === history)} close={() => setHistory('')} />}
      {edit && <IncidentEditor {...props} initial={edit === 'new' ? undefined : edit} close={() => setEdit(undefined)}
        done={() => { setEdit(undefined); setPage(1); data.reload(); }} />}
    </div>
  );
}

function Events(props: View) {
  const { call, lang, can } = props;
  const t = tr(lang);
  const link = props.params?.get('alert') || '';
  const rule = props.params?.get('rule') || '';
  const [query, setQuery] = useState({ page: 1, state: '', level: '', node: '', rule, id: link });
  const [history, setHistory] = useState('');
  useEffect(() => {
    setQuery({ page: 1, state: '', level: '', node: '', rule, id: link });
    setHistory(link && /^[A-Za-z0-9_-]{1,64}$/.test(link) ? link : '');
  }, [link, rule]);
  const filter = (next: Partial<typeof query>) => setQuery({ ...query, ...next, page: 1 });
  const [target, setTarget] = useState<{ event: AlertEvent; action: string }>();
  const [incident, setIncident] = useState<AlertEvent>();
  const { run, busy } = useAction(lang);
  const [form] = Form.useForm<{ note: string }>();
  const path = base + '/events?' + new URLSearchParams({
    state: query.state, id: query.id, rule: query.rule, node: query.node, level: query.level,
    offset: String((query.page - 1) * pageSize), limit: String(pageSize),
  });
  const data = useLoad(() => call<AlertEvents>(path), path, lang);
  const respond = can('observability.respond');
  const actions = (v: AlertEvent) => (
    <div className="yk-actions">
      {respond && v.state === 'firing' && <Button type="link" onClick={() => setTarget({ event: v, action: 'acknowledge' })}>{t('确认告警', 'Acknowledge')}</Button>}
      {respond && v.state !== 'closed' && <Button type="link" onClick={() => setTarget({ event: v, action: 'close' })}>{t('关闭告警', 'Close alert')}</Button>}
      {respond && <Button type="link" onClick={() => setIncident(v)}>{t('登记故障', 'Report incident')}</Button>}
      <Button type="link" onClick={() => setHistory(v.id)}>{t('处理历史', 'History')}</Button>
    </div>
  );
  const condition = (v: AlertEvent) => v.metric + ' ' + Number(v.value.toFixed(3)) + ' ' + operators[v.compare] + ' ' + v.threshold;
  return (
    <div className="yk-stack" style={stack}>
      <div className="yk-toolbar">
        <Select style={{ width: 175 }} value={query.state} onChange={(state) => filter({ state })}
          options={[{ value: '', label: t('全部告警', 'All statuses') }, ...options(ruleStates, lang)]} />
        <Select style={{ minWidth: 132 }} value={query.level} onChange={(level) => filter({ level })}
          options={[{ value: '', label: t('全部等级', 'All levels') }, ...options(['info', 'warning', 'critical'], lang)]} />
        <Input.Search style={{ maxWidth: 198 }} key={query.node} defaultValue={query.node} allowClear
          placeholder={t('节点标识', 'Node ID')} onSearch={(v) => filter({ node: v.trim() })} />
        {query.id && <Tag closable onClose={() => filter({ id: '' })}>{query.id}</Tag>}
        {query.rule && <Tag closable onClose={() => filter({ rule: '' })}>{query.rule}</Tag>}
        <Button onClick={data.reload}>{t('刷新事件', 'Refresh events')}</Button>
      </div>
      <LoadError request={data} lang={lang} />
      <Rows<AlertEvent> lang={lang} rowKey={(v) => v.id} loading={data.loading} rows={data.data?.items}
        page={query.page} total={data.data?.total} onChange={(page) => setQuery({ ...query, page })} width={1010}
        columns={[
          { title: t('事件', 'Event'), render: (_, v) => <div>{v.name}<div><Identifier value={v.id} lang={lang} /></div></div> },
          { title: t('触发指标 / 节点', 'Reading / node'), render: (_, v) => <div>{condition(v)}<div>{v.node}</div></div> },
          { title: t('等级 / 状态', 'Severity / status'), render: (_, v) => <>{status(v.level, lang)}{status(v.state, lang)}</> },
          { title: t('触发时间', 'Fired'), render: (_, v) => date(v.firedAt, lang) },
          { title: t('通知', 'Delivery'), render: (_, v) => status(v.delivery, lang) },
          { title: t('操作', 'Actions'), render: (_, v) => actions(v), width: 192 },
        ]}
        compact={(v) => <><div>{status(v.level, lang)}{status(v.state, lang)}{v.name}</div>
          <div>{condition(v)} · {v.node}</div><div>{status(v.delivery, lang)} {date(v.firedAt, lang)}</div>{actions(v)}</>} />
      {history && <History {...props} id={history} alert={data.data?.items.find((v) => v.id === history)} close={() => setHistory('')} />}
      {incident && <IncidentEditor {...props} event={incident} close={() => setIncident(undefined)}
        done={() => { setIncident(undefined); props.refresh(); }} />}
      {target && (
        <Modal open title={target.action === 'close' ? t('关闭告警', 'Close alert') : t('确认告警', 'Acknowledge alert')}
          okText={t('提交处理', 'Submit response')} onOk={() => form.submit()} confirmLoading={busy} onCancel={() => setTarget(undefined)}>
          <Form layout="vertical" form={form} clearOnDestroy onFinish={({ note }) => void run(async () => {
            await call(base + '/events/' + target.event.id, { action: target.action, revision: target.event.revision, note: note ?? '' });
            setTarget(undefined); data.reload();
          })}>
            <Form.Item name="note" label={t('处理说明', 'Response')} rules={target.action === 'close' ? required : []}>
              <Input.TextArea maxLength={512} rows={3} />
            </Form.Item>
          </Form>
        </Modal>
      )}
    </div>
  );
}

export default function Observability(props: FeatureProps) {
  const { lang, can, call } = props;
  const t = tr(lang);
  const [tab, setTab] = useState('summary');
  const [last, setLast] = useState<MonitorOverview>();
  const overview = useLoad(() => call<MonitorOverview>(base + '/overview'), 'overview', lang);
  const { busy, run } = useAction(lang);
  const diagnose = can('observability.diagnose');
  const deepLink = props.params?.toString() ?? '';
  useEffect(() => {
    const target = new URLSearchParams(deepLink);
    if (target.has('alert') || target.has('rule')) setTab('events');
    else if (target.has('incident') || target.has('related')) setTab('incidents');
    else if (target.has('trace') && diagnose) setTab('traces');
  }, [deepLink, diagnose]);
  useEffect(() => {
    if (overview.data) setLast(overview.data);
  }, [overview.data]);
  useEffect(() => {
    if (!['summary', 'traffic'].includes(tab)) return;
    const timer = window.setInterval(() => {
      if (!document.hidden) overview.reload();
    }, 15000);
    return () => window.clearInterval(timer);
  }, [overview.reload, tab]);
  async function download() {
    const report = await call<Diagnostics>(base + '/diagnostics', {});
    const link = document.createElement('a');
    const url = URL.createObjectURL(new Blob([JSON.stringify(report, null, 2)], { type: 'application/json' }));
    link.href = url;
    link.download = 'diagnostics-' + report.at + '.json';
    link.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
  const data = overview.data ?? last;
  if (!data) return overview.error ? <LoadError request={overview} lang={lang} /> : <Spin />;
  const view = { ...props, overview: data, refresh: overview.reload };
  const main = ['cpu_percent', 'memory_percent', 'disk_percent', 'qps', 'latency_p95', 'error_percent', 'jobs_waiting'];
  const failed = data.snapshot.checks.filter((v) => v.state === 'unhealthy');
  const groups = [
    { key: 'summary', label: t('服务概览', 'Overview'), children: <Health {...view} /> },
    { key: 'traffic', label: t('接口与连接', 'API and streams'), children: <Traffic {...view} /> },
    { key: 'events', label: t('告警事件', 'Alerts'), children: <Events {...view} /> },
    ...(can('observability.manage') ? [{ key: 'settings', label: t('规则与静默', 'Rules and silences'), children: <Settings {...view} /> }] : []),
    { key: 'incidents', label: t('故障管理', 'Incidents'), children: <Incidents {...view} /> },
    ...(diagnose ? [{ key: 'traces', label: t('调用链路', 'Traces'), children: <Traces {...view} /> }] : []),
  ];
  return (
    <div className="yk-stack" style={stack}>
      <div className="yk-split">
        <div className="yk-muted" style={{ overflowWrap: 'anywhere' }}>
          {data.snapshot.node.id} · {data.snapshot.node.version} · {t('采样于 ', 'Sampled ')}
          {new Date(data.snapshot.at * 1000).toLocaleTimeString(lang)}
        </div>
        <div className="yk-actions">
          <Button onClick={overview.reload} loading={overview.loading}>{t('刷新指标', 'Refresh')}</Button>
          {diagnose && <>
            <Button disabled={busy} onClick={() => void run(download)}>{t('导出诊断', 'Export diagnostics')}</Button>
            <Button type="primary" loading={busy} onClick={() => void run(async () => {
              await call<MonitorSnapshot>(base + '/check', {}); setTab('summary'); overview.reload();
            }, t('已执行自检', 'Checks complete'))}>{t('系统自检', 'Run checks')}</Button>
          </>}
        </div>
      </div>
      <LoadError request={overview} lang={lang} />
      {failed.length > 0 && <Alert type="error" showIcon
        title={t('自检异常 · ', 'Unhealthy · ') + failed.map((v) => named(v.key, lang)).join(' / ')} />}
      <dl className="yn-overview" style={{ margin: 0 }}>
        {main.map((key) => {
          const metric = data.snapshot.metrics.find((v) => v.key === key);
          return metric && <div key={key}><dt>{metricName(metric, lang)}</dt><dd>{display(metric, lang)}</dd></div>;
        })}
      </dl>
      <Tabs style={{ minWidth: 0 }} destroyOnHidden activeKey={tab} onChange={setTab} items={groups} />
    </div>
  );
}
