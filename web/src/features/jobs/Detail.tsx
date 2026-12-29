import { Alert, Button, Descriptions, Drawer, Flex, Progress, Spin, Tag } from 'antd';
import type { JobDetail, JobItem } from '../../../../sdk/typescript/src';
import type { FeatureProps } from '../shared';
import { date, Identifier, type Lang, tr, useAction } from '../../system/shared';

export const phases: Record<string, [string, string, string]> = {
  queued: ['等待中', 'Queued', 'blue'], running: ['执行中', 'Running', 'processing'],
  pausing: ['正在暂停', 'Pausing', 'orange'], paused: ['已暂停', 'Paused', 'orange'],
  cancelling: ['正在取消', 'Cancelling', 'orange'], cancelled: ['已取消', 'Cancelled', 'default'],
  failed: ['失败', 'Failed', 'red'], timed_out: ['超时', 'Timed out', 'red'],
  succeeded: ['已完成', 'Succeeded', 'green'], interrupted: ['中断', 'Interrupted', 'orange'],
};

export function phase(state: string, lang: Lang) {
  const item = phases[state];
  return item ? <Tag color={item[2]}>{tr(lang)(item[0], item[1])}</Tag> : state;
}

export function progress(row: JobItem, lang: Lang) {
  const t = tr(lang);
  const count = row.total ? row.processed + ' / ' + row.total : String(row.processed);
  return (
    <div style={{ minWidth: 130 }}>
      {row.total > 0 && (
        <Progress percent={Math.floor(100 * row.processed / row.total)} size="small" showInfo={false}
          status={['failed', 'timed_out'].includes(row.state) ? 'exception' : undefined} />
      )}
      <div className="yk-muted">
        {count}{row.total > 0 && row.total > row.processed
          ? t(' · 剩余 ', ' · Remaining ') + (row.total - row.processed) : ''}
      </div>
    </div>
  );
}

export function Detail({ current, lang, client, can, close }: {
  current?: JobDetail;
  lang: Lang;
  client: FeatureProps['client'];
  can: FeatureProps['can'];
  close(): void;
}) {
  const t = tr(lang);
  const { busy, run } = useAction(lang);
  const row = current?.job;
  const download = () => void run(async () => {
    if (!row?.fileId) return;
    const data = await client.download(row.fileId);
    const bytes = Uint8Array.from(atob(data.data), (v) => v.charCodeAt(0));
    if (bytes.length !== data.file.size) throw new Error('Invalid file size');
    const url = URL.createObjectURL(new Blob([bytes], { type: 'application/octet-stream' }));
    const a = document.createElement('a');
    a.download = data.file.name.replace(/[/\\]/g, '_');
    a.href = url;
    a.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 30000);
  });
  return (
    <Drawer open size="large" onClose={close} title={t('执行记录', 'Job details')}>
      {row && current ? (
        <div className="yk-stack">
          <Flex gap={8} wrap align="center">{phase(row.state, lang)}<Identifier value={row.id} lang={lang} full /></Flex>
          {progress(row, lang)}
          {row.errorCode && <Alert showIcon type="warning" title={row.errorCode} description={row.detail} />}
          <Descriptions size="small" bordered column={1}>
            <Descriptions.Item label={t('方法', 'Method')}>{row.method}</Descriptions.Item>
            <Descriptions.Item label={t('参数', 'Arguments')}><code>{row.spec.arguments}</code></Descriptions.Item>
            <Descriptions.Item label={t('来源', 'Source')}>{row.source} {row.schedule || row.event}</Descriptions.Item>
            {!!row.scheduleAt && <Descriptions.Item label={t('计划触发时间', 'Scheduled at')}>{date(row.scheduleAt, lang)}</Descriptions.Item>}
            {row.eventId && <Descriptions.Item label={t('事件编号', 'Event ID')}>
              {can('owner') ? <a href={'#/events?id=' + encodeURIComponent(row.eventId)}>{row.eventId}</a> : row.eventId}
              {row.eventVersion ? ' · v' + row.eventVersion : ''} {row.eventResource || ''}
            </Descriptions.Item>}
            {row.traceId && can('observability.diagnose') && <Descriptions.Item label="Trace ID">
              <a href={'#/observability?trace=' + row.traceId}>{row.traceId}</a>
            </Descriptions.Item>}
            <Descriptions.Item label={t('队列 / 优先级', 'Queue / Priority')}>{row.spec.queue} · {row.spec.priority}</Descriptions.Item>
            <Descriptions.Item label={t('执行节点', 'Worker')}>{row.node || '—'}</Descriptions.Item>
            <Descriptions.Item label={t('入队时间', 'Queued at')}>{date(row.createdAt, lang)}</Descriptions.Item>
            <Descriptions.Item label={t('最早可执行', 'Ready at')}>{date(row.readyAt, lang)}</Descriptions.Item>
            <Descriptions.Item label={t('等待截止时间', 'Queue deadline')}>{date(current.waitUntil, lang)}</Descriptions.Item>
            {!!row.waitTimeouts && <Descriptions.Item label={t('等待超时次数 / 最近一次', 'Queue timeouts / Latest')}>
              {row.waitTimeouts} · {date(row.lastWaitTimeout ?? 0, lang)}
            </Descriptions.Item>}
            <Descriptions.Item label={t('开始 / 结束', 'Start / End')}>{date(row.startedAt, lang)} – {date(row.endedAt, lang)}</Descriptions.Item>
            <Descriptions.Item label={t('累计执行耗时', 'Execution time')}>{current.durationMs} ms</Descriptions.Item>
            <Descriptions.Item label={t('执行超时 / 最多重试', 'Timeout / Retry limit')}>
              {row.spec.timeoutSeconds} s · {row.spec.retries} · {row.spec.retrySeconds} s · {row.spec.backoff}
            </Descriptions.Item>
            <Descriptions.Item label={t('执行结果', 'Result')}>
              {current.expired ? t('结果已过期', 'Result expired') : row.result || '—'}
              {row.fileId && can('files') && (
                <Button type="link" loading={busy} onClick={download}>{t('下载产物', 'Download')}</Button>
              )}
            </Descriptions.Item>
            <Descriptions.Item label={t('结果有效期至', 'Result expires')}>{date(row.expiresAt, lang)}</Descriptions.Item>
          </Descriptions>
          <span>{t('历次尝试', 'Attempts')}</span>
          {current.attempts.length === 0 && <span className="yk-muted">{t('尚未开始执行', 'No attempts yet')}</span>}
          {current.attempts.map((a) => (
            <section key={a.number} className="yk-choice">
              <Flex gap={6} wrap>#{a.number} {phase(a.state, lang)} <span>{a.node}</span></Flex>
              <div>{date(a.startedAt, lang)} – {date(a.endedAt, lang)} · {a.durationMs} ms</div>
              <span>{a.processed} / {a.total || '—'} {a.errorCode} {a.detail}</span>
            </section>
          ))}
        </div>
      ) : <Spin />}
    </Drawer>
  );
}
