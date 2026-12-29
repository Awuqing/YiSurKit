import { useState } from 'react';
import { Button, Descriptions, Popconfirm, Space } from 'antd';
import type { MaintenanceSweep } from '../../../../sdk/typescript/src';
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

export default function Cleanup({
  client,
  lang,
}: Pick<FeatureProps, 'client' | 'lang'>) {
  const t = tr(lang);
  const { run, busy } = useAction(lang);
  const [page, move] = useState(1);
  const plan = useLoad(() => client.previewMaintenanceCleanup(), 'plan', lang);
  const rows = useLoad(
    () =>
      client.cleanupHistory({ limit: pageSize, offset: (page - 1) * pageSize }),
    String(page),
    lang,
  );
  const v = plan.data;
  const action = (s: MaintenanceSweep) =>
    !s.runs ? (
      '—'
    ) : s.restoredAt ? (
      date(s.restoredAt, lang)
    ) : (
      <Popconfirm
        title={t('放回历史列表？', 'Restore task history?')}
        description={t(
          '仅恢复任务的历史记录，任务不会重新执行。',
          'Only task history is restored. Tasks will not run again.',
        )}
        okText={t('确认放回', 'Restore history')}
        onConfirm={() =>
          run(async () => {
            await client.restoreMaintenanceRuns(s.id);
            plan.reload();
            rows.reload();
          })
        }
      >
        <Button type="link" disabled={busy}>
          {t('放回历史列表', 'Restore history')}
        </Button>
      </Popconfirm>
    );
  return (
    <>
      <p className="yk-muted">
        {t(
          '仅处理 30 天前已失效的临时认证数据和已结束的定时任务记录。每类一次最多 200 条，清单有效期 5 分钟。请先在个人中心完成身份复核。',
          'Only expired authentication data and completed task records older than 30 days are eligible. Up to 200 per category. Confirm your identity in Profile. This preview expires in five minutes.',
        )}
      </p>
      <LoadError request={plan} lang={lang} />
      {v && (
        <Descriptions
          size="small"
          column={{ xs: 1, sm: 2, lg: 3 }}
          items={[
            {
              key: 'at',
              label: t('截止时间', 'Cutoff'),
              children: date(v.before, lang),
            },
            {
              key: 'sessions',
              label: t('过期会话', 'Expired sessions'),
              children: v.sessions,
            },
            {
              key: 'codes',
              label: t('验证码挑战', 'Challenges'),
              children: v.challenges,
            },
            {
              key: 'tickets',
              label: t('临时票据', 'Temporary tickets'),
              children: v.tickets,
            },
            {
              key: 'runs',
              label: t('待归档任务', 'Task runs to archive'),
              children: v.runs,
            },
          ]}
        />
      )}
      <p>
        <Space wrap>
          <Button disabled={busy} onClick={plan.reload}>
            {t('更新清单', 'Refresh preview')}
          </Button>
          {v && (
            <Popconfirm
              title={t('按清单执行维护？', 'Run this cleanup?')}
              description={t(
                '将移除已过期的认证记录，失效凭据不可恢复。历史任务转入可恢复的归档。',
                'Expired authentication records will be removed permanently. Task history can be restored from its archive.',
              )}
              okText={t('确认维护', 'Confirm cleanup')}
              onConfirm={() =>
                run(async () => {
                  await client.runMaintenanceCleanup(v);
                  move(1);
                  rows.reload();
                  plan.reload();
                }, t('维护已完成', 'Cleanup completed'))
              }
            >
              <Button
                type="primary"
                disabled={
                  busy ||
                  plan.loading ||
                  !!plan.error ||
                  (!v.sessions && !v.challenges && !v.tickets && !v.runs)
                }
              >
                {t('执行清理', 'Run cleanup')}
              </Button>
            </Popconfirm>
          )}
        </Space>
      </p>
      <LoadError request={rows} lang={lang} />
      <Rows<MaintenanceSweep>
        lang={lang}
        rows={rows.data?.items}
        total={rows.data?.total}
        loading={rows.loading}
        page={page}
        onChange={move}
        rowKey={(s) => s.id}
        columns={[
          {
            title: t('处理时间', 'Processed'),
            render: (_, s) => date(s.createdAt, lang),
          },
          {
            title: t('截止时间', 'Cutoff'),
            render: (_, s) => date(s.before, lang),
          },
          { title: t('过期记录', 'Expired records'), dataIndex: 'pruned' },
          { title: t('任务归档数', 'Archived runs'), dataIndex: 'runs' },
          {
            title: t('恢复历史', 'Restored history'),
            render: (_, s) => action(s),
          },
        ]}
        compact={(s) => (
          <>
            <p>{date(s.createdAt, lang)}</p>
            <div>
              {t('过期记录', 'Expired records')} · {s.pruned} /{' '}
              {t('任务归档数', 'Archived runs')} · {s.runs}
            </div>
            {action(s)}
          </>
        )}
      />
    </>
  );
}
