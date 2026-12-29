import { useEffect, useState } from 'react';
import {
  Alert,
  App,
  Button,
  Divider,
  Form,
  Input,
  Modal,
  Popconfirm,
  QRCode,
  Space,
  Tag,
} from 'antd';
import {
  type FactorSetup as Setup,
  type Client,
  type Session,
} from '../../../../sdk/typescript/src';
import { basePath } from '../shared';
import {
  date,
  LoadError,
  tr,
  useAction,
  useLoad,
  type Lang,
} from '../../system/feedback';

import { Enrollment, VerifiedEmail } from './Enrollment';
import { ContactSecurity, LoginFactor } from './Verification';
import { DirectoryButton } from './Directory';
type Person = { lang: Lang; session: Session; client: Client };
const consentKey = 'kit:consent:' + basePath;
const oauth = () => new URLSearchParams(location.search).get('oauth');
function providerName(name: string, lang: Lang) {
  const t = tr(lang);
  return (
    (
      {
        github: 'GitHub',
        oidc: t('企业单点登录', 'Enterprise SSO'),
        ldap: t('企业目录', 'Directory'),
        dingtalk: t('钉钉', 'DingTalk'),
        wecom: t('企业微信', 'WeCom'),
        feishu: t('飞书', 'Feishu'),
      } as Record<string, string>
    )[name] ?? name
  );
}

function clearQuery(key: string) {
  const url = new URL(location.href);
  url.searchParams.delete(key);
  history.replaceState(null, '', url);
}

async function begin(client: Client, provider: string, binding = false) {
  const { url } = binding
    ? await client.oAuthBind(provider)
    : await client.oAuthLogin(provider);
  const id = new URLSearchParams(location.search).get('sso');
  if (id && !binding) sessionStorage.setItem(consentKey, id);
  if (new URL(url).protocol !== 'https:') throw new Error('Invalid provider');
  location.assign(url);
}

export function LoginChannels({
  lang,
  client,
  onLogin,
}: {
  lang: Lang;
  client: Client;
  onLogin: (v: Session) => void;
}) {
  const t = tr(lang);
  const methods = useLoad(() => client.oAuthChannels(), 'providers', lang);
  const { run, busy } = useAction(lang);
  return (
    <>
      {methods.data && (
        <Enrollment
          lang={lang}
          client={client}
          onLogin={onLogin}
          emailEnabled={methods.data.emailEnabled}
        />
      )}
      <LoadError request={methods} lang={lang} />
      {oauth() === 'unbound' && (
        <Alert
          type="info"
          showIcon
          title={t(
            '尚未绑定。请先使用短信或邮箱验证码登录，在个人中心绑定账号。',
            'Sign in with an SMS or email code, then link this account in My profile.'
          )}
        />
      )}
      {oauth() === 'reset' && (
        <Alert
          type="warning"
          showIcon
          title={t(
            '请通过“找回密码”验证身份并设置新密码。',
            'Use Forgot password to verify your identity and set a new password.'
          )}
        />
      )}
      {oauth() === 'failed' && (
        <Alert
          type="error"
          showIcon
          title={t(
            '第三方验证失败，请重新发起登录。',
            'Verification failed. Start sign-in again.'
          )}
        />
      )}
      {!!methods.data?.items.length && (
        <>
          <Divider>{t('其他登录方式', 'Other sign-in options')}</Divider>
          <Space wrap>
            {methods.data.items.map(({ provider }) =>
              provider === 'ldap' ? (
                <DirectoryButton
                  key={provider}
                  client={client}
                  lang={lang}
                  disabled={busy}
                  onLogin={onLogin}
                />
              ) : (
                <Button
                  key={provider}
                  disabled={busy}
                  onClick={() => void run(() => begin(client, provider))}
                >
                  {providerName(provider, lang)}
                </Button>
              )
            )}
          </Space>
        </>
      )}
    </>
  );
}

export function ProviderFactor({
  lang,
  client,
  onLogin,
}: {
  lang: Lang;
  client: Client;
  onLogin: (v: Session) => void;
}) {
  const t = tr(lang);
  const { run, busy } = useAction(lang);
  return (
    <section className="kit-login">
      <h1>{t('二次验证', 'Two-step verification')}</h1>
      <Form
        layout="vertical"
        onFinish={(values: { otp: string }) =>
          void run(async () => {
            const v = await client.oAuthConfirm({ otp: values.otp.trim() });
            clearQuery('oauth');
            onLogin(v);
          })
        }
      >
        <LoginFactor client={client} lang={lang} />
        <Button block loading={busy} type="primary" htmlType="submit">
          {t('确认登录', 'Confirm sign-in')}
        </Button>
        <Button block type="link" href={basePath + '/'}>
          {t('返回登录', 'Back to sign-in')}
        </Button>
      </Form>
    </section>
  );
}

function Devices({
  session,
  lang,
  client,
  recent,
}: Person & { recent: boolean }) {
  const t = tr(lang);
  const { run, busy } = useAction(lang);
  const devices = useLoad(() => client.sessionDevices(), session.user.id, lang);
  const browsers = useLoad(() => client.loginBrowsers(), session.user.id, lang);
  const trust = (id: string, trusted: boolean) =>
    void run(async () => {
      await client.trustBrowser(id, { trusted });
      browsers.reload();
      devices.reload();
    });

  const remove = (id?: string) =>
    void run(async () => {
      if (id) await client.revokeDevice(id);
      else await client.logoutAll();
      if (!id) location.replace(basePath + '/');
      else devices.reload();
    });
  return (
    <>
      <Divider>{t('在线设备', 'Signed-in devices')}</Divider>
      <LoadError request={devices} lang={lang} />
      {devices.data?.items.map((d) => (
        <div className="yk-toolbar" key={d.id}>
          <div>
            <div>
              {d.client} · {d.ip || '—'}{' '}
              {d.current && <Tag color="blue">{t('当前', 'Current')}</Tag>}
            </div>
            <div className="yk-muted">
              {t('登录', 'Signed in')} {date(d.createdAt, lang)} ·{' '}
              {t('最近活动', 'Last active')} {date(d.lastSeen, lang)}
            </div>
          </div>
          {!d.current && (
            <Button
              className="yk-end"
              disabled={busy}
              onClick={() => remove(d.id)}
            >
              {t('退出', 'Sign out')}
            </Button>
          )}
        </div>
      ))}
      <Space wrap>
        <Popconfirm
          title={t('所有设备将需要重新登录', 'Sign out on all devices?')}
          onConfirm={() => remove()}
        >
          <Button disabled={busy}>
            {t('退出所有设备', 'Sign out everywhere')}
          </Button>
        </Popconfirm>
        <Popconfirm
          title={t(
            '撤销当前设备的 API 和已授权应用访问？',
            'Revoke this device’s API and app access?'
          )}
          onConfirm={() =>
            void run(async () => {
              await client.revokeTokens();
            }, t('访问凭据已撤销', 'Access revoked'))
          }
        >
          <Button disabled={busy}>
            {t('撤销访问凭据', 'Revoke API access')}
          </Button>
        </Popconfirm>
      </Space>
      <Divider>{t('常用浏览器', 'Known browsers')}</Divider>
      <p className="yk-muted">
        {t(
          '信任 30 天内的地址变更，仍须通过二次验证。撤销会退出该浏览器的其他会话。',
          'Trust address changes for 30 days. MFA still applies. Revoking signs out other sessions on that browser.'
        )}
      </p>
      <LoadError request={browsers} lang={lang} />
      {browsers.data?.items.map((d) => {
        const trusted = d.trustedUntil > Date.now() / 1000;
        return (
          <div className="yk-toolbar" key={d.id}>
            <div>
              <div>
                {d.client} · {d.ip}{' '}
                {d.current && <Tag color="blue">{t('当前', 'Current')}</Tag>}
              </div>
              <div className="yk-muted">
                {t('上次登录', 'Last login')} {date(d.lastLogin, lang)}
              </div>
              {trusted && (
                <div className="yk-muted">
                  {t('信任至', 'Trusted until')} {date(d.trustedUntil, lang)}
                </div>
              )}
              {d.alertAt > 0 && (
                <div>
                  {t('新设备或地址变更提醒', 'Sign-in alert')}{' '}
                  {date(d.alertAt, lang)}
                </div>
              )}
            </div>
            {d.current && !trusted ? (
              <Button
                className="yk-end"
                disabled={busy || !recent}
                onClick={() => trust(d.id, true)}
              >
                {t('信任此浏览器', 'Trust browser')}
              </Button>
            ) : (
              <Popconfirm
                title={t(
                  '撤销信任并退出该浏览器的其他会话？',
                  'Revoke trust and sign out other sessions in this browser?'
                )}
                disabled={!recent || busy}
                onConfirm={() => trust(d.id, false)}
              >
                <Button className="yk-end" disabled={busy || !recent}>
                  {trusted
                    ? t('撤销信任', 'Revoke trust')
                    : t('退出此浏览器', 'Sign out browser')}
                </Button>
              </Popconfirm>
            )}
          </div>
        );
      })}
    </>
  );
}

export function SecurityProfile({
  lang,
  session,
  client,
  reload,
}: Person & { reload: () => Promise<void> }) {
  const t = tr(lang);
  const { run, busy } = useAction(lang);
  const [setup, setSetup] = useState<Setup>();
  const [otp, setCode] = useState('');
  const methods = useLoad(() => client.oAuthLinks(), session.user.id, lang);
  const recent = !!methods.data?.recentCode;
  const [version, refresh] = useState(0);
  const enabled = !!methods.data?.mfa;
  const change = () =>
    void run(
      async () => {
        if (enabled) await client.disableFactor({ otp });
        else await client.enableFactor({ otp });
        refresh((v) => v + 1);
        setSetup(undefined);
        setCode('');
        methods.reload();
      },
      enabled
        ? t('已关闭验证器', 'Authenticator disabled')
        : t('已启用验证器', 'Authenticator enabled')
    );
  return (
    <>
      <Alert
        type="info"
        title={t(
          '绑定账号、修改二次验证和信任设备前，请在五分钟内通过短信、安全邮箱或已绑定的验证器复核身份。',
          'Verify your identity using SMS, email or your linked authenticator within five minutes before linking accounts or changing security settings.'
        )}
      />
      <LoadError request={methods} lang={lang} />
      {methods.data && !recent && (
        <ContactSecurity
          client={client}
          lang={lang}
          channels={methods.data}
          hasPassword={!!session.user.account}
          changed={methods.reload}
        />
      )}
      {methods.data?.emailEnabled && (
        <>
          <Divider>{t('安全邮箱', 'Recovery email')}</Divider>
          <VerifiedEmail
            client={client}
            lang={lang}
            verified={methods.data.verifiedEmail}
            initial={session.user.email}
            enabled={recent}
            saved={async () => {
              methods.reload();
              refresh((v) => v + 1);
              await reload();
            }}
          />
        </>
      )}
      {!!methods.data?.items.length && (
        <Divider>{t('第三方账号', 'Linked accounts')}</Divider>
      )}
      {methods.data?.items.map(({ provider, bound, boundAt }) => (
        <div key={provider} className="yk-toolbar">
          {providerName(provider, lang)}
          {bound && (
            <span className="yk-muted">{date(boundAt ?? 0, lang)}</span>
          )}
          {bound ? (
            <Popconfirm
              title={t(
                '解绑并退出该渠道的登录设备？',
                'Unlink and sign out devices using this provider?'
              )}
              disabled={!recent}
              onConfirm={() =>
                void run(async () => {
                  await client.oAuthUnbind(provider);
                  refresh((v) => v + 1);
                  methods.reload();
                })
              }
            >
              <Button className="yk-end" disabled={!recent || busy}>
                {t('解绑', 'Unlink')}
              </Button>
            </Popconfirm>
          ) : provider === 'ldap' ? (
            <DirectoryButton
              client={client}
              lang={lang}
              disabled={!recent || busy}
              linked={() => {
                refresh((v) => v + 1);
                methods.reload();
              }}
            />
          ) : (
            <Button
              className="yk-end"
              disabled={!recent || busy}
              onClick={() => void run(() => begin(client, provider, true))}
            >
              {t('绑定', 'Link')}
            </Button>
          )}
        </div>
      ))}
      <Divider>{t('二次验证', 'Two-step verification')}</Divider>
      {methods.data && recent && !setup && (
        <ContactSecurity
          client={client}
          lang={lang}
          channels={methods.data}
          hasPassword={!!session.user.account}
          changed={() => {
            methods.reload();
            refresh((v) => v + 1);
          }}
        />
      )}
      {methods.data && !enabled && !setup && (
        <Button
          disabled={!recent || busy}
          onClick={() =>
            void run(async () => setSetup(await client.setupFactor()))
          }
        >
          {t('设置验证器', 'Set up authenticator')}
        </Button>
      )}
      {setup && (
        <Space orientation="vertical">
          <p>
            {t(
              '用验证器扫码，或输入以下密钥。',
              'Scan with your authenticator, or enter this secret.'
            )}
          </p>
          <QRCode size={160} value={setup.uri} />
          <Input
            aria-label={t('验证器密钥', 'Secret')}
            readOnly
            value={setup.secret}
          />
          <p>
            {t(
              '请离线保存一次性恢复码。恢复后将退出其他设备并解除验证器。',
              'Save your one-time recovery code offline. Recovery removes MFA and signs out other devices.'
            )}
          </p>
          <Input
            aria-label={t('一次性恢复码', 'Recovery code')}
            readOnly
            value={setup.recovery}
          />
        </Space>
      )}
      {(setup || methods.data?.factorMethod === 'totp') && (
        <Space wrap>
          <Input
            placeholder={t('验证器六位口令', 'Six-digit code')}
            aria-label={t('验证器六位口令', 'Six-digit code')}
            disabled={!recent}
            inputMode="numeric"
            maxLength={6}
            value={otp}
            onChange={(e) => setCode(e.target.value)}
          />
          <Popconfirm
            title={t(
              '将撤销已有访问凭据并退出其他设备，继续？',
              'Revoke existing tokens and sign out other devices?'
            )}
            onConfirm={change}
          >
            <Button disabled={!recent || busy || !/^\d{6}$/.test(otp)}>
              {enabled
                ? t('关闭验证器', 'Disable MFA')
                : t('确认启用', 'Enable MFA')}
            </Button>
          </Popconfirm>
        </Space>
      )}
      <Devices
        recent={recent}
        key={version}
        session={session}
        lang={lang}
        client={client}
      />
    </>
  );
}

export function FederationPrompt({ session, lang, client }: Person) {
  const t = tr(lang);
  const { message } = App.useApp();
  const [id, setID] = useState(
    () =>
      new URLSearchParams(location.search).get('sso') ||
      sessionStorage.getItem(consentKey)
  );
  const { run, busy } = useAction(lang);
  const prompt = useLoad(
    () => (id ? client.consentPrompt({ request: id }) : Promise.resolve(null)),
    String(id) + session.user.id,
    lang
  );
  useEffect(() => {
    sessionStorage.removeItem(consentKey);
    if (oauth() === 'linked')
      message.success(t('第三方账号绑定成功', 'Account linked'));
    if (oauth() === 'failed')
      message.error(
        t(
          '第三方验证未完成，请重新操作',
          'Could not verify this account. Try again.'
        )
      );
    if (oauth()) clearQuery('oauth');
  }, [message, lang]);
  useEffect(() => {
    let renewing = false;
    const active = () => {
      if (renewing || session.expiresAt - Date.now() / 1000 > 1800) return;
      renewing = true;
      client.renewSession().catch(() => {
        renewing = false;
      });
    };
    addEventListener('pointerdown', active);
    addEventListener('keydown', active);
    return () => {
      removeEventListener('pointerdown', active);
      removeEventListener('keydown', active);
    };
  }, [session.csrfToken, session.expiresAt, client]);
  if (!id) return null;
  const decide = (allow: boolean) =>
    void run(async () => {
      if (prompt.data) {
        const { url } = await client.consentDecision({ request: id, allow });
        const to = new URL(url);
        if (
          to.protocol !== 'https:' &&
          !(
            to.protocol === 'http:' &&
            ['localhost', '127.0.0.1', '[::1]'].includes(to.hostname)
          )
        )
          throw new Error('Invalid callback');
        location.replace(url);
      }
      clearQuery('sso');
      setID(null);
    });
  return (
    <Modal
      open
      title={t('授权外部应用', 'Authorize application')}
      closable={false}
      mask={{ closable: false }}
      footer={
        <Space>
          <Button
            disabled={busy || prompt.loading}
            onClick={() => decide(false)}
          >
            {t('拒绝', 'Deny')}
          </Button>
          <Button
            type="primary"
            disabled={!prompt.data}
            loading={busy}
            onClick={() => decide(true)}
          >
            {t('允许', 'Allow')}
          </Button>
        </Space>
      }
    >
      <LoadError request={prompt} lang={lang} />
      {prompt.data && (
        <>
          <p>
            {prompt.data.name}{' '}
            {t(
              '申请读取你的显示名称和应用专属身份标识。',
              'requests your display name and app-specific identity.'
            )}
          </p>
          {prompt.data.scope.includes('email') && (
            <p>
              {t(
                '另外将共享个人资料中的邮箱。',
                'Your profile email will also be shared.'
              )}
            </p>
          )}
          <p className="yk-change">
            {t('当前用户', 'Current user')} · {session.user.name}
          </p>
          <div className="yk-muted" style={{ overflowWrap: 'anywhere' }}>
            {prompt.data.redirectUri}
          </div>
        </>
      )}
    </Modal>
  );
}
