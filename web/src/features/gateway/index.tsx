import { useState, lazy, Suspense } from 'react';
import {
  Alert,
  Button,
  Drawer,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Spin,
  Switch,
  Table,
  Tabs,
  Tag,
} from 'antd';
import { ReloadOutlined } from '@ant-design/icons';
import type {
  AccessLog,
  EndpointInfo,
  EndpointRule,
} from '../../../../sdk/typescript/src';
import {
  Rows,
  date,
  pageSize,
  LoadError,
  tr,
  useAction,
  useLoad,
} from '../../system/shared';
import type { FeatureProps } from '../shared';
import ModuleConfig from './Modules';

const Limits = lazy(() => import('./Limits'));
const Docs = lazy(() => import('./Docs'));
export default function Gateway(props: FeatureProps) {
  return props.page === 'traces' ? (
    <Traces {...props} />
  ) : (
    <Catalog {...props} />
  );
}
function Catalog({ client, lang, openStartup }: FeatureProps) {
  const t = tr(lang);
  const [active, tab] = useState('apis');
  const [search, word] = useState('');
  const [group, section] = useState<string>();
  const [edit, choose] = useState<EndpointInfo>();
  const { run, busy } = useAction(lang);
  const q = useLoad(
    async () => {
      const [data, permissions] = await Promise.all([
        client.endpoints(),
        client.permissions(),
      ]);
      return { ...data, permissions: permissions.items };
    },
    'catalog',
    lang
  );
  const permission = (key: string) =>
    q.data?.permissions.find((v) => v.key === key)?.name ||
    (
      {
        owner: t('主管理员', 'Owner'),
        public: t('公开', 'Public'),
        session: t('已登录', 'Signed in'),
      } as Record<string, string>
    )[key] ||
    key;
  const groups = Array.from(
    new Set(q.data?.items.map((row) => row.rule.group || row.group))
  );
  const items = q.data?.items.filter(
    (v) =>
      (!group || (v.rule.group || v.group) === group) &&
      [v.summary, v.name, v.path, v.method, v.rule.title, v.permission].some(
        (value) => value.toLowerCase().includes(search.trim().toLowerCase())
      )
  );
  const route = (v: EndpointInfo) => (
    <div>
      {v.rule.title || v.summary}{' '}
      {v.rule.disabled && <Tag>{t('已暂停', 'Paused')}</Tag>}
      {v.rule.deprecated && (
        <Tag color="warning">{t('即将停用', 'Deprecated')}</Tag>
      )}
      <div className="yk-muted" style={{ overflowWrap: 'anywhere' }}>
        {v.method} {v.path}
      </div>
    </div>
  );
  return (
    <section className="yk-panel">
      <Tabs
        activeKey={active}
        onChange={tab}
        items={[
          { key: 'apis', label: t('接口列表', 'Endpoints') },
          { key: 'limits', label: t('调用限额', 'Call limits') },
          { key: 'usage', label: t('用量统计', 'Usage') },
          { key: 'modules', label: t('功能模块', 'Modules') },
          { key: 'docs', label: t('接口文档', 'Swagger UI') },
        ]}
      />
      <LoadError request={q} lang={lang} />
      {(active === 'limits' || active === 'usage') && q.data ? (
        <Suspense fallback={<Spin />}>
          <Limits
            key={active}
            usage={active === 'usage'}
            client={client}
            lang={lang}
            apis={q.data.items}
          />
        </Suspense>
      ) : active === 'docs' ? (
        <Suspense fallback={<Spin />}>
          {!!q.data?.apiOrigins?.length && (
            <p className="yk-muted">
              {t('允许跨站调用的来源', 'Allowed web origins')} ·{' '}
              {q.data.apiOrigins.join('、')}
            </p>
          )}
          <Docs lang={lang} />
        </Suspense>
      ) : active === 'modules' ? (
        <>
          {q.data?.modules && (
            <ModuleConfig
              lang={lang}
              items={q.data.modules}
              client={client}
              offer={q.data.offer}
              openStartup={openStartup}
            />
          )}
          <Table
            rowKey="key"
            loading={q.loading}
            dataSource={q.data?.modules}
            pagination={false}
            size="middle"
            scroll={{ x: 630 }}
            columns={[
              {
                title: t('模块', 'Module'),
                render: (_, v) => (
                  <>
                    {v.name}
                    <div className="yk-muted">{v.key}</div>
                    {v.description && lang === 'zh-CN' && (
                      <div className="yk-muted">{v.description}</div>
                    )}
                  </>
                ),
              },
              { title: t('版本', 'Version'), dataIndex: 'version' },
              {
                title: t('依赖', 'Requires'),
                render: (_, v) => v.dependencies.join(' · ') || '—',
              },
              { title: t('接口数', 'Endpoints'), dataIndex: 'routes' },
              {
                title: t('状态', 'Status'),
                render: (_, v) => (
                  <>
                    <Tag color={v.enabled ? 'success' : 'default'}>
                      {v.restricted
                        ? t('未授权', 'Unavailable')
                        : v.enabled
                        ? t('运行中', 'Running')
                        : t('未启用', 'Off')}
                    </Tag>
                    {v.roleGate && (
                      <div className="yk-muted">
                        {t('按角色开放', 'Role required')}
                      </div>
                    )}
                  </>
                ),
              },
            ]}
          />
        </>
      ) : (
        <>
          <div className="yk-toolbar">
            <Input
              value={search}
              onChange={(e) => word(e.target.value)}
              placeholder={t(
                '搜索名称、路径或权限',
                'Search name, path or permission'
              )}
              allowClear
            />
            <Select
              value={group}
              style={{ minWidth: 150 }}
              onChange={section}
              allowClear
              placeholder={t('全部分组', 'All groups')}
              options={groups.map((v) => ({ label: v, value: v }))}
            />
            <Button
              icon={<ReloadOutlined />}
              onClick={q.reload}
              loading={q.loading}
            >
              {t('刷新', 'Refresh')}
            </Button>
            <span className="yk-muted yk-end">
              {t('近 5 分钟', 'Last 5 minutes')}
            </span>
          </div>
          {!!q.data?.dropped && (
            <Alert
              showIcon
              type="warning"
              title={
                t('未写入的访问记录', 'Access records dropped') +
                ' ' +
                q.data.dropped
              }
            />
          )}
          <Table
            size="middle"
            rowKey="name"
            loading={q.loading}
            dataSource={items}
            pagination={{
              pageSize: 15,
              showSizeChanger: false,
              hideOnSinglePage: true,
            }}
            scroll={{ x: 840 }}
            columns={[
              {
                title: t('接口', 'Endpoint'),
                render: (_, v) => route(v),
                width: '38%',
              },
              {
                title: t('权限', 'Access'),
                render: (_, v) => (
                  <>
                    {v.authentication || permission(v.permission)}
                    {v.rule.needed && <div>{permission(v.rule.needed)}</div>}
                  </>
                ),
              },
              {
                title: t('调用', 'Calls'),
                render: (_, v) => v.metrics.requests,
                sorter: (a, b) => a.metrics.requests - b.metrics.requests,
              },
              {
                title: t('异常', 'Failures'),
                render: (_, v) => v.metrics.failures,
                sorter: (a, b) => a.metrics.failures - b.metrics.failures,
              },
              {
                title: t('平均耗时', 'Mean time'),
                render: (_, v) => v.metrics.averageMs + ' ms',
                sorter: (a, b) => a.metrics.averageMs - b.metrics.averageMs,
              },
              {
                title: t('操作', 'Actions'),
                render: (_, v) => (
                  <Button type="link" onClick={() => choose(v)}>
                    {t('设置', 'Settings')}
                  </Button>
                ),
              },
            ]}
          />
        </>
      )}
      {edit && (
        <Drawer
          title={edit.rule.title || edit.summary}
          size={480}
          open
          onClose={() => choose(undefined)}
          extra={
            <Button
              form="api-settings"
              htmlType="submit"
              loading={busy}
              type="primary"
            >
              {t('保存', 'Save')}
            </Button>
          }
        >
          <div className="yk-stack">
            <div className="yk-muted">
              {edit.method} {edit.path}
            </div>
            <dl className="yn-overview">
              <div>
                <dt>{t('每秒调用', 'Calls/s')}</dt>
                <dd>{edit.metrics.rate}</dd>
              </div>
              <div>
                <dt>P95</dt>
                <dd>{edit.metrics.p95} ms</dd>
              </div>
              <div>
                <dt>P99</dt>
                <dd>{edit.metrics.p99} ms</dd>
              </div>
              <div>
                <dt>{t('被拒绝', 'Rejected')}</dt>
                <dd>{edit.metrics.rejections}</dd>
              </div>
            </dl>
            <Form
              id="api-settings"
              layout="vertical"
              initialValues={{
                ...edit.rule,
                needed: edit.rule.needed || undefined,
                successor: edit.rule.successor || undefined,
              }}
              onFinish={(v: EndpointRule) =>
                void run(async () => {
                  await client.setEndpoint(edit.name, {
                    ...edit.rule,
                    ...v,
                    needed: v.needed || '',
                    successor: v.deprecated ? v.successor || '' : '',
                  });
                  q.reload();
                  choose(undefined);
                }, t('设置已更新', 'Settings updated'))
              }
            >
              <Form.Item label={t('显示名称', 'Display name')} name="title">
                <Input maxLength={120} placeholder={edit.summary} />
              </Form.Item>
              <Form.Item label={t('分组', 'Group')} name="group">
                <Input maxLength={64} placeholder={edit.group} />
              </Form.Item>
              {edit.protected ? (
                <Alert
                  type="info"
                  title={t(
                    '系统入口仅可修改名称和分组',
                    'Protected endpoint. You may edit its name and group.'
                  )}
                />
              ) : (
                <>
                  <Form.Item
                    label={t('附加权限', 'Additional permission')}
                    name="needed"
                    extra={
                      t('同时需要', 'Also requires') +
                      ' ' +
                      (edit.authentication || permission(edit.permission))
                    }
                  >
                    <Select
                      showSearch={{ optionFilterProp: 'label' }}
                      allowClear
                      options={q.data?.permissions.map((k) => ({
                        value: k.key,
                        label: k.name,
                      }))}
                    />
                  </Form.Item>
                  <Form.Item
                    label={t('每人每分钟调用上限', 'Calls per user per minute')}
                    extra={t(
                      '0 表示沿用系统限制',
                      'Use 0 to keep the system limit'
                    )}
                    name="perMinute"
                    rules={[{ required: true }]}
                  >
                    <InputNumber
                      min={0}
                      max={1000000}
                      precision={0}
                      className="yk-fit"
                    />
                  </Form.Item>
                  <Form.Item
                    name="deprecated"
                    valuePropName="checked"
                    label={t('标记即将停用', 'Mark as deprecated')}
                  >
                    <Switch />
                  </Form.Item>
                  <Form.Item noStyle dependencies={['deprecated']}>
                    {({ getFieldValue }) =>
                      getFieldValue('deprecated') && (
                        <Form.Item
                          label={t('替代接口', 'Replacement')}
                          name="successor"
                          extra={t(
                            '仅提示调用方，不会自动跳转。',
                            'Clients see a notice. Requests stay on the original endpoint.'
                          )}
                        >
                          <Select
                            showSearch={{ optionFilterProp: 'label' }}
                            allowClear
                            placeholder={t('可选', 'Optional')}
                            options={q.data?.items
                              .filter(
                                (r) =>
                                  r.name !== edit.name &&
                                  !r.rule.disabled &&
                                  !r.rule.deprecated
                              )
                              .map((r) => ({
                                value: r.name,
                                label:
                                  (r.rule.title || r.summary) +
                                  ' · ' +
                                  r.method +
                                  ' ' +
                                  r.path,
                              }))}
                          />
                        </Form.Item>
                      )
                    }
                  </Form.Item>
                  <Form.Item
                    label={t('暂停调用', 'Pause requests')}
                    valuePropName="checked"
                    name="disabled"
                  >
                    <Switch />
                  </Form.Item>
                </>
              )}
            </Form>
          </div>
        </Drawer>
      )}
    </section>
  );
}

function Traces({ client, lang, can }: FeatureProps) {
  const t = tr(lang);
  const [page, move] = useState(1);
  const [category, choose] = useState('');
  const [criteria, set] = useState({
    requestId: '',
    traceId: '',
    actor: '',
    operation: '',
  });
  const [detail, select] = useState<AccessLog>();
  const { run, busy } = useAction(lang);
  const q = useLoad(
    () =>
      client.accessLogs({
        ...criteria,
        category,
        offset: (page - 1) * pageSize,
        limit: pageSize,
      }),
    JSON.stringify([criteria, page, category]),
    lang
  );
  const status = (row: AccessLog) => (
    <Tag
      color={
        row.status >= 500 ? 'error' : row.status >= 400 ? 'warning' : 'success'
      }
    >
      {row.status}
    </Tag>
  );
  const display = (row: AccessLog) => (
    <Button type="link" onClick={() => select(row)}>
      {t('详情', 'Details')}
    </Button>
  );
  return (
    <section className="yk-panel">
      <div className="yk-toolbar">
        <Select
          style={{ minWidth: 144 }}
          value={category}
          onChange={(v) => {
            choose(v);
            move(1);
          }}
          options={Object.entries({
            '': t('全部请求', 'All requests'),
            security: t('访问受限', 'Denied'),
            slow: t('响应较慢', 'Slow'),
            error: t('服务异常', 'Errors'),
            open: t('待处理', 'Unresolved'),
          }).map(([value, label]) => ({ value, label }))}
        />
        <Form
          layout="inline"
          onFinish={(v) => {
            move(1);
            set(v);
          }}
        >
          <Form.Item name="requestId">
            <Input allowClear placeholder={t('请求编号', 'Request ID')} />
          </Form.Item>
          <Form.Item name="traceId">
            <Input allowClear placeholder={t('追踪编号', 'Trace ID')} />
          </Form.Item>
          <Button htmlType="submit">{t('查询', 'Search')}</Button>
        </Form>
        <Button
          icon={<ReloadOutlined />}
          aria-label={t('刷新', 'Refresh')}
          onClick={q.reload}
        />
      </div>
      <LoadError request={q} lang={lang} />
      <Rows<AccessLog>
        rowKey={(v) => v.id}
        lang={lang}
        rows={q.data?.items}
        page={page}
        total={q.data?.total}
        onChange={move}
        loading={q.loading}
        columns={[
          {
            title: t('时间', 'Time'),
            render: (_, v) => date(v.createdAt, lang),
          },
          {
            title: t('接口', 'Endpoint'),
            render: (_, v) => v.method + ' ' + v.path,
          },
          { title: t('来源', 'Source'), dataIndex: 'source' },
          { title: t('结果', 'Result'), render: (_, v) => status(v) },
          { title: t('耗时', 'Elapsed'), render: (_, v) => v.elapsed + ' ms' },
          { title: t('操作', 'Actions'), render: (_, v) => display(v) },
        ]}
        compact={(v) => (
          <>
            <div className="yk-split">
              {status(v)}
              {date(v.createdAt, lang)}
            </div>
            <div style={{ overflowWrap: 'anywhere' }}>
              {v.method} {v.path}
            </div>
            {display(v)}
          </>
        )}
      />
      {detail && (
        <Modal
          open
          title={detail.method + ' ' + detail.path}
          onCancel={() => select(undefined)}
          footer={null}
        >
          <div className="yk-stack">
            {[
              [t('请求编号', 'Request ID'), detail.requestId],
              [t('追踪编号', 'Trace ID'), detail.traceId],
              [t('操作人', 'Actor'), detail.actor],
              [t('应用编号', 'Application'), detail.application || ''],
              [t('凭据编号', 'Credential'), detail.credential || ''],
              [
                t('接收 / 发送', 'Received / sent'),
                (detail.received || 0) + ' B / ' + detail.bytes + ' B',
              ],
              [t('异常', 'Error'), detail.error],
              [t('处理记录', 'Resolution'), detail.resolution],
            ].map(([k, v]) =>
              v ? (
                <div key={k}>
                  <div className="yk-muted">{k}</div>
                  <div className="yk-id-full">{v}</div>
                </div>
              ) : null
            )}
            {can('owner') && detail.status >= 400 && !detail.resolution && (
              <Form
                layout="vertical"
                onFinish={(values) =>
                  void run(async () => {
                    await client.resolveError(detail.id, { note: values.note });
                    select(undefined);
                    q.reload();
                  })
                }
              >
                <Form.Item
                  name="note"
                  label={t('处理记录', 'Resolution')}
                  rules={[{ required: true, whitespace: true }]}
                >
                  <Input.TextArea maxLength={240} />
                </Form.Item>
                <Button htmlType="submit" loading={busy} type="primary">
                  {t('标为已处理', 'Resolve')}
                </Button>
              </Form>
            )}
          </div>
        </Modal>
      )}
    </section>
  );
}
