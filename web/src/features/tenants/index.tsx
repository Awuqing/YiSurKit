import { useState } from 'react';
import {
  Alert,
  Button,
  Checkbox,
  DatePicker,
  Drawer,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Switch,
  Table,
  Tabs,
  Tag,
} from 'antd';
import { PlusOutlined } from '@ant-design/icons';
import dayjs, { type Dayjs } from 'dayjs';
import type {
  Tenant,
  TenantChange,
  TenantLimits,
  TenantPlan,
  TenantPlans,
  TenantSnapshot,
} from '../../../../sdk/typescript/src';
import {
  Rows,
  LoadError,
  useAction,
  useLoad,
  pageSize,
  date,
  tr,
} from '../../system/shared';
import type { FeatureProps } from '../shared';

const mb = 1024 * 1024;
const empty: TenantLimits = {
  users: 0,
  storage: 0,
  dailyRequests: 0,
  concurrency: 0,
  jobs: 0,
};
type Editor =
  | { kind: 'tenant'; item?: Tenant }
  | { kind: 'plan'; item?: TenantPlan };
type Values = TenantChange & {
  enabled: boolean;
  expiry?: Dayjs;
  mb?: number;
  confirm?: string;
};
const keyRule = /^[a-z][a-z0-9_]{1,39}$/;
function labels(t: ReturnType<typeof tr>): Record<string, string> {
  return {
    active: t('正常', 'Active'),
    frozen: t('冻结', 'Frozen'),
    disabled: t('停用', 'Disabled'),
    expired: t('已到期', 'Expired'),
    closed: t('注销', 'Closed'),
    failed: t('开通失败', 'Setup failed'),
    provisioning: t('开通中', 'Opening'),
  };
}
function Grant({
  edit,
  plans,
  client,
  lang,
  close,
  done,
}: Pick<FeatureProps, 'client' | 'lang'> & {
  edit: Editor;
  plans: TenantPlans;
  close: () => void;
  done: () => void;
}) {
  const t = tr(lang);
  const { run, busy } = useAction(lang);
  const [form] = Form.useForm<Values>();
  const v = edit.item;
  const tenant = edit.kind === 'tenant';
  const record = edit.kind === 'tenant' ? edit.item : undefined;
  const plan = Form.useWatch('plan', form);
  const state = Form.useWatch('state', form);
  const driver = Form.useWatch('driver', form);
  const custom = !tenant || !plan;
  const limits = v?.limits ?? empty;
  const initial = {
    ...v,
    driver: record?.driver ?? 'sqlite',
    plan: record?.plan ?? '',
    limits,
    mb: limits.storage / mb,
    enabled: edit.kind === 'plan' ? edit.item?.enabled ?? true : true,
    state:
      record?.state === 'active' ||
      record?.state === 'disabled' ||
      record?.state === 'frozen'
        ? record.state
        : 'active',
    expiry: record?.expiresAt ? dayjs.unix(record.expiresAt) : undefined,
    modules: v?.modules ?? plans.modules.map((m) => m.key),
  };
  const title = tenant
    ? v
      ? t('编辑授权', 'Edit access')
      : t('开通租户', 'New tenant')
    : v
    ? t('编辑套餐', 'Edit plan')
    : t('新增套餐', 'New plan');
  const submit = (values: Values) =>
    void run(async () => {
      const limits = {
        ...empty,
        ...values.limits,
        storage: Math.round((values.mb ?? 0) * mb),
      };
      const common = {
        name: values.name.trim(),
        key: values.key,
        modules: values.modules ?? [],
        limits,
        revision: v?.revision ?? 0,
      };
      if (tenant) {
        await client.saveTenant(common.key, {
          ...common,
          adminPhone: values.adminPhone,
          driver: values.driver,
          state: values.state,
          expiresAt: values.expiry?.unix() || 0,
          plan: values.plan || '',
        });
      } else
        await client.saveTenantPlan(common.key, {
          ...common,
          enabled: values.enabled,
        });
      done();
    }, t('已保存', 'Saved'));
  const titleRule = {
    required: true,
    whitespace: true,
    message: t('请输入名称', 'Enter a name'),
  };
  const fields: [keyof TenantLimits, string, number][] = [
    ['users', t('账号数', 'Accounts'), 1000000000],
    ['storage', t('存储空间（MB）', 'Storage (MB)'), 100000000],
    ['dailyRequests', t('每日接口调用', 'Requests per day'), 1000000000],
    ['concurrency', t('同时处理的请求', 'Concurrent requests'), 2048],
    ['jobs', t('同时处理的任务', 'Concurrent jobs'), 64],
  ];
  return (
    <Drawer
      open
      title={title}
      size={596}
      onClose={close}
      extra={
        <Button type="primary" loading={busy} onClick={() => form.submit()}>
          {tenant && !v ? t('开通', 'Open') : t('保存', 'Save')}
        </Button>
      }
    >
      <Form
        form={form}
        layout="vertical"
        initialValues={initial}
        onFinish={submit}
        requiredMark={false}
      >
        <div className="yk-fields">
          <Form.Item
            name="name"
            label={
              tenant ? t('租户名称', 'Tenant name') : t('套餐名称', 'Plan name')
            }
            rules={[titleRule]}
          >
            <Input maxLength={100} />
          </Form.Item>
          <Form.Item
            name="key"
            label={
              tenant ? t('租户标识', 'Tenant ID') : t('套餐标识', 'Plan ID')
            }
            rules={[
              {
                required: true,
                pattern: keyRule,
                message: t(
                  '以小写字母开头，可用数字和下划线，共 2 到 40 位',
                  'Use 2–40 lowercase letters, numbers and underscores. Start with a letter.'
                ),
              },
            ]}
          >
            <Input
              maxLength={40}
              disabled={!!v}
              placeholder={tenant ? 'acme' : 'standard'}
            />
          </Form.Item>
          {tenant ? (
            <>
              {!v && (
                <Form.Item
                  name="adminPhone"
                  label={t('管理员手机号', 'Admin phone')}
                  rules={[
                    {
                      required: true,
                      pattern: /^1\d{10}$/,
                      message: t('请输入手机号', 'Enter a mobile number'),
                    },
                  ]}
                >
                  <Input inputMode="tel" maxLength={11} />
                </Form.Item>
              )}
              <Form.Item name="driver" label={t('数据库', 'Database')}>
                <Select
                  disabled={!!v}
                  options={[
                    { label: 'SQLite', value: 'sqlite' },
                    { label: 'MySQL', value: 'mysql' },
                    { label: 'PostgreSQL', value: 'postgres' },
                  ]}
                />
              </Form.Item>
              {!v && driver && driver !== 'sqlite' && (
                <Form.Item noStyle shouldUpdate>
                  {() => (
                    <div className="yk-wide">
                      <Alert
                        type="info"
                        showIcon
                        title={t(
                          '需预先配置独立空库',
                          'Set up a separate empty database'
                        )}
                        description={
                          <code>
                            YISURKIT_TENANT_
                            {String(
                              form.getFieldValue('key') || 'ID'
                            ).toUpperCase()}
                            _SQL_DSN
                          </code>
                        }
                      />
                    </div>
                  )}
                </Form.Item>
              )}
              <Form.Item name="plan" label={t('授权套餐', 'Plan')}>
                <Select
                  options={[
                    { label: t('自定义', 'Custom'), value: '' },
                    ...plans.items
                      .filter((p) => p.enabled || p.key === record?.plan)
                      .map((p) => ({
                        label: p.name,
                        value: p.key,
                        disabled: !p.enabled,
                      })),
                  ]}
                />
              </Form.Item>
              <Form.Item name="expiry" label={t('到期时间', 'Expires')}>
                <DatePicker
                  showTime
                  placeholder={t('长期有效', 'No expiration')}
                />
              </Form.Item>
              {v && (
                <Form.Item name="state" label={t('状态', 'Status')}>
                  <Select
                    options={['active', 'frozen', 'disabled', 'closed'].map(
                      (s) => ({ value: s, label: labels(t)[s] })
                    )}
                  />
                </Form.Item>
              )}
              {state === 'closed' && (
                <Form.Item
                  name="confirm"
                  label={t(
                    '输入租户标识确认注销',
                    'Confirm closure with tenant ID'
                  )}
                  rules={[
                    {
                      required: true,
                      validator: (_, value) =>
                        value === v?.key
                          ? Promise.resolve()
                          : Promise.reject(
                              new Error(t('标识不一致', 'ID mismatch'))
                            ),
                    },
                  ]}
                >
                  <Input />
                </Form.Item>
              )}
            </>
          ) : (
            <Form.Item
              name="enabled"
              valuePropName="checked"
              label={t('可供新授权使用', 'Available to assign')}
            >
              <Switch />
            </Form.Item>
          )}
        </div>
        {custom ? (
          <>
            <Form.Item
              name="modules"
              label={t('可用模块', 'Available modules')}
            >
              <Checkbox.Group
                className="yk-choices"
                options={plans.modules.map((m) => ({
                  value: m.key,
                  label: lang === 'zh-CN' ? m.name : m.key,
                }))}
              />
            </Form.Item>
            <h3 className="yk-section-title">
              {t('资源额度', 'Quotas')}{' '}
              <span className="yk-muted">
                {t('填 0 表示不限', '0 means unlimited')}
              </span>
            </h3>
            <div className="yk-fields">
              {fields.map(([key, label, max]) => (
                <Form.Item
                  key={key}
                  label={label}
                  name={key === 'storage' ? 'mb' : ['limits', key]}
                  rules={[{ required: true }]}
                >
                  <InputNumber
                    min={0}
                    max={max}
                    precision={key === 'storage' ? 3 : 0}
                  />
                </Form.Item>
              ))}
            </div>
          </>
        ) : (
          <div className="yk-actions">
            {plans.items
              .find((v) => v.key === plan)
              ?.modules.map((k) => (
                <Tag key={k}>
                  {lang === 'zh-CN'
                    ? plans.modules.find((m) => m.key === k)?.name
                    : k}
                </Tag>
              ))}
          </div>
        )}
        {v && (
          <Alert
            type="info"
            showIcon
            title={
              tenant
                ? state === 'closed'
                  ? t(
                      '注销后不可重新开通，原数据保留',
                      'Closed tenants cannot reopen. Data will be retained.'
                    )
                  : t(
                      '保存后按新授权生效，成员需重新登录',
                      'Members must sign in again after this change'
                    )
                : t(
                    '已开通租户保持原有授权',
                    'Existing access remains unchanged'
                  )
            }
          />
        )}
      </Form>
    </Drawer>
  );
}
function Snapshots({
  item,
  lang,
  client,
  close,
  done,
}: Pick<FeatureProps, 'lang' | 'client'> & {
  item: Tenant;
  close: () => void;
  done: () => void;
}) {
  const t = tr(lang);
  const q = useLoad(() => client.tenantSnapshots(item.key), item.key, lang);
  const usage = useLoad(() => client.tenantUsage(item.key), item.key, lang);
  const [snapshot, set] = useState<TenantSnapshot>();
  const { busy, run } = useAction(lang);
  const canRestore = ['disabled', 'frozen'].includes(item.state);
  const data = usage.data;
  return (
    <Drawer title={item.name} size={610} open onClose={close}>
      <div className="yk-stack">
        <LoadError request={usage} lang={lang} />
        {data && (
          <dl className="yn-overview">
            {[
              [t('账号', 'Users'), data.users],
              [
                t('存储空间', 'Storage'),
                (data.storage / mb).toFixed(2) + ' MB',
              ],
              [t('今日调用', 'Requests today'), data.requests],
              [t('累计登录', 'Sign-ins'), data.logins],
              [t('运行任务', 'Enabled jobs'), data.tasks],
            ].map(([k, v]) => (
              <div key={k}>
                <dt>{k}</dt>
                <dd>{v}</dd>
              </div>
            ))}
          </dl>
        )}
        <div className="yk-split">
          <h3>{t('备份记录', 'Backups')}</h3>
          <Popconfirm
            title={t(
              '备份时将暂时停止该租户的访问，继续吗？',
              'Pause access briefly and back up this tenant?'
            )}
            onConfirm={() =>
              run(async () => {
                await client.backupTenant(item.key, {
                  revision: item.revision,
                });
                q.reload();
              }, t('已完成备份和校验', 'Backup verified'))
            }
          >
            <Button loading={busy}>{t('立即备份', 'Back up')}</Button>
          </Popconfirm>
        </div>
        <div className="yk-muted">
          {t(
            '包含数据库和本地文件。云存储对象需在存储平台另行备份。恢复前请先冻结租户。',
            'Includes database and local files. Back up cloud objects separately. Freeze the tenant before restoring.'
          )}
        </div>
        <LoadError request={q} lang={lang} />
        <Table
          size="small"
          dataSource={q.data?.items}
          rowKey="id"
          loading={q.loading}
          pagination={{ pageSize: 8, hideOnSinglePage: true }}
          columns={[
            {
              title: t('备份时间', 'Created'),
              render: (_, v) => date(v.createdAt, lang),
            },
            {
              title: t('大小', 'Size'),
              render: (_, v) => (v.bytes / mb).toFixed(2) + ' MB',
            },
            {
              title: t('操作', 'Actions'),
              render: (_, v) => (
                <Button
                  type="link"
                  disabled={!canRestore}
                  onClick={() => set(v)}
                >
                  {t('恢复', 'Restore')}
                </Button>
              ),
            },
          ]}
        />
      </div>
      {snapshot && (
        <Modal
          title={t('恢复至新实例', 'Restore to a new instance')}
          open
          onCancel={() => set(undefined)}
          footer={null}
        >
          <Form
            layout="vertical"
            onFinish={(values) =>
              void run(async () => {
                await client.restoreTenant(item.key, snapshot.id, {
                  confirm: values.confirm,
                  target: values.target,
                  revision: item.revision,
                });
                done();
              }, t('已恢复，请检查后启用租户', 'Restored. Check the data before enabling the tenant.'))
            }
          >
            <Alert
              showIcon
              type="warning"
              title={date(snapshot.createdAt, lang)}
              description={t(
                '校验通过后切换到新实例，保留原实例和当前授权。',
                'The original instance and current access plan are retained.'
              )}
            />
            {item.driver !== 'sqlite' && (
              <Form.Item
                name="target"
                label={t('新空库标识', 'New database ID')}
                extra={
                  'YISURKIT_TENANT_' +
                  item.key.toUpperCase() +
                  '_SQL_DSN_RESTORE_<ID>'
                }
                rules={[{ required: true, pattern: keyRule }]}
              >
                <Input />
              </Form.Item>
            )}
            <Form.Item
              name="confirm"
              label={
                t('输入租户标识确认', 'Confirm tenant ID') + ' · ' + item.key
              }
              rules={[
                {
                  required: true,
                  validator: (_, v) =>
                    v === item.key
                      ? Promise.resolve()
                      : Promise.reject(
                          new Error(t('标识不一致', 'ID mismatch'))
                        ),
                },
              ]}
            >
              <Input autoComplete="off" />
            </Form.Item>
            <Button type="primary" htmlType="submit" loading={busy}>
              {t('校验并恢复', 'Verify and restore')}
            </Button>
          </Form>
        </Modal>
      )}
    </Drawer>
  );
}
export default function TenantsPage({ client, lang }: FeatureProps) {
  const t = tr(lang);
  const [section, tab] = useState('tenant');
  const [page, move] = useState(1);
  const [edit, set] = useState<Editor>();
  const [view, inspect] = useState<Tenant>();
  const data = useLoad(
    () => client.tenants({ offset: (page - 1) * pageSize, limit: pageSize }),
    String(page),
    lang
  );
  const plans = useLoad(() => client.tenantPlans(), 'plans', lang);
  const done = () => {
    set(undefined);
    inspect(undefined);
    data.reload();
    plans.reload();
  };
  const actions = (item: Tenant) => (
    <div className="yk-actions">
      {!['closed', 'provisioning'].includes(item.state) && (
        <Button type="link" onClick={() => set({ kind: 'tenant', item })}>
          {item.state === 'failed' ? t('重试', 'Retry') : t('编辑授权', 'Edit')}
        </Button>
      )}
      {!['closed', 'provisioning', 'failed'].includes(item.state) && (
        <Button type="link" onClick={() => inspect(item)}>
          {t('用量与备份', 'Usage & backups')}
        </Button>
      )}
      {item.state === 'active' && (
        <a href={'/t/' + item.key + '/'} target="_blank" rel="noreferrer">
          {t('进入', 'Open')}
        </a>
      )}
    </div>
  );
  const state = (item: Tenant) => (
    <Tag
      color={
        item.state === 'active'
          ? 'success'
          : item.state === 'failed'
          ? 'error'
          : 'default'
      }
    >
      {labels(t)[item.state]}
    </Tag>
  );
  const editPlan = (item: TenantPlan) => (
    <Button type="link" onClick={() => set({ kind: 'plan', item })}>
      {t('编辑', 'Edit')}
    </Button>
  );
  return (
    <section className="yk-panel">
      <Tabs
        activeKey={section}
        onChange={tab}
        items={[
          { key: 'tenant', label: t('租户', 'Tenants') },
          { key: 'plan', label: t('授权套餐', 'Plans') },
        ]}
        tabBarExtraContent={
          <Button
            type="primary"
            icon={<PlusOutlined />}
            disabled={!plans.data}
            onClick={() =>
              set(section === 'tenant' ? { kind: 'tenant' } : { kind: 'plan' })
            }
          >
            {section === 'tenant'
              ? t('开通租户', 'New tenant')
              : t('新增套餐', 'New plan')}
          </Button>
        }
      />
      <LoadError request={plans} lang={lang} />
      {section === 'tenant' ? (
        <>
          <LoadError request={data} lang={lang} />
          <Rows<Tenant>
            lang={lang}
            rowKey={(v) => v.key}
            rows={data.data?.items}
            loading={data.loading}
            page={page}
            onChange={move}
            total={data.data?.total}
            width={880}
            columns={[
              {
                title: t('租户', 'Tenant'),
                render: (_, v) => (
                  <div>
                    {v.name}
                    <div className="yk-muted">{v.key}</div>
                  </div>
                ),
              },
              { title: t('管理员', 'Admin'), dataIndex: 'admin' },
              {
                title: t('套餐', 'Plan'),
                render: (_, v) =>
                  plans.data?.items.find((p) => p.key === v.plan)?.name ||
                  t('自定义', 'Custom'),
              },
              { title: t('状态', 'Status'), render: (_, v) => state(v) },
              {
                title: t('到期时间', 'Expires'),
                render: (_, v) =>
                  v.expiresAt
                    ? date(v.expiresAt, lang)
                    : t('长期有效', 'No expiration'),
              },
              { title: t('操作', 'Actions'), render: (_, v) => actions(v) },
            ]}
            compact={(v) => (
              <>
                <div className="yk-split">
                  {v.name}
                  {state(v)}
                </div>
                <div className="yk-muted">
                  {v.key} · {v.admin}
                </div>
                {actions(v)}
              </>
            )}
          />
        </>
      ) : (
        <Rows<TenantPlan>
          lang={lang}
          rowKey={(v) => v.key}
          rows={plans.data?.items}
          loading={plans.loading}
          columns={[
            { title: t('套餐', 'Plan'), dataIndex: 'name' },
            { title: t('标识', 'ID'), dataIndex: 'key' },
            {
              title: t('功能模块', 'Modules'),
              render: (_, v) => v.modules.length,
            },
            {
              title: t('状态', 'State'),
              render: (_, v) =>
                v.enabled ? t('可使用', 'Available') : t('已停用', 'Disabled'),
            },
            { title: t('操作', 'Actions'), render: (_, v) => editPlan(v) },
          ]}
          compact={(v) => (
            <>
              {v.name}
              {editPlan(v)}
            </>
          )}
        />
      )}
      {edit && plans.data && (
        <Grant
          edit={edit}
          plans={plans.data}
          client={client}
          lang={lang}
          done={done}
          close={() => set(undefined)}
        />
      )}
      {view && (
        <Snapshots
          item={view}
          lang={lang}
          client={client}
          done={done}
          close={() => inspect(undefined)}
        />
      )}
    </section>
  );
}
