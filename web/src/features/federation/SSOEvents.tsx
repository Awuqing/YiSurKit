import { useState } from 'react';
import { Button, Modal, Popconfirm, Select, Tag } from 'antd';
import type { OAuthApp, SSODelivery } from '../../../../sdk/typescript/src';
import type { FeatureProps } from '../shared';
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

export function SSOEvents({
  client,
  lang,
  app,
  close,
}: Pick<FeatureProps, 'client' | 'lang'> & { app: OAuthApp; close: () => void }) {
  const t = tr(lang);
  const { busy, run } = useAction(lang);
  const [page, setPage] = useState(1);
  const [state, setState] = useState('');
  const list = useLoad(
    () =>
      client.sSOEvents({
        clientId: app.id,
        state: state || undefined,
        limit: pageSize,
        offset: (page - 1) * pageSize,
      }),
    [app.id, state, page].join('/'),
    lang,
  );
  const labels: Record<string, string> = {
    pending: t('待投递', 'Pending'),
    sent: t('已送达', 'Delivered'),
    dead: t('已隔离', 'Quarantined'),
    skipped: t('已跳过', 'Skipped'),
  };
  const event = (row: SSODelivery) => (
    <>
      <div>
        {row.event === 'SSOLogout'
          ? t('统一退出', 'Sign-out')
          : t('资料更新', 'Profile update')}
      </div>
      <Identifier lang={lang} value={row.id} />
    </>
  );
  const status = (row: SSODelivery) => (
    <>
      <Tag color={row.state === 'sent' ? 'green' : row.state === 'dead' ? 'red' : undefined}>
        {labels[row.state] || row.state}
      </Tag>
      {row.status > 0 ? 'HTTP ' + row.status : null}
    </>
  );
  const retry = (row: SSODelivery) =>
    row.state === 'dead' && (
      <Popconfirm
        title={t('按原事件 ID 重新投递？', 'Retry delivery with the original event ID?')}
        onConfirm={() =>
          void run(async () => {
            await client.retrySSOEvent(row.id);
            setPage(1);
            list.reload();
          }, t('已安排重试', 'Retry scheduled'))
        }
      >
        <Button type="link" disabled={busy}>{t('重试', 'Retry')}</Button>
      </Popconfirm>
    );
  return (
    <Modal open width={860} title={app.name + ' · ' + t('通知记录', 'Notifications')} onCancel={close} footer={null}>
      <p className="yk-muted">
        {t(
          '连续投递失败后通知将被隔离。请先确认接收端可用，再用短信或邮箱验证码重新登录并重试。',
          'After repeated failures, check the receiver, sign in with an SMS or email code, then retry.',
        )}
      </p>
      <div className="yk-toolbar">
        <Select
          aria-label={t('投递状态', 'Delivery state')}
          options={Object.entries({ '': t('全部状态', 'All states'), ...labels }).map(([value, label]) => ({ value, label }))}
          value={state}
          onChange={(value) => {
            setState(value);
            setPage(1);
          }}
        />
        <Button onClick={list.reload}>{t('刷新', 'Refresh')}</Button>
      </div>
      <LoadError request={list} lang={lang} />
      <Rows<SSODelivery>
        lang={lang}
        rows={list.data?.items}
        loading={list.loading}
        rowKey={(row) => row.id}
        page={page}
        total={list.data?.total}
        onChange={setPage}
        columns={[
          { title: t('事件', 'Event'), render: (_, row) => event(row) },
          { title: t('投递状态', 'Delivery'), render: (_, row) => status(row) },
          { title: t('次数', 'Tries'), dataIndex: 'attempts' },
          { title: t('发生时间', 'Created'), render: (_, row) => date(row.createdAt, lang) },
          { title: t('最近投递', 'Last attempt'), render: (_, row) => row.lastAt ? date(row.lastAt, lang) : '—' },
          { title: t('操作', 'Actions'), render: (_, row) => retry(row) },
        ]}
        compact={(row) => (
          <>
            {event(row)}
            <div>{status(row)}</div>
            <div>{t('投递次数', 'Attempts')} {row.attempts} · {date(row.lastAt || row.createdAt, lang)}</div>
            {retry(row)}
          </>
        )}
      />
    </Modal>
  );
}
