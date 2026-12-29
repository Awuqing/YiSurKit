import { useState } from 'react';
import {
  Alert,
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Space,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import { ReloadOutlined } from '@ant-design/icons';
import type {
  AccessCredential,
  CredentialSecret,
  ServiceAccount,
} from '../../../../sdk/typescript/src';
import {
  date,
  LoadError,
  pageSize,
  Rows,
  tr,
  useAction,
  useLoad,
} from '../../system/shared';
import type { FeatureProps } from '../shared';
import { localTime, timestamp } from '../localTime';
export default function Access(props: FeatureProps) {
  const t = tr(props.lang),
    [tab, change] = useState('tokens');
  return (
    <section className="yk-panel">
      {props.session.owner && (
        <Tabs
          activeKey={tab}
          onChange={change}
          items={[
            { key: 'tokens', label: t('访问凭据', 'Credentials') },
            { key: 'service', label: t('服务账号', 'Service accounts') },
          ]}
        />
      )}
      {tab === 'tokens' ? <Tokens {...props} /> : <Services {...props} />}
    </section>
  );
}
function Tokens(props: FeatureProps) {
  const { client, lang, session } = props;
  const t = tr(lang);
  const [page, move] = useState(1);
  const query = useLoad(
    () =>
      client.credentials({ limit: pageSize, offset: (page - 1) * pageSize }),
    String(page),
    lang
  );
  const [creating, create] = useState(false),
    [rotation, rotate] = useState<AccessCredential>(),
    [secret, show] = useState<CredentialSecret>(),
    [info, view] = useState<AccessCredential>();
  const { busy, run } = useAction(lang);
  function complete(v: CredentialSecret) {
    move(1);
    create(false);
    rotate(undefined);
    query.reload();
    show(v);
  }
  const state = (row: AccessCredential) =>
    row.revoked ? (
      <Tag>{t('已撤销', 'Revoked')}</Tag>
    ) : row.expiresAt * 1000 <= Date.now() ? (
      <Tag color="orange">{t('已过期', 'Expired')}</Tag>
    ) : (
      <Tag color="green">{t('可用', 'Active')}</Tag>
    );
  const actions = (row: AccessCredential) => (
    <Space size={0} wrap>
      <Button type="link" onClick={() => view(row)}>
        {t('详情', 'Details')}
      </Button>
      {!row.revoked && (
        <>
          {row.canRotate && (
            <Button type="link" onClick={() => rotate(row)}>
              {t('轮换', 'Rotate')}
            </Button>
          )}
          <Popconfirm
            title={t(
              '撤销后该凭据立即失效，继续吗？',
              'Revoke this credential immediately?'
            )}
            onConfirm={() =>
              run(async () => {
                await client.revokeCredential(row.id, {
                  revision: row.revision,
                });
                query.reload();
              }, t('已撤销', 'Revoked'))
            }
          >
            <Button type="link" danger>
              {t('撤销', 'Revoke')}
            </Button>
          </Popconfirm>
        </>
      )}
    </Space>
  );
  return (
    <>
      <div className="yk-toolbar">
        <Button type="primary" onClick={() => create(true)}>
          {t('签发凭据', 'Issue credential')}
        </Button>
        <Button
          icon={<ReloadOutlined />}
          onClick={query.reload}
          aria-label={t('刷新', 'Refresh')}
        />
      </div>
      <LoadError request={query} lang={lang} />
      <Rows<AccessCredential>
        lang={lang}
        loading={query.loading || busy}
        rows={query.data?.items}
        rowKey={(v) => v.id}
        total={query.data?.total}
        onChange={move}
        page={page}
        columns={[
          {
            title: t('名称', 'Name'),
            render: (_, v) => (
              <>
                {v.name}
                <div className="yk-muted">{v.userName}</div>
              </>
            ),
          },
          { title: t('状态', 'Status'), render: (_, v) => state(v) },
          {
            title: t('今日调用 / 上限', 'Today / limit'),
            render: (_, v) => v.today + ' / ' + v.perDay,
          },
          {
            title: t('到期时间', 'Expires'),
            render: (_, v) => date(v.expiresAt, lang),
          },
          {
            title: t('最近使用', 'Last used'),
            render: (_, v) => date(v.lastUsed, lang),
          },
          {
            title: t('操作', 'Actions'),
            width: 210,
            render: (_, v) => actions(v),
          },
        ]}
        compact={(v) => (
          <>
            <div className="yk-split">
              {v.name}
              {state(v)}
            </div>
            <div>
              {v.userName} · {v.today} / {v.perDay}
            </div>
            <div className="yk-muted">
              {t('到期 ', 'Expires ')}
              {date(v.expiresAt, lang)}
            </div>
            {actions(v)}
          </>
        )}
      />
      {info && (
        <Modal
          open
          title={info.name}
          onCancel={() => view(undefined)}
          footer={null}
        >
          <div className="yk-stack">
            <div>
              {info.userName} · {state(info)}
            </div>
            <div>
              {t('接口范围', 'Allowed endpoints')}
              <div>
                {info.scopes.map((k) => (
                  <Tag key={k}>{k}</Tag>
                ))}
              </div>
            </div>
            <div>
              {t('来源地址', 'Source IPs')}
              <div>{info.allowedIp || t('跟随系统策略', 'System policy')}</div>
            </div>
            <div>
              {t('每分钟 ', 'Per minute ')}
              {info.perMinute} · {t('每日 ', 'Per day ')}
              {info.perDay} · {t('累计 ', 'Total ')}
              {info.calls}
            </div>
            <div>
              {t('签发于 ', 'Issued ')}
              {date(info.createdAt, lang)}
            </div>
          </div>
        </Modal>
      )}
      {creating && (
        <NewToken {...props} done={complete} close={() => create(false)} />
      )}
      {rotation && (
        <Modal
          open
          title={t('轮换凭据', 'Rotate credential')}
          onCancel={() => rotate(undefined)}
          footer={null}
        >
          <p>{rotation.name}</p>
          <Alert
            type="warning"
            title={t(
              '旧凭据将立即失效，已用额度不变。',
              'The old credential will stop working. Usage is retained.'
            )}
          />
          <Form
            layout="vertical"
            initialValues={{
              end: localTime(Math.floor(Date.now() / 1000) + 86400 * 90),
            }}
            onFinish={(v) =>
              void run(async () =>
                complete(
                  await client.rotateCredential(rotation.id, {
                    revision: rotation.revision,
                    expiresAt: timestamp(v.end),
                  })
                )
              )
            }
          >
            <Form.Item
              label={t('到期时间', 'Expires')}
              name="end"
              rules={[{ required: true }]}
            >
              <Input type="datetime-local" />
            </Form.Item>
            <Button htmlType="submit" type="primary" loading={busy}>
              {t('确认轮换', 'Confirm rotation')}
            </Button>
          </Form>
        </Modal>
      )}
      {secret && (
        <Modal
          open
          title={t('保存访问凭据', 'Save your credential')}
          mask={{ closable: false }}
          onCancel={() => show(undefined)}
          footer={
            <Button type="primary" onClick={() => show(undefined)}>
              {t('已保存', 'Saved')}
            </Button>
          }
        >
          <p>
            {t(
              '仅显示一次，请保存在服务端的密钥管理工具中。',
              'Shown once. Store in a server-side secret manager.'
            )}
          </p>
          <Typography.Paragraph copyable style={{ overflowWrap: 'anywhere' }}>
            {secret.secret}
          </Typography.Paragraph>
        </Modal>
      )}
    </>
  );
}
function NewToken({
  client,
  lang,
  session,
  close,
  done,
}: FeatureProps & { close: () => void; done: (v: CredentialSecret) => void }) {
  const t = tr(lang),
    [form] = Form.useForm();
  const [user, select] = useState(session.user.id);
  const services = useLoad(
    async () =>
      session.owner
        ? (await client.serviceAccounts()).items.filter((v) => !v.disabled)
        : [],
    session.user.id,
    lang
  );
  const scope = useLoad(
    () => client.credentialScopes({ userId: user }),
    user,
    lang
  );
  const { busy, run } = useAction(lang);
  return (
    <Modal
      open
      title={t('签发凭据', 'Issue credential')}
      onCancel={close}
      footer={null}
    >
      <LoadError request={services} lang={lang} />
      <LoadError request={scope} lang={lang} />
      <Form
        form={form}
        layout="vertical"
        initialValues={{
          userId: user,
          perMinute: 60,
          perDay: 3000,
          end: localTime(Math.floor(Date.now() / 1000) + 86400 * 90),
        }}
        onFinish={(v) =>
          void run(async () =>
            done(
              await client.createCredential({
                userId: user,
                name: v.name,
                scopes: v.scopes,
                perMinute: v.perMinute,
                perDay: v.perDay,
                expiresAt: timestamp(v.end),
                allowedIp: v.allowedIp || '',
              })
            )
          )
        }
      >
        <div className="yk-fields">
          <Form.Item
            label={t('名称', 'Name')}
            name="name"
            rules={[{ required: true, whitespace: true }]}
          >
            <Input maxLength={80} />
          </Form.Item>
          <Form.Item label={t('使用账号', 'Account')} name="userId">
            <Select
              onChange={(value) => {
                select(value);
                form.resetFields(['scopes']);
              }}
              options={[
                { value: session.user.id, label: t('本人', 'My account') },
                ...(services.data?.map((s) => ({
                  label: s.name,
                  value: s.id,
                })) || []),
              ]}
            />
          </Form.Item>
        </div>
        <Form.Item
          label={t('允许的接口', 'Allowed endpoints')}
          name="scopes"
          rules={[{ required: true }]}
        >
          <Select
            loading={scope.loading}
            mode="multiple"
            showSearch={{ optionFilterProp: 'label' }}
            options={scope.data?.items.map((v) => ({
              label: v.summary + ' · ' + v.name,
              value: v.name,
            }))}
          />
        </Form.Item>
        <div className="yk-fields">
          <Form.Item
            label={t('每分钟上限', 'Per minute')}
            name="perMinute"
            rules={[{ required: true }]}
          >
            <InputNumber min={1} max={10000} precision={0} />
          </Form.Item>
          <Form.Item
            label={t('每日上限，按 UTC 结算', 'Daily limit, UTC')}
            name="perDay"
            rules={[{ required: true }]}
          >
            <InputNumber min={1} max={10000000} precision={0} />
          </Form.Item>
        </div>
        <Form.Item
          label={t('来源地址，可选', 'Allowed IPs, optional')}
          name="allowedIp"
        >
          <Input
            placeholder={t(
              '多个 IP 或网段用逗号隔开',
              'Comma-separated IPs or networks'
            )}
            maxLength={1024}
          />
        </Form.Item>
        <Form.Item
          label={t('到期时间，最长一年', 'Expires, up to one year')}
          name="end"
          rules={[{ required: true }]}
        >
          <Input type="datetime-local" />
        </Form.Item>
        <Button htmlType="submit" type="primary" loading={busy}>
          {t('确认签发', 'Issue')}
        </Button>
      </Form>
    </Modal>
  );
}
function Services({ client, lang }: FeatureProps) {
  const t = tr(lang);
  const q = useLoad(
    async () => {
      const [services, units, roles] = await Promise.all([
        client.serviceAccounts(),
        client.units(),
        client.roles({ limit: 200 }),
      ]);
      return {
        items: services.items,
        units: units.items.filter((v) => v.enabled),
        roles: roles.items.filter((v) => v.key !== 'admin'),
      };
    },
    'services',
    lang
  );
  const [creating, create] = useState(false);
  const { busy, run } = useAction(lang);
  const toggle = (row: ServiceAccount) => (
    <Popconfirm
      title={
        row.disabled
          ? t('启用该账号？', 'Enable this account?')
          : t(
              '停用后该账号的所有凭据都会暂停，继续吗？',
              'Suspend all credentials for this account?'
            )
      }
      onConfirm={() =>
        run(async () => {
          await client.changeAccess(row.id, {
            disabled: !row.disabled,
            role: row.role,
            unit: row.unit,
            revision: row.revision,
          });
          q.reload();
        })
      }
    >
      <Button type="link" danger={!row.disabled}>
        {row.disabled ? t('启用', 'Enable') : t('停用', 'Disable')}
      </Button>
    </Popconfirm>
  );
  const role = (row: ServiceAccount) =>
    q.data?.roles.find((r) => r.key === row.role)?.name || row.role;
  return (
    <>
      <div className="yk-toolbar">
        <Button type="primary" onClick={() => create(true)}>
          {t('创建服务账号', 'New service account')}
        </Button>
      </div>
      <LoadError request={q} lang={lang} />
      <Rows<ServiceAccount>
        lang={lang}
        rows={q.data?.items}
        rowKey={(v) => v.id}
        loading={q.loading || busy}
        columns={[
          { title: t('名称', 'Name'), dataIndex: 'name' },
          { title: t('角色', 'Role'), render: (_, v) => role(v) },
          {
            title: t('状态', 'Status'),
            render: (_, v) =>
              v.disabled ? t('停用', 'Disabled') : t('启用', 'Active'),
          },
          { title: t('操作', 'Actions'), render: (_, v) => toggle(v) },
        ]}
        compact={(v) => (
          <>
            <div>
              {v.name} · {role(v)}
            </div>
            {toggle(v)}
          </>
        )}
      />
      {creating && (
        <Modal
          open
          title={t('创建服务账号', 'New service account')}
          onCancel={() => create(false)}
          footer={null}
        >
          <Form
            layout="vertical"
            initialValues={{ role: 'user' }}
            onFinish={(v) =>
              void run(async () => {
                await client.createService(v);
                q.reload();
                create(false);
              }, t('服务账号已创建', 'Service account created'))
            }
          >
            <Form.Item
              label={t('名称', 'Name')}
              name="name"
              rules={[{ required: true, whitespace: true }]}
            >
              <Input maxLength={80} />
            </Form.Item>
            <Form.Item
              label={t('角色', 'Role')}
              name="role"
              rules={[{ required: true }]}
            >
              <Select
                options={q.data?.roles.map((r) => ({
                  label: r.name,
                  value: r.key,
                }))}
              />
            </Form.Item>
            <Form.Item label={t('部门', 'Department')} name="unit">
              <Select
                allowClear
                options={q.data?.units.map((u) => ({
                  label: u.name,
                  value: u.key,
                }))}
              />
            </Form.Item>
            <Button type="primary" htmlType="submit" loading={busy}>
              {t('创建', 'Create')}
            </Button>
          </Form>
        </Modal>
      )}
    </>
  );
}
