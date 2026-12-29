import { LoginFactor } from './Verification';
import { useState } from 'react';
import { Alert, Button, Form, Input, Modal } from 'antd';
import {
  APIError,
  type Client,
  type DirectoryCredentials,
  type Session,
} from '../../../../sdk/typescript/src';
import { describe, tr, type Lang } from '../../system/feedback';

type Props = {
  lang: Lang;
  client: Client;
  disabled: boolean;
} & ({ linked: () => void } | { onLogin: (session: Session) => void });

export function DirectoryButton(props: Props) {
  const { lang, client } = props;
  const t = tr(lang);
  const bind = 'linked' in props;
  const [open, show] = useState(false);
  const [busy, setBusy] = useState(false);
  const [factor, setFactor] = useState(false);
  const [error, setError] = useState('');
  const [form] = Form.useForm<DirectoryCredentials & { otp?: string }>();
  const close = () => {
    form.resetFields();
    setFactor(false);
    setError('');
    show(false);
  };
  const submit = async (values: DirectoryCredentials & { otp?: string }) => {
    if (busy) return;
    setBusy(true);
    setError('');
    const credentials = {
      account: values.account?.trim(),
      password: values.password,
    };
    form.resetFields(['password', 'otp']);
    try {
      if (bind) {
        await client.directoryBind(credentials);
        close();
        props.linked();
      } else {
        const session = factor
          ? await client.oAuthConfirm({ otp: values.otp?.trim() || '' })
          : await client.directoryLogin(credentials);
        close();
        props.onLogin(session);
      }
    } catch (e) {
      if (
        !bind &&
        !factor &&
        e instanceof APIError &&
        e.problem.code === 'otp_required'
      ) {
        form.resetFields();
        setFactor(true);
      } else if (e instanceof APIError && e.status === 401) {
        if (factor) setFactor(false);
        setError(
          factor
            ? t(
                '验证已过期，请重新登录。',
                'Verification expired. Please sign in again.'
              )
            : t(
                '目录验证失败，请检查账号、密码和绑定状态。',
                'Check your directory credentials and account link.'
              )
        );
      } else setError(describe(e, lang));
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <Button
        disabled={props.disabled}
        className={bind ? 'yk-end' : undefined}
        onClick={() => show(true)}
      >
        {bind ? t('绑定', 'Link') : t('企业目录', 'Directory')}
      </Button>
      <Modal
        title={
          bind
            ? t('绑定企业目录账号', 'Link directory account')
            : t('企业目录登录', 'Directory sign-in')
        }
        open={open}
        footer={null}
        closable={!busy}
        keyboard={!busy}
        mask={{ closable: !busy }}
        onCancel={close}
        destroyOnHidden
      >
        <Form
          form={form}
          layout="vertical"
          onFinish={submit}
          preserve={false}
          disabled={busy}
        >
          {error && <Alert showIcon type="error" title={error} />}
          {factor ? (
            <LoginFactor client={client} lang={lang} />
          ) : (
            <>
              {!bind && (
                <p className="yk-muted">
                  {t(
                    '首次使用请先用短信或邮箱验证码登录，在个人中心绑定企业目录账号。',
                    'First sign in with an SMS or email code and link your directory account in My profile.'
                  )}
                </p>
              )}
              <Form.Item
                name="account"
                label={t('目录账号', 'Directory account')}
                rules={[{ required: true, whitespace: true }]}
              >
                <Input
                  autoComplete="username"
                  maxLength={128}
                  autoCapitalize="none"
                />
              </Form.Item>
              <Form.Item
                name="password"
                label={t('目录密码', 'Directory password')}
                rules={[{ required: true }]}
              >
                <Input.Password
                  autoComplete="current-password"
                  maxLength={1024}
                />
              </Form.Item>
            </>
          )}
          <Button block type="primary" htmlType="submit" loading={busy}>
            {bind
              ? t('确认绑定', 'Confirm link')
              : t('确认登录', 'Confirm sign-in')}
          </Button>
        </Form>
      </Modal>
    </>
  );
}
