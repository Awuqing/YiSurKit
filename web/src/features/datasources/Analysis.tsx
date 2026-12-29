import { useRef, useState } from 'react';
import {
  Button,
  Flex,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Switch,
  Table,
  Tag,
  Typography,
} from 'antd';
import { PlusOutlined } from '@ant-design/icons';
import {
  newKey,
  type SequenceRule,
  type SourceDataset,
  type SourceRun,
  type SourceTrendPoint,
} from '../../../../sdk/typescript/src';
import {
  LoadError,
  Rows,
  date,
  pageSize,
  tr,
  useAction,
  useLoad,
} from '../../system/shared';
import type { FeatureProps } from '../shared';

type Props = Pick<FeatureProps, 'client' | 'lang'> & { version: number };
function sample(v: Partial<SequenceRule>) {
  return (
    (v.prefix || '') +
    (v.withDate
      ? new Date().toISOString().slice(0, 10).replaceAll('-', '')
      : '') +
    '1'.padStart(v.width || 1, '0')
  );
}

export function Sequences({ client, lang, version }: Props) {
  const t = tr(lang);
  const [page, move] = useState(1);
  const [editing, edit] = useState<Partial<SequenceRule>>();
  const [value, show] = useState<{ key: string; number: string }>();
  const [form] = Form.useForm();
  const pending = useRef<Record<string, string>>({});
  const { run, busy } = useAction(lang);
  const q = useLoad(
    () =>
      client.sequenceRules({ offset: (page - 1) * pageSize, limit: pageSize }),
    JSON.stringify([version, page]),
    lang,
  );
  const buttons = (v: SequenceRule) => (
    <Flex wrap>
      <Button size="small" type="link" onClick={() => edit(v)}>
        {t('编辑', 'Edit')}
      </Button>
      {v.enabled && (
        <Popconfirm
          title={t('确认使用一个正式编号？', 'Allocate a real number?')}
          onConfirm={() =>
            run(async () => {
              const identity = v.key + '-' + v.revision;
              const response = await client.issueNumber(
                v.key,
                { revision: v.revision },
                (pending.current[identity] ??= newKey()),
              );
              delete pending.current[identity];
              show({ key: v.name, number: response.number });
              q.reload();
            })
          }
        >
          <Button size="small" type="link" disabled={busy}>
            {t('分配编号', 'Allocate')}
          </Button>
        </Popconfirm>
      )}
    </Flex>
  );
  return (
    <div className="src-stack">
      <Flex wrap gap="small" align="center">
        <Button
          type="primary"
          icon={<PlusOutlined />}
          onClick={() =>
            edit({ enabled: true, withDate: false, width: 5, revision: 0 })
          }
        >
          {t('新增规则', 'New rule')}
        </Button>
        {value && (
          <span role="status">
            {value.key} ·{' '}
            <Typography.Text copyable>{value.number}</Typography.Text>
          </span>
        )}
      </Flex>
      <LoadError request={q} lang={lang} />
      <Rows<SequenceRule>
        rows={q.data?.items}
        loading={q.loading}
        page={page}
        total={q.data?.total}
        onChange={move}
        lang={lang}
        rowKey={(v) => v.key}
        columns={[
          { title: t('规则名称', 'Name'), dataIndex: 'name' },
          { title: t('标识', 'Key'), dataIndex: 'key' },
          { title: t('编号示例', 'Example'), render: (_, v) => sample(v) },
          {
            title: t('状态', 'Status'),
            render: (_, v) => (
              <Tag color={v.enabled ? 'success' : 'default'}>
                {v.enabled ? t('已启用', 'Enabled') : t('已停用', 'Disabled')}
              </Tag>
            ),
          },
          { title: t('操作', 'Actions'), render: (_, v) => buttons(v) },
        ]}
        compact={(v) => (
          <>
            <div>
              {v.name} · {v.key}
            </div>
            <div>
              {sample(v)} ·{' '}
              {v.enabled ? t('已启用', 'Enabled') : t('已停用', 'Disabled')}
            </div>
            {buttons(v)}
          </>
        )}
      />
      {editing && (
        <Modal
          open
          title={
            editing.key
              ? t('编辑编号规则', 'Edit rule')
              : t('新增编号规则', 'New numbering rule')
          }
          okText={t('保存', 'Save')}
          confirmLoading={busy}
          onOk={() => form.submit()}
          onCancel={() => edit(undefined)}
        >
          <Form
            form={form}
            layout="vertical"
            clearOnDestroy
            initialValues={editing}
            onFinish={(v: SequenceRule) =>
              void run(async () => {
                await client.saveSequenceRule(v.key, {
                  ...v,
                  prefix: v.prefix || '',
                  revision: editing.revision || 0,
                });
                edit(undefined);
                q.reload();
              }, t('已保存', 'Saved'))
            }
          >
            <Form.Item
              name="name"
              label={t('规则名称', 'Name')}
              rules={[{ required: true, whitespace: true }]}
            >
              <Input maxLength={80} />
            </Form.Item>
            <Form.Item
              name="key"
              label={t('规则标识', 'Rule key')}
              rules={[
                {
                  required: true,
                  pattern: /^[a-z][a-z0-9_]{0,36}$/,
                  message: t(
                    '用小写字母开头，可包含数字和下划线',
                    'Start with a lowercase letter. Use letters, numbers or underscores.',
                  ),
                },
              ]}
            >
              <Input
                maxLength={37}
                placeholder="orders"
                disabled={!!editing.key}
              />
            </Form.Item>
            <div className="src-grid">
              <Form.Item
                name="prefix"
                label={t('固定前缀', 'Prefix')}
                rules={[
                  {
                    pattern: /^[a-zA-Z0-9_-]{0,24}$/,
                    message: t(
                      '可填写字母、数字、短横线或下划线',
                      'Use letters, digits, dashes or underscores',
                    ),
                  },
                ]}
              >
                <Input
                  placeholder="OR-"
                  disabled={editing.issued}
                  maxLength={24}
                />
              </Form.Item>
              <Form.Item
                name="width"
                label={t('最少位数', 'Minimum digits')}
                rules={[{ required: true }]}
              >
                <InputNumber
                  min={1}
                  max={18}
                  precision={0}
                  style={{ width: '100%' }}
                  disabled={editing.issued}
                />
              </Form.Item>
              <Form.Item
                name="withDate"
                label={t('加入日期（UTC）', 'Include UTC date')}
                valuePropName="checked"
              >
                <Switch disabled={editing.issued} />
              </Form.Item>
              <Form.Item
                name="enabled"
                label={t('启用', 'Enabled')}
                valuePropName="checked"
              >
                <Switch />
              </Form.Item>
            </div>
            <Form.Item noStyle shouldUpdate>
              {() => (
                <div className="src-note">
                  <span>
                    {t('示例', 'Example')} · {sample(form.getFieldsValue())}
                  </span>
                  {editing.issued
                    ? t(
                        '已开始分配，格式无法修改。',
                        'Format locked after first use.',
                      )
                    : t(
                        '序号连续递增，跨日不重置。',
                        'The sequence does not reset daily.',
                      )}
                </div>
              )}
            </Form.Item>
          </Form>
        </Modal>
      )}
    </div>
  );
}

function Summary({
  points,
  lang,
  days,
}: {
  points: SourceTrendPoint[];
  lang: Props['lang'];
  days: number;
}) {
  const t = tr(lang);
  const dateKey = (v: SourceTrendPoint) =>
    new Date(v.start * 1000)
      .toISOString()
      .slice(0, days === 1 ? 13 : 10)
      .replace('T', ' ') + (days === 1 ? ':00' : '');
  const average = (v: SourceTrendPoint) =>
    v.calls ? (v.totalMs / v.calls).toFixed(1) + ' ms' : '—';
  const total = points.reduce((sum, p) => sum + p.calls, 0);
  const slow = points.reduce((sum, p) => sum + p.slow, 0);
  const peak = Math.max(1, ...points.map((p) => p.calls));
  const width = 760 / points.length;
  return (
    <div className="src-stack">
      <Flex gap="middle" wrap>
        <span>
          {t('查询次数', 'Queries')} {total}
        </span>
        <span>
          {t('慢查询', 'Slow')} {slow}
        </span>
        <span>
          {t('失败', 'Failed')} {points.reduce((sum, v) => sum + v.failed, 0)}
        </span>
        <span>
          {t('最长耗时', 'Longest')}{' '}
          {Math.max(0, ...points.map((p) => p.maxMs))} ms
        </span>
      </Flex>
      {total > 0 && (
        <div>
          <svg
            viewBox="0 0 760 118"
            width="100%"
            role="img"
            aria-label={t('查询次数趋势', 'Query volume over time')}
            style={{ maxHeight: 180, display: 'block' }}
          >
            {[8, 60, 112].map((y) => (
              <line
                x1="0"
                x2="760"
                y1={y}
                y2={y}
                stroke="currentColor"
                opacity=".14"
                key={y}
              />
            ))}
            {points.map((p, i) => (
              <g key={p.start}>
                <title>
                  {dateKey(p) +
                    ' UTC · ' +
                    t('查询', 'Queries') +
                    p.calls +
                    ' · ' +
                    t('慢查询', 'Slow') +
                    p.slow +
                    ' · ' +
                    average(p)}
                </title>
                {[p.calls, p.slow].map((v, j) => (
                  <rect
                    key={j}
                    x={i * width + width * 0.15}
                    y={112 - (104 * v) / peak}
                    width={width * 0.7}
                    height={(104 * v) / peak}
                    fill={
                      j
                        ? 'var(--ant-color-warning,#e37318)'
                        : 'var(--ant-color-primary,#0052d9)'
                    }
                  />
                ))}
              </g>
            ))}
          </svg>
          <Flex justify="space-between" wrap className="src-dim">
            <span>{dateKey(points[0])} UTC</span>
            <span>{t('橙色部分为慢查询', 'Orange shows slow calls')}</span>
            <span>{dateKey(points[points.length - 1])} UTC</span>
          </Flex>
        </div>
      )}
      <details>
        <summary>{t('分时统计', 'Breakdown')}</summary>
        <Table
          rowKey="start"
          size="small"
          scroll={{ x: 580 }}
          pagination={{
            pageSize: 10,
            showSizeChanger: false,
            hideOnSinglePage: true,
          }}
          dataSource={[...points].reverse()}
          columns={[
            {
              title: t('时间（UTC）', 'Time (UTC)'),
              render: (_, v) => dateKey(v),
            },
            { title: t('调用', 'Calls'), dataIndex: 'calls' },
            { title: t('命中缓存', 'Cache hits'), dataIndex: 'hits' },
            { title: t('慢查询', 'Slow'), dataIndex: 'slow' },
            { title: t('失败', 'Failed'), dataIndex: 'failed' },
            {
              title: t('平均耗时', 'Mean latency'),
              render: (_, v) => average(v),
            },
            {
              title: t('最长耗时', 'Max latency'),
              render: (_, v) => (v.calls ? v.maxMs + ' ms' : '—'),
            },
          ]}
        />
      </details>
    </div>
  );
}
export function QueryHistory({
  client,
  lang,
  datasets,
  version,
}: Props & { datasets: SourceDataset[] }) {
  const t = tr(lang);
  const [page, move] = useState(1);
  const [days, range] = useState(7);
  const [dataset, filter] = useState<string>();
  const [threshold, minimum] = useState(500);
  const q = useLoad(
    () =>
      client.sourceTrends({
        dataset,
        days,
        threshold,
        offset: (page - 1) * pageSize,
        limit: pageSize,
      }),
    JSON.stringify([days, dataset, threshold, page, version]),
    lang,
  );
  const label = (key: string) =>
    datasets.find((d) => d.key === key)?.title || key;
  const detail = (v: SourceRun) => v.operation || v.purpose;
  return (
    <div className="src-stack">
      <Flex gap="small" wrap align="center">
        <Select
          className="src-field"
          showSearch={{ optionFilterProp: 'label' }}
          aria-label={t('按数据集筛选', 'Select dataset')}
          value={dataset}
          onChange={(v) => {
            filter(v);
            move(1);
          }}
          allowClear
          placeholder={t('全部数据集', 'All datasets')}
          options={datasets.map((v) => ({ label: v.title, value: v.key }))}
        />
        <Select
          aria-label={t('查询周期', 'Time window')}
          value={days}
          onChange={(v) => {
            range(v);
            move(1);
          }}
          options={[1, 7, 30, 90].map((value) => ({
            value,
            label: t(
              value === 1 ? '近 24 小时' : '近 ' + value + ' 天',
              value === 1 ? 'Last 24 hours' : 'Last ' + value + ' days',
            ),
          }))}
        />
        <Select
          aria-label={t('慢查询标准', 'Slow threshold')}
          value={threshold}
          onChange={(v) => {
            minimum(v);
            move(1);
          }}
          options={[100, 500, 1000, 3000].map((value) => ({
            value,
            label: t('耗时 ≥ ', 'Duration ≥ ') + value + ' ms',
          }))}
        />
      </Flex>
      <LoadError lang={lang} request={q} />
      {!!q.data?.points.length && (
        <Summary
          points={q.data.points}
          days={q.data.points.length === 24 ? 1 : days}
          lang={lang}
        />
      )}
      {q.data?.total ? (
        <Rows<SourceRun>
          lang={lang}
          rows={q.data.slow}
          rowKey={(v) => v.id}
          loading={q.loading}
          page={page}
          total={q.data.total}
          onChange={move}
          columns={[
            {
              title: t('时间', 'Time'),
              render: (_, v) => date(v.createdAt, lang),
            },
            {
              title: t('数据集', 'Dataset'),
              render: (_, v) => label(v.dataset),
            },
            { title: t('调用来源', 'Operation'), render: (_, v) => detail(v) },
            {
              title: t('查询用时', 'Latency'),
              render: (_, v) => v.durationMs + ' ms',
            },
            {
              title: t('请求编号', 'Request ID'),
              render: (_, v) => v.requestId || '—',
            },
          ]}
          compact={(v) => (
            <>
              <div>
                {label(v.dataset)} · {v.durationMs} ms
              </div>
              <div>
                {detail(v)} · {date(v.createdAt, lang)}
              </div>
              {v.requestId}
            </>
          )}
        />
      ) : null}
      {q.data && (
        <details>
          <summary>
            {t('系统库慢查询', 'System slow calls')} · {q.data.system.length}
          </summary>
          <p className="src-dim">
            {t(
              '当前实例保留最近 100 次耗时至少 500 ms 的调用。',
              'Last 100 calls of 500 ms or longer on this instance.',
            )}{' '}
            {t('累计异常', 'Errors')} {q.data.errors} ·{' '}
            {t('异常断开', 'Disconnects')} {q.data.connectionsLost}
          </p>
          <Table
            rowKey="index"
            dataSource={q.data.system.map((v, index) => ({ ...v, index }))}
            scroll={{ x: 510 }}
            pagination={{
              pageSize: 10,
              hideOnSinglePage: true,
              showSizeChanger: false,
            }}
            size="small"
            columns={[
              {
                title: t('时间', 'Time'),
                render: (_, v) => date(v.started, lang),
              },
              {
                title: t('来源', 'Source'),
                render: (_, v) =>
                  v.operation || t('后台处理', 'Background job'),
              },
              {
                title: t('执行用时', 'Duration'),
                render: (_, v) => v.durationMs + ' ms',
              },
              {
                title: t('结果', 'Result'),
                render: (_, v) =>
                  v.failed ? t('失败', 'Failed') : t('成功', 'Succeeded'),
              },
            ]}
          />
        </details>
      )}
    </div>
  );
}
