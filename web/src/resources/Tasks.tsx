import { Alert, Button, Drawer, Flex, InputNumber, Segmented, Switch } from 'antd';
import { useCallback, useState, type ReactNode } from 'react';
import type { Page, Run, Task } from '../../../sdk/typescript/src';
import {
  Confirm,
  date,
  Failure,
  Refresh,
  Rows,
  Status,
  useAction,
  useRows,
  type BaseProps,
  type Text,
} from './shared';

function taskName(key: string, t: Text) {
  return key === 'cleanup' ? t('系统清理', 'System cleanup') : key;
}

function duration(seconds: number, t: Text) {
  for (const [unit, label] of [
    [86400, t('天', 'd')],
    [3600, t('小时', 'h')],
    [60, t('分钟', 'min')],
  ] as const) {
    if (seconds >= unit && seconds % unit === 0) return seconds / unit + ' ' + label;
  }
  return seconds + t(' 秒', ' s');
}

function status(value: string, t: Text) {
  switch (value) {
    case 'idle':
      return <Status ok>{t('已启用', 'Enabled')}</Status>;
    case 'disabled':
      return <Status>{t('已停用', 'Disabled')}</Status>;
    case 'running':
      return <Status>{t('运行中', 'Running')}</Status>;
    case 'success':
      return <Status ok>{t('成功', 'Success')}</Status>;
    case 'failed':
      return <Status ok={false}>{t('执行失败', 'Failed')}</Status>;
    case 'interrupted':
      return <Status ok={false}>{t('已中断', 'Interrupted')}</Status>;
    default:
      return <Status>{t('状态未知', 'Unknown')}</Status>;
  }
}

function outcome(row: Run, t: Text) {
  if (!row.errorCode) return status(row.state, t);
  const reason =
    row.errorCode === 'deadline_exceeded'
      ? t('执行超时', 'Timed out')
      : row.errorCode === 'interrupted'
      ? t('执行中断', 'Interrupted')
      : t('执行失败', 'Failed');
  return (
    <details>
      <summary>
        <Status ok={false}>{reason}</Status>
      </summary>
      <span className="yk-resource-muted">{t('错误代码', 'Error code')} · </span>
      <span className="yk-resource-value">{row.errorCode}</span>
    </details>
  );
}

export function Tasks(props: BaseProps) {
  const [history, show] = useState(false);
  const t = props.text;
  const selector = (
    <Segmented
      aria-label={t('任务视图', 'Task view')}
      value={history ? 'history' : 'plan'}
      onChange={(key) => show(key === 'history')}
      options={[
        { value: 'plan', label: t('任务计划', 'Schedules') },
        { value: 'history', label: t('执行记录', 'Run history') },
      ]}
    />
  );
  return history ? <History {...props} selector={selector} /> : <Schedule {...props} selector={selector} />;
}

type ListProps = BaseProps & { selector: ReactNode };

function History({ client, text: t, selector }: ListProps) {
  const rows = useRows(useCallback((page: Page) => client.runs(page), [client]));
  return (
    <>
      <Flex align="center" justify="space-between" gap="small" wrap>
        {selector}
        <Refresh text={t} state={rows} />
      </Flex>
      <Rows<Run>
        text={t}
        state={rows}
        rowKey={(row) => row.id}
        columns={[
          [t('任务', 'Task'), (row) => taskName(row.taskKey, t)],
          [t('执行结果', 'Result'), (row) => outcome(row, t)],
          [t('开始时间', 'Started'), (row) => date(row.startedAt), 172],
          [t('结束时间', 'Ended'), (row) => date(row.endedAt), 172],
          [t('处理数量', 'Processed'), (row) => row.processed, 106],
        ]}
      />
    </>
  );
}

function Schedule({ client, text: t, selector }: ListProps) {
  const rows = useRows(useCallback((page: Page) => client.tasks(page), [client]));
  const [editor, setEditor] = useState<Task>();
  const [target, setTarget] = useState<Task>();
  const [notice, setNotice] = useState(false);
  const now = t('提前执行', 'Run now');
  return (
    <>
      <Flex align="center" justify="space-between" gap="small" wrap>
        {selector}
        <Refresh text={t} state={rows} />
      </Flex>
      {notice && (
        <Alert
          type="success"
          closable
          onClose={() => setNotice(false)}
          title={t('已安排提前执行，结果见执行记录', 'Scheduled. Check run history for the result.')}
        />
      )}
      <Rows<Task>
        text={t}
        state={rows}
        rowKey={(row) => row.key}
        columns={[
          [t('任务', 'Task'), (row) => taskName(row.key, t)],
          [t('状态', 'Status'), (row) => status(row.state, t), 110],
          [t('执行间隔', 'Interval'), (row) => duration(row.intervalSeconds, t)],
          [t('下次执行', 'Next run'), (row) => (row.enabled ? date(row.nextAt) : '—'), 176],
        ]}
        actions={(row) => (
          <Flex gap="small" wrap>
            <Button
              size="small"
              onClick={() => {
                setNotice(false);
                setEditor(row);
              }}
            >
              {t('设置', 'Edit')}
            </Button>
            <Button
              size="small"
              disabled={!row.enabled || row.state === 'running'}
              onClick={() => {
                setNotice(false);
                setTarget(row);
              }}
            >
              {now}
            </Button>
          </Flex>
        )}
      />
      {editor && (
        <TaskEditor
          text={t}
          client={client}
          task={editor}
          close={() => setEditor(undefined)}
          saved={() => {
            setEditor(undefined);
            rows.refresh();
          }}
        />
      )}
      {target && (
        <Confirm
          text={t}
          title={t('提前执行这个任务？', 'Run this task early?')}
          content={taskName(target.key, t)}
          onCancel={() => setTarget(undefined)}
          onConfirm={async () => {
            await client.schedule(target.key, { revision: target.revision });
            setTarget(undefined);
            setNotice(true);
            rows.refresh();
          }}
        />
      )}
    </>
  );
}

function TaskEditor({
  client,
  task,
  text: t,
  close,
  saved,
}: BaseProps & {
  task: Task;
  close(): void;
  saved(): void;
}) {
  const [seconds, setSeconds] = useState<number | null>(task.intervalSeconds);
  const [enabled, enable] = useState(task.enabled);
  const action = useAction();
  const invalid = seconds == null || !Number.isInteger(seconds) || seconds < 5 || seconds > 2592000;
  const unchanged = enabled === task.enabled && seconds === task.intervalSeconds;
  const interval = t('执行间隔（秒）', 'Interval (seconds)');
  const toggle = t('启用任务', 'Enable task');
  function save() {
    if (invalid || unchanged || action.busy) return;
    void action.run(async () => {
      await client.configureTask(task.key, { intervalSeconds: seconds, enabled, revision: task.revision });
      saved();
    });
  }
  return (
    <Drawer
      open
      size="min(100%, 420px)"
      title={taskName(task.key, t)}
      onClose={() => {
        if (!action.busy) close();
      }}
      footer={
        <Flex gap="small" justify="end">
          <Button disabled={action.busy} onClick={close}>
            {t('取消', 'Cancel')}
          </Button>
          <Button type="primary" loading={action.busy} disabled={invalid || unchanged} onClick={save}>
            {t('保存', 'Save')}
          </Button>
        </Flex>
      }
    >
      <Flex vertical gap="middle">
        <Flex justify="space-between" align="center">
          {toggle}
          <Switch aria-label={toggle} disabled={action.busy} checked={enabled} onChange={enable} />
        </Flex>
        <Flex vertical gap="small">
          {interval}
          <InputNumber
            aria-label={interval}
            style={{ width: '100%' }}
            disabled={action.busy}
            precision={0}
            min={5}
            max={2592000}
            changeOnBlur={false}
            status={invalid ? 'error' : undefined}
            value={seconds}
            onChange={setSeconds}
          />
          <span>
            {t(
              '5 秒至 30 天。保存后重新计时。',
              'Use 5 seconds to 30 days. The interval restarts when saved.',
            )}
          </span>
        </Flex>
        <Failure error={action.error} text={t} />
      </Flex>
    </Drawer>
  );
}
