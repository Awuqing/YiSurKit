import { Alert, Button, Flex, Input, Switch } from 'antd';
import dayjs from 'dayjs';
import { useCallback, useEffect, useState, type ReactNode } from 'react';
import type { LoginEvent, LoginQuery, Page } from '../../../sdk/typescript/src';
import {
  bytes,
  date,
  Failure,
  Refresh,
  Rows,
  Status,
  useData,
  useRows,
  type BaseProps,
  type Text,
} from './shared';

function uptime(seconds: number, t: Text) {
  const d = Math.floor(seconds / 86400);
  const h = Math.floor(seconds / 3600) % 24;
  const m = Math.floor(seconds / 60) % 60;
  return (
    (d ? d + t(' 天 ', ' d ') : '') +
    (d || h ? h + t(' 小时 ', ' h ') : '') +
    (d || h || m ? m + t(' 分钟', ' min') : seconds + t(' 秒', ' s'))
  );
}

function Metrics({
  name,
  status,
  entries,
}: {
  name: string;
  status?: ReactNode;
  entries: [string, ReactNode][];
}) {
  return (
    <section className="yk-resource-metrics" aria-label={name}>
      <Flex gap="small" wrap align="center" justify="space-between">
        <span>{name}</span>
        {status}
      </Flex>
      <dl>
        {entries.map(([label, value]) => (
          <div key={label}>
            <dt>{label}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
    </section>
  );
}

export function Monitor({ client, text: t }: BaseProps) {
  const state = useData(useCallback(() => client.monitor(), [client]));
  const [auto, setAuto] = useState(false);
  const { data, refresh, error, busy } = state;
  useEffect(() => {
    if (!auto || busy || error) return;
    const id = window.setInterval(() => {
      if (document.visibilityState === 'visible') refresh();
    }, 30000);
    return () => window.clearInterval(id);
  }, [auto, busy, error, refresh]);
  const autoLabel = t('每 30 秒刷新', 'Every 30 seconds');
  const online = (ok: boolean) => (
    <Status ok={ok}>{ok ? t('正常', 'Healthy') : t('不可用', 'Unavailable')}</Status>
  );
  const ms = (value: number) => value + ' ms';
  return (
    <>
      <div className="yk-resource-toolbar">
        {data && (
          <span className="yk-resource-muted">
            {t('采样时间', 'Sampled')} {date(data.now)}
          </span>
        )}
        <Flex className="yk-resource-end" align="center" gap="small">
          <Switch size="small" aria-label={autoLabel} checked={auto} onChange={setAuto} />
          <span>{autoLabel}</span>
          <Refresh text={t} state={state} />
        </Flex>
      </div>
      <Failure error={error} text={t} retry={refresh} />
      {data && (
        <div className="yk-resource-monitor">
          <Metrics
            name={t('接口请求', 'API requests')}
            status={t('近 5 分钟', 'Last 5 minutes')}
            entries={[
              [t('请求数', 'Requests'), data.api.requests],
              [t('服务错误（5xx）', 'Server errors (5xx)'), data.api.failures],
              [t('平均耗时', 'Average latency'), data.api.requests ? ms(data.api.averageMs) : '—'],
              [t('最长耗时', 'Longest request'), data.api.requests ? ms(data.api.longestMs) : '—'],
            ]}
          />
          <Metrics
            name={t('服务进程', 'Service')}
            entries={[
              [t('运行时长', 'Uptime'), uptime(Math.max(0, data.now - data.startedAt), t)],
              [t('协程数', 'Goroutines'), data.goroutines],
              [t('堆内存', 'Heap'), bytes(data.heapBytes)],
              [
                t('文件存储', 'File storage'),
                data.storage === 'local' ? t('本地', 'Local') : data.storage || '—',
              ],
            ]}
          />
          <Metrics
            name={t('数据库', 'Database')}
            status={online(data.database.reachable)}
            entries={[
              [t('探测耗时', 'Probe latency'), ms(data.database.latencyMs)],
              [t('使用中 / 已连接', 'In use / open'), data.database.inUse + ' / ' + data.database.open],
              [t('连接上限', 'Connection limit'), data.database.maxOpen || t('不限', 'Unlimited')],
              [t('累计等待次数', 'Total waits'), data.database.waitCount],
            ]}
          />
          <Metrics
            name={
              t('缓存', 'Cache') +
              ' · ' +
              (data.cache.backend === 'local' ? t('本地', 'Local') : data.cache.backend)
            }
            status={online(data.cache.healthy)}
            entries={[
              [t('探测耗时', 'Probe latency'), ms(data.cache.latencyMs)],
              [t('命中 / 未命中', 'Hits / misses'), data.cache.hits + ' / ' + data.cache.misses],
              [t('写入 / 错误', 'Writes / errors'), data.cache.writes + ' / ' + data.cache.errors],
              [t('限流通过 / 拒绝', 'Allowed / denied'), data.cache.allowed + ' / ' + data.cache.denied],
              data.cache.backend === 'local'
                ? [t('缓存项', 'Entries'), data.cache.entries]
                : [
                    t('连接 / 空闲', 'Connections / idle'),
                    data.cache.connections + ' / ' + data.cache.idle,
                  ],
            ]}
          />
        </div>
      )}
    </>
  );
}

export function Logins({ client, text: t }: BaseProps) {
  const [user, setUser] = useState('');
  const [request, setRequest] = useState('');
  const [from, setFrom] = useState('');
  const [to, setTo] = useState('');
  const [invalid, setInvalid] = useState(false);
  const [filters, setFilters] = useState<LoginQuery>({});
  const rows = useRows(
    useCallback((page: Page) => client.logins({ ...page, ...filters }), [client, filters]),
  );
  const userLabel = t('用户 ID', 'User ID');
  const requestLabel = t('请求 ID', 'Request ID');
  function search() {
    if (from && to && from > to) {
      setInvalid(true);
      return;
    }
    setInvalid(false);
    rows.change(1);
    setFilters({
      userId: user.trim() || undefined,
      requestId: request.trim() || undefined,
      createdFrom: from ? Math.max(0, dayjs(from).startOf('day').unix()) : undefined,
      createdTo: to ? dayjs(to).add(1, 'day').startOf('day').unix() : undefined,
    });
  }
  function reset() {
    setUser('');
    setRequest('');
    setFrom('');
    setTo('');
    setInvalid(false);
    rows.change(1);
    setFilters({});
  }
  return (
    <>
      <form
        className="yk-resource-toolbar"
        onSubmit={(event) => {
          event.preventDefault();
          search();
        }}
      >
        <Input
          value={user}
          onChange={(e) => setUser(e.target.value)}
          maxLength={64}
          placeholder={userLabel}
          aria-label={userLabel}
          allowClear
        />
        <Input
          value={request}
          onChange={(e) => setRequest(e.target.value)}
          maxLength={64}
          placeholder={requestLabel}
          aria-label={requestLabel}
          allowClear
        />
        <div className="yk-resource-dates">
          <Input
            type="date"
            value={from}
            min="1970-01-01"
            aria-label={t('开始日期', 'Start date')}
            onChange={(e) => setFrom(e.target.value)}
          />
          <span>{t('至', 'to')}</span>
          <Input
            type="date"
            value={to}
            min="1970-01-01"
            aria-label={t('结束日期', 'End date')}
            onChange={(e) => setTo(e.target.value)}
          />
        </div>
        <Button type="primary" htmlType="submit" loading={rows.busy}>
          {t('查询', 'Search')}
        </Button>
        <Button onClick={reset}>{t('重置', 'Reset')}</Button>
        <div className="yk-resource-end">
          <Refresh text={t} state={rows} />
        </div>
      </form>
      {invalid && (
        <Alert
          type="error"
          title={t('结束日期不能早于开始日期', 'End date must not precede start date.')}
        />
      )}
      <Rows<LoginEvent>
        state={rows}
        text={t}
        rowKey={(row) => row.id}
        columns={[
          [t('登录时间', 'Sign-in time'), (row) => date(row.createdAt), 174],
          [userLabel, (row) => row.userId || '—'],
          [
            t('登录方式', 'Method'),
            (row) =>
              row.method === 'sms'
                ? t('短信', 'SMS')
                : row.method === 'account'
                ? t('账号密码', 'Password')
                : row.method,
            110,
          ],
          [
            t('结果', 'Result'),
            (row) => (
              <Status ok={row.result === 'success'}>
                {row.result === 'success'
                  ? t('成功', 'Success')
                  : row.result === 'failed'
                  ? t('失败', 'Failed')
                  : row.result}
              </Status>
            ),
            104,
          ],
          [t('客户端', 'Client'), (row) => row.client || '—'],
          [requestLabel, (row) => row.requestId || '—'],
        ]}
      />
    </>
  );
}
