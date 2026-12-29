import { useEffect, useState } from 'react';
import { Alert, Button, Input, Modal, Tag } from 'antd';
import type { ReleaseEvent } from '../../../../sdk/typescript/src';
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
import type { FeatureProps } from '../shared';

export default function Releases({
  client,
  lang,
  reloadBackups,
}: Pick<FeatureProps, 'client' | 'lang'> & { reloadBackups: () => void }) {
  const t = tr(lang);
  const [page, move] = useState(1);
  const [selected, choose] = useState<ReleaseEvent>();
  const [confirm, set] = useState('');
  const { busy, run } = useAction(lang);
  const rows = useLoad(
    () =>
      client.releaseHistory({ limit: pageSize, offset: (page - 1) * pageSize }),
    String(page),
    lang,
  );
  const pending = rows.data?.items.some(
    (v) => v.state === 'queued' || v.state === 'running',
  );
  useEffect(() => {
    if (!pending) return;
    const handle = window.setTimeout(rows.reload, 1500);
    return () => window.clearTimeout(handle);
  }, [pending, rows.data, rows.reload]);
  const kind: Record<string, string> = {
    observed: t('已加载版本', 'Running release'),
    preflight: t('升级预检', 'Preflight'),
    rollback: t('升级失败 · 回退演练', 'Upgrade failure · recovery drill'),
  };
  const status: Record<string, string> = {
    observed: t('已记录', 'Recorded'),
    queued: t('已排队', 'Queued'),
    running: t('执行中', 'Running'),
    succeeded: t('通过', 'Passed'),
    failed: t('失败', 'Failed'),
  };
  const state = (v: ReleaseEvent) => (
    <Tag
      color={
        v.state === 'succeeded'
          ? 'success'
          : v.state === 'failed'
          ? 'error'
          : undefined
      }
    >
      {status[v.state]}
    </Tag>
  );
  const details = (v: ReleaseEvent) => (
    <>
      {v.previous || '—'} → {v.version}
      <div className="yk-muted">{v.revision}</div>
    </>
  );
  const controls = (v: ReleaseEvent) =>
    v.kind === 'preflight' && v.state === 'succeeded' ? (
      <Button
        type="link"
        disabled={busy || pending}
        onClick={() => {
          set('');
          choose(v);
        }}
      >
        {t('登记失败并演练回退', 'Record failure and rehearse recovery')}
      </Button>
    ) : (
      v.reason || '—'
    );
  return (
    <>
      <p className="yk-muted">
        {t(
          '在备份记录中选择快照进行预检。预检复查完整性、源库结构和成功演练，目标版本仅用于登记。部署后以实际启动记录为准。',
          'Select a snapshot under Backups to check archive integrity, source schema and restore history. The target is a label. Running releases are recorded on startup.',
        )}
      </p>
      <LoadError request={rows} lang={lang} />
      <Rows<ReleaseEvent>
        lang={lang}
        page={page}
        onChange={move}
        loading={rows.loading}
        rows={rows.data?.items}
        total={rows.data?.total}
        rowKey={(v) => v.id}
        columns={[
          {
            title: t('时间', 'Time'),
            render: (_, v) => date(v.createdAt, lang),
          },
          { title: t('事件', 'Event'), render: (_, v) => kind[v.kind] },
          { title: t('版本', 'Version'), render: (_, v) => details(v) },
          {
            title: t('快照', 'Snapshot'),
            render: (_, v) =>
              v.snapshot ? <Identifier value={v.snapshot} lang={lang} /> : '—',
          },
          { title: t('状态', 'Status'), render: (_, v) => state(v) },
          { title: t('处理', 'Action'), render: (_, v) => controls(v) },
        ]}
        compact={(v) => (
          <>
            <div className="yk-split">
              {kind[v.kind]} {state(v)}
            </div>
            <p>{details(v)}</p>
            {date(v.createdAt, lang)}
            <div>{controls(v)}</div>
          </>
        )}
      />
      {selected && (
        <Modal
          open
          title={t('回退演练', 'Recovery drill')}
          onCancel={() => choose(undefined)}
          okText={t('确认回退演练', 'Confirm rehearsal')}
          okButtonProps={{ disabled: confirm !== selected.snapshot }}
          confirmLoading={busy}
          onOk={() =>
            void run(async () => {
              await client.prepareRollback(selected.id, { confirm });
              choose(undefined);
              move(1);
              rows.reload();
              reloadBackups();
            }, t('已提交回退演练', 'Recovery drill submitted'))
          }
        >
          <Alert
            type="warning"
            showIcon
            title={t(
              '会登记升级失败，用原版本程序和已预检快照还原至预设隔离空库。在线库和运行程序保持不变。',
              'This records an upgrade failure and uses the original release to restore the checked snapshot into an isolated empty database. Live data and binaries stay in place.',
            )}
          />
          <p>
            <Identifier lang={lang} value={selected.snapshot} full />
          </p>
          <label htmlFor="rollback-snapshot">
            {t('输入回退快照编号', 'Enter recovery snapshot ID')}
          </label>
          <Input
            id="rollback-snapshot"
            autoComplete="off"
            value={confirm}
            onChange={(e) => set(e.target.value.trim())}
          />
        </Modal>
      )}
    </>
  );
}
