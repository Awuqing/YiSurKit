import { useState } from 'react';
import {
  Alert,
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Segmented,
  Select,
  Space,
  Switch,
  Tag,
} from 'antd';
import { basePath, type FeatureProps } from '../shared';
import { SSOEvents } from './SSOEvents';
import { Passwords } from './Passwords';
import {
  date,
  Identifier,
  LoadError,
  pageSize,
  Rows,
  tr,
  useAction,
  useLoad,
} from '../../system/shared';

import type {
  OAuthApp as App,
  OAuthAppSecret as Secret,
  SessionDevice as Device,
  LoginPolicy as Policy,
} from '../../../../sdk/typescript/src';
function Applications({ client, lang }: FeatureProps) {
  const t = tr(lang);
  const { busy, run } = useAction(lang);
  const [edit, setEdit] = useState<Partial<App>>();
  const [secret, showSecret] = useState<Secret>();
  const [notices, showNotices] = useState<App>();
  const apps = useLoad(() => client.oAuthApps(), 'sso-apps', lang);
  const actions = (a: App) => (
    <div className="yk-actions">
      {a.signedEvents && (
        <Button type="link" onClick={() => showNotices(a)}>
          {t('通知记录', 'Notifications')}
        </Button>
      )}
      <Button type="link" disabled={busy} onClick={() => setEdit(a)}>
        {t('编辑', 'Edit')}
      </Button>
      <Popconfirm
        title={t(
          '轮换后旧密钥、未兑换授权码和已发令牌将失效。',
          'Invalidate the old secret, codes and tokens?',
        )}
        onConfirm={() =>
          void run(async () => {
            showSecret(
              await client.rotateOAuthApp(a.id, {
                revision: a.revision,
              }),
            );
            apps.reload();
          })
        }
      >
        <Button type="link" disabled={busy}>
          {t('轮换密钥', 'Rotate secret')}
        </Button>
      </Popconfirm>
    </div>
  );
  const status = (a: App) => (
    <Tag color={a.enabled ? 'green' : undefined}>
      {a.enabled ? t('已启用', 'Enabled') : t('已停用', 'Disabled')}
    </Tag>
  );
  const root = location.origin + basePath + '/v1/oauth/';
  return (
    <>
      <div className="yk-toolbar">
        <span className="yk-muted">
          {t(
            '仅限能在服务端妥善保存密钥的应用。使用授权码和 PKCE S256。',
            'For confidential server clients using authorization code and PKCE S256.',
          )}
        </span>
        <Button
          type="primary"
          className="yk-end"
          onClick={() =>
            setEdit({ enabled: true, scope: 'profile', revision: 0 })
          }
        >
          {t('注册应用', 'Register application')}
        </Button>
      </div>
      <LoadError request={apps} lang={lang} />
      <Rows<App>
        lang={lang}
        rows={apps.data?.items}
        loading={apps.loading}
        rowKey={(a) => a.id}
        columns={[
          {
            title: t('应用', 'Application'),
            render: (_, a) => (
              <>
                <div>{a.name}</div>
                <Identifier value={a.id} lang={lang} />
              </>
            ),
          },
          {
            title: t('回调地址', 'Redirect URI'),
            dataIndex: 'redirectUri',
            ellipsis: true,
          },
          { title: t('授权范围', 'Scope'), dataIndex: 'scope' },
          { title: t('状态', 'Status'), render: (_, a) => status(a) },
          { title: t('操作', 'Actions'), render: (_, a) => actions(a) },
        ]}
        compact={(a) => (
          <>
            <div className="yk-split">
              {a.name}
              {status(a)}
            </div>
            <Identifier lang={lang} value={a.id} />
            <p style={{ overflowWrap: 'anywhere' }}>{a.redirectUri}</p>
            <div>{a.scope}</div>
            {actions(a)}
          </>
        )}
      />
      <details className="yk-change">
        <summary>{t('接入端点', 'Endpoints')}</summary>
        {['authorize', 'token', 'userinfo', 'revoke'].map((op) => (
          <div key={op} style={{ overflowWrap: 'anywhere' }}>
            {root + op}
          </div>
        ))}
      </details>
      {edit && (
        <Modal
          open
          title={
            edit.id
              ? t('编辑授权应用', 'Edit application')
              : t('注册应用', 'Register application')
          }
          onCancel={() => setEdit(undefined)}
          confirmLoading={busy}
          okText={t('保存', 'Save')}
          okButtonProps={{ htmlType: 'submit', form: 'sso-app' }}
        >
          <Form
            id="sso-app"
            layout="vertical"
            initialValues={edit}
            onFinish={(values: App) =>
              void run(async () => {
                const body = {
                  ...values,
                  name: values.name.trim(),
                  redirectUri: values.redirectUri.trim(),
                  revision: edit.revision ?? 0,
                };
                if (edit.id) await client.saveOAuthApp(edit.id, body);
                else showSecret(await client.createOAuthApp(body));
                setEdit(undefined);
                apps.reload();
              })
            }
          >
            {edit.id && (
              <Alert
                type="warning"
                showIcon
                title={t(
                  '保存后已发出的授权码与令牌会失效。',
                  'Saving invalidates existing codes and tokens.',
                )}
              />
            )}
            <Form.Item
              name="name"
              label={t('应用名称', 'Name')}
              rules={[{ required: true, whitespace: true, max: 80 }]}
            >
              <Input />
            </Form.Item>
            <Form.Item
              name="redirectUri"
              label={t('回调地址', 'Redirect URI')}
              rules={[{ required: true, max: 2048 }]}
            >
              <Input placeholder="https://app.example.com/login/callback" />
            </Form.Item>
            <Form.Item name="scope" label={t('授权范围', 'Scope')}>
              <Select
                options={[
                  {
                    value: 'profile',
                    label: t('名称与应用专属标识', 'Name and app-specific ID'),
                  },
                  {
                    value: 'profile email',
                    label: t(
                      '名称、应用专属标识与邮箱',
                      'Name, app-specific ID and email',
                    ),
                  },
                ]}
              />
            </Form.Item>
            <Form.Item
              name="enabled"
              valuePropName="checked"
              label={t('启用', 'Enabled')}
            >
              <Switch />
            </Form.Item>
          </Form>
        </Modal>
      )}
      {notices && (
        <SSOEvents
          client={client}
          lang={lang}
          app={notices}
          close={() => showNotices(undefined)}
        />
      )}
      {secret && (
        <Modal
          open
          title={t('保存应用凭据', 'Save application credentials')}
          onCancel={() => showSecret(undefined)}
          footer={
            <Button type="primary" onClick={() => showSecret(undefined)}>
              {t('已安全保存', 'Saved securely')}
            </Button>
          }
        >
          <Alert
            type="warning"
            showIcon
            title={t(
              '只显示一次。请将密钥保存在应用服务端。',
              'Shown once. Store this secret on the application server.',
            )}
          />
          <Form layout="vertical">
            <Form.Item label="Client ID">
              <Input value={secret.id} readOnly />
            </Form.Item>
            <Form.Item label="Client secret">
              <Input value={secret.secret} readOnly />
            </Form.Item>
          </Form>
        </Modal>
      )}
    </>
  );
}

function Sessions({ client, lang, reload }: FeatureProps) {
  const t = tr(lang);
  const { busy, run } = useAction(lang);
  const [page, setPage] = useState(1);
  const rows = useLoad(
    () =>
      client.onlineSessions({ limit: pageSize, offset: (page - 1) * pageSize }),
    String(page),
    lang,
  );
  const actions = (d: Device) => (
    <Popconfirm
      title={t(
        '退出此设备并撤销其应用访问凭据？',
        'Sign out this device and revoke app access?',
      )}
      onConfirm={() =>
        void run(async () => {
          await client.forceLogout(d.id);
          if (d.current) await reload();
          else rows.reload();
        })
      }
    >
      <Button type="link" danger disabled={busy}>
        {t('强制下线', 'Sign out')}
      </Button>
    </Popconfirm>
  );
  const name = (d: Device) => (
    <>
      <div>
        {d.name} {d.current && <Tag color="blue">{t('当前', 'Current')}</Tag>}
      </div>
      <Identifier value={d.userId} lang={lang} />
    </>
  );
  return (
    <>
      <div className="yk-toolbar">
        <Button onClick={rows.reload}>{t('刷新', 'Refresh')}</Button>
      </div>
      <LoadError request={rows} lang={lang} />
      <Rows<Device>
        lang={lang}
        rows={rows.data?.items}
        loading={rows.loading}
        rowKey={(d) => d.id}
        page={page}
        total={rows.data?.total}
        onChange={setPage}
        columns={[
          { title: t('用户', 'User'), render: (_, d) => name(d) },
          {
            title: t('设备与来源', 'Device and source'),
            render: (_, d) => (
              <>
                {d.client}
                <div className="yk-muted">{d.ip || '—'}</div>
              </>
            ),
          },
          { title: t('登录方式', 'Method'), dataIndex: 'method' },
          {
            title: t('登录时间', 'Signed in'),
            render: (_, d) => date(d.createdAt, lang),
          },
          {
            title: t('最后活动', 'Last active'),
            render: (_, d) => date(d.lastSeen, lang),
          },
          { title: t('操作', 'Actions'), render: (_, d) => actions(d) },
        ]}
        compact={(d) => (
          <>
            {name(d)}
            <div>
              {d.client} · {d.ip || '—'} · {d.method}
            </div>
            <div>
              {t('最后活动', 'Last active')} {date(d.lastSeen, lang)}
            </div>
            {actions(d)}
          </>
        )}
      />
    </>
  );
}

function Security({ client, lang }: FeatureProps) {
  const t = tr(lang);
  const { busy, run } = useAction(lang);
  const policy = useLoad(() => client.loginPolicy(), 'policy', lang);
  const number = (key: string, label: string, min: number, max: number) => (
    <Form.Item label={label} name={key} rules={[{ required: true }]}>
      <InputNumber min={min} max={max} precision={0} />
    </Form.Item>
  );
  return (
    <>
      <LoadError request={policy} lang={lang} />
      {policy.data && (
        <Form
          layout="vertical"
          key={policy.data.revision}
          initialValues={policy.data}
          onFinish={(values: Policy) =>
            void run(async () => {
              await client.saveLoginPolicy({
                ...values,
                revision: policy.data!.revision,
              });
              policy.reload();
            }, t('登录策略已更新', 'Sign-in policy saved'))
          }
        >
          <div className="yk-dialog-grid">
            {number(
              'sessions',
              t(
                '每人设备上限（1 表示互斥）',
                'Device limit (1 for exclusive sign-in)',
              ),
              1,
              10,
            )}
            {number(
              'idleMinutes',
              t('空闲分钟数（0 不限制）', 'Idle minutes (0 for no limit)'),
              0,
              480,
            )}
            {number(
              'passwordLength',
              t('密码最少字符数', 'Minimum password length'),
              12,
              64,
            )}
            {number(
              'passwordKinds',
              t(
                '密码至少含几类字符（1 至 4）',
                'Minimum character classes (1–4)',
              ),
              1,
              4,
            )}
            {number(
              'passwordDays',
              t(
                '密码有效天数（0 不限制）',
                'Password lifetime in days (0 for no limit)',
              ),
              0,
              365,
            )}
            {number(
              'passwordHistory',
              t('禁止复用最近密码数', 'Passwords blocked from reuse'),
              0,
              5,
            )}
          </div>
          <p className="yk-muted">
            {t(
              '密码字符分为大写字母、其他字母、数字和符号。以下每行一个 IP 或 CIDR，可留空。拒绝列表优先。',
              'Password classes include uppercase letters, other letters, numbers and symbols. One IP or CIDR per line. Leave blank to allow all. Deny rules take precedence.',
            )}
          </p>
          <div className="yk-dialog-grid">
            <Form.Item name="allow" label={t('允许来源', 'Allow list')}>
              <Input.TextArea maxLength={2048} rows={3} />
            </Form.Item>
            <Form.Item name="deny" label={t('拒绝来源', 'Deny list')}>
              <Input.TextArea maxLength={2048} rows={3} />
            </Form.Item>
            <Form.Item
              name="adminAllow"
              label={t('管理员允许来源', 'Administrator allow list')}
            >
              <Input.TextArea maxLength={2048} rows={3} />
            </Form.Item>
            <Form.Item
              name="adminDeny"
              label={t('管理员拒绝来源', 'Administrator deny list')}
            >
              <Input.TextArea maxLength={2048} rows={3} />
            </Form.Item>
          </div>
          <p className="yk-change">
            {t(
              '管理员规则额外限制站点所有者和主角色为 admin 的账号。降低设备上限将立即退出较早登录的设备。',
              'Administrator rules apply in addition to site rules to the owner and accounts with the admin role. Lowering the limit signs out older devices immediately.',
            )}
          </p>
          <Button type="primary" htmlType="submit" loading={busy}>
            {t('保存策略', 'Save policy')}
          </Button>
        </Form>
      )}
    </>
  );
}

export default function Federation(props: FeatureProps) {
  const t = tr(props.lang);
  const [view, setView] = useState('apps');
  return (
    <div className="yk-panel">
      <div className="yk-toolbar">
        <Segmented
          value={view}
          onChange={setView}
          options={[
            { value: 'apps', label: t('授权应用', 'Applications') },
            { value: 'online', label: t('在线设备', 'Devices') },
            { value: 'passwords', label: t('密码账号', 'Passwords') },
            { value: 'policy', label: t('安全策略', 'Policy') },
          ]}
        />
      </div>
      <p className="yk-change">
        {t(
          '修改应用、策略或强制下线、改密前，请先在个人中心复核身份，或在五分钟内通过短信或安全邮箱验证码登录。',
          'Verify your identity in your profile or sign in with an SMS or email code within five minutes before changing settings, signing out other devices or requiring a password reset.',
        )}
      </p>
      {view === 'apps' ? (
        <Applications {...props} />
      ) : view === 'online' ? (
        <Sessions {...props} />
      ) : view === 'passwords' ? (
        <Passwords {...props} />
      ) : (
        <Security {...props} />
      )}
    </div>
  );
}
