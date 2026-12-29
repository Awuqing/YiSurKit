import { useEffect, useState } from 'react';
import { Button, Input, Popconfirm, Select, Tabs, Tag } from 'antd';
import type {
  WorkflowCase,
  WorkflowDesign,
} from '../../../../sdk/typescript/src';
import type { FeatureProps } from '../shared';
import {
  date,
  LoadError,
  pageSize,
  Rows,
  tr,
  useAction,
  useLoad,
} from '../../system/shared';
import Designer from './Designer';
import { Application, CaseDetail, labels } from './Case';

function Designs(props: FeatureProps) {
  const { client, lang } = props;
  const t = tr(lang);
  const { run, busy } = useAction(lang);
  const [page, set] = useState(1);
  const [edit, open] = useState<WorkflowDesign>();
  const rows = useLoad(
    () =>
      client.workflowDesigns({
        history: true,
        limit: pageSize,
        offset: (page - 1) * pageSize,
      }),
    String(page),
    lang,
  );
  const state = (v: WorkflowDesign) => (
    <Tag color={v.enabled ? 'green' : undefined}>
      {v.enabled
        ? t('使用中', 'Active')
        : v.published
        ? t('已停用或已归档', 'Inactive')
        : t('草稿', 'Draft')}
    </Tag>
  );
  const actions = (v: WorkflowDesign) => (
    <div className="yk-actions">
      <Button type="link" onClick={() => open({ ...v, published: false })}>
        {t('编辑新版本', 'Edit as new version')}
      </Button>
      {v.enabled && (
        <Popconfirm
          title={t(
            '停止接收新申请？已提交的申请会继续流转。',
            'Stop new requests? Existing requests will continue.',
          )}
          onConfirm={() =>
            void run(async () => {
              await client.disableWorkflow(v.key, { revision: v.revision });
              rows.reload();
            })
          }
        >
          <Button danger type="link" disabled={busy}>
            {t('停用', 'Disable')}
          </Button>
        </Popconfirm>
      )}
    </div>
  );
  return (
    <>
      <div className="yk-toolbar">
        <span className="yk-muted">
          {t(
            '每次保存保留新版本。可以基于任意历史版本重新发布。',
            'Each save creates a version. Republish from any previous version.',
          )}
        </span>
        <Button
          className="yk-end"
          type="primary"
          onClick={() =>
            open({
              key: '',
              name: '',
              steps: [
                {
                  key: 'step1',
                  name: t('初审', 'Review'),
                  mode: 'any',
                  assignee: 'role',
                  targets: ['admin'],
                },
              ],
              published: false,
              enabled: false,
              revision: 0,
              version: 0,
            })
          }
        >
          {t('新建流程', 'New workflow')}
        </Button>
      </div>
      <LoadError lang={lang} request={rows} />
      <Rows<WorkflowDesign>
        lang={lang}
        rows={rows.data?.items}
        total={rows.data?.total}
        loading={rows.loading}
        page={page}
        onChange={set}
        rowKey={(v) => v.key + ':' + v.version}
        columns={[
          {
            title: t('流程名称', 'Workflow'),
            render: (_, v) => (
              <>
                {v.name}
                <div className="yk-muted">{v.key}</div>
              </>
            ),
          },
          { title: t('版本', 'Version'), render: (_, v) => 'v' + v.version },
          { title: t('节点数', 'Steps'), render: (_, v) => v.steps.length },
          { title: t('状态', 'Status'), render: (_, v) => state(v) },
          {
            title: t('保存时间', 'Saved'),
            render: (_, v) => date(v.createdAt ?? 0, lang),
          },
          { title: t('操作', 'Actions'), render: (_, v) => actions(v) },
        ]}
        compact={(v) => (
          <>
            <div className="yk-split">
              {v.name} · v{v.version} {state(v)}
            </div>
            <div>
              {v.key} · {v.steps.length} {t('个节点', 'steps')}
            </div>
            {actions(v)}
          </>
        )}
      />
      {edit && (
        <Designer
          {...props}
          design={edit}
          close={() => open(undefined)}
          saved={() => {
            open(undefined);
            set(1);
            rows.reload();
          }}
        />
      )}
    </>
  );
}
export default function Workflow(props: FeatureProps) {
  const { client, lang, can } = props;
  const { t, text, status } = labels(lang);
  const [box, select] = useState('todo');
  const [query, choose] = useState({ page: 1, word: '', state: '' });
  const [creating, start] = useState(false);
  const [detail, show] = useState('');
  const linked = props.params?.get('id');
  useEffect(() => {
    if (linked && /^[A-Za-z0-9_-]{22}$/.test(linked)) show(linked);
  }, [linked]);
  const groups = can('workflow.manage')
    ? ['todo', 'done', 'started', 'cc', 'all', 'design']
    : ['todo', 'done', 'started', 'cc'];
  const rows = useLoad(
    () =>
      box === 'design'
        ? Promise.resolve(undefined)
        : client.workflowInbox({
            box,
            word: query.word,
            state: query.state,
            limit: pageSize,
            offset: (query.page - 1) * pageSize,
          }),
    JSON.stringify([box, query]),
    lang,
  );
  const switchBox = (key: string) => {
    select(key);
    choose({ page: 1, word: '', state: '' });
  };
  const open = (v: WorkflowCase) => (
    <Button type="link" onClick={() => show(v.id)}>
      {box === 'todo' ? t('处理审批', 'Review') : t('查看详情', 'View details')}
    </Button>
  );
  return (
    <div className="yk-panel">
      <Tabs
        activeKey={box}
        onChange={switchBox}
        items={groups.map((key) => ({ key, label: text(key) }))}
      />
      {box === 'design' ? (
        <Designs {...props} />
      ) : (
        <>
          <div className="yk-toolbar">
            <Input.Search
              key={box}
              allowClear
              maxLength={128}
              placeholder={t(
                '搜索申请或流程名称',
                'Search requests or workflows',
              )}
              onSearch={(word) => choose({ ...query, word, page: 1 })}
            />
            <Select
              aria-label={t('审批状态', 'Status')}
              value={query.state}
              options={['', 'pending', 'approved', 'rejected', 'withdrawn'].map(
                (value) => ({
                  value,
                  label: value ? text(value) : t('全部状态', 'All statuses'),
                }),
              )}
              onChange={(state) => choose({ ...query, page: 1, state })}
            />
            <Button onClick={rows.reload}>{t('刷新', 'Refresh')}</Button>
            <Button
              className="yk-end"
              type="primary"
              onClick={() => start(true)}
            >
              {t('发起申请', 'New request')}
            </Button>
          </div>
          <LoadError lang={lang} request={rows} />
          <Rows<WorkflowCase>
            lang={lang}
            rows={rows.data?.items}
            total={rows.data?.total}
            loading={rows.loading}
            rowKey={(v) => v.id}
            page={query.page}
            onChange={(page) => choose({ ...query, page })}
            columns={[
              {
                title: t('申请主题', 'Request'),
                render: (_, v) => (
                  <>
                    {v.title}
                    <div className="yk-muted">
                      {v.name} · v{v.version}
                    </div>
                  </>
                ),
              },
              { title: t('发起人', 'Requested by'), dataIndex: 'applicant' },
              { title: t('审批节点', 'Current step'), dataIndex: 'stepName' },
              { title: t('状态', 'Status'), render: (_, v) => status(v.state) },
              {
                title: t('最近更新', 'Updated'),
                render: (_, v) => date(v.updatedAt, lang),
              },
              { title: t('操作', 'Actions'), render: (_, v) => open(v) },
            ]}
            compact={(v) => (
              <>
                <div className="yk-split">
                  {v.title}
                  {status(v.state)}
                </div>
                <p>
                  {v.name} · {v.applicant} · {v.stepName}
                </p>
                {open(v)}
              </>
            )}
          />
        </>
      )}
      {creating && (
        <Application
          {...props}
          close={() => start(false)}
          sent={() => {
            start(false);
            switchBox('started');
            rows.reload();
          }}
        />
      )}
      {detail && (
        <CaseDetail
          {...props}
          id={detail}
          close={() => show('')}
          changed={() => {
            show('');
            rows.reload();
          }}
        />
      )}
    </div>
  );
}
