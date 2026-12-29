import { lazy, Suspense, useState } from 'react';
import { Alert, Button, Space, Spin, Switch, Tag } from 'antd';
import type { EventDirectory, EventJob } from '../../../../sdk/typescript/src';
import { LoadError, Rows, pageSize, tr, useAction, useLoad } from '../../system/shared';
import type { FeatureProps } from '../shared';

const Editor = lazy(() => import('../jobs/Editor'));

export default function Jobs({ props, directory, reload }: {
  props: FeatureProps;
  directory: EventDirectory;
  reload(): void;
}) {
  const { lang, client, call, can } = props;
  const t = tr(lang);
  const { run, busy } = useAction(lang);
  const [editing, setEditing] = useState<EventJob | 'create'>();
  const [page, setPage] = useState(1);
  const methods = useLoad(() => client.jobOverview(), 'overview', lang);
  const available = directory.items;
  const manage = can('jobs.manage') && can('jobs.execute');
  const event = (j: EventJob) => available.find((e) => e.name === j.event);
  const current = (j: EventJob) => event(j)?.version === j.version;
  const title = (j: EventJob) => (event(j)?.title || j.event) + ' · v' + j.version;
  const actions = (j: EventJob) => manage && (
    <Space>
      <Switch checked={j.enabled} loading={busy} aria-label={j.key}
        disabled={!j.enabled && !current(j)} onChange={(enabled) => void run(async () => {
          await client.saveEventJob({ ...j, enabled });
          reload();
        })} />
      <Button type="link" disabled={!event(j) || !methods.data} onClick={() => setEditing(j)}>{t('编辑', 'Edit')}</Button>
    </Space>
  );
  return (
    <div className="yk-stack">
      <div className="yk-toolbar">
        <span className="yk-muted">{t('每次事件提交后，每项有效订阅创建一个异步任务。', 'Each active binding queues one job per committed event.')}</span>
        {manage && <Button type="primary" disabled={!methods.data || !available.length} onClick={() => setEditing('create')}>
          {t('绑定任务', 'Bind job')}
        </Button>}
      </div>
      <LoadError request={methods} lang={lang} />
      {directory.jobs.some((j) => j.enabled && !current(j)) && <Alert type="warning" showIcon title={t(
        '部分事件已下线或升级，旧版本订阅将停止接收新事件。请检查后重新保存。',
        'Some event types are disabled or upgraded. Review and save their bindings again.',
      )} />}
      <Rows<EventJob> lang={lang} rowKey={(j) => j.key} loading={busy}
        rows={directory.jobs.slice((page - 1) * pageSize, page * pageSize)} page={page} onChange={setPage} total={directory.jobs.length}
        columns={[
          { title: t('订阅标识', 'Binding'), dataIndex: 'key' },
          { title: t('业务事件', 'Event'), render: (_, j) => title(j) },
          { title: t('注册方法', 'Job method'), render: (_, j) => j.spec.method },
          { title: t('队列', 'Queue'), render: (_, j) => j.spec.queue },
          { title: t('状态', 'State'), render: (_, j) => j.enabled && current(j) ? <Tag color="green">{t('已启用', 'Enabled')}</Tag> : t('未生效', 'Inactive') },
          { title: t('操作', 'Actions'), render: (_, j) => actions(j) },
        ]}
        compact={(j) => <><span>{j.key} · {title(j)}</span><span>{j.spec.queue} · {j.spec.method}</span>{actions(j)}</>}
      />
      {editing && methods.data && <Suspense fallback={<Spin />}>
        <Editor current={{ events: available, binding: editing === 'create' ? undefined : editing }} lang={lang}
          call={call} overview={methods.data} close={() => setEditing(undefined)} saved={() => { setEditing(undefined); reload(); }} />
      </Suspense>}
    </div>
  );
}
