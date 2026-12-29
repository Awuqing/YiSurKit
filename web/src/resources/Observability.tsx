import { Alert, Button, Flex, Input, Switch } from 'antd';
import dayjs from 'dayjs';
import { useCallback, useEffect, useState, type ReactNode } from 'react';
import type { LoginEvent, LoginQuery, Page } from '../../../sdk/typescript/src';
import {
  bytes,
  date,
  Failure,
  Reference,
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
  extra,
}: {
  name: string;
  extra?: false | [string, ReactNode][];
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
        {entries.concat(extra || []).map(([label, value]) => (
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
  const [expanded, setExpanded] = useState(false);
  const { data, refresh, error, busy } = state;
  useEffect(() => {
    if (!auto || busy || error) return;
    const id = window.setInterval(() => {
      if (document.visibilityState === 'visible') refresh();
    }, 30000);
    return () => window.clearInterval(id);
  }, [auto, busy, error, refresh]);
  const autoLabel = t('每 30 秒刷新', 'Refresh every 30 s');
  const online = (ok: boolean) => (
    <Status ok={ok}>{ok ? t('正常', 'Healthy') : t('不可用', 'Unavailable')}</Status>
  );
  const ms = (value: number) => value + ' ms';
  return (
    <>
      <div className="yk-resource-toolbar">
        {data && (
          <span className="yk-resource-muted">
            {t('更新于', 'Updated')} {date(data.now)}
          </span>
        )}
        <Flex className="yk-resource-end" align="center" gap="small" wrap>
          <Button type="link" size="small" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
            {expanded ? t('收起详情', 'Less detail') : t('更多指标', 'More metrics')}
          </Button>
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
              [t('请求总数', 'Total requests'), data.api.requests],
              [t('服务端错误', 'Server errors'), data.api.failures],
              [t('平均响应时间', 'Average response'), data.api.requests ? ms(data.api.averageMs) : '—'],
            ]}
            extra={
              expanded && [
                [t('最长响应时间', 'Slowest response'), data.api.requests ? ms(data.api.longestMs) : '—'],
                [t('错误统计范围', 'Errors counted'), 'HTTP 5xx'],
              ]
            }
          />
          <Metrics
            name={t('服务概况', 'Service overview')}
            entries={[
              [t('已运行', 'Uptime'), uptime(Math.max(0, data.now - data.startedAt), t)],
              [t('堆内存占用', 'Heap memory used'), bytes(data.heapBytes)],
              [
                t('文件存储', 'File storage'),
                data.storage === 'local' ? t('本地', 'Local') : data.storage || '—',
              ],
            ]}
            extra={
              expanded && [
                [t('启动时间', 'Started'), date(data.startedAt)],
                [t('协程数', 'Goroutines'), data.goroutines],
              ]
            }
          />
          <Metrics
            name={t('数据库', 'Database')}
            status={online(data.database.reachable)}
            entries={[
              [t('响应时间', 'Response time'), ms(data.database.latencyMs)],
              [t('使用中的连接', 'Connections in use'), data.database.inUse],
              [t('连接上限', 'Connection limit'), data.database.maxOpen || t('不限', 'Unlimited')],
            ]}
            extra={
              expanded && [
                [t('已建立的连接', 'Open connections'), data.database.open],
                [t('累计等待次数', 'Total waits'), data.database.waitCount],
              ]
            }
          />
          <Metrics
            name={
              data.cache.backend === 'local'
                ? t('本地缓存', 'Local cache')
                : data.cache.backend === 'redis'
                  ? t('Redis 缓存', 'Redis cache')
                  : t('缓存', 'Cache') + ' · ' + data.cache.backend
            }
            status={online(data.cache.healthy)}
            entries={[
              [t('响应时间', 'Response time'), ms(data.cache.latencyMs)],
              data.cache.backend === 'local'
                ? [t('缓存条数', 'Cache entries'), data.cache.entries]
                : data.cache.backend === 'redis'
                  ? [t('连接数', 'Connections'), data.cache.connections]
                  : [t('命中次数', 'Hits'), data.cache.hits],
              [t('错误次数', 'Errors'), data.cache.errors],
            ]}
            extra={
              expanded && [
                [t('命中 / 未命中', 'Hits / misses'), data.cache.hits + ' / ' + data.cache.misses],
                [t('写入次数', 'Writes'), data.cache.writes],
                [
                  t('限流通过 / 拒绝', 'Allowed / rate-limited'),
                  data.cache.allowed + ' / ' + data.cache.denied,
                ],
                ...(data.cache.backend !== 'redis'
                  ? []
                  : [[t('空闲连接', 'Idle connections'), data.cache.idle] as [string, number]]),
              ]
            }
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
  const requestLabel = t('请求编号', 'Request ID');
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
            onChange={(e) => {
              setInvalid(false);
              setFrom(e.target.value);
            }}
          />
          <span>{t('至', 'to')}</span>
          <Input
            type="date"
            value={to}
            min="1970-01-01"
            aria-label={t('结束日期', 'End date')}
            onChange={(e) => {
              setInvalid(false);
              setTo(e.target.value);
            }}
          />
        </div>
        <Button type="primary" htmlType="submit" loading={rows.busy}>
          {t('查询', 'Search')}
        </Button>
        {(user || request || from || to || Object.values(filters).some((v) => v !== undefined)) && (
          <Button onClick={reset}>{t('重置', 'Reset')}</Button>
        )}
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
          [userLabel, (row) => <Reference value={row.userId} />],
          [
            t('登录方式', 'Method'),
            (row) =>
              row.method === 'sms'
                ? t('短信', 'SMS')
                : row.method === 'account'
                ? t('账号密码', 'Password')
                : t('其他', 'Other'),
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
                  : t('未知', 'Unknown')}
              </Status>
            ),
            104,
          ],
          [
            t('登录来源', 'Client'),
            (row) =>
              row.requestId ? (
                <details>
                  <summary title={t('查看请求编号', 'Show request ID')}>
                    {row.client || t('查看详情', 'Details')}
                  </summary>
                  <div className="yk-resource-muted">{requestLabel}</div>
                  <span className="yk-resource-value">{row.requestId}</span>
                </details>
              ) : (
                row.client || '—'
              ),
          ],
        ]}
      />
    </>
  );
}
