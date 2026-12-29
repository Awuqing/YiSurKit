import {
  Alert,
  Button,
  DatePicker,
  Flex,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Progress,
  Select,
  Table,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useState } from 'react';
import type {
  ExchangeCatalog,
  ExchangeJob,
  ExchangeQuery,
  ExchangeRetention,
} from '../../../../sdk/typescript/src';
import { bytes } from '../../resources/shared';
import { date, LoadError, tr, useAction, useLoad } from '../../system/shared';
import type { FeatureProps } from '../shared';
import { downloadResult, labels, resources, maxUpload } from './files';
import { CorrectForm } from './CorrectForm';
import { ImportForm } from './ImportForm';
import { ExportForm } from './ExportForm';
import './exchange.css';

type Shared = Pick<FeatureProps, 'client' | 'lang'>;
const transitions = ['completed', 'partial', 'failed', 'cancelled'];
const live = ['uploading', 'queued', 'running'];
const list = (values: string[], names: Record<string, string>) =>
  values.map((value) => ({ value, label: names[value] }));

export default function Exchange({ client, lang }: FeatureProps) {
  const t = tr(lang);
  const text = labels(lang);
  const action = useAction(lang);
  const registry = useLoad(() => client.exchangeCatalog(), 'exchange', lang);
  const [catalog, loaded] = useState<ExchangeCatalog>();
  useEffect(() => {
    if (registry.data) loaded(registry.data);
  }, [registry.data]);
  const [dialog, show] = useState('');
  const [tab, switchTo] = useState('active');
  const [query, filter] = useState<ExchangeQuery>({});
  const [page, paginate] = useState(1);
  const [history, inspect] = useState('');
  const [timeKey, resetTime] = useState(0);
  const view = tab === 'policy' ? 'active' : tab;
  const jobs = useLoad(
    () => client.exchangeJobs({ ...query, view, offset: (page - 1) * 15, limit: 15 }),
    JSON.stringify({ page, view, query }),
    lang,
  );
  useEffect(() => {
    if (
      !jobs.data?.items.some((item) => live.includes(item.state)) ||
      dialog ||
      tab !== 'active' ||
      action.busy
    )
      return;
    const timer = window.setTimeout(jobs.reload, 2000);
    return () => window.clearTimeout(timer);
  }, [jobs.data, jobs.reload, dialog, tab, action.busy]);
  const select = (next: Partial<ExchangeQuery>) => {
    filter({ ...query, ...next });
    paginate(1);
  };
  const reset = () => {
    filter({});
    paginate(1);
    resetTime((v) => v + 1);
  };
  const close = () => {
    show('');
    jobs.reload();
  };
  const done = () => {
    switchTo('active');
    reset();
    close();
  };
  const change = (job: ExchangeJob, op: string) =>
    void action.run(async () => {
      await client.exchangeAction(job.id, { action: op, revision: job.revision });
      jobs.reload();
    });
  const scoped = (job: ExchangeJob, op: string) => {
    const label = text[op];
    const button = (
      <Button
        size="small"
        danger={op === 'purge'}
        disabled={action.busy}
        onClick={op === 'purge' || op === 'cancel' ? undefined : () => change(job, op)}
      >
        {label}
      </Button>
    );
    if (op !== 'purge' && op !== 'cancel') return button;
    return (
      <Popconfirm
        title={
          op === 'purge'
            ? t('彻底移除任务记录和文件？', 'Permanently remove this job and its files?')
            : t('取消任务并清理临时文件？', 'Cancel and remove its temporary files?')
        }
        description={t('已导入的用户和部门不会受影响。', 'Imported users and departments are unchanged.')}
        onConfirm={() => change(job, op)}
      >
        {button}
      </Popconfirm>
    );
  };
  const options = { client, lang, close, done };
  return (
    <div className="yk-exchange">
      <LoadError request={registry} lang={lang} />
      <Tabs
        activeKey={tab}
        onChange={(k) => {
          switchTo(k);
          paginate(1);
        }}
        items={[
          { key: 'active', label: t('交换任务', 'Jobs') },
          { key: 'archive', label: t('已归档', 'Archived') },
          { key: 'trash', label: t('回收站', 'Trash') },
          { key: 'policy', label: t('保留规则', 'Retention') },
        ]}
      />
      {tab === 'policy' ? (
        catalog && <Retention client={client} lang={lang} catalog={catalog} refresh={registry.reload} />
      ) : (
        <>
          <Flex gap="small" wrap align="center">
            <Select
              allowClear
              placeholder={t('数据对象', 'Dataset')}
              aria-label={t('数据对象', 'Dataset')}
              style={{ width: 136 }}
              value={query.resource}
              options={resources(lang)}
              onChange={(resource) => select({ resource })}
            />
            <Select
              allowClear
              placeholder={t('类型', 'Task type')}
              aria-label={t('类型', 'Task type')}
              style={{ width: 116 }}
              value={query.kind}
              options={list(['import', 'export'], text)}
              onChange={(kind) => select({ kind })}
            />
            <Select
              allowClear
              placeholder={t('执行状态', 'State')}
              aria-label={t('执行状态', 'State')}
              style={{ width: 130 }}
              value={query.state}
              options={list([...live, ...transitions], text)}
              onChange={(state) => select({ state })}
            />
            <DatePicker.RangePicker
              key={timeKey}
              onChange={(range) =>
                select({ from: range?.[0]?.startOf('day').unix(), to: range?.[1]?.endOf('day').unix() })
              }
            />
            <Button onClick={reset}>{t('重置', 'Reset')}</Button>
            <Button onClick={jobs.reload} loading={jobs.loading}>
              {t('刷新', 'Refresh')}
            </Button>
          </Flex>
          <Flex gap="small" wrap align="center">
            <Button
              onClick={() => {
                inspect('');
                show('history');
              }}
            >
              {t('变更历史', 'Change history')}
            </Button>
            {tab === 'active' && (
              <>
                <Button className="ex-tail" disabled={!catalog} onClick={() => show('export')}>
                  {t('新建导出', 'Create export')}
                </Button>
                <Button type="primary" disabled={!catalog} onClick={() => show('import')}>
                  {t('导入资料', 'Import data')}
                </Button>
              </>
            )}
          </Flex>
          <LoadError request={jobs} lang={lang} />
          <Table<ExchangeJob>
            size="small"
            rowKey="id"
            dataSource={jobs.data?.items}
            loading={jobs.loading}
            scroll={{ x: 930 }}
            pagination={{
              pageSize: 15,
              showSizeChanger: false,
              total: jobs.data?.total,
              current: page,
              hideOnSinglePage: true,
              onChange: paginate,
            }}
            columns={[
              {
                title: t('对象 / 操作', 'Dataset / Type'),
                width: 165,
                render: (_, j) => (
                  <details>
                    <summary>
                      {text[j.resource]} · {j.checkOnly ? t('仅校验', 'Validate') : text[j.kind]}
                    </summary>
                    <div>{j.format.toUpperCase()}</div>
                    <Typography.Text copyable>{j.id}</Typography.Text>
                    <div>{t('创建人', 'Creator')}</div>
                    <Typography.Text copyable>{j.actor}</Typography.Text>
                  </details>
                ),
              },
              {
                title: t('时间 / 耗时', 'Created / Duration'),
                width: 160,
                render: (_, j) => (
                  <>
                    {date(j.createdAt, lang)}
                    {j.endedAt && j.startedAt ? (
                      <div>{Math.max(j.endedAt - j.startedAt, 0)} s</div>
                    ) : null}
                  </>
                ),
              },
              {
                title: t('执行情况', 'Progress'),
                width: 184,
                render: (_, j) => (
                  <div>
                    <Tag
                      color={
                        j.state === 'completed'
                          ? 'success'
                          : j.state === 'partial'
                          ? 'warning'
                          : j.state === 'failed'
                          ? 'error'
                          : 'default'
                      }
                    >
                      {text[j.state]}
                    </Tag>
                    {j.done}/{j.rows}
                    {j.state === 'running' && j.rows > 0 && (
                      <Progress percent={Math.floor((100 * j.done) / j.rows)} size="small" />
                    )}
                    <div>
                      {t('跳过 ', 'Skipped ')}
                      {j.skipped} · {t('错误 ', 'Errors ')}
                      {j.errors}
                    </div>
                    {j.failure && <Typography.Text type="danger">{j.failure}</Typography.Text>}
                  </div>
                ),
              },
              {
                title: t('文件 / 失效时间', 'File / Expires'),
                width: 162,
                render: (_, j) =>
                  j.resultSize && j.expiresAt ? (
                    <>
                      {bytes(j.resultSize)}
                      <div>{date(j.expiresAt, lang)}</div>
                    </>
                  ) : (
                    '—'
                  ),
              },
              {
                title: t('操作', 'Actions'),
                render: (_, j) => (
                  <Flex gap="small" wrap>
                    {j.resultSize && j.expiresAt && j.expiresAt * 1000 > Date.now() && tab !== 'trash' ? (
                      <Button
                        size="small"
                        disabled={action.busy}
                        onClick={() => void action.run(() => downloadResult(client, j))}
                      >
                        {j.kind === 'import'
                          ? t('下载错误报告', 'Download errors')
                          : t('下载结果', 'Download result')}
                      </Button>
                    ) : null}
                    {j.kind === 'import' &&
                    j.resultSize &&
                    j.resultSize <= maxUpload &&
                    j.expiresAt &&
                    j.expiresAt * 1000 > Date.now() &&
                    tab !== 'trash' ? (
                      <Button
                        size="small"
                        onClick={() => {
                          inspect(j.id);
                          show('correct');
                        }}
                      >
                        {t('修正错误', 'Correct errors')}
                      </Button>
                    ) : null}
                    {['queued', 'uploading'].includes(j.state) && scoped(j, 'cancel')}
                    {!live.includes(j.state) && (
                      <>
                        <Button
                          size="small"
                          onClick={() => {
                            inspect(j.id);
                            show('history');
                          }}
                        >
                          {t('记录', 'History')}
                        </Button>
                        {scoped(j, tab === 'active' ? 'archive' : 'restore')}
                        {scoped(j, tab === 'trash' ? 'purge' : 'trash')}
                      </>
                    )}
                  </Flex>
                ),
              },
            ]}
          />
        </>
      )}
      {dialog === 'correct' && <CorrectForm {...options} job={history} />}
      {catalog && dialog === 'import' && <ImportForm {...options} catalog={catalog} />}
      {catalog && dialog === 'export' && (
        <ExportForm {...options} catalog={catalog} refresh={registry.reload} />
      )}
      {dialog === 'history' && <History client={client} lang={lang} job={history} close={close} />}
    </div>
  );
}

function History({ client, lang, job, close }: Shared & { job: string; close: () => void }) {
  const t = tr(lang);
  const text = labels(lang);
  const [page, setPage] = useState(1);
  const [target, find] = useState('');
  const query = useLoad(
    () => client.exchangeHistory({ job, target, offset: (page - 1) * 12, limit: 12 }),
    JSON.stringify([job, target, page]),
    lang,
  );
  return (
    <Modal open onCancel={close} title={t('变更历史', 'Change history')} footer={null} width={930}>
      <div className="yk-exchange">
        <Input.Search
          allowClear
          placeholder={t('按用户、部门或任务编号查询', 'User, department or job ID')}
          onSearch={(id) => {
            find(id.trim());
            setPage(1);
          }}
        />
        <LoadError request={query} lang={lang} />
        <Table
          rowKey="id"
          size="small"
          dataSource={query.data?.items}
          loading={query.loading}
          scroll={{ x: 810 }}
          pagination={{
            pageSize: 12,
            total: query.data?.total,
            current: page,
            onChange: setPage,
            hideOnSinglePage: true,
            showSizeChanger: false,
          }}
          columns={[
            {
              title: t('操作 / 时间', 'Action / Time'),
              width: 165,
              render: (_, v) => (
                <>
                  {v.action === 'ImportUser'
                    ? t('用户导入', 'User import')
                    : v.action === 'ImportUnit'
                    ? t('部门导入', 'Unit import')
                    : text[v.action] ?? v.action}
                  <div>{date(v.createdAt, lang)}</div>
                </>
              ),
            },
            {
              title: t('目标 / 操作人', 'Target / Actor'),
              width: 172,
              render: (_, v) => (
                <>
                  <Typography.Text copyable>{v.target}</Typography.Text>
                  <div>{v.actor}</div>
                </>
              ),
            },
            {
              title: t('更改字段', 'Changed'),
              width: 110,
              render: (_, v) => v.fields.join(', ') || '—',
            },
            { title: t('变更前', 'Before'), dataIndex: 'before' },
            { title: t('变更后', 'After'), dataIndex: 'after' },
          ]}
        />
      </div>
    </Modal>
  );
}
function Retention({
  client,
  lang,
  catalog,
  refresh,
}: Shared & { catalog: ExchangeCatalog; refresh: () => void }) {
  const t = tr(lang);
  const text = labels(lang);
  const task = useAction(lang);
  const [resource, choose] = useState('users');
  const [kind, type] = useState('import');
  const [state, status] = useState('completed');
  const [draft, write] = useState<ExchangeRetention>();
  const original = catalog.policies.find(
    (v) => v.resource === resource && v.kind === kind && v.state === state,
  );
  const v = draft ??
    original ?? { resource, kind, state, archiveDays: 0, trashDays: 0, purgeDays: 0, revision: 0 };
  const apply = () =>
    void task.run(async () => {
      const next = await client.exchangeRetention(v);
      write(next);
      refresh();
    }, t('已保存保留规则', 'Retention policy saved'));
  return (
    <>
      <Alert
        type="info"
        title={t(
          '仅处理数据交换任务及附带的临时文件。',
          'Only exchange jobs and their temporary files are affected.',
        )}
        description={t(
          '0 表示关闭。归档、回收按任务结束日计算，永久删除按移入回收站的日期计算。结果文件仍按单独有效期清理。',
          'Zero disables a step. Archive and trash count from completion. Permanent removal counts from the day moved to trash. File expiry is independent.',
        )}
      />
      <Flex gap="small" wrap>
        <Select
          aria-label={t('数据对象', 'Dataset')}
          value={resource}
          style={{ width: 142 }}
          options={resources(lang)}
          onChange={(s) => {
            write(undefined);
            choose(s);
          }}
        />
        <Select
          aria-label={t('类型', 'Task type')}
          value={kind}
          style={{ width: 130 }}
          options={list(['import', 'export'], text)}
          onChange={(s) => {
            write(undefined);
            type(s);
          }}
        />
        <Select
          aria-label={t('执行状态', 'State')}
          value={state}
          style={{ width: 150 }}
          options={list(transitions, text)}
          onChange={(s) => {
            write(undefined);
            status(s);
          }}
        />
      </Flex>
      <Flex gap="middle" wrap align="end">
        {(['archiveDays', 'trashDays', 'purgeDays'] as const).map((k, i) => (
          <label key={k}>
            {
              [
                t('归档天数', 'Days to archive'),
                t('回收天数', 'Days to trash'),
                t('永久删除天数', 'Days to purge'),
              ][i]
            }{' '}
            <InputNumber
              precision={0}
              min={0}
              max={3650}
              value={v[k]}
              onChange={(n) => write({ ...v, [k]: n ?? 0 })}
            />
          </label>
        ))}
        <Popconfirm
          title={t('应用规则到所有匹配的历史和后续任务？', 'Apply to existing and future matching jobs?')}
          description={
            v.purgeDays
              ? t(
                  '达到设定天数后，回收站中的匹配记录将永久删除。',
                  'Matching trashed jobs will be permanently removed at the configured age.',
                )
              : undefined
          }
          onConfirm={apply}
        >
          <Button
            type="primary"
            loading={task.busy}
            disabled={!draft || (v.archiveDays > 0 && v.trashDays > 0 && v.trashDays <= v.archiveDays)}
          >
            {t('保存规则', 'Save rule')}
          </Button>
        </Popconfirm>
      </Flex>
      {v.archiveDays > 0 && v.trashDays > 0 && v.trashDays <= v.archiveDays && (
        <Alert
          type="warning"
          title={t('回收天数须大于归档天数。', 'Days to trash must exceed days to archive.')}
        />
      )}
      <Table
        size="small"
        rowKey={(r) => r.resource + r.kind + r.state}
        dataSource={catalog.policies}
        pagination={false}
        scroll={{ x: 570 }}
        columns={[
          {
            title: t('匹配条件', 'Match'),
            render: (_, r) => [text[r.resource], text[r.kind], text[r.state]].join(' · '),
          },
          { title: t('归档', 'Archive'), dataIndex: 'archiveDays' },
          { title: t('回收', 'Trash'), dataIndex: 'trashDays' },
          { title: t('永久删除', 'Purge'), dataIndex: 'purgeDays' },
          {
            title: t('操作', 'Action'),
            render: (_, r) => (
              <Button
                size="small"
                onClick={() => {
                  write(undefined);
                  choose(r.resource);
                  type(r.kind);
                  status(r.state);
                }}
              >
                {t('编辑', 'Edit')}
              </Button>
            ),
          },
        ]}
      />
    </>
  );
}
