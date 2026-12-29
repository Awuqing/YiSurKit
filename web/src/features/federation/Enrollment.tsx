import { LoginFactor } from './Verification';
import { useEffect, useState } from 'react';
import { Alert, Button, Form, Input, Modal, Segmented, Space } from 'antd';
import {
  APIError,
  type Client,
  type Session,
} from '../../../../sdk/typescript/src';
import { describe, tr, type Lang } from '../../system/feedback';

type Purpose = 'register' | 'recover' | 'login' | 'bind';
type Details = {
  client: Client;
  lang: Lang;
} & (
  | { purpose: 'bind'; saved: () => Promise<void>; initial?: string }
  | {
      purpose: Exclude<Purpose, 'bind'>;
      emailEnabled: boolean;
      onLogin: (v: Session) => void;
    }
);
type Fields = {
  address: string;
  code: string;
  account?: string;
  password: string;
  otp?: string;
};

function Verify(props: Details & { close: () => void }) {
  const { client, lang, purpose, close } = props;
  const t = tr(lang);
  const [form] = Form.useForm<Fields>();
  const plain = purpose === 'register' || purpose === 'recover';
  const [email, byEmail] = useState(!plain);
  const [busy, setBusy] = useState(false);
  const [remaining, seconds] = useState(0);
  const [challenge, setChallenge] = useState<{
    address: string;
    id: string;
    local: boolean;
  }>();
  const [error, fail] = useState('');
  const [otp, requireOTP] = useState(false);
  const heading = {
    register: t('注册账号', 'Create account'),
    recover: t('找回密码', 'Reset password'),
    login: t('邮箱登录', 'Email sign-in'),
    bind: t('验证安全邮箱', 'Verify recovery email'),
  }[purpose];
  useEffect(() => {
    if (!remaining) return;
    const id = window.setTimeout(() => seconds(remaining - 1), 1000);
    return () => clearTimeout(id);
  }, [remaining]);
  const send = async () => {
    const fields = await form.validateFields(['address']).catch(() => null);
    if (!fields || busy) return;
    setBusy(true);
    fail('');
    try {
      const address = fields.address.trim();
      const v =
        purpose === 'bind'
          ? await client.verifyEmailChallenge({ email: address, purpose })
          : email
          ? await client.emailChallenge({ email: address, purpose })
          : await client.challenge({ phone: address });
      setChallenge({ id: v.challengeId, address, local: !!v.localCode });
      form.setFieldValue('code', v.localCode || '');
      seconds(60);
    } catch (e) {
      fail(describe(e, lang));
    } finally {
      setBusy(false);
    }
  };
  const submit = async (values: Fields) => {
    if (busy) return;
    const address = values.address.trim();
    if (!challenge || challenge.address !== address) {
      fail(
        t(
          '请先向当前地址发送验证码。',
          'Request a code for this address first.'
        )
      );
      return;
    }
    setBusy(true);
    fail('');
    try {
      const code = {
        challengeId: challenge.id,
        code: values.code,
        ...(values.otp ? { otp: values.otp.trim() } : {}),
      };
      if (props.purpose === 'bind') {
        await client.verifyEmail({ ...code, email: address });
        await props.saved();
        close();
        return;
      }
      const account = {
        ...code,
        ...(email ? { email: address } : { phone: address }),
        password: values.password,
      };
      const session =
        purpose === 'register'
          ? await client.registerAccount({
              ...account,
              account: values.account?.trim(),
            })
          : purpose === 'recover'
          ? await client.recoverPassword(account)
          : await client.emailLogin({ ...code, email: address });
      props.onLogin(session);
    } catch (e) {
      if (e instanceof APIError && e.problem.code === 'otp_required') {
        requireOTP(true);
        fail(
          t(
            '请输入验证器动态口令或一次性恢复码。',
            'Enter an authenticator code or a recovery code.'
          )
        );
      } else if (
        e instanceof APIError &&
        e.problem.code === 'password_reset_required'
      ) {
        fail(
          t(
            '请通过“找回密码”验证身份并设置新密码。',
            'Use Forgot password to verify your identity and set a new password.'
          )
        );
      } else if (e instanceof APIError && e.status === 401) {
        fail(
          t(
            '请核对验证码和已验证的联系方式。',
            'Check the code and your verified contact details.'
          )
        );
      } else if (
        e instanceof APIError &&
        e.status === 409 &&
        e.problem.code !== 'no_account'
      ) {
        fail(
          t(
            '账号或地址不可用，请检查后重试。',
            'This username or address is unavailable.'
          )
        );
      } else fail(describe(e, lang));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      open
      title={heading}
      footer={null}
      onCancel={close}
      closable={!busy}
      mask={{ closable: !busy }}
    >
      {props.purpose !== 'bind' && plain && props.emailEnabled && (
        <Segmented
          block
          disabled={busy}
          value={email ? 'email' : 'phone'}
          options={[
            { label: t('手机号', 'Phone'), value: 'phone' },
            { label: t('邮箱', 'Email'), value: 'email' },
          ]}
          onChange={(mode) => {
            byEmail(mode === 'email');
            fail('');
            setChallenge(undefined);
            seconds(0);
            requireOTP(false);
            form.resetFields(['address', 'code', 'otp']);
          }}
        />
      )}
      <Form
        form={form}
        name="verify-identity"
        layout="vertical"
        onFinish={submit}
        disabled={busy}
        requiredMark={false}
        initialValues={
          props.purpose === 'bind' ? { address: props.initial } : {}
        }
      >
        {purpose === 'recover' && (
          <p className="yk-muted">
            {t(
              '重置后将退出其他设备，请使用已验证的手机号或安全邮箱。',
              'Use a verified phone or recovery email. Other devices will be signed out.'
            )}
          </p>
        )}
        {purpose === 'bind' && (
          <p className="yk-muted">
            {t(
              '验证后会同步更新资料邮箱并退出其他设备。此邮箱可用于登录和找回密码。',
              'This address will be used for sign-in, recovery and your profile. Other devices will be signed out.'
            )}
          </p>
        )}
        <Form.Item
          name="address"
          label={
            email
              ? t('邮箱地址', 'Email address')
              : t('手机号码', 'Mobile number')
          }
          rules={
            email
              ? [
                  {
                    required: true,
                    type: 'email',
                    max: 254,
                    message: t('请输入有效邮箱', 'Enter a valid email address'),
                  },
                ]
              : [
                  {
                    required: true,
                    pattern: /^1[3-9]\d{9}$/,
                    message: t(
                      '请输入有效手机号',
                      'Enter a valid mobile number'
                    ),
                  },
                ]
          }
        >
          <Input
            maxLength={email ? 254 : 11}
            autoComplete={email ? 'email' : 'tel'}
            inputMode={email ? 'email' : 'tel'}
          />
        </Form.Item>
        <Form.Item
          label={t('验证码', 'Verification code')}
          htmlFor="verify-identity_code"
        >
          <div className="kit-code">
            <Form.Item
              name="code"
              noStyle
              rules={[
                {
                  required: true,
                  pattern: /^\d{6}$/,
                  message: t('请输入六位验证码', 'Enter the six-digit code'),
                },
              ]}
            >
              <Input
                maxLength={6}
                inputMode="numeric"
                autoComplete="one-time-code"
              />
            </Form.Item>
            <Button onClick={send} disabled={busy || !!remaining}>
              {remaining ? remaining + ' s' : t('获取验证码', 'Get code')}
            </Button>
          </div>
        </Form.Item>
        {challenge?.local && (
          <p role="status">{t('测试验证码已填入', 'Local code filled in')}</p>
        )}
        {purpose === 'register' && (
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
            <Input autoComplete="username" maxLength={64} />
          </Form.Item>
        )}
        {plain && (
          <Form.Item
            name="password"
            label={t('新密码', 'New password')}
            rules={[
              {
                required: true,
                min: 12,
                message: t('密码至少 12 位', 'Use at least 12 characters'),
              },
              {
                validator: (_, v: string) =>
                  new TextEncoder().encode(v || '').length <= 72
                    ? Promise.resolve()
                    : Promise.reject(
                        new Error(
                          t('密码不得超过 72 字节', 'Use at most 72 bytes')
                        )
                      ),
              },
            ]}
          >
            <Input.Password autoComplete="new-password" maxLength={72} />
          </Form.Item>
        )}
        {otp && <LoginFactor client={client} lang={lang} />}
        {error && <Alert type="error" showIcon title={error} />}
        <Button type="primary" htmlType="submit" loading={busy} block>
          {
            {
              register: t('注册并登录', 'Create account and sign in'),
              recover: t('重置并登录', 'Reset and sign in'),
              login: t('验证并登录', 'Verify and sign in'),
              bind: t('验证并绑定', 'Verify and link'),
            }[purpose]
          }
        </Button>
      </Form>
    </Modal>
  );
}

export function Enrollment(
  props: Omit<Extract<Details, { emailEnabled: boolean }>, 'purpose'>
) {
  const [mode, open] = useState<Exclude<Purpose, 'bind'>>();
  const t = tr(props.lang);
  return (
    <>
      <Space wrap size="small">
        <Button size="small" type="link" onClick={() => open('register')}>
          {t('注册账号', 'Register')}
        </Button>
        <Button size="small" type="link" onClick={() => open('recover')}>
          {t('找回密码', 'Reset password')}
        </Button>
        {props.emailEnabled && (
          <Button size="small" type="link" onClick={() => open('login')}>
            {t('邮箱登录', 'Email sign-in')}
          </Button>
        )}
      </Space>
      {mode && (
        <Verify {...props} purpose={mode} close={() => open(undefined)} />
      )}
    </>
  );
}

export function VerifiedEmail(
  props: Omit<Extract<Details, { purpose: 'bind' }>, 'purpose'> & {
    enabled: boolean;
    verified?: string;
  }
) {
  const [show, open] = useState(false);
  const t = tr(props.lang);
  return (
    <>
      <div className="yk-toolbar">
        <div style={{ overflowWrap: 'anywhere' }}>
          {props.verified || t('未验证', 'Unverified')}
        </div>
        <Button
          className="yk-end"
          disabled={!props.enabled}
          onClick={() => open(true)}
        >
          {props.verified
            ? t('更换邮箱', 'Change email')
            : t('验证邮箱', 'Verify email')}
        </Button>
      </div>
      {show && <Verify {...props} purpose="bind" close={() => open(false)} />}
    </>
  );
}
