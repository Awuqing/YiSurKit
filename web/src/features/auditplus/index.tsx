import { useState } from 'react';
import {
  Button,
  DatePicker,
  Descriptions,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Tabs,
  Tag,
} from 'antd';
import dayjs from 'dayjs';
import type { AuditEvent, AuditFilter } from '../../../../sdk/typescript/src';
import type { FeatureProps } from '../shared';
import {
  date,
  Identifier,
  LoadError,
  pageSize,
  Rows,
  tr,
  useAction,
  useLoad,
} from '../../system/shared';
import LogFiles from './LogFiles';
import Archives, { saveAuditFile } from './Archives';

function Events({ client, session, lang }: FeatureProps) {
  const t = tr(lang);
  const text: Record<string, string> = {
    access: t('访问', 'Access'),
    login: t('登录', 'Sign-in'),
    change: t('变更', 'Change'),
    operation: t('操作', 'Operation'),
    success: t('成功', 'Success'),
    denied: t('拒绝', 'Denied'),
    rejected: t('请求未通过', 'Rejected'),
    failed: t('异常', 'Failed'),
    scope: t('数据范围', 'Data scope'),
    permissions: t('权限', 'Permissions'),
    parent: t('上级', 'Parent'),
    position: t('排序', 'Position'),
    role: t('角色', 'Role'),
    disabled: t('停用', 'Disabled'),
    enabled: t('启用', 'Enabled'),
    unit: t('部门', 'Unit'),
    members: t('成员', 'Members'),
    leader: t('负责人', 'Leader'),
    teamKind: t('组织类型', 'Team kind'),
    subjectKind: t('授权类型', 'Grantee type'),
    subject: t('授权对象', 'Grantee'),
    starts: t('开始时间', 'Start'),
    ends: t('结束时间', 'End'),
    units: t('部门范围', 'Units'),
    permission: t('所需权限', 'Permission'),
    perMinute: t('每分钟请求数', 'Requests per minute'),
    permission_error: t('权限不足', 'Forbidden'),
    authentication: t('身份验证失败', 'Authentication failed'),
    rate_limit: t('请求频繁', 'Rate limited'),
    server: t('服务异常', 'Server error'),
    request: t('请求未通过', 'Request rejected'),
    credentials: t('登录凭据校验失败', 'Invalid login credentials'),
    otp_required: t('需要二次验证', 'Second factor required'),
    factor_unavailable: t('二次验证不可用', 'Second factor unavailable'),
    password_reset_required: t('需找回并重置密码', 'Password reset required'),
  };
  const options = (keys: string[]) =>
    keys.map((value) => ({ value, label: text[value] }));
  const { busy, run } = useAction(lang);
  const [page, changePage] = useState(1);
  const [active, open] = useState<AuditEvent>();
  const [filter, update] = useState<AuditFilter>({
    from: dayjs().startOf('day').unix(),
    until: dayjs().add(1, 'day').startOf('day').unix(),
  });
  const rows = useLoad(
    () =>
      client.auditEvents({
        ...filter,
        offset: (page - 1) * pageSize,
        limit: pageSize,
      }),
    JSON.stringify([page, filter]),
    lang,
  );
  const state = (v: AuditEvent) => (
    <Tag
      color={
        v.result === 'success'
          ? 'success'
          : v.result === 'failed'
          ? 'error'
          : 'warning'
      }
    >
      {text[v.result]}
      {v.status ? ' · ' + v.status : ''}
    </Tag>
  );
  const details = (v: AuditEvent) => (
    <Button type="link" onClick={() => open(v)}>
      {t('查看详情', 'Details')}
    </Button>
  );
  const owner = session.owner;
  const showValue = (key: string, value: string) => {
    if (!value) return '—';
    if (key === 'starts' || key === 'ends') return date(Number(value), lang);
    return value;
  };
  return (
    <>
      <Form
        layout="inline"
        initialValues={{ dates: [dayjs(), dayjs()] }}
        onFinish={(values) => {
          const { dates, ...fields } = values;
          update({
            ...fields,
            from: dates?.[0]?.startOf('day').unix(),
            until: dates?.[1]?.add(1, 'day').startOf('day').unix(),
          });
          changePage(1);
          rows.reload();
        }}
      >
        <Space wrap>
          <Form.Item name="dates">
            <DatePicker.RangePicker style={{ maxWidth: '100%' }} />
          </Form.Item>
          <Form.Item name="kind">
            <Select
              aria-label={t('类型', 'Type')}
              allowClear
              style={{ width: 116 }}
              placeholder={t('类型', 'Type')}
              options={options(['login', 'access', 'operation', 'change'])}
            />
          </Form.Item>
          <Form.Item name="result">
            <Select
              aria-label={t('结果', 'Result')}
              allowClear
              style={{ width: 136 }}
              placeholder={t('结果', 'Result')}
              options={options(['success', 'denied', 'rejected', 'failed'])}
            />
          </Form.Item>
          {(['action', 'actor', 'request'] as const).map((key, i) => {
            const label = [
              t('操作标识', 'Action'),
              t('人员代号', 'Actor alias'),
              t('请求代号', 'Request alias'),
            ][i];
            return (
              <Form.Item name={key} key={key}>
                <Input
                  style={{ width: 147 }}
                  aria-label={label}
                  placeholder={label}
                  maxLength={96}
                  allowClear
                />
              </Form.Item>
            );
          })}
          <Button type="primary" htmlType="submit">
            {t('查询', 'Search')}
          </Button>
          {owner && (
            <Button
              disabled={
                busy ||
                !filter.from ||
                !filter.until ||
                !rows.data?.total ||
                rows.data.total > 1000 ||
                filter.until - filter.from > 32 * 86400
              }
              onClick={() =>
                void run(async () =>
                  saveAuditFile(await client.exportAudit(filter)),
                )
              }
            >
              {t('导出当前结果', 'Export results')}
            </Button>
          )}
        </Space>
      </Form>
      <p className="yk-muted">
        {t(
          '人员与请求使用代号，来源地址仅显示网段。',
          'Actor and request IDs are pseudonymous. Only the network prefix is shown.',
        )}
        {owner &&
          t(
            '按查询条件导出，单次限 32 天、1000 条。',
            ' Export the filtered results for up to 32 days and 1,000 events.',
          )}
      </p>
      <LoadError lang={lang} request={rows} />
      <Rows<AuditEvent>
        lang={lang}
        rows={rows.data?.items}
        total={rows.data?.total}
        rowKey={(v) => String(v.sequence)}
        loading={rows.loading}
        page={page}
        onChange={changePage}
        columns={[
          { title: t('序号', 'Seq.'), dataIndex: 'sequence' },
          {
            title: t('时间', 'Time'),
            render: (_, v) => date(v.createdAt, lang),
          },
          {
            title: t('事件', 'Event'),
            render: (_, v) => (
              <>
                {v.action}
                <div className="yk-muted">
                  {text[v.kind]} · {v.module}
                </div>
              </>
            ),
          },
          {
            title: t('人员代号', 'Actor'),
            render: (_, v) => <Identifier value={v.actor} lang={lang} />,
          },
          {
            title: t('授权依据', 'Required'),
            render: (_, v) => (
              <>
                {v.permission || '—'}
                <div className="yk-muted">{v.scope}</div>
              </>
            ),
          },
          { title: t('结果', 'Result'), render: (_, v) => state(v) },
          { title: t('操作', 'Action'), render: (_, v) => details(v) },
        ]}
        compact={(v) => (
          <>
            <div className="yk-split">
              {v.action}
              {state(v)}
            </div>
            <p>
              {text[v.kind]} · {date(v.createdAt, lang)}
            </p>
            {details(v)}
          </>
        )}
      />
      {active && (
        <Modal
          open
          title={active.action + ' · #' + active.sequence}
          footer={null}
          onCancel={() => open(undefined)}
        >
          <Descriptions
            size="small"
            column={1}
            items={[
              {
                key: 'result',
                label: t('结果', 'Result'),
                children: (
                  <>
                    {state(active)}
                    {active.reason === 'permission'
                      ? text.permission_error
                      : text[active.reason]}
                  </>
                ),
              },
              {
                key: 'actor',
                label: t('人员代号', 'Actor alias'),
                children: <Identifier lang={lang} full value={active.actor} />,
              },
              {
                key: 'resource',
                label: t('资源', 'Resource'),
                children: active.resource || '—',
              },
              {
                key: 'request',
                label: t('请求代号', 'Request alias'),
                children: (
                  <Identifier lang={lang} full value={active.request} />
                ),
              },
              {
                key: 'route',
                label: t('接口模板', 'Route'),
                children: active.method + ' ' + active.route,
              },
              {
                key: 'auth',
                label: t('登录方式与角色', 'Authentication and role'),
                children: [active.auth, active.role]
                  .filter(Boolean)
                  .join(' · '),
              },
              {
                key: 'rule',
                label: t('授权依据', 'Required'),
                children:
                  [active.permission, active.extra]
                    .filter(Boolean)
                    .join(' + ') || '—',
              },
              {
                key: 'scope',
                label: t('数据范围', 'Data scope'),
                children:
                  [active.scope, active.units].filter(Boolean).join(' · ') ||
                  '—',
              },
              {
                key: 'client',
                label: t('客户端与网段', 'Client and network'),
                children: active.client + ' · ' + active.source,
              },
              {
                key: 'time',
                label: t('记录时间', 'Recorded'),
                children:
                  date(active.createdAt, lang) +
                  (active.status ? ' · ' + active.elapsed + ' ms' : ''),
              },
            ]}
          />
          {active.paging && (
            <p>
              {t('分页参数', 'Paging')} · {active.paging}
            </p>
          )}
          {active.stack?.length ? (
            <>
              <p>{t('异常调用栈', 'Exception stack')}</p>
              <pre style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>
                {active.stack.join('\n')}
              </pre>
            </>
          ) : null}
          {active.changes.length > 0 && (
            <>
              <p>{t('变更前后对比', 'Changes')}</p>
              {active.changes.map((v) => (
                <div
                  className="yk-panel"
                  style={{ overflowWrap: 'anywhere' }}
                  key={v.field}
                >
                  {text[v.field] || v.field}
                  <div className="yk-muted">
                    {t('变更前', 'Before')} · {showValue(v.field, v.before)}
                  </div>
                  <div>
                    {t('变更后', 'After')} · {showValue(v.field, v.after)}
                  </div>
                </div>
              ))}
            </>
          )}
        </Modal>
      )}
    </>
  );
}
export default function AuditPlus(props: FeatureProps) {
  const t = tr(props.lang);
  return (
    <div className="yk-panel">
      <Tabs
        destroyOnHidden
        items={[
          {
            key: 'events',
            label: t('审计记录', 'Audit events'),
            children: <Events {...props} />,
          },
          ...(props.session.owner
            ? [
                {
                  key: 'archive',
                  label: t('归档与校验', 'Archives and verification'),
                  children: <Archives {...props} />,
                },
                {
                  key: 'files',
                  label: t('文件日志', 'Log files'),
                  children: <LogFiles {...props} />,
                },
              ]
            : []),
        ]}
      />
    </div>
  );
}
