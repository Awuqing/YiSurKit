import { useEffect, useState } from 'react';
import {
  Alert,
  Button,
  Descriptions,
  Form,
  Input,
  InputNumber,
  Modal,
  Space,
  Switch,
  Tabs,
  Tag,
} from 'antd';
import type {
  BackupPlan,
  BackupRun,
  MaintenanceInfo,
  MigrationStatus,
} from '../../../../sdk/typescript/src';
import {
  date,
  Identifier,
  LoadError,
  pageSize,
  Rows,
  tr,
  useAction,
  useLoad,
  type Lang,
} from '../../system/shared';
import type { FeatureProps } from '../shared';

import Cleanup from './Cleanup';
import Releases from './Releases';

const bytes = (size: number) => {
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  let unit = 0;
  while (size >= 1024 && unit < units.length - 1) {
    unit++;
    size /= 1024;
  }
  return size.toFixed(unit === 0 ? 0 : 1) + ' ' + units[unit];
};

function Versions({ info, lang }: { info: MaintenanceInfo; lang: Lang }) {
  const t = tr(lang);
  const [page, set] = useState(1);
  const status = (m: MigrationStatus) => (
    <Tag color={m.complete ? 'success' : 'error'}>
      {m.complete ? t('已应用', 'Applied') : t('未完成', 'Incomplete')}
    </Tag>
  );
  return (
    <>
      <Descriptions
        size="small"
        column={{ xs: 1, sm: 2, lg: 3 }}
        items={[
          { key: 'v', label: t('运行版本', 'Release'), children: info.version },
          { key: 'db', label: t('数据库', 'Database'), children: info.driver },
          {
            key: 'runtime',
            label: t('运行环境', 'Runtime'),
            children: info.goVersion,
          },
          {
            key: 'revision',
            label: t('提交版本', 'Revision'),
            children: info.revision || '—',
          },
          {
            key: 'build',
            label: t('构建来源时间', 'Source timestamp'),
            children: info.buildTime
              ? new Date(info.buildTime).toLocaleString(lang)
              : '—',
          },
          {
            key: 'start',
            label: t('启动时间', 'Started'),
            children: date(info.startedAt, lang),
          },
        ]}
      />
      <p className="yk-muted">
        {t(
          '升级前请先在当前版本备份并完成恢复演练，再用目标版本检查迁移记录。过期缓存和历史任务请在定时任务、任务中心查看。',
          'Before upgrading, create a snapshot and rehearse a restore with the current release. Check the migration history after upgrading. See Tasks and Jobs for cleanup.',
        )}
      </p>
      <Rows<MigrationStatus>
        lang={lang}
        rowKey={(m) => m.module + ':' + m.version}
        page={page}
        onChange={set}
        total={info.history.length}
        loading={false}
        rows={info.history.slice((page - 1) * pageSize, page * pageSize)}
        columns={[
          { title: t('迁移模块', 'Module'), dataIndex: 'module' },
          { title: t('数据版本', 'Schema'), dataIndex: 'version' },
          {
            title: t('执行时间', 'Applied at'),
            render: (_, m) => date(m.appliedAt, lang),
          },
          { title: t('结果', 'Result'), render: (_, m) => status(m) },
        ]}
        compact={(m) => (
          <>
            <div className="yk-split">
              {m.module} · v{m.version}
              {status(m)}
            </div>
            {date(m.appliedAt, lang)}
          </>
        )}
      />
    </>
  );
}

function PlanDialog({
  plan,
  lang,
  busy,
  close,
  save,
}: {
  plan: BackupPlan;
  lang: Lang;
  busy: boolean;
  close: () => void;
  save: (v: BackupPlan) => void;
}) {
  const t = tr(lang);
  const [form] = Form.useForm<BackupPlan>();
  return (
    <Modal
      open
      title={t('备份计划', 'Backup plan')}
      onCancel={close}
      okText={t('保存计划', 'Save plan')}
      confirmLoading={busy}
      onOk={() => form.submit()}
    >
      <Form
        layout="vertical"
        form={form}
        initialValues={plan}
        onFinish={(v) => save({ ...plan, ...v })}
      >
        <Form.Item
          name="enabled"
          label={t('启用定时备份', 'Enable scheduled backups')}
          valuePropName="checked"
        >
          <Switch />
        </Form.Item>
        <div className="yk-dialog-grid">
          <Form.Item
            name="hours"
            label={t('间隔小时数', 'Interval in hours')}
            rules={[{ required: true }]}
          >
            <InputNumber min={1} max={720} precision={0} />
          </Form.Item>
          <Form.Item
            name="retainDays"
            label={t('建议保留天数', 'Suggested retention in days')}
            rules={[{ required: true }]}
          >
            <InputNumber min={1} max={3650} precision={0} />
          </Form.Item>
        </div>
        <div className="yk-muted">
          {t(
            '保存后从当前时间起计算下一次备份。保留期适用于新快照，到期后仅作标记，文件由运维人员评估后处理。',
            'The next run is measured from now. Retention applies to new snapshots. Expired files are marked for manual review.',
          )}
        </div>
      </Form>
    </Modal>
  );
}
function labels(lang: Lang) {
  const t = tr(lang);
  const kind: Record<string, string> = {
    create: t('数据备份', 'Snapshot'),
    verify: t('完整性校验', 'Verification'),
    drill: t('恢复演练', 'Restore drill'),
    preflight: t('升级预检', 'Preflight'),
    rollback: t('回退演练', 'Recovery drill'),
  };
  const states: Record<string, string> = {
    queued: t('已排队', 'Queued'),
    running: t('执行中', 'Running'),
    succeeded: t('已完成', 'Completed'),
    failed: t('失败', 'Failed'),
  };
  const notes: Record<string, string> = {
    integrity: t(
      '快照校验失败，请检查文件与备份密钥。',
      'Check the archive and encryption key.',
    ),
    interrupted: t(
      '任务中断，请人工核实结果。',
      'Interrupted. Inspect the target manually.',
    ),
    snapshot: t(
      '未能生成完整备份，请检查文件存储与备份目录。',
      'Check file storage and the backup directory.',
    ),
    target: t(
      '目标不可用或已有数据，请配置新的隔离空库。',
      'Check the isolated directory and provision an empty database.',
    ),
    schema: t(
      '结构或迁移版本不匹配，请核对原版本及启用模块。',
      'Check the original release and enabled modules.',
    ),
    restore: t(
      '恢复校验未完成，请检查隔离环境。',
      'Restore checks did not finish. Inspect the isolated environment.',
    ),
    missing: t('找不到有效备份。', 'Snapshot unavailable.'),
    expired: t(
      '快照已到期，请创建新备份。',
      'Create a new snapshot. This one expired.',
    ),
    drill_required: t(
      '请先对本快照完成恢复演练。',
      'Complete a restore drill for this snapshot first.',
    ),
  };
  const state = (v: BackupRun) => (
    <Tag
      color={
        v.state === 'succeeded'
          ? 'success'
          : v.state === 'failed'
          ? 'error'
          : 'processing'
      }
    >
      {states[v.state]}
    </Tag>
  );
  return { t, kind, state, notes };
}

export default function Maintenance({ client, lang }: FeatureProps) {
  const { t, kind, state, notes } = labels(lang);
  const { busy, run } = useAction(lang);
  const [page, setPage] = useState(1);
  const [editing, changePlan] = useState<BackupPlan>();
  const [detail, show] = useState<BackupRun>();
  const [drill, choose] = useState<BackupRun>();
  const [confirm, type] = useState('');
  const [check, inspect] = useState<BackupRun>();
  const [target, release] = useState('');
  const config = useLoad(() => client.maintenanceInfo(), 'maintenance', lang);
  const rows = useLoad(
    () =>
      client.backupHistory({ offset: (page - 1) * pageSize, limit: pageSize }),
    String(page),
    lang,
  );
  const info = config.data,
    plan = info?.plan;
  const active = rows.data?.items.some(
    (v) => v.state === 'queued' || v.state === 'running',
  );
  const reload = () => {
    config.reload();
    rows.reload();
  };
  useEffect(() => {
    if (!active) return;
    const timer = window.setTimeout(rows.reload, 1500);
    return () => window.clearTimeout(timer);
  }, [active, rows.data, rows.reload]);
  const submit = (action: () => Promise<BackupRun>) =>
    void run(async () => {
      await action();
      choose(undefined);
      inspect(undefined);
      setPage(1);
      reload();
    }, t('任务已提交', 'Task queued'));
  const actions = (v: BackupRun) => (
    <div className="yk-actions">
      <Button type="link" onClick={() => show(v)}>
        {t('查看记录', 'Details')}
      </Button>
      {v.kind === 'create' && v.state === 'succeeded' && (
        <>
          <Button
            type="link"
            disabled={!info?.ready || busy || active}
            onClick={() => submit(() => client.verifyBackup(v.id))}
          >
            {t('重新校验', 'Verify')}
          </Button>
          <Button
            type="link"
            disabled={!info?.drillReady || busy || active}
            onClick={() => {
              type('');
              choose(v);
            }}
          >
            {t('恢复演练', 'Restore drill')}
          </Button>
          <Button
            type="link"
            disabled={busy || active || !info?.ready}
            onClick={() => {
              release('');
              inspect(v);
            }}
          >
            {t('升级预检', 'Preflight')}
          </Button>
        </>
      )}
    </div>
  );
  const coverage = (v: BackupRun) =>
    v.state === 'succeeded' ? (
      <>
        <div>
          {v.tables} {t('张表', 'tables')} · {v.records}{' '}
          {t('条记录', 'records')}
        </div>
        <div className="yk-muted">
          {v.files} {t('个文件', 'files')} · {bytes(v.fileBytes)}
        </div>
      </>
    ) : (
      <span className="yk-muted">{notes[v.reason] || '—'}</span>
    );
  const backup = (
    <>
      <div className="yk-toolbar">
        <span>
          {info?.driver} ·{' '}
          {plan?.enabled
            ? t('下次备份 ', 'Next ') + date(plan.nextAt, lang)
            : t('未启用定时备份', 'Schedule off')}
        </span>
        <Button className="yk-end" onClick={reload}>
          {t('刷新', 'Refresh')}
        </Button>
        <Button
          onClick={() => changePlan(plan)}
          disabled={!info?.ready && !plan?.enabled}
        >
          {t('备份计划', 'Backup plan')}
        </Button>
        <Button
          type="primary"
          loading={busy}
          disabled={!info?.ready || active}
          onClick={() => submit(() => client.createBackup())}
        >
          {t('立即备份', 'Back up now')}
        </Button>
      </div>
      {info && !info.ready && (
        <Alert
          type="warning"
          showIcon
          title={t(
            '请在服务端设置专用备份目录和独立密钥。',
            'Configure a private backup directory and an independent encryption key on the server.',
          )}
        />
      )}
      {info?.ready && !info.drillReady && (
        <Alert
          type="info"
          showIcon
          title={t(
            '请在服务端预置隔离目录和演练空库后再恢复。',
            'Configure an isolated directory and empty restore target on the server.',
          )}
        />
      )}
      {!!info?.expired && (
        <Alert
          type="warning"
          title={
            info.expired +
            t(
              ' 份备份已到建议保留期限，请人工核对。',
              ' backups are due for retention review.',
            )
          }
        />
      )}
      <p className="yk-muted">
        {t(
          '每次备份包含数据库、库内配置和业务文件，写入后自动校验。',
          'Each encrypted archive includes database records, stored configuration and business files. Verification runs automatically.',
        )}
        {info &&
          !info.alerts &&
          t(
            '启用消息中心可接收失败提醒。',
            ' Enable Messages for failure alerts.',
          )}
      </p>
      <LoadError lang={lang} request={rows} />
      <Rows<BackupRun>
        lang={lang}
        page={page}
        onChange={setPage}
        rowKey={(v) => v.id}
        rows={rows.data?.items}
        total={rows.data?.total}
        loading={rows.loading}
        columns={[
          {
            title: t('任务', 'Task'),
            render: (_, v) => (
              <>
                {kind[v.kind]}
                {v.scheduled && <Tag>{t('计划', 'Scheduled')}</Tag>}
                <div>
                  <Identifier lang={lang} value={v.id} />
                </div>
              </>
            ),
          },
          {
            title: t('创建时间', 'Created'),
            render: (_, v) => date(v.createdAt, lang),
          },
          { title: t('状态', 'Status'), render: (_, v) => state(v) },
          { title: t('数据范围', 'Contents'), render: (_, v) => coverage(v) },
          {
            title: t('归档大小', 'Archive size'),
            render: (_, v) => (v.bytes ? bytes(v.bytes) : '—'),
          },
          { title: t('操作', 'Actions'), render: (_, v) => actions(v) },
        ]}
        compact={(v) => (
          <>
            <div className="yk-split">
              {kind[v.kind]} {state(v)}
            </div>
            <p>
              {date(v.createdAt, lang)} · {bytes(v.bytes)}
            </p>
            {coverage(v)}
            {actions(v)}
          </>
        )}
      />
    </>
  );
  return (
    <div className="yk-panel">
      <LoadError lang={lang} request={config} />
      <Tabs
        items={[
          {
            key: 'backups',
            label: t('备份与演练', 'Backups and drills'),
            children: backup,
          },
          {
            key: 'version',
            label: t('版本与迁移', 'Release and migrations'),
            children: info && <Versions info={info} lang={lang} />,
          },
          {
            key: 'history',
            label: t('升级记录', 'Release history'),
            children: (
              <Releases lang={lang} client={client} reloadBackups={reload} />
            ),
          },
          {
            key: 'cleanup',
            label: t('数据清理', 'Cleanup'),
            children: <Cleanup lang={lang} client={client} />,
          },
        ]}
      />
      {editing && (
        <PlanDialog
          plan={editing}
          lang={lang}
          busy={busy}
          close={() => changePlan(undefined)}
          save={(v) =>
            void run(async () => {
              await client.saveBackupPlan(v);
              changePlan(undefined);
              config.reload();
            }, t('备份计划已保存', 'Plan saved'))
          }
        />
      )}
      {detail && (
        <Modal
          title={t('任务记录', 'Task details')}
          open
          footer={null}
          onCancel={() => show(undefined)}
        >
          <Descriptions
            size="small"
            column={1}
            items={[
              {
                key: 'status',
                label: kind[detail.kind],
                children: state(detail),
              },
              {
                key: 'id',
                label: t('任务编号', 'Task ID'),
                children: <Identifier lang={lang} value={detail.id} full />,
              },
              {
                key: 'snapshot',
                label: t('快照编号', 'Snapshot ID'),
                children: (
                  <Identifier lang={lang} value={detail.snapshot} full />
                ),
              },
              {
                key: 'layout',
                label: t('数据范围', 'Contents'),
                children: coverage(detail),
              },
              {
                key: 'begin',
                label: t('开始', 'Started'),
                children: date(detail.startedAt, lang),
              },
              {
                key: 'end',
                label: t('结束', 'Finished'),
                children: date(detail.endedAt, lang),
              },
              {
                key: 'expiry',
                label: t('建议保留至', 'Review after'),
                children: date(detail.expiresAt, lang),
              },
              {
                key: 'digest',
                label: t('密文 SHA-256', 'Archive SHA-256'),
                children: (
                  <span style={{ overflowWrap: 'anywhere' }}>
                    {detail.digest || '—'}
                  </span>
                ),
              },
            ]}
          />
        </Modal>
      )}
      {check && (
        <Modal
          open
          title={t('升级前检查', 'Pre-upgrade checks')}
          onCancel={() => inspect(undefined)}
          okText={t('开始预检', 'Start checks')}
          okButtonProps={{
            disabled:
              !/^[A-Za-z0-9_.+-]{1,80}$/.test(target) ||
              target === info?.version,
          }}
          confirmLoading={busy}
          onOk={() =>
            submit(() => client.preflightUpgrade(check.id, { version: target }))
          }
        >
          <p>
            {t(
              '检查所选快照的有效期、完整性、恢复演练、当前模块和迁移结构。目标程序还需在隔离环境中验证。',
              'The selected snapshot is checked for expiry, integrity, restore history, modules and migration state. Verify the target binary in isolation.',
            )}
          </p>
          <p>
            <Identifier value={check.id} full lang={lang} />
          </p>
          <label htmlFor="upgrade-version">
            {t('计划升级版本', 'Target release')}
          </label>
          <Input
            id="upgrade-version"
            value={target}
            onChange={(e) => release(e.target.value.trim())}
            maxLength={80}
          />
        </Modal>
      )}
      {drill && (
        <Modal
          title={t('恢复演练', 'Restore drill')}
          open
          onCancel={() => choose(undefined)}
          confirmLoading={busy}
          okButtonProps={{ disabled: confirm !== drill.id }}
          okText={t('开始演练', 'Start drill')}
          onOk={() => submit(() => client.drillBackup(drill.id, { confirm }))}
        >
          <Alert
            type="warning"
            showIcon
            title={t(
              '会在预设的隔离空库和全新目录写入一份数据副本。请确认该环境仅限授权人员访问。',
              'A copy will be written to the designated empty database and a new directory. Check that only authorized staff have access.',
            )}
          />
          <p>
            {t('快照编号', 'Snapshot ID')}{' '}
            <Identifier lang={lang} value={drill.id} full />
          </p>
          <label htmlFor="backup-confirm">
            {t('输入快照编号确认', 'Confirm the snapshot ID')}
          </label>
          <Input
            id="backup-confirm"
            autoComplete="off"
            value={confirm}
            onChange={(e) => type(e.target.value.trim())}
          />
        </Modal>
      )}
    </div>
  );
}
