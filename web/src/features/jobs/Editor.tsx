import { useState } from 'react';
import { Alert, Button, DatePicker, Drawer, Form, Input, InputNumber, Select, Space, Switch } from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { newKey, type EventJob, type EventMetadata, type JobOverview, type JobSchedule, type JobSpec, type JobTimes } from '../../../../sdk/typescript/src';
import type { FeatureProps } from '../shared';
import { date, keyRules, tr, useAction } from '../../system/shared';

export type EditorState = 'submit' | 'schedule' | JobSchedule | { copy: JobSpec }
  | { events: EventMetadata[]; binding?: EventJob };
type Draft = Omit<JobSchedule, 'at' | 'spec'> & JobSpec & {
  at?: Dayjs;
  event?: string;
  parameters: Record<string, string | number | boolean>;
};

export default function Editor({ current, lang, call, overview, close, saved }: {
  current: EditorState;
  lang: FeatureProps['lang'];
  call: FeatureProps['call'];
  overview: JobOverview;
  close(): void;
  saved(): void;
}) {
  const t = tr(lang);
  const old = typeof current === 'object' && 'kind' in current ? current : undefined;
  const source = typeof current === 'object' && 'events' in current ? current : undefined;
  const binding = source?.binding;
  const copy = typeof current === 'object' && 'copy' in current ? current.copy : undefined;
  const scheduled = current === 'schedule' || !!old;
  const spec = old?.spec ?? binding?.spec ?? copy;
  const [times, setTimes] = useState<number[]>([]);
  const [form] = Form.useForm<Draft>();
  const { busy, run } = useAction(lang);
  const [idempotencyKey] = useState(newKey);
  const key = Form.useWatch('method', form);
  const method = overview.methods.find((v) => v.key === key);
  const kind = Form.useWatch('kind', form);
  const overlap = Form.useWatch('overlap', form);
  const required = { required: true, message: t('请填写此项', 'Required') };
  const number = (name: keyof Draft, label: string, min: number, max: number) => (
    <Form.Item name={name} label={label} rules={[required]}>
      <InputNumber min={min} max={max} precision={0} />
    </Form.Item>
  );
  const preview = () => void run(async () => {
    const v = form.getFieldsValue();
    const next = await call<JobTimes>('/v1/jobs/preview', {
      kind: v.kind, timezone: v.timezone || 'UTC', expression: v.expression || '',
      at: v.at?.unix() ?? 0, intervalSeconds: v.intervalSeconds ?? 0,
    });
    setTimes(next.times);
  });
  const save = (v: Draft) => void run(async () => {
    const spec: JobSpec = {
      method: v.method, arguments: JSON.stringify(v.parameters ?? {}), queue: v.queue, priority: v.priority,
      timeoutSeconds: v.timeoutSeconds, waitSeconds: v.waitSeconds, retries: v.retries, retrySeconds: v.retrySeconds,
      backoff: v.backoff, retentionSeconds: v.retentionSeconds, node: v.node ?? '',
      waitPolicy: v.waitPolicy, timeoutPolicy: v.timeoutPolicy,
    };
    if (source) {
      const event = source.events.find((o) => o.name === v.event);
      if (!event) throw new Error(t('请选择已登记的事件', 'Select a registered event'));
      await call('/v1/events/jobs', {
        key: v.key, event: event.name, version: event.version, enabled: true,
        spec, revision: binding?.revision ?? 0,
      }, 'PUT');
    } else if (scheduled) {
      await call('/v1/jobs/schedules/' + encodeURIComponent(v.key), {
        key: v.key, name: v.name, kind: v.kind, expression: v.expression ?? '',
        timezone: v.timezone ?? 'UTC', intervalSeconds: v.intervalSeconds ?? 0,
        at: v.at?.unix() ?? 0, overlap: v.overlap, missed: v.missed, enabled: v.enabled,
        parallelism: v.parallelism ?? 1, spec, revision: old?.revision ?? 0,
      }, 'PUT');
    } else {
      await call('/v1/jobs/queue', { spec, idempotencyKey });
    }
    saved();
  }, source ? t('已保存并启用订阅', 'Subscription enabled') : scheduled ? t('已保存调度', 'Schedule saved') : t('任务已入队', 'Job queued'));
  return (
    <Drawer
      open size="large" closable={!busy} mask={{ closable: !busy }} onClose={close}
      title={source ? t('订阅事件并触发任务', 'Run a job for each event') : scheduled ? old ? t('编辑调度', 'Edit schedule') : t('创建调度', 'Create schedule') : t('提交任务', 'Submit job')}
      extra={
        <Space>
          <Button disabled={busy} onClick={close}>{t('取消', 'Cancel')}</Button>
          <Button type="primary" loading={busy} onClick={() => form.submit()}>
            {source ? t('保存并启用', 'Save and enable') : scheduled ? t('保存', 'Save') : t('提交', 'Submit')}
          </Button>
        </Space>
      }
    >
      {copy && <Alert showIcon type="warning" title={t(
        '将使用新的幂等键创建任务。请确认可以再次执行业务操作。',
        'This creates a new job with a new idempotency key. Confirm it is safe to repeat.',
      )} />}
      <Form<Draft>
        onValuesChange={() => setTimes([])}
        layout="vertical" disabled={busy} form={form} preserve={false} onFinish={save}
        initialValues={{
          enabled: true, kind: 'interval', intervalSeconds: 300, timezone: 'Asia/Shanghai',
          expression: '0 9 * * *', overlap: 'queue', missed: 'once', parallelism: 1,
          method: overview.methods[0]?.key, queue: 'default', priority: 50, retries: 0,
          waitPolicy: 'fail', timeoutPolicy: 'retry',
          retrySeconds: 30, backoff: 'constant', waitSeconds: 86400, timeoutSeconds: 300, retentionSeconds: 86400,
          ...old, ...spec, key: binding?.key ?? old?.key, event: binding?.event,
          at: old?.at ? dayjs.unix(old.at) : undefined,
          parameters: JSON.parse(spec?.arguments || '{}'), node: spec?.node || undefined,
        }}
      >
        <div className="yk-fields">
          {source && <>
            <Form.Item label={t('订阅标识', 'Binding key')} name="key" rules={[required, ...keyRules(lang)]}>
              <Input disabled={!!binding || busy} maxLength={63} placeholder="ticket_summary" />
            </Form.Item>
            <Form.Item label={t('业务事件', 'Event')} name="event" rules={[required]}>
              <Select disabled={!!binding || busy} options={source.events.map((o) => ({
                value: o.name, label: o.title + ' · ' + o.name + ' v' + o.version,
              }))} showSearch={{ optionFilterProp: 'label' }} />
            </Form.Item>
            <div className="yk-wide yk-muted">{t(
              '按当前事件版本订阅。保存后，旧配置中尚未投递的事件会跳过，已入队的任务不受影响。',
              'A new revision skips pending deliveries from the previous binding. Already queued jobs continue.',
            )}</div>
          </>}
          {scheduled && (
            <>
              <Form.Item label={t('调度标识', 'Schedule key')} name="key" rules={[required, ...keyRules(lang)]}>
                <Input disabled={!!old || busy} maxLength={63} placeholder="daily_summary" />
              </Form.Item>
              <Form.Item label={t('调度名称', 'Schedule name')} name="name" rules={[required]}>
                <Input maxLength={50} />
              </Form.Item>
            </>
          )}
          <Form.Item name="method" label={t('注册方法', 'Method')} rules={[required]} className="yk-wide"
            extra={method?.description}>
            <Select options={overview.methods.map((m) => ({ value: m.key, label: m.name + ' · ' + m.key }))}
              onChange={() => form.setFieldValue('parameters', {})} />
          </Form.Item>
          {method?.parameters.map((param) => (
            <Form.Item key={method.key + '/' + param.name} name={['parameters', param.name]}
              label={param.name} extra={param.description}
              rules={param.required && param.kind !== 'boolean' ? [required] : []}
              valuePropName={param.kind === 'boolean' ? 'checked' : 'value'}
              initialValue={param.kind === 'boolean' ? false : undefined}
            >
              {param.kind === 'boolean' ? <Switch /> :
                param.kind === 'integer' ? <InputNumber min={Number.MIN_SAFE_INTEGER} max={Number.MAX_SAFE_INTEGER} precision={0} /> :
                <Input maxLength={512} />}
            </Form.Item>
          ))}
          {scheduled && (
            <>
              <Form.Item label={t('调度方式', 'Schedule')} name="kind" rules={[required]}>
                <Select options={[
                  { value: 'interval', label: t('固定间隔', 'Interval') },
                  { value: 'cron', label: t('周期性 Cron', 'Recurring cron') },
                  { value: 'once', label: t('指定时间', 'Once') },
                ]} />
              </Form.Item>
              <Form.Item label={t('启用调度', 'Enabled')} name="enabled" valuePropName="checked"><Switch /></Form.Item>
              {kind === 'interval' && number('intervalSeconds', t('间隔秒数', 'Interval in seconds'), 5, 31536000)}
              {kind === 'cron' && (
                <>
                  <Form.Item name="expression" label="Cron" rules={[required]}
                    extra={t('分 时 日 月 周，例如 0 9 * * 1-5', 'Minute hour day month weekday, e.g. 0 9 * * 1-5')}>
                    <Input maxLength={160} placeholder="0 9 * * 1-5" />
                  </Form.Item>
                  <Form.Item name="timezone" label={t('时区', 'Time zone')} rules={[required]}>
                    <Input placeholder="Asia/Shanghai" maxLength={64} />
                  </Form.Item>
                </>
              )}
              {kind === 'once' && (
                <Form.Item name="at" label={t('执行时间（设备本地时间）', 'Start time (local)')} rules={[required]}>
                  <DatePicker showTime />
                </Form.Item>
              )}
              <div className="yk-wide">
                <Button onClick={preview}>{t('预览执行时间', 'Preview start times')}</Button>
                {times.length > 0 && <div className="yk-muted">
                  {t('预计触发时间（设备本地时间）', 'Upcoming runs (local time)')}
                  {times.map((v) => <div key={v}>{date(v, lang)}</div>)}
                </div>}
              </div>
              <Form.Item name="overlap" label={t('上次任务未结束时', 'Overlap')} rules={[required]}>
                <Select options={[
                  { value: 'queue', label: t('排队等待', 'Queue') },
                  { value: 'skip', label: t('跳过本次', 'Skip') },
                  { value: 'parallel', label: t('允许并行', 'Allow parallel runs') },
                ]} />
              </Form.Item>
              {overlap === 'parallel' && number('parallelism', t('计划并发上限', 'Parallel runs'), 1, overview.maximum)}
              <Form.Item name="missed" label={t('错过执行时间时', 'Missed runs')} rules={[required]}>
                <Select options={[
                  { value: 'once', label: t('补执行一次', 'Run once') },
                  { value: 'all', label: t('按顺序补发', 'Catch up') },
                  { value: 'skip', label: t('跳过', 'Skip') },
                ]} />
              </Form.Item>
            </>
          )}
          <Form.Item name="queue" label={t('队列', 'Queue')} rules={[required, ...keyRules(lang)]}>
            <Input maxLength={63} />
          </Form.Item>
          {number('priority', t('优先级（100 最高）', 'Priority (100 highest)'), 0, 100)}
          <Form.Item name="node" label={t('首选执行节点', 'Preferred worker')} className="yk-wide">
            <Select allowClear placeholder={t('自动分配', 'Automatic')}
              options={overview.nodes.map((n) => ({ value: n.id, label: n.id }))} />
          </Form.Item>
          {number('waitSeconds', t('等待超时（秒）', 'Queue timeout (s)'), 1, 2592000)}
          {number('timeoutSeconds', t('执行超时（秒）', 'Execution timeout (s)'), 1, 86400)}
          {(['waitPolicy', 'timeoutPolicy'] as const).map((field) => (
            <Form.Item key={field} name={field} rules={[required]}
              label={field === 'waitPolicy' ? t('等待超时后', 'Queue timeout action') : t('执行超时后', 'Execution timeout action')}>
              <Select options={[
                { value: 'fail', label: t('终止并记录超时', 'Stop and mark as timed out') },
                { value: 'retry', label: t('按剩余次数退避重试', 'Retry with remaining budget') },
              ]} />
            </Form.Item>
          ))}
          <div className="yk-wide yk-muted">{t('失败和超时共用重试次数。设为 0 时仅可手动重试。', 'Errors and timeouts share a retry budget. Set it to 0 for manual retries only.')}</div>
          {number('retries', t('最多重试次数', 'Maximum retries'), 0, 20)}
          {number('retrySeconds', t('重试间隔（秒）', 'Retry interval (s)'), 1, 86400)}
          <Form.Item name="backoff" label={t('退避策略', 'Retry backoff')} rules={[required]}>
            <Select options={[
              { value: 'constant', label: t('固定间隔', 'Constant') },
              { value: 'exponential', label: t('指数退避', 'Exponential') },
            ]} />
          </Form.Item>
          {number('retentionSeconds', t('结果有效期（秒）', 'Result lifetime (s)'), 60, 31536000)}
        </div>
        <Alert type="info" showIcon title={t(
          '任务参数会保存在执行记录中，请勿填写密码或密钥。',
          'Arguments are recorded. Keep credentials out of job parameters.',
        )} />
      </Form>
    </Drawer>
  );
}
