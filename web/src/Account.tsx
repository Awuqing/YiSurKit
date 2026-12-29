import { lazy, Suspense, useEffect, useState, type ReactNode } from 'react';
import { Alert, Button, Form, Input, Modal, Segmented, Spin } from 'antd';
import { APIError } from '../../sdk/typescript/src';
import type { Client, Session } from '../../sdk/typescript/src';
import { describe, tr, useAction } from './system/feedback';
import type { Lang } from './system';

const federationPages = () => import('./features/federation/Account');
const LoginChannels = lazy(() =>
  federationPages().then((v) => ({ default: v.LoginChannels }))
);
const ProviderFactor = lazy(() =>
  federationPages().then((v) => ({ default: v.ProviderFactor }))
);
const SecurityProfile = lazy(() =>
  federationPages().then((v) => ({ default: v.SecurityProfile }))
);

const LoginFactor = lazy(() =>
  import('./features/federation/Verification').then((v) => ({
    default: v.LoginFactor,
  }))
);

interface Props {
  client: Client;
  lang: Lang;
  federation?: boolean;
  onLogin: (session: Session) => void;
}

export function SignIn({
  client,
  lang,
  onLogin,
  local,
  federation = true,
}: { local: boolean } & Props) {
  const t = tr(lang);
  const [method, choose] = useState('sms');
  const [form] = Form.useForm();
  const [ticket, setTicket] = useState<{
    id: string;
    phone: string;
    filled: boolean;
  }>();
  const [count, left] = useState(0);
  const [error, fail] = useState('');
  const [busy, setBusy] = useState(false);
  const [factor, askFactor] = useState(false);
  useEffect(() => {
    if (!count) return;
    const id = window.setTimeout(() => left(count - 1), 1000);
    return () => clearTimeout(id);
  }, [count]);
  const send = async () => {
    const values = await form.validateFields(['phone']).catch(() => null);
    if (!values || busy) return;
    setBusy(true);
    fail('');
    try {
      const v = await client.challenge({ phone: values.phone });
      setTicket({
        id: v.challengeId,
        phone: values.phone,
        filled: !!v.localCode,
      });
      form.setFieldValue('code', v.localCode || '');
      left(60);
    } catch (e) {
      fail(describe(e, lang));
    } finally {
      setBusy(false);
    }
  };
  const login = async (v: {
    phone: string;
    code: string;
    account: string;
    password: string;
    otp?: string;
  }) => {
    if (method === 'sms' && (!ticket || ticket.phone !== v.phone)) {
      fail(t('请先获取验证码', 'Request a code first'));
      return;
    }
    if (busy) return;
    setBusy(true);
    fail('');
    try {
      const data =
        method === 'sms'
          ? await client.login({
              phone: v.phone,
              code: v.code,
              challengeId: ticket!.id,
              ...(v.otp ? { otp: v.otp.trim() } : {}),
            })
          : await client.accountLogin({
              account: v.account,
              password: v.password,
              ...(v.otp ? { otp: v.otp.trim() } : {}),
            });
      onLogin(data);
    } catch (e) {
      if (
        federation &&
        e instanceof APIError &&
        e.problem.code === 'otp_required'
      ) {
        askFactor(true);
        fail(
          t(
            '请完成二次验证或使用一次性恢复码。',
            'Complete two-step verification or use a recovery code.'
          )
        );
      } else if (
        e instanceof APIError &&
        e.problem.code === 'password_reset_required'
      ) {
        fail(
          t(
            '请点击“找回密码”，用原手机号或安全邮箱验证身份并设置新密码。',
            'Select Forgot password and verify your original phone or email to reset your password.'
          )
        );
      } else if (
        e instanceof APIError &&
        e.problem.code === 'password_expired'
      ) {
        fail(
          t(
            '密码已过期，请通过已验证的手机号或邮箱重置。',
            'Password expired. Reset it using a verified phone or email.'
          )
        );
      } else if (e instanceof APIError && e.status === 401) {
        fail(
          method === 'sms'
            ? t(
                '验证码有误或已过期，请重新获取',
                'The code is incorrect or expired. Request a new one.'
              )
            : t('账号或密码有误，请重试', 'Check your username and password.')
        );
      } else fail(describe(e, lang));
    } finally {
      setBusy(false);
    }
  };
  if (
    federation &&
    new URLSearchParams(location.search).get('oauth') === 'factor'
  )
    return (
      <Suspense fallback={<Spin />}>
        <ProviderFactor client={client} lang={lang} onLogin={onLogin} />
      </Suspense>
    );
  return (
    <section className="kit-login">
      <h1>{t('登录管理后台', 'Sign in')}</h1>
      <Segmented
        block
        value={method}
        disabled={busy}
        options={[
          { label: t('短信登录', 'SMS'), value: 'sms' },
          { label: t('账号登录', 'Password'), value: 'account' },
        ]}
        onChange={(v) => {
          choose(v);
          askFactor(false);
          form.setFieldValue('otp', '');
          fail('');
        }}
      />
      <Form layout="vertical" form={form} onFinish={login} requiredMark={false}>
        {method === 'sms' ? (
          <>
            <Form.Item
              name="phone"
              label={t('手机号', 'Phone number')}
              rules={[
                {
                  required: true,
                  pattern: /^1[3-9]\d{9}$/,
                  message: t('请输入有效手机号', 'Enter a valid mobile number'),
                },
              ]}
            >
              <Input
                disabled={busy}
                placeholder={t('请输入手机号', 'Phone number')}
                autoComplete="tel"
                inputMode="tel"
                maxLength={11}
              />
            </Form.Item>
            <Form.Item label={t('验证码', 'Verification code')} htmlFor="code">
              <div className="kit-code">
                <Form.Item
                  name="code"
                  noStyle
                  rules={[
                    {
                      required: true,
                      pattern: /^\d{6}$/,
                      message: t(
                        '请输入六位验证码',
                        'Enter the six-digit code'
                      ),
                    },
                  ]}
                >
                  <Input
                    id="code"
                    disabled={busy}
                    maxLength={6}
                    autoComplete="one-time-code"
                    inputMode="numeric"
                    placeholder={t('六位验证码', '6 digits')}
                  />
                </Form.Item>
                <Button onClick={send} disabled={busy || !!count}>
                  {count ? count + ' s' : t('获取验证码', 'Get code')}
                </Button>
              </div>
            </Form.Item>
            {local && (
              <p role="status">
                {ticket?.filled
                  ? t('测试验证码已填入', 'Local code filled in')
                  : t(
                      '测试模式下自动填写验证码',
                      'Local mode fills the SMS code automatically'
                    )}
              </p>
            )}
          </>
        ) : (
          <>
            <Form.Item
              name="account"
              label={t('账号', 'Account')}
              rules={[{ required: true }]}
            >
              <Input
                autoComplete="username"
                placeholder={
                  federation
                    ? t(
                        '账号、手机号或已验证邮箱',
                        'Username, phone or verified email'
                      )
                    : undefined
                }
              />
            </Form.Item>
            <Form.Item
              name="password"
              label={t('密码', 'Password')}
              rules={[{ required: true }]}
            >
              <Input.Password autoComplete="current-password" />
            </Form.Item>
          </>
        )}
        {federation && factor && (
          <Suspense fallback={<Spin />}>
            <LoginFactor lang={lang} client={client} />
          </Suspense>
        )}
        {error && <Alert type="error" showIcon title={error} />}
        <Button type="primary" htmlType="submit" block loading={busy}>
          {t('登录', 'Sign in')}
        </Button>
      </Form>
      {federation && (
        <Suspense fallback={null}>
          <LoginChannels lang={lang} client={client} onLogin={onLogin} />
        </Suspense>
      )}
    </section>
  );
}

export function Profile({
  client,
  session,
  lang,
  close,
  reload,
  profileExtra,
  federation = true,
}: {
  client: Client;
  session: Session;
  lang: Lang;
  federation?: boolean;
  profileExtra?: ReactNode;
  close(): void;
  reload(): Promise<void>;
}) {
  const t = tr(lang);
  const [section, choose] = useState('info');
  const { run, busy } = useAction(lang);
  const account = section === 'account';
  const [reviewed, check] = useState(false);
  useEffect(() => {
    let current = true;
    if (account && federation)
      client.oAuthLinks().then(
        (v) => {
          if (current) check(!!v.recentCode);
        },
        () => {
          if (current) check(false);
        }
      );
    return () => {
      current = false;
    };
  }, [account, client, federation]);
  const locked =
    account && (federation ? !reviewed : session.authMethod !== 'sms');
  return (
    <Modal
      open
      title={t('个人中心', 'My profile')}
      onCancel={close}
      footer={federation && section === 'security' ? null : undefined}
      confirmLoading={busy}
      okText={t('保存', 'Save')}
      okButtonProps={{
        disabled: locked,
        htmlType: 'submit',
        form: 'kit-profile',
      }}
    >
      <Segmented
        block
        options={[
          { label: t('个人资料', 'Profile'), value: 'info' },
          { label: t('账号与密码', 'Account and password'), value: 'account' },
          ...(federation
            ? [{ label: t('登录安全', 'Security'), value: 'security' }]
            : []),
        ]}
        value={section}
        onChange={choose}
      />
      {section === 'info' && profileExtra}
      {federation && section === 'security' ? (
        <Suspense fallback={<Spin />}>
          <SecurityProfile
            session={session}
            lang={lang}
            client={client}
            reload={reload}
          />
        </Suspense>
      ) : (
        <Form
          id="kit-profile"
          key={section}
          initialValues={session.user}
          layout="vertical"
          disabled={busy || locked}
          onFinish={(v) =>
            run(async () => {
              if (account)
                await client.setAccount({
                  account: v.account,
                  password: v.password,
                });
              else
                await client.profile({
                  name: v.name.trim(),
                  email: v.email?.trim() || '',
                  revision: session.user.revision,
                });
              await reload();
              close();
            }, t('已保存', 'Saved'))
          }
        >
          {account ? (
            <>
              <p className="yk-change">
                {t(
                  federation
                    ? '请在短信或安全邮箱验证码登录后 5 分钟内设置密码，也可以先在“登录安全”复核身份。'
                    : '请在短信登录后 5 分钟内设置密码。',
                  federation
                    ? 'Use a recent SMS or email code, or verify this session under Security first.'
                    : 'Sign in with SMS within five minutes before setting a password.'
                )}
              </p>
              <Form.Item
                name="account"
                label={t('登录账号', 'Username')}
                rules={[
                  {
                    required: true,
                    pattern: /^[a-zA-Z][a-zA-Z0-9_.-]{2,63}$/,
                    message: t(
                      '以字母开头，长度 3 至 64 位',
                      'Use 3–64 characters starting with a letter'
                    ),
                  },
                ]}
              >
                <Input autoComplete="username" />
              </Form.Item>
              <Form.Item
                name="password"
                label={t('新密码', 'New password')}
                rules={[
                  {
                    required: true,
                    min: 12,
                    max: 72,
                    message: t(
                      '请输入 12 至 72 位密码',
                      'Use a password of 12–72 characters'
                    ),
                  },
                ]}
              >
                <Input.Password autoComplete="new-password" />
              </Form.Item>
            </>
          ) : (
            <>
              <Form.Item
                name="name"
                label={t('显示名称', 'Display name')}
                rules={[{ required: true, max: 80, whitespace: true }]}
              >
                <Input />
              </Form.Item>
              <Form.Item
                name="email"
                label={t('邮箱', 'Email')}
                rules={[{ type: 'email' }]}
              >
                <Input autoComplete="email" />
              </Form.Item>
            </>
          )}
        </Form>
      )}
    </Modal>
  );
}
