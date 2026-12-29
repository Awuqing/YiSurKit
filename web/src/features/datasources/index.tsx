import { Alert, Button, Flex, Input, Modal, Popconfirm, Spin, Table, Tabs, Tag, Typography } from 'antd';
import { useState } from 'react';
import type {
  SourceDataset,
  SourceNode,
  SourcePage,
  SourceUsage,
  SourceValue,
} from '../../../../sdk/typescript/src';
import { bytes } from '../../resources/shared';
import { date, LoadError, tr, useAction, useLoad } from '../../system/shared';
import type { FeatureProps } from '../shared';
import { DatasetEditor, NodeEditor } from './Configure';
import { QueryHistory, Sequences } from './Analysis';
import './sources.css';

type Basic = Pick<FeatureProps, 'lang' | 'client'>;
function Preview({ client, lang, source, close }: Basic & { source: SourceDataset; close: () => void }) {
  const t = tr(lang);
  const [values, write] = useState<Record<string, string>>({});
  const [query, change] = useState<{ offset: number; filters: SourceValue[]; index: number }>({
    offset: 0,
    filters: [],
    index: 0,
  });
  const load = useLoad(
    () => client.sourcePreview(source.key, { offset: query.offset, limit: 20, filters: query.filters }),
    JSON.stringify(query),
    lang,
  );
  const page: SourcePage | undefined = load.data;
  const cols = source.columns.filter((c) => c.filter);
  const search = () =>
    change({
      offset: 0,
      index: query.index + 1,
      filters: cols.filter((c) => values[c.key]).map((c) => ({ key: c.key, value: values[c.key] })),
    });
  return (
    <Modal
      open
      width={950}
      onCancel={close}
      footer={null}
      title={t('预览', 'Preview') + ' · ' + source.title}
    >
      <div className="src-stack">
        <Flex gap="small" wrap align="center">
          {cols.map((c) => (
            <Input
              key={c.key}
              value={values[c.key] ?? ''}
              maxLength={256}
              onChange={(e) => write({ ...values, [c.key]: e.target.value })}
              placeholder={c.title + ' ' + t('精确匹配', 'equals')}
              aria-label={c.title}
              allowClear
              onPressEnter={search}
              className="src-field"
            />
          ))}
          <Button onClick={search} loading={load.loading}>
            {t('查询', 'Search')}
          </Button>
          {page && (
            <Tag color={page.cached ? 'blue' : undefined}>
              {page.cached ? t('来自缓存', 'Cached') : t('实时读取', 'Live query')}
            </Tag>
          )}
        </Flex>
        <LoadError request={load} lang={lang} />
        {load.loading && <Spin />}
        {page && (
          <>
            <Table
              size="small"
              scroll={{ x: Math.max(560, page.columns.length * 180), y: 430 }}
              pagination={false}
              rowKey="index"
              dataSource={page.rows.map((r, index) => ({ ...r, index }))}
              columns={page.columns.map((c, i) => ({
                title: c.title,
                key: c.key,
                render: (_, r) =>
                  r.nulls?.includes(i) ? (
                    <Typography.Text type="secondary">NULL</Typography.Text>
                  ) : (
                    <div className="src-value">{r.values[i]}</div>
                  ),
              }))}
            />
            <Flex justify="end" align="center" wrap gap="small">
              <span>
                {t('第', 'Page')} {query.offset / 20 + 1} {t('页', '')} · {page.rows.length}{' '}
                {t('行', 'rows')}
              </span>
              <Button
                disabled={!query.offset}
                onClick={() => change({ ...query, offset: query.offset - 20 })}
              >
                {t('上一页', 'Previous')}
              </Button>
              <Button
                disabled={!page.more || query.offset >= 10000}
                onClick={() => change({ ...query, offset: query.offset + 20 })}
              >
                {t('下一页', 'Next')}
              </Button>
            </Flex>
          </>
        )}
      </div>
    </Modal>
  );
}
function Usage({ client, lang, data, reload }: Basic & { data: SourceUsage; reload: () => void }) {
  const t = tr(lang);
  const task = useAction(lang);
  const [pending, warn] = useState(false);
  const purge = (prefix: string) =>
    void task.run(async () => {
      const result = await client.sourcePurge({ prefix });
      warn(result.pending);
      reload();
    }, t('旧版本缓存已失效', 'Old entries invalidated'));
  const states: Record<string, string> = {
    read: t('实时读取', 'Live read'),
    hit: t('缓存命中', 'Cache hit'),
    error: t('失败', 'Failed'),
  };
  const purposes: Record<string, string> = {
    preview: t('预览', 'Preview'),
    designer: t('表单与报表', 'Forms and reports'),
    export: t('导出', 'Export'),
  };
  return (
    <div className="src-stack">
      <div className="src-note">
        <Flex wrap gap="middle" align="center">
          <Tag color={data.healthy ? 'success' : 'error'}>
            {data.backend === 'redis'
              ? 'Redis'
              : data.backend === 'local'
                ? t('本地缓存', 'Local cache')
                : data.backend} ·{' '}
            {data.healthy ? t('正常', 'Healthy') : t('无法连接', 'Offline')}
          </Tag>
          <span>
            {t('探测耗时', 'Latency')} {data.latencyMs} ms
          </span>
          {(data.backend === 'redis' || data.backend === 'local') && (
            <span>
              {data.backend === 'redis'
                ? t('实例内存', 'Server memory')
                : t('本地值大小', 'Local payloads')}{' '}
              {data.memoryBytes < 0 ? '—' : bytes(data.memoryBytes)}
            </span>
          )}
          {data.backend === 'redis' && (
            <span>
              {t('连接', 'Connections')} {data.connections}
            </span>
          )}
        </Flex>
        {t(
          '按数据集统计近 24 小时查询。缓存条目和字节数来自未过期索引，可能受服务重启、淘汰影响。',
          'Dataset activity over 24 hours. Counts and bytes use the live cache index and may lag restarts or eviction.',
        )}
      </div>
      {pending && (
        <Alert
          title={t(
            '旧缓存已失效，未回收的副本会在到期后释放。',
            'Old entries are invalid. Remaining copies will expire automatically.',
          )}
          type="info"
        />
      )}
      <Table
        pagination={{ pageSize: 10, hideOnSinglePage: true }}
        size="small"
        scroll={{ x: 940 }}
        dataSource={data.groups}
        rowKey="prefix"
        columns={[
          {
            title: t('数据集与清理范围', 'Dataset / scope'),
            render: (_, v) => (
              <>
                {v.title}
                <div className="src-dim">{v.prefix}</div>
              </>
            ),
          },
          {
            title: t('有效期', 'TTL'),
            render: (_, v) => (v.seconds ? v.seconds + ' s' : t('关闭', 'Off')),
          },
          { title: t('缓存条目', 'Entries'), dataIndex: 'keys' },
          { title: t('缓存大小', 'Size'), render: (_, v) => bytes(v.bytes) },
          { title: t('查询', 'Queries'), dataIndex: 'requests' },
          {
            title: t('命中率', 'Hit rate'),
            render: (_, v) => (v.requests ? ((100 * v.hits) / v.requests).toFixed(1) + '%' : '—'),
          },
          { title: t('耗时 ≥ 500 ms', '≥ 500 ms'), dataIndex: 'slow' },
          { title: t('失败', 'Errors'), dataIndex: 'errors' },
          {
            title: t('操作', 'Action'),
            render: (_, v) => (
              <Popconfirm
                title={t('让下列前缀的所有缓存失效？', 'Invalidate this dataset prefix?')}
                description={v.prefix}
                onConfirm={() => purge(v.prefix)}
              >
                <Button type="link" size="small" disabled={task.busy || !v.keys}>
                  {t('清理缓存', 'Clear cache')}
                </Button>
              </Popconfirm>
            ),
          },
        ]}
      />
      <div>{t('最近 100 次数据集访问', 'Last 100 queries')}</div>
      <Table
        pagination={{ pageSize: 10, hideOnSinglePage: true }}
        size="small"
        scroll={{ x: 760 }}
        dataSource={data.runs.map((v, index) => ({ ...v, index }))}
        rowKey="index"
        columns={[
          { title: t('时间', 'Time'), render: (_, v) => date(v.createdAt, lang) },
          { title: t('数据源', 'Source'), dataIndex: 'node' },
          { title: t('数据集', 'Dataset'), dataIndex: 'dataset' },
          { title: t('用途', 'Purpose'), render: (_, v) => purposes[v.purpose] },
          {
            title: t('状态', 'Status'),
            render: (_, v) => (
              <Tag color={v.state === 'error' ? 'error' : undefined}>{states[v.state]}</Tag>
            ),
          },
          { title: t('行数', 'Rows'), dataIndex: 'count' },
          {
            title: t('耗时', 'Duration'),
            render: (_, v) => (
              <Typography.Text type={v.durationMs >= 500 ? 'warning' : undefined}>
                {v.durationMs} ms
              </Typography.Text>
            ),
          },
        ]}
      />
    </div>
  );
}

export default function Sources({ client, session, lang }: FeatureProps) {
  const t = tr(lang);
  const catalog = useLoad(() => client.sourceCatalog(), 'sources', lang);
  const [tab, switchTo] = useState('sets');
  const [node, editNode] = useState<SourceNode>();
  const [set, editSet] = useState<SourceDataset>();
  const [preview, show] = useState<SourceDataset>();
  const [term, filter] = useState('');
  const owner = session.owner;
  const [version, renew] = useState(0);
  const fetchUsage = owner && (tab === 'cache' || tab === 'nodes');
  const usage = useLoad<SourceUsage | undefined>(
    () => (fetchUsage ? client.sourceUsage() : Promise.resolve(undefined)),
    tab,
    lang,
  );
  const data = catalog.data;
  const reload = () => {
    catalog.reload();
    if (fetchUsage) usage.reload();
    renew(n => n + 1);
  };
  if (catalog.error) return <LoadError lang={lang} request={catalog} />;
  if (!data) return <Spin />;
  const nodes = data.nodes;
  const canAdd = nodes.some((n) => n.enabled);
  const sets = data.datasets.filter((v) =>
    (v.key + ' ' + v.title).toLowerCase().includes(term.trim().toLowerCase()),
  );
  const createNode = () =>
    editNode({
      key: '',
      title: '',
      driver: 'sqlite',
      roles: [],
      enabled: true,
      maxOpen: 4,
      maxIdle: 1,
      lifetime: 300,
      timeout: 4,
      revision: 0,
    });
  const createSet = () =>
    editSet({
      key: '',
      title: '',
      node: nodes.find((n) => n.enabled)?.key,
      table: '',
      columns: [],
      enabled: true,
      designer: false,
      export: false,
      cacheSeconds: 0,
      revision: 0,
    });
  const close = () => {
    editNode(undefined);
    editSet(undefined);
  };
  const saved = () => {
    close();
    reload();
  };
  const common = { lang, client, catalog: data, close, saved };
  return (
    <div className="src-stack">
      <Flex wrap gap="small" align="center">
        {owner ? (
          <Tabs
            activeKey={tab}
            onChange={switchTo}
            items={[
              { key: 'sets', label: t('数据集', 'Datasets') },
              { key: 'nodes', label: t('数据源', 'Sources') },
              { key: 'cache', label: t('缓存与查询', 'Cache and queries') },
              { key: 'history', label: t('查询趋势', 'Query trends') },
              { key: 'numbers', label: t('编号规则', 'Numbering') },
            ]}
          />
        ) : (
          <div>{t('授权数据集', 'Authorized datasets')}</div>
        )}
        <Button className="src-end" onClick={reload}>
          {t('刷新', 'Refresh')}
        </Button>
        {owner && tab === 'sets' && canAdd && (
          <Button type="primary" onClick={createSet}>
            {t('新建数据集', 'New dataset')}
          </Button>
        )}
        {owner && (tab === 'nodes' || (tab === 'sets' && !canAdd)) && (
          <Button type="primary" onClick={createNode}>
            {t('添加数据源', 'Add source')}
          </Button>
        )}
      </Flex>
      {tab === 'sets' && (
        <>
          {owner && !canAdd ? (
            <Alert
              type="info"
              showIcon
              title={t(
                '先配置并启用一个只读连接，再选择要开放的表、字段和角色。',
                'Set up a read-only connection, then select the tables, columns and roles.',
              )}
            />
          ) : (
            <Input
              className="src-field"
              placeholder={t('搜索数据集', 'Find datasets')}
              value={term}
              onChange={(e) => filter(e.target.value)}
              allowClear
            />
          )}
          <Table
            size="small"
            rowKey="key"
            scroll={{ x: 740 }}
            dataSource={sets}
            pagination={{ pageSize: 15, hideOnSinglePage: true }}
            columns={[
              {
                title: t('数据集', 'Dataset'),
                render: (_, v) => (
                  <>
                    {v.title}
                    <div className="src-dim">{v.key}</div>
                  </>
                ),
              },
              { title: t('来源', 'Source'), hidden: !owner, render: (_, v) => v.node + ' / ' + v.table },
              {
                title: t('字段', 'Columns'),
                render: (_, v) => (
                  <>
                    {v.columns.slice(0, 3).map((c) => (
                      <Tag key={c.key}>{c.title}</Tag>
                    ))}
                    {v.columns.length > 3 ? ' +' + (v.columns.length - 3) : ''}
                  </>
                ),
              },
              {
                title: t('用途', 'Use'),
                render: (_, v) => (
                  <>
                    {!v.enabled ? (
                      <Tag>{t('停用', 'Disabled')}</Tag>
                    ) : (
                      <Tag color="blue">{t('预览', 'Preview')}</Tag>
                    )}
                    {v.designer && <Tag>{t('设计器', 'Designer')}</Tag>}
                    {v.export && <Tag>{t('导出', 'Export')}</Tag>}
                  </>
                ),
              },
              {
                title: t('操作', 'Actions'),
                width: 156,
                render: (_, v) => (
                  <Flex wrap gap="small">
                    <Button
                      size="small"
                      disabled={
                        !v.enabled || (owner && !nodes.some((n) => n.key === v.node && n.enabled))
                      }
                      onClick={() => show(v)}
                    >
                      {t('预览数据', 'Preview')}
                    </Button>
                    {owner && (
                      <Button type="link" size="small" onClick={() => editSet(v)}>
                        {t('编辑', 'Edit')}
                      </Button>
                    )}
                  </Flex>
                ),
              },
            ]}
          />
        </>
      )}
      {fetchUsage && <LoadError request={usage} lang={lang} />}
      {tab === 'nodes' && owner && (
        <>
          <Typography.Text type="secondary">
            {t(
              '连接信息只保存在服务端环境中。停用后，该连接下的数据集和报表将停止读取。',
              'Credentials stay in the server environment. Disabling a connection also blocks its datasets and reports.',
            )}
          </Typography.Text>
          <Table
            size="small"
            dataSource={nodes}
            rowKey="key"
            pagination={false}
            loading={usage.loading}
            scroll={{ x: 960 }}
            columns={[
              {
                title: t('名称与别名', 'Name / alias'),
                render: (_, v) => (
                  <>
                    {v.title}
                    <div className="src-dim">{v.key}</div>
                  </>
                ),
              },
              { title: t('驱动', 'Driver'), dataIndex: 'driver' },
              {
                title: t('状态', 'Status'),
                render: (_, v) => {
                  const h = usage.data?.nodes.find((n) => n.key === v.key);
                  return !v.enabled ? (
                    <Tag>{t('停用', 'Disabled')}</Tag>
                  ) : h ? (
                    <Tag color={h.healthy ? 'success' : 'error'}>
                      {h.healthy ? t('正常', 'Healthy') : t('连接失败', 'Offline')} · {h.latencyMs} ms
                    </Tag>
                  ) : (
                    '—'
                  );
                },
              },
              {
                title: t('使用 / 空闲 / 上限', 'In use / idle / max'),
                render: (_, v) => {
                  const h = usage.data?.nodes.find((n) => n.key === v.key);
                  return h ? [h.inUse, h.idle, h.maxOpen].join(' / ') : '—';
                },
              },
              {
                title: t('累计等待', 'Waits'),
                render: (_, v) => {
                  const h = usage.data?.nodes.find((n) => n.key === v.key);
                  return h ? h.waitCount + ' · ' + h.waitMs + ' ms' : '—';
                },
              },
              {
                title: t('操作', 'Action'),
                render: (_, v) => (
                  <Button type="link" size="small" onClick={() => editNode(v)}>
                    {t('连接设置', 'Settings')}
                  </Button>
                ),
              },
            ]}
          />
        </>
      )}
      {tab === 'cache' &&
        owner &&
        (usage.loading ? (
          <Spin />
        ) : usage.data ? (
          <Usage client={client} lang={lang} data={usage.data} reload={usage.reload} />
        ) : null)}
      {owner && tab === 'history' && (
        <QueryHistory client={client} lang={lang} datasets={data.datasets} version={version} />
      )}
      {owner && tab === 'numbers' && <Sequences client={client} lang={lang} version={version} />}
      {node && <NodeEditor {...common} source={node} />}
      {set && <DatasetEditor {...common} source={set} />}
      {preview && <Preview client={client} lang={lang} source={preview} close={() => show(undefined)} />}
    </div>
  );
}
