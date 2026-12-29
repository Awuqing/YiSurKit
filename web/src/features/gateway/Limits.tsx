import { useEffect, useState } from 'react';
import {
  Button,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
} from 'antd';
import { PlusOutlined, ReloadOutlined } from '@ant-design/icons';
import type {
  CallLimit,
  CallLimitInput,
  EndpointInfo,
  RouteUsage,
  UsageQuery,
} from '../../../../sdk/typescript/src';
import {
  LoadError,
  Rows,
  date,
  pageSize,
  tr,
  useAction,
  useLoad,
} from '../../system/shared';
import { bytes } from '../../resources/shared';
import type { FeatureProps } from '../shared';
import { People } from '../People';

type Base = Pick<FeatureProps, 'client' | 'lang'>;
type Props = Base & { apis: EndpointInfo[]; usage: boolean };
function Target({
  client,
  lang,
  scope,
  id,
  value,
  onChange,
}: Base & {
  scope: string;
  id?: string;
  value?: string;
  onChange?: (s: string) => void;
}) {
  const [keyword, search] = useState('');
  const [debounced, filter] = useState('');
  useEffect(() => {
    const handle = setTimeout(() => filter(keyword.trim()), 250);
    return () => clearTimeout(handle);
  }, [keyword]);
  const q = useLoad(
    () => client.callTargets({ scope, keyword: debounced }),
    JSON.stringify([scope, debounced]),
    lang
  );
  return (
    <>
      <LoadError request={q} lang={lang} />
      <Select
        id={id}
        value={value}
        onChange={onChange}
        loading={q.loading}
        showSearch={{ filterOption: false, onSearch: search }}
        options={q.data?.items.map((v) => ({
          value: v.id,
          label: v.name + ' · ' + v.id.slice(-8),
        }))}
      />
    </>
  );
}
function Caller({ scope, client, lang }: Base & { scope: string }) {
  const t = tr(lang);
  if (scope === 'global') return null;
  return (
    <Form.Item
      label={t('指定对象', 'Target')}
      name="target"
      rules={[{ required: true, whitespace: true }]}
    >
      {scope === 'ip' ? (
        <Input maxLength={64} placeholder="192.0.2.1" />
      ) : scope === 'user' ? (
        <People client={client} lang={lang} />
      ) : (
        <Target key={scope} scope={scope} client={client} lang={lang} />
      )}
    </Form.Item>
  );
}
function Usage({
  client,
  lang,
  query,
  apis,
}: Base & { query: UsageQuery; apis: EndpointInfo[] }) {
  const t = tr(lang);
  const [page, move] = useState(1);
  const q = useLoad(
    () => client.accessUsage(query),
    JSON.stringify(query),
    lang
  );
  const name = (v: RouteUsage) => {
    const op = apis.find((o) => o.name === v.operation);
    return op?.rule.title || op?.summary || v.operation;
  };
  const rate = (v: RouteUsage) =>
    ((v.success * 100) / v.requests).toFixed(1) + '%';
  const body = (v: RouteUsage) => bytes(v.received) + ' / ' + bytes(v.sent);
  const avg = (v: RouteUsage) => Math.round(v.elapsed / v.requests) + ' ms';
  return (
    <>
      <LoadError request={q} lang={lang} />
      {q.data?.dropped ? (
        <div role="status">
          {t('当前实例未写入的记录', 'Unrecorded on this instance')} ·{' '}
          {q.data.dropped}
        </div>
      ) : null}
      <Rows<RouteUsage>
        lang={lang}
        loading={q.loading}
        page={page}
        onChange={move}
        rows={q.data?.items.slice((page - 1) * pageSize, page * pageSize)}
        total={q.data?.items.length}
        rowKey={(v) => v.operation}
        columns={[
          {
            title: t('接口', 'Endpoint'),
            render: (_, v) => <span title={v.operation}>{name(v)}</span>,
          },
          { title: t('调用次数', 'Requests'), dataIndex: 'requests' },
          { title: t('成功率', 'Success'), render: (_, v) => rate(v) },
          { title: t('超限次数', 'Limited'), dataIndex: 'rejected' },
          { title: t('平均耗时', 'Avg. time'), render: (_, v) => avg(v) },
          {
            title: t('接收 / 发送', 'Received / sent'),
            render: (_, v) => body(v),
          },
          {
            title: t('最近调用', 'Last request'),
            render: (_, v) => date(v.last, lang),
          },
        ]}
        compact={(v) => (
          <>
            <div>
              {name(v)} · {date(v.last, lang)}
            </div>
            <div>
              {t('成功', 'Success')} {v.success} / {v.requests} · {rate(v)} ·{' '}
              {t('超限', 'Limited')} {v.rejected}
            </div>
            <span className="yk-muted">
              {avg(v)} · {body(v)}
            </span>
          </>
        )}
      />
    </>
  );
}
export default function Limits({ client, lang, apis, usage }: Props) {
  const t = tr(lang);
  const [page, move] = useState(1);
  const [current, edit] = useState<Partial<CallLimit>>();
  const [scope, choose] = useState('global');
  const [submission, refresh] = useState(0);
  const [query, search] = useState<UsageQuery>({ days: 1 });
  const [form] = Form.useForm();
  const [criteria] = Form.useForm();
  const { run, busy } = useAction(lang);
  const q = useLoad(
    () => client.callLimits({ offset: (page - 1) * pageSize, limit: pageSize }),
    String(page),
    lang
  );
  const labels: Record<string, string> = {
    global: t('全站', 'All callers'),
    user: t('用户', 'User'),
    ip: t('IP 地址', 'IP address'),
    credential: t('访问凭据', 'Credential'),
    application: t('外部应用', 'Application'),
  };
  const scopes = q.data?.scopes.map((value) => ({
    value,
    label: labels[value],
  }));
  const opName = (name: string) => {
    const api = apis.find((a) => a.name === name);
    return api
      ? (api.rule.title || api.summary) + ' · ' + api.method + ' ' + api.path
      : name || t('全部适用接口', 'All eligible endpoints');
  };
  const allowed = apis.filter(
    (a) =>
      usage ||
      (scope === 'application'
        ? ['OAuthExchange', 'OAuthUserInfo'].includes(a.name)
        : scope === 'credential'
        ? a.credential
        : a.limitable)
  );
  const calls = (kind: string, f: typeof form) => (
    <>
      <Form.Item label={t('调用方', 'Caller')} name="scope">
        <Select
          style={{ minWidth: 135 }}
          options={scopes}
          onChange={(value) => {
            choose(value);
            f.resetFields(['target', 'operation']);
          }}
        />
      </Form.Item>
      <Caller scope={kind} client={client} lang={lang} />
      <Form.Item label={t('接口', 'Endpoint')} name="operation">
        <Select
          style={{ minWidth: 200, maxWidth: '100%' }}
          showSearch={{ optionFilterProp: 'label' }}
          allowClear
          placeholder={t('全部适用接口', 'All eligible endpoints')}
          options={allowed.map((v) => ({
            value: v.name,
            label: opName(v.name),
          }))}
        />
      </Form.Item>
    </>
  );
  const subject = (v: Partial<CallLimit>) =>
    [labels[v.scope || 'global'], v.name].filter(Boolean).join(' · ');
  const count = (used: number, max: number) =>
    used + ' / ' + (max || t('不限', 'no limit'));
  const actions = (v: CallLimit) => (
    <div className="yk-actions">
      <Button
        size="small"
        type="link"
        onClick={() => {
          choose(v.scope);
          edit(v);
        }}
      >
        {t('调整', 'Edit')}
      </Button>
      <Popconfirm
        title={t('移除这条限额？', 'Remove this limit?')}
        onConfirm={() =>
          run(async () => {
            await client.removeCallLimit(v.id!, { revision: v.revision });
            if (page > 1 && q.data?.items.length === 1) move(page - 1);
            else q.reload();
          }, t('已移除', 'Removed'))
        }
      >
        <Button size="small" type="link" danger disabled={busy}>
          {t('移除', 'Remove')}
        </Button>
      </Popconfirm>
    </div>
  );
  if (usage)
    return (
      <div className="yk-stack">
        <Form
          form={criteria}
          layout="vertical"
          className="yk-actions"
          initialValues={{ scope: 'global' }}
          onFinish={(v) => {
            refresh((i) => i + 1);
            search({
              ...v,
              target: v.scope === 'global' ? undefined : v.target,
              operation: v.operation,
            });
          }}
        >
          {calls(scope, criteria)}
          <Form.Item
            label={t('统计周期', 'Period')}
            name="days"
            initialValue={1}
          >
            <Select
              style={{ minWidth: 116 }}
              options={[1, 7, 30, 90].map((value) => ({
                value,
                label: t('近' + value + '天', 'Last ' + value + 'd'),
              }))}
            />
          </Form.Item>
          <Form.Item label=" ">
            <Button type="primary" htmlType="submit">
              {t('查询', 'Search')}
            </Button>
          </Form.Item>
        </Form>
        <LoadError request={q} lang={lang} />
        <Usage
          key={submission}
          client={client}
          lang={lang}
          apis={apis}
          query={query}
        />
      </div>
    );
  return (
    <>
      <div className="yk-toolbar">
        <Button
          type="primary"
          icon={<PlusOutlined />}
          onClick={() => {
            choose('global');
            edit({});
          }}
        >
          {t('新增限额', 'New limit')}
        </Button>
        <Button
          icon={<ReloadOutlined />}
          loading={q.loading}
          onClick={() => q.reload()}
        >
          {t('刷新', 'Refresh')}
        </Button>
      </div>
      <LoadError request={q} lang={lang} />
      <Rows<CallLimit>
        lang={lang}
        loading={q.loading}
        rowKey={(v) => v.id!}
        rows={q.data?.items}
        page={page}
        onChange={move}
        total={q.data?.total}
        columns={[
          {
            title: t('调用方', 'Caller'),
            render: (_, v) => <span title={v.target}>{subject(v)}</span>,
          },
          {
            title: t('接口', 'Endpoint'),
            render: (_, v) => opName(v.operation),
          },
          {
            title: t('本分钟 / 上限', 'Minute / limit'),
            render: (_, v) => count(v.minuteUsed, v.perMinute),
          },
          {
            title: t('今日 / 上限', 'Today / limit'),
            render: (_, v) => count(v.dayUsed, v.perDay),
          },
          { title: t('操作', 'Actions'), render: (_, v) => actions(v) },
        ]}
        compact={(v) => (
          <>
            <div>
              {subject(v)} · {opName(v.operation)}
            </div>
            <div>
              {t('本分钟', 'Minute')} {count(v.minuteUsed, v.perMinute)} ·{' '}
              {t('今日', 'Today')} {count(v.dayUsed, v.perDay)}
            </div>
            {actions(v)}
          </>
        )}
      />
      {current && (
        <Modal
          open
          title={
            current.id
              ? t('调整限额', 'Edit limit')
              : t('新增限额', 'New limit')
          }
          okText={t('保存', 'Save')}
          confirmLoading={busy}
          onOk={() => form.submit()}
          onCancel={() => edit(undefined)}
        >
          <Form
            form={form}
            layout="vertical"
            preserve={false}
            clearOnDestroy
            initialValues={{ scope: 'global', ...current }}
            onFinish={(v: CallLimitInput) =>
              void run(async () => {
                await client.setCallLimit({
                  id: current.id,
                  revision: current.revision || 0,
                  scope: current.scope || v.scope,
                  target:
                    current.target ??
                    (v.scope === 'global' ? '' : (v.target || '').trim()),
                  operation: current.operation ?? v.operation ?? '',
                  perMinute: v.perMinute || 0,
                  perDay: v.perDay || 0,
                });
                edit(undefined);
                move(1);
                q.reload();
              }, t('已保存', 'Saved'))
            }
          >
            {current.id ? (
              <p>
                {subject(current)} · {opName(current.operation || '')}
              </p>
            ) : (
              calls(scope, form)
            )}
            <Form.Item
              label={t('每分钟次数', 'Requests per minute')}
              name="perMinute"
            >
              <InputNumber
                min={0}
                max={100000000}
                precision={0}
                placeholder={t('不限', 'No limit')}
                style={{ width: '100%' }}
              />
            </Form.Item>
            <Form.Item
              label={t('每日次数', 'Requests per day')}
              name="perDay"
              dependencies={['perMinute']}
              rules={[
                ({ getFieldValue }) => ({
                  validator: (_, v) =>
                    v > 0 || getFieldValue('perMinute') > 0
                      ? Promise.resolve()
                      : Promise.reject(
                          new Error(
                            t(
                              '至少设置一项大于零的限额',
                              'Set at least one positive limit'
                            )
                          )
                        ),
                }),
              ]}
              extra={t(
                '每日按 UTC 零点重置。登录、退出和限额管理不受影响。',
                'Resets at midnight UTC. Sign-in, sign-out and limit management are exempt.'
              )}
            >
              <InputNumber
                min={0}
                max={10000000000}
                precision={0}
                placeholder={t('不限', 'No limit')}
                style={{ width: '100%' }}
              />
            </Form.Item>
          </Form>
        </Modal>
      )}
    </>
  );
}
