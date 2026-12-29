import { useState } from 'react';
import { Button, Checkbox, Input, Popconfirm, Tag } from 'antd';
import type { PasswordAccount } from '../../../../sdk/typescript/src';
import type { FeatureProps } from '../shared';
import {
  date,
  LoadError,
  pageSize,
  Rows,
  tr,
  useAction,
  useLoad,
} from '../../system/shared';

export function Passwords({ client, session, lang }: FeatureProps) {
  const t = tr(lang);
  const { busy, run } = useAction(lang);
  const [query, set] = useState({ keyword: '', restricted: false, page: 1 });
  const rows = useLoad(
    () =>
      client.passwordAccounts({
        keyword: query.keyword,
        restricted: query.restricted,
        limit: pageSize,
        offset: (query.page - 1) * pageSize,
      }),
    JSON.stringify(query),
    lang,
  );
  const state = (a: PasswordAccount) =>
    a.requiredAt > 0 ? (
      <>
        <Tag color="orange">{t('待改密', 'Reset required')}</Tag>
        {date(a.requiredAt, lang)}
      </>
    ) : a.lockedUntil > 0 ? (
      <>
        <Tag color="red">{t('锁定至', 'Locked until')}</Tag>
        {date(a.lockedUntil, lang)}
      </>
    ) : (
      t('正常', 'Active')
    );
  const action = (a: PasswordAccount) =>
    a.requiredAt > 0 || a.id === session.user.id ? (
      '—'
    ) : !a.canReset ? (
      <span className="yk-muted">
        {t('无可用找回渠道', 'No recovery channel')}
      </span>
    ) : (
      <Popconfirm
        title={t('要求账号更改密码？', 'Require a password reset?')}
        description={
          <>
            {a.account}
            <br />
            {t(
              '将退出所有设备。用户须通过已验证的手机号或邮箱找回密码。',
              'All devices will be signed out. Recovery requires a verified phone or email.',
            )}
          </>
        }
        okText={t('确认改密', 'Require reset')}
        cancelText={t('取消', 'Cancel')}
        onConfirm={() =>
          void run(async () => {
            await client.requirePasswordReset(a.id, { revision: a.revision });
            rows.reload();
          }, t('已要求用户改密', 'Password reset required'))
        }
      >
        <Button type="link" danger disabled={busy}>
          {t('强制改密', 'Require reset')}
        </Button>
      </Popconfirm>
    );
  return (
    <>
      <div className="yk-toolbar">
        <Input.Search
          aria-label={t('账号或姓名', 'Account or name')}
          placeholder={t('账号或姓名', 'Account or name')}
          allowClear
          style={{ width: 220, maxWidth: '100%' }}
          onSearch={(keyword) =>
            set({ ...query, keyword: keyword.trim(), page: 1 })
          }
          maxLength={64}
        />
        <Checkbox
          checked={query.restricted}
          onChange={(e) =>
            set({ ...query, restricted: e.target.checked, page: 1 })
          }
        >
          {t('仅锁定或待改密', 'Locked or reset required')}
        </Checkbox>
        <Button onClick={rows.reload}>{t('刷新', 'Refresh')}</Button>
      </div>
      <p className="yk-muted">
        {t(
          '15 分钟内连续输错密码 5 次，暂停密码登录 15 分钟。验证码登录仍可使用。',
          'Five consecutive mistakes in 15 minutes pause password sign-in for 15 minutes. Sign-in by code remains available.',
        )}
      </p>
      <LoadError request={rows} lang={lang} />
      <Rows<PasswordAccount>
        lang={lang}
        rows={rows.data?.items}
        total={rows.data?.total}
        loading={rows.loading}
        page={query.page}
        onChange={(page) => set({ ...query, page })}
        rowKey={(a) => a.id}
        columns={[
          { title: t('账号', 'Account'), dataIndex: 'account', ellipsis: true },
          { title: t('姓名', 'Name'), dataIndex: 'name', ellipsis: true },
          {
            title: t('上次改密', 'Last change'),
            render: (_, a) => date(a.changedAt, lang),
          },
          { title: t('状态', 'Status'), render: (_, a) => state(a) },
          { title: t('操作', 'Actions'), render: (_, a) => action(a) },
        ]}
        compact={(a) => (
          <>
            <div>
              {a.account} · {a.name}
            </div>
            <div>{state(a)}</div>
            <div>
              {t('上次改密', 'Last change')} {date(a.changedAt, lang)}
            </div>
            {action(a)}
          </>
        )}
      />
    </>
  );
}
