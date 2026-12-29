import { useEffect, useState } from 'react';
import { Alert, Button, Form, Input, Popconfirm, Segmented, Space } from 'antd';
import type {
  Client,
  OAuthChannels,
  VerificationChallenge,
} from '../../../../sdk/typescript/src';
import {
  tr,
  useLoad,
  useAction,
  LoadError,
  type Lang,
} from '../../system/feedback';

type Props = { client: Client; lang: Lang };

export function LoginFactor({ client, lang }: Props) {
  const t = tr(lang);
  const method = useLoad(() => client.factorMethod(), 'login-factor', lang);
  const { run, busy } = useAction(lang);
  const [delivered, sent] = useState(false);
  const contact = method.data?.method;
  const byCode = contact === 'email' || contact === 'sms';
  const only = method.data?.recoveryOnly;
  const [local, fill] = useState('');
  const send = () =>
    void run(async () => {
      const v = await client.sendLoginFactor();
      fill(v.localCode || '');
      sent(true);
    });
  return (
    <>
      <LoadError lang={lang} request={method} />
      {only ? (
        <Alert
          type="warning"
          title={t(
            '当前登录和二次验证使用同一渠道。请改用账号密码登录，或输入一次性恢复码。',
            'Use password sign-in or a recovery code. A channel cannot verify both steps.',
          )}
        />
      ) : (
        byCode && (
          <div className="yk-toolbar">
            <Button loading={busy} onClick={send}>
              {contact === 'email'
                ? t('发送邮箱二次验证码', 'Send second code by email')
                : t('发送短信二次验证码', 'Send second code by SMS')}
            </Button>
            {delivered && (
              <span className="yk-muted" role="status">
                {t(
                  '验证码已发送，三分钟内有效',
                  'Code sent. Valid for three minutes.',
                )}
              </span>
            )}
          </div>
        )
      )}
      <Form.Item
        name="otp"
        label={
          only
            ? t('一次性恢复码', 'Recovery code')
            : byCode
            ? t('二次验证码或恢复码', 'Verification or recovery code')
            : t('动态口令或恢复码', 'Authenticator or recovery code')
        }
        rules={[{ required: true }]}
      >
        <CodeInput local={local} />
      </Form.Item>
    </>
  );
}

function CodeInput({
  local,
  onChange,
  value,
  id,
}: {
  local: string;
  onChange?: (value: string) => void;
  value?: string;
  id?: string;
}) {
  useEffect(() => {
    if (local) onChange?.(local);
  }, [local]);
  return (
    <Input
      id={id}
      value={value || ''}
      onChange={(e) => onChange?.(e.target.value)}
      autoComplete="one-time-code"
      maxLength={43}
      autoFocus
    />
  );
}

type Action = 'setup' | 'verify' | 'disable';

export function ContactSecurity({
  client,
  lang,
  channels,
  changed,
  hasPassword,
}: Props & {
  channels: OAuthChannels;
  changed: () => void;
  hasPassword: boolean;
}) {
  const t = tr(lang);
  const { run, busy } = useAction(lang);
  const [phone, edit] = useState('');
  const [challenge, set] = useState<VerificationChallenge>();
  const [otp, code] = useState('');
  const active = channels.factorMethod;
  const viaContact = active === 'sms' || active === 'email';
  const methods = [
    ...(active === 'totp' && !channels.recentCode
      ? [{ value: 'totp', label: t('验证器', 'Authenticator') }]
      : []),
    ...(channels.emailEnabled && channels.verifiedEmail
      ? [{ value: 'email', label: t('安全邮箱', 'Verified email') }]
      : []),
    ...(channels.smsAvailable
      ? [{ value: 'sms', label: t('手机短信', 'SMS') }]
      : []),
  ];
  const [selected, choose] = useState('');
  const action: Action = !channels.recentCode
    ? 'verify'
    : viaContact
    ? 'disable'
    : 'setup';
  const method =
    action === 'disable'
      ? active
      : methods.find((m) => m.value === selected)?.value || methods[0]?.value;
  const submit = () =>
    void run(async () => {
      const response = await client.sendVerification({
        purpose: action,
        method: method!,
        ...(method === 'sms' && action !== 'disable'
          ? { phone: phone.trim() }
          : {}),
      });
      set(response);
      code(response.localCode || '');
    });
  const finish = () =>
    void run(
      async () => {
        if (action === 'verify') await client.verifySession({ otp, method });
        else if (action === 'setup') await client.enableFactor({ otp });
        else await client.disableFactor({ otp });
        set(undefined);
        code('');
        edit('');
        choose('');
        changed();
      },
      action === 'verify'
        ? t('已复核身份，五分钟内有效', 'Identity verified for five minutes')
        : action === 'disable'
        ? t('已关闭二次验证', 'MFA disabled')
        : t('已启用二次验证', 'MFA enabled'),
    );
  if (!method || (action === 'setup' && channels.mfa)) return null;
  if (action === 'setup' && !hasPassword)
    return (
      <p className="yk-muted">
        {t(
          '使用短信或邮箱二次验证前，请先设置账号密码。',
          'Set an account password before enabling two-step verification by email or SMS.',
        )}
      </p>
    );
  const confirm = (
    <Button
      type="primary"
      disabled={!/^[0-9]{6}$/.test(otp)}
      loading={busy}
      onClick={action === 'verify' ? finish : undefined}
    >
      {action === 'setup'
        ? t('启用二次验证', 'Enable two-step verification')
        : action === 'disable'
        ? t('停用二次验证', 'Disable two-step verification')
        : t('确认复核', 'Verify identity')}
    </Button>
  );
  return (
    <Space orientation="vertical" style={{ width: '100%' }}>
      {action === 'verify' ? (
        <div>{t('复核当前身份', 'Verify this session')}</div>
      ) : action === 'setup' ? (
        <div>{t('短信或邮箱二次验证', 'SMS or email verification')}</div>
      ) : (
        <div>
          {method === 'email'
            ? t('已开启邮箱二次验证', 'Email verification enabled')
            : t('已开启短信二次验证', 'SMS verification enabled')}
        </div>
      )}
      {action === 'setup' && (
        <span className="yk-muted">
          {t(
            '启用后请使用账号密码登录，再输入独立验证码。请优先使用验证器，并妥善保管一次性恢复码。',
            'Sign in with a password before using a separate code. Prefer an authenticator and save your recovery code.',
          )}
        </span>
      )}
      {action !== 'disable' && methods.length > 1 && (
        <Segmented
          disabled={busy}
          value={method}
          options={methods}
          onChange={(v) => {
            choose(v);
            set(undefined);
            code('');
          }}
        />
      )}
      {method === 'sms' && action !== 'disable' && (
        <Input
          maxLength={11}
          aria-label={t('已验证手机号', 'Verified phone')}
          placeholder={t('已验证手机号', 'Verified phone')}
          value={phone}
          onChange={(e) => {
            edit(e.target.value);
            set(undefined);
          }}
        />
      )}
      {method === 'totp' ? (
        <>
          <Input
            aria-label={t('复核动态口令', 'Verification TOTP')}
            placeholder={t(
              '验证器六位动态口令',
              'Six-digit authenticator code',
            )}
            inputMode="numeric"
            autoComplete="one-time-code"
            maxLength={6}
            value={otp}
            onChange={(e) => code(e.target.value)}
          />
          {confirm}
        </>
      ) : (
        <Button
          disabled={
            method === 'sms' && action !== 'disable' && !/^\d{11}$/.test(phone)
          }
          loading={busy}
          onClick={submit}
        >
          {action === 'setup'
            ? t('获取绑定验证码', 'Send setup code')
            : action === 'disable'
            ? t('获取停用验证码', 'Send deactivation code')
            : t('获取复核验证码', 'Send verification code')}
        </Button>
      )}
      {challenge && (
        <>
          {challenge.recovery && (
            <>
              <Alert
                type="warning"
                title={t(
                  '请离线保存一次性恢复码。恢复后会停用二次验证并退出旧会话。',
                  'Save this single-use recovery code offline. Recovery disables two-step verification and signs out existing sessions.',
                )}
              />
              <Input
                aria-label={t('一次性恢复码', 'Recovery code')}
                readOnly
                value={challenge.recovery}
              />
            </>
          )}
          <p className="yk-muted" role="status">
            {t(
              '验证码已发送，三分钟内有效',
              'Code sent. Valid for three minutes.',
            )}
          </p>
          <Input
            aria-label={t('身份验证码', 'Verification code')}
            inputMode="numeric"
            autoComplete="one-time-code"
            maxLength={6}
            value={otp}
            onChange={(e) => code(e.target.value)}
          />
          {action === 'verify' ? (
            confirm
          ) : (
            <Popconfirm
              title={t(
                '将退出其他设备并撤销已有访问凭据，继续？',
                'Revoke access credentials and sign out other devices?',
              )}
              okText={t('确认操作', 'Confirm')}
              onConfirm={finish}
            >
              {confirm}
            </Popconfirm>
          )}
        </>
      )}
    </Space>
  );
}
