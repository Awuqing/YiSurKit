import { useCallback, useEffect, useRef, useState } from 'react';
import {
  Alert, Button, Checkbox, Flex, Form, Input, InputNumber, Modal, Popconfirm,
  Select, Space, Tag, Tabs,
} from 'antd';
import {
  newKey, type JobDetail, type JobItem, type JobItems, type JobOverview,
  type JobSchedule, type JobSchedules,
} from '../../../../sdk/typescript/src';
import { basePath, type FeatureProps } from '../shared';
import {
  date, describe, Identifier, LoadError, pageSize, Rows, tr, useAction,
} from '../../system/shared';
import { Detail, phase, phases, progress } from './Detail';
import Routing from './Routing';
import Editor, { type EditorState } from './Editor';

function useChanges() {
  const [count, setCount] = useState(0);
  const reload = useCallback(() => setCount((v) => v + 1), []);
  useEffect(() => {
    let last = '';
    // 节点心跳不改变任务序号，连接正常时仍刷新在线状态。
    let live = false;
    let timer = window.setInterval(reload, 8000);
    if (basePath || !window.EventSource) return () => window.clearInterval(timer);
    const source = new EventSource('/v1/jobs/events');
    source.onmessage = (event) => {
      if (!live) {
        live = true;
        window.clearInterval(timer);
        timer = window.setInterval(reload, 20000);
      }
      if (last !== event.data) reload();
      last = event.data;
    };
    source.onerror = () => {
      if (!live) return;
      live = false;
      window.clearInterval(timer);
      timer = window.setInterval(reload, 8000);
    };
    return () => { source.close(); window.clearInterval(timer); };
  }, [reload]);
  return { count, reload };
}

// 推送刷新保留当前页，筛选条件变化时立即隐藏原结果。
function useLive<T>({ call, lang }: FeatureProps, path: string, generation: number) {
  const [result, setResult] = useState<{ key: string; value?: T; error?: string }>();
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    if (!path) return;
    let active = true;
    void call<T>(path).then(
      (value) => { if (active) setResult({ key: path, value }); },
      (error) => { if (active) setResult({ key: path, error: describe(error, lang) }); },
    );
    return () => { active = false; };
  }, [path, generation, call, retry, lang]);
  return {
    data: result?.key === path ? result.value : undefined,
    error: result?.key === path ? result.error : undefined,
    loading: result?.key !== path, reload: () => setRetry((n) => n + 1),
  };
}

const statesFor: Record<string, string[]> = {
  pause: ['queued', 'running'], resume: ['paused'], cancel: ['queued', 'running', 'paused', 'pausing'],
  retry: ['failed', 'timed_out', 'cancelled'],
};

function Concurrency({ overview, lang, call, close, saved }: {
  overview: JobOverview;
  lang: FeatureProps['lang'];
  call: FeatureProps['call'];
  close(): void;
  saved(): void;
}) {
  const t = tr(lang);
  const { busy, run } = useAction(lang);
  const [initial] = useState(overview.concurrency);
  const [form] = Form.useForm<{ limit: number }>();
  return (
    <Modal open onCancel={close} onOk={() => form.submit()} confirmLoading={busy}
      title={t('设置并发上限', 'Concurrency limit')}>
      <Form form={form} layout="vertical" initialValues={initial}
        onFinish={({ limit }) => void run(async () => {
          await call('/v1/jobs/concurrency', { revision: initial.revision, limit }, 'PUT');
          saved();
        })}>
        <Form.Item label={t('所有节点合计', 'Across all workers')} name="limit" rules={[{ required: true }]}
          extra={t('降低上限不会中断已经运行的任务。', 'Running jobs continue when the limit is lowered.')}>
          <InputNumber min={1} max={overview.maximum} precision={0} />
        </Form.Item>
      </Form>
    </Modal>
  );
}

export default function Jobs(props: FeatureProps) {
  const { call, lang, can, client } = props;
  const t = tr(lang);
  const { busy, run } = useAction(lang);
  const { count, reload } = useChanges();
  const [tab, setTab] = useState('queue');
  const [edit, setEdit] = useState<EditorState>();
  const [tuning, setTuning] = useState(false);
  const [selected, setSelected] = useState<string[]>([]);
  const [view, setView] = useState('');
  const [routing, setRouting] = useState<JobItem>();
  const linked = props.params?.get('id');
  useEffect(() => { setView(linked && /^[a-f0-9]{32}$/.test(linked) ? linked : ''); }, [linked]);
  const [schedulePage, setSchedulePage] = useState(1);
  const [q, setQuery] = useState({ state: '', queue: '', method: '', source: '', schedule: '', page: 1 });
  const triggerKeys = useRef(new Map<string, string>());
  const overview = useLive<JobOverview>(props, '/v1/jobs/overview', count);
  const info = overview.data;
  const params = new URLSearchParams({ offset: String((q.page - 1) * pageSize), limit: String(pageSize) });
  if (q.state) params.set('state', q.state);
  if (q.method) params.set('method', q.method);
  if (q.queue) params.set('queue', q.queue);
  if (q.source) params.set('source', q.source);
  if (q.schedule) params.set('schedule', q.schedule);
  const queue = useLive<JobItems>(props, tab === 'queue' ? '/v1/jobs/queue?' + params.toString() : '', count);
  const schedules = useLive<JobSchedules>(props, tab === 'schedules' ?
    '/v1/jobs/schedules?offset=' + (schedulePage - 1) * pageSize + '&limit=' + pageSize : '', count);
  const detail = useLive<JobDetail>(props, view ? '/v1/jobs/queue/' + view : '', count);
  const manage = can('jobs.manage');
  const execute = can('jobs.execute');
  const control = can('jobs.control');
  const selectedRows = (queue.data?.items ?? []).filter((j) => selected.includes(j.id));
  const methods = info?.methods ?? [];
  const method = (key: string) => methods.find((m) => m.key === key)?.name ?? key;
  const refreshed = () => { setEdit(undefined); setTuning(false); setRouting(undefined); setSelected([]); reload(); };
  function filter(changes: Partial<typeof q>) {
    setSelected([]);
    setQuery({ ...q, page: 1, ...changes });
  }
  function controlJobs(action: string) {
    return run(async () => {
      try {
        await call('/v1/jobs/control', { action, targets: selectedRows.map(({ id, revision }) => ({ id, revision })) });
        setSelected([]);
      } finally {
        reload();
      }
    });
  }
  const toggle = (j: JobItem) => (
    <Checkbox aria-label={t('选择任务 ', 'Select job ') + j.id} checked={selected.includes(j.id)}
      onChange={(ev) => setSelected(ev.target.checked ? [...selected, j.id] : selected.filter((id) => id !== j.id))} />
  );
  const inspect = (j: JobItem) => (
    <Space size={0} wrap>
      <Button type="link" onClick={() => setView(j.id)}>{t('执行记录', 'Details')}</Button>
      {control && ['queued', 'paused'].includes(j.state) && (
        <Button type="link" onClick={() => setRouting(j)}>{t('调整', 'Adjust')}</Button>
      )}
      {execute && j.state === 'succeeded' && (
        <Button type="link" onClick={() => setEdit({ copy: j.spec })}>{t('再次提交', 'Run again')}</Button>
      )}
    </Space>
  );
  const scheduleAction = (s: JobSchedule, action: 'toggle' | 'remove' | 'trigger') => run(async () => {
    const path = '/v1/jobs/schedules/' + s.key;
    if (action === 'trigger') {
      const idempotencyKey = triggerKeys.current.get(s.key) ?? newKey();
      triggerKeys.current.set(s.key, idempotencyKey);
      const job = await call<JobItem>(path + '/trigger', { idempotencyKey, revision: s.revision });
      triggerKeys.current.delete(s.key);
      setView(job.id);
    } else if (action === 'toggle') {
      await call(path, { ...s, enabled: !s.enabled }, 'PUT');
    } else {
      await call(path, { revision: s.revision }, 'DELETE');
      if (schedules.data?.items.length === 1 && schedulePage > 1) setSchedulePage(schedulePage - 1);
    }
    reload();
  });
  const scheduleButtons = (s: JobSchedule) => (
    <div className="yk-actions">
      <Button type="link" onClick={() => {
        filter({ schedule: s.key, method: '', state: '', source: '', queue: '' });
        setTab('queue');
      }}>{t('记录', 'History')}</Button>
      {execute && (
        <Button type="link" disabled={!s.enabled || busy} onClick={() => void scheduleAction(s, 'trigger')}>
          {t('立即执行', 'Run now')}
        </Button>
      )}
      {manage && (
        <>
          <Button type="link" disabled={busy} onClick={() => setEdit(s)}>{t('编辑', 'Edit')}</Button>
          <Button type="link" disabled={busy} onClick={() => void scheduleAction(s, 'toggle')}>
            {s.enabled ? t('停用', 'Disable') : t('启用', 'Enable')}
          </Button>
          <Popconfirm title={t('删除此调度？已入队任务和历史记录将保留。', 'Delete this schedule? Existing jobs and history will be kept.')}
            onConfirm={() => scheduleAction(s, 'remove')}>
            <Button type="link" danger disabled={busy}>{t('删除', 'Delete')}</Button>
          </Popconfirm>
        </>
      )}
    </div>
  );
  function scheduleRule(s: JobSchedule) {
    if (s.kind === 'once') return date(s.at, lang);
    if (s.kind === 'cron') return s.expression + ' · ' + s.timezone;
    return t('每 ' + s.intervalSeconds + ' 秒', 'Every ' + s.intervalSeconds + 's');
  }
  const metrics = info ? [
    [t('排队', 'Queued'), info.waiting],
    [t('执行中 / 上限', 'Running / limit'), info.running + ' / ' + info.concurrency.limit],
    [t('已暂停', 'Paused'), info.paused],
    [t('完成', 'Succeeded'), info.succeeded],
    [t('异常 / 超时', 'Failed / timed out'), info.failed + ' / ' + info.timedOut],
    [t('成功率', 'Success rate'), info.failed + info.succeeded + info.timedOut > 0 ? info.successRate / 100 + '%' : '—'],
    [t('平均耗时', 'Mean duration'), info.averageMs + ' ms'],
  ] : [];
  const actions: [string, string][] = [
    ['pause', t('暂停', 'Pause')], ['resume', t('继续', 'Resume')],
    ['retry', t('重新执行', 'Retry')], ['cancel', t('取消任务', 'Cancel jobs')],
  ];
  const batch = control && selectedRows.length > 0 && (
    <Flex wrap gap={8} align="center">
      <span>{t('已选 ', 'Selected ') + selectedRows.length}</span>
      {actions.map(([key, label]) => (
        <Popconfirm key={key} title={t('确认对所选任务执行「' + label + '」？', label + ' for all selected jobs?')}
          onConfirm={() => controlJobs(key)}>
          <Button danger={key === 'cancel'} disabled={busy || !selectedRows.every((j) => statesFor[key].includes(j.state))}>
            {label}
          </Button>
        </Popconfirm>
      ))}
    </Flex>
  );
  const taskList = (
    <div className="yk-stack">
      <div className="yk-toolbar">
        <Input.Search key={q.queue} defaultValue={q.queue} allowClear placeholder={t('队列名称', 'Queue name')} maxLength={63} style={{ width: 175 }}
          onSearch={(v) => filter({ queue: v.trim() })} />
        <Select style={{ width: 154 }} aria-label={t('任务状态', 'Status')} value={q.state}
          onChange={(state) => filter({ state })} options={[
            { value: '', label: t('全部状态', 'All statuses') },
            ...Object.entries(phases).filter(([k]) => k !== 'interrupted')
              .map(([value, names]) => ({ value, label: t(names[0], names[1]) })),
          ]} />
        <Select style={{ width: 140 }} aria-label={t('任务来源', 'Job source')} value={q.source}
          onChange={(source) => filter({ source })} options={[
            { value: '', label: t('全部来源', 'All sources') },
            { value: 'manual', label: t('手动', 'Manual') },
            { value: 'schedule', label: t('计划', 'Schedule') },
            { value: 'event', label: t('事件', 'Event') },
            { value: 'business', label: t('业务', 'Business') },
          ]} />
        <Select style={{ width: 172 }} aria-label={t('执行方法', 'Method')} value={q.method}
          onChange={(method) => filter({ method })} options={[
            { value: '', label: t('全部方法', 'All methods') },
            ...methods.map((m) => ({ value: m.key, label: m.name })),
          ]} />
        {execute && (
          <Button type="primary" className="yk-end" disabled={!methods.length} onClick={() => setEdit('submit')}>
            {t('提交任务', 'Submit job')}
          </Button>
        )}
      </div>
      {q.schedule && <div>
        <Tag closable onClose={() => filter({ schedule: '' })}>{t('调度 ', 'Schedule ') + q.schedule}</Tag>
      </div>}
      {batch}
      <LoadError request={queue} lang={lang} />
      <Rows<JobItem>
        lang={lang} loading={queue.loading} rows={queue.data?.items} rowKey={(j) => j.id}
        page={q.page} total={queue.data?.total} onChange={(page) => filter({ page })} width={1020}
        columns={[
          ...(control ? [{ title: t('选', 'Select'), render: (_: unknown, j: JobItem) => toggle(j), width: 58 }] : []),
          { title: t('方法 / 编号', 'Method / ID'), width: 190, render: (_, j) => (
            <div><div>{method(j.method)} · {j.source}</div><Identifier value={j.id} lang={lang} /></div>
          ) },
          { title: t('队列 / 优先级', 'Queue / Priority'), width: 150, render: (_, j) => j.spec.queue + ' · ' + j.spec.priority },
          { title: t('状态', 'Status'), width: 120, render: (_, j) => phase(j.state, lang) },
          { title: t('已处理 / 总数', 'Progress'), width: 165, render: (_, j) => progress(j, lang) },
          { title: t('执行节点', 'Worker'), width: 138, ellipsis: true, render: (_, j) => j.node || '—' },
          { title: t('入队时间', 'Queued'), width: 166, render: (_, j) => date(j.createdAt, lang) },
          { title: t('操作', 'Action'), render: (_, j) => inspect(j), width: 198 },
        ]}
        compact={(j) => (
          <>
            <Flex gap={8} align="center" wrap>{control && toggle(j)}{method(j.method)}{phase(j.state, lang)}</Flex>
            <span>{j.spec.queue} · {date(j.createdAt, lang)}</span>
            {progress(j, lang)}
            <Flex justify="space-between" align="center"><Identifier value={j.id} lang={lang} />{inspect(j)}</Flex>
          </>
        )}
      />
    </div>
  );
  const scheduleList = (
    <div className="yk-stack">
      {manage && <div><Button type="primary" disabled={!info} onClick={() => setEdit('schedule')}>{t('创建调度', 'Create schedule')}</Button></div>}
      <LoadError request={schedules} lang={lang} />
      <Rows<JobSchedule>
        lang={lang} loading={schedules.loading} rows={schedules.data?.items} rowKey={(s) => s.key}
        page={schedulePage} total={schedules.data?.total} onChange={setSchedulePage} width={1060}
        columns={[
          { title: t('调度名称', 'Schedule'), dataIndex: 'name', width: 150 },
          { title: t('方法', 'Method'), render: (_, s) => method(s.spec.method), width: 140 },
          { title: t('规则', 'Rule'), render: (_, s) => scheduleRule(s), width: 205 },
          { title: t('状态', 'Status'), render: (_, s) => s.enabled ? t('启用', 'Enabled') : t('停用', 'Disabled'), width: 90 },
          { title: t('上次触发 / 跳过次数', 'Last run / Skipped'), width: 180, render: (_, s) => date(s.lastAt, lang) + ' · ' + s.skipped },
          { title: t('下次执行', 'Next run'), render: (_, s) => date(s.nextAt, lang), width: 168 },
          { title: t('操作', 'Actions'), render: (_, s) => scheduleButtons(s), width: 382 },
        ]}
        compact={(s) => (
          <>
            <span>{s.name} · {method(s.spec.method)}</span>
            <span>{scheduleRule(s)}</span>
            <span>{t('上次触发 / 跳过次数 ', 'Last run / Skipped ') + date(s.lastAt, lang) + ' · ' + s.skipped}</span>
            <span>{s.enabled ? t('下次执行 ', 'Next ') + date(s.nextAt, lang) : t('已停用', 'Disabled')}</span>
            {scheduleButtons(s)}
          </>
        )}
      />
    </div>
  );
  return (
    <div className="yk-stack" style={{ gridTemplateColumns: 'minmax(0, 1fr)' }}>
      <LoadError request={overview} lang={lang} />
      <dl className="yn-overview">
        {metrics.map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}
      </dl>
      {info && (info.failed + info.timedOut > 0 || info.waiting > 0 && !info.nodes.length) && (
        <Alert showIcon type="warning"
          title={info.waiting > 0 && !info.nodes.length ?
            t('队列有积压，当前没有在线节点。', 'Jobs are waiting without an online worker.') :
            t('存在失败或超时任务，请查看执行记录。', 'Failed or timed-out jobs need review.')}
          action={<Button size="small" onClick={() => {
            setTab('queue');
            filter({ method: '', queue: '', source: '', schedule: '', state: !info.nodes.length && info.waiting ? 'queued' : info.failed ? 'failed' : 'timed_out' });
          }}>{t('查看', 'Review')}</Button>}
        />
      )}
      <Tabs style={{ minWidth: 0 }} activeKey={tab} onChange={setTab} tabBarExtraContent={<Button onClick={reload}>{t('刷新', 'Refresh')}</Button>}
        items={[
          { key: 'queue', label: t('任务队列', 'Queue'), children: taskList },
          { key: 'schedules', label: t('定时调度', 'Schedules'), children: scheduleList },
          { key: 'methods', label: t('注册方法', 'Methods'), children: (
            <div className="yk-stack">{methods.map((m) => (
              <section className="yk-choice" key={m.key}>
                <span>{m.name} · {m.key}</span><span className="yk-muted">{m.description}</span>
                {m.parameters.map((param) => (
                  <div key={param.name}>
                    <Tag>{param.kind}</Tag>{param.name} {param.required && t('（必填）', '(required)')} · {param.description}
                  </div>
                ))}
              </section>
            ))}</div>
          ) },
          { key: 'workers', label: t('执行节点', 'Workers'), children: (
            <div className="yk-stack">
              {manage && <div><Button onClick={() => setTuning(true)}>{t('设置并发上限', 'Set concurrency')}</Button></div>}
              {!info?.nodes.length && <span>{t('暂无活跃节点', 'No live workers')}</span>}
              {info?.nodes.map((n) => (
                <Space wrap key={n.id}>
                  <Identifier value={n.id} full lang={lang} />
                  <Tag color="blue">{t('执行中 ', 'Running ') + n.running}</Tag>
                  <span>{t('最近心跳 ', 'Last heartbeat ') + date(n.lastSeen, lang)}</span>
                </Space>
              ))}
            </div>
          ) },
        ]} />
      {edit && info && <Editor current={edit} call={call} lang={lang} overview={info} close={() => setEdit(undefined)} saved={refreshed} />}
      {routing && info && <Routing row={routing} overview={info} call={call} lang={lang} close={() => setRouting(undefined)} saved={refreshed} />}
      {tuning && info && <Concurrency overview={info} call={call} lang={lang} close={() => setTuning(false)} saved={refreshed} />}
      <LoadError request={detail} lang={lang} />
      {view && !detail.error && <Detail current={detail.data} client={client} lang={lang} can={can} close={() => setView('')} />}
    </div>
  );
}
