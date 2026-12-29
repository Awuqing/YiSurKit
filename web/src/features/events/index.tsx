import { useEffect, useState } from 'react';
import {
  Alert,
  Button,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Switch,
  Table,
  Tabs,
  Tag,
} from 'antd';
import { ReloadOutlined } from '@ant-design/icons';
import type { EventRecord, Hook } from '../../../../sdk/typescript/src';
import {
  Rows,
  tr,
  useLoad,
  useAction,
  date,
  LoadError,
  pageSize,
} from '../../system/shared';
import Jobs from './Jobs';
import Attempts from './Attempts';
import type { FeatureProps } from '../shared';

export default function Events(props: FeatureProps) {
  const { client, lang, can, params } = props;
  const linked = params?.get('id') || '';
  const [field, setField] = useState(linked ? 'eventId' : 'requestId');
  const t = tr(lang),
    [view, tab] = useState('log'),
    [page, move] = useState(1);
  const [name, choose] = useState<string>(),
    [state, filter] = useState<string>(),
    [query, search] = useState(linked);
  useEffect(() => {
    if (linked) { tab('log'); move(1); filter(undefined); choose(undefined); setField('eventId'); }
    search(linked);
  }, [linked]);
  const [adding, add] = useState(false),
    [detail, show] = useState<EventRecord>();
  const { run, busy } = useAction(lang);
  const directory = useLoad(() => client.eventDirectory(), 'hooks', lang);
  const input = {
    event: name,
    [field]: query,
    state,
    limit: pageSize,
    offset: (page - 1) * pageSize,
  };
  const records = useLoad(
    () => client.eventHistory(input),
    JSON.stringify(input),
    lang
  );
  const options = directory.data?.items.map((v) => ({
    value: v.name,
    label: v.title + ' · ' + v.name + ' v' + v.version,
  }));
  const title = (event: string) =>
    directory.data?.items.find((v) => v.name === event)?.title || event;
  const available = (hook: Hook) => directory.data?.targets.includes(hook.target)
    && directory.data.items.some((v) => v.name === hook.event);
  const states: Record<string, string> = {
    recorded: t('已记录', 'Recorded'),
    sent: t('已处理', 'Delivered'),
    pending: t('待处理', 'Pending'),
    skipped: t('已跳过', 'Skipped'),
    dead: t('投递失败', 'Failed'),
  };
  const status = (v: EventRecord) => (
    <Tag
      color={
        v.state === 'dead' ? 'red' : v.state === 'sent' ? 'green' : undefined
      }
    >
      {states[v.state] || v.state}
    </Tag>
  );
  const action = (v: EventRecord) => (
    <Space size={0}>
      <Button type="link" onClick={() => show(v)}>
        {t('详情', 'Details')}
      </Button>
      {v.state === 'dead' && (
        <Button
          type="link"
          onClick={() =>
            void run(async () => {
              await client.retryDelivery(v.id);
              records.reload();
            }, t('已重新排队', 'Queued'))
          }
        >
          {t('重试', 'Retry')}
        </Button>
      )}
    </Space>
  );
  const save = (v: Hook) =>
    run(async () => {
      await client.saveSubscription(v);
      add(false);
      directory.reload();
    }, t('订阅已更新', 'Subscription updated'));
  return (
    <section className="yk-panel">
      <Tabs
        activeKey={view}
        onChange={tab}
        items={[
          { key: 'log', label: t('处理记录', 'History') },
          { key: 'hooks', label: t('外部订阅', 'Webhooks') },
          ...(directory.data?.jobsEnabled ? [{ key: 'jobs', label: t('任务订阅', 'Job bindings') }] : []),
          { key: 'events', label: t('事件目录', 'Events') },
        ]}
      />
      <LoadError request={directory} lang={lang} />
      {view === 'log' ? (
        <>
          <div className="yk-toolbar">
            <Select
              allowClear
              showSearch={{ optionFilterProp: 'label' }}
              style={{ minWidth: 198, maxWidth: '100%' }}
              placeholder={t('所有事件', 'All events')}
              options={options}
              value={name}
              onChange={(v) => {
                choose(v);
                move(1);
              }}
            />
            <Select
              allowClear
              style={{ minWidth: 134 }}
              placeholder={t('全部状态', 'All states')}
              options={Object.entries(states).map(([value, label]) => ({
                value,
                label,
              }))}
              value={state}
              onChange={(v) => {
                filter(v);
                move(1);
              }}
            />
            <Select style={{ width: 145 }} value={field} aria-label={t('查询条件', 'Filter by')}
              options={[
                { value: 'requestId', label: t('请求编号', 'Request ID') },
                { value: 'eventId', label: t('事件编号', 'Event ID') },
                { value: 'resource', label: t('业务编号', 'Resource ID') },
                { value: 'consumer', label: t('接收方', 'Consumer') },
                { value: 'source', label: t('来源模块', 'Source') },
              ]} onChange={(v) => { move(1); setField(v); search(''); }} />
            <Input.Search
              key={field + query}
              defaultValue={query}
              allowClear
              style={{ maxWidth: 260 }}
              placeholder={t('输入完整内容', 'Exact value')}
              onSearch={(v) => {
                move(1);
                search(v.trim());
              }}
            />
            <Button
              aria-label={t('刷新', 'Refresh')}
              icon={<ReloadOutlined />}
              onClick={records.reload}
            />
          </div>
          <LoadError request={records} lang={lang} />
          <Rows<EventRecord>
            lang={lang}
            rowKey={(v) => v.id}
            rows={records.data?.items}
            loading={records.loading || busy}
            page={page}
            onChange={move}
            total={records.data?.total}
            columns={[
              { title: t('事件', 'Event'), render: (_, v) => title(v.event) },
              {
                title: t('来源模块', 'Source'),
                render: (_, v) => v.source || '—',
              },
              {
                title: t('接收方', 'Consumer'),
                render: (_, v) => v.consumer || '—',
              },
              { title: t('状态', 'State'), render: (_, v) => status(v) },
              { title: t('尝试次数', 'Attempts'), dataIndex: 'attempts' },
              {
                title: t('发生时间', 'Time'),
                render: (_, v) => date(v.createdAt, lang),
              },
              { title: t('操作', 'Actions'), render: (_, v) => action(v) },
            ]}
            compact={(v) => (
              <>
                <div className="yk-split">
                  {title(v.event)}
                  {status(v)}
                </div>
                <div className="yk-muted">
                  {v.consumer} · {date(v.createdAt, lang)}
                </div>
                {action(v)}
              </>
            )}
          />
          {detail && (
            <Modal
              open
              title={title(detail.event)}
              footer={null}
              onCancel={() => show(undefined)}
            >
              <div className="yk-stack" style={{ overflowWrap: 'anywhere' }}>
                <div>
                  {status(detail)} {detail.event} · v{detail.version}
                </div>
                {[
                  [t('事件编号', 'Event ID'), detail.eventId],
                  [t('业务编号', 'Resource ID'), detail.resource],
                  [t('来源模块', 'Source'), detail.source],
                  [t('订阅修订号', 'Subscription revision'), detail.revision],
                  [t('请求编号', 'Request ID'), detail.requestId],
                  [t('接收方', 'Receiver'), detail.consumer],
                  [t('响应码', 'HTTP status'), detail.status],
                  [t('上次处理', 'Last attempt'), date(detail.lastAt, lang)],
                  [t('下次尝试', 'Next attempt'), date(detail.readyAt ?? 0, lang)],
                ].map(([key, value]) => (
                  <div key={key}>
                    <div className="yk-muted">{key}</div>
                    {value || '—'}
                  </div>
                ))}
                {detail.traceId && can('observability.diagnose') && <a href={'#/observability?trace=' + detail.traceId}>
                  {t('追踪请求链路', 'View trace')}
                </a>}
                {detail.consumer && <Attempts id={detail.id} props={props} />}
              </div>
            </Modal>
          )}
        </>
      ) : view === 'jobs' && directory.data ? (
        <Jobs props={props} directory={directory.data} reload={directory.reload} />
      ) : view === 'events' ? (
        <div className="yk-stack">
        <details>
          <summary>{t('事件数据结构 · JSON', 'Event schema · JSON')}</summary>
          {directory.data?.fields.map((field) => <div key={field.name}>
            <code>{field.name}</code> · {field.type} · {field.description}
          </div>)}
        </details>
        <Table
          size="middle"
          rowKey="name"
          dataSource={directory.data?.items}
          loading={directory.loading}
          pagination={false}
          scroll={{ x: 560 }}
          columns={[
            {
              title: t('事件', 'Event'),
              render: (_, v) => (
                <>
                  {v.title}
                  <div className="yk-muted">{v.name}</div>
                </>
              ),
            },
            { title: t('版本', 'Version'), dataIndex: 'version' },
            { title: t('来源模块', 'Source'), dataIndex: 'source' },
            {
              title: t('当前订阅', 'Subscriptions'),
              render: (_, v) => v.consumers.join(' · ') || '—',
            },
          ]}
        />
        </div>
      ) : (
        <>
          <div className="yk-toolbar">
            {directory.data?.targets.length ? (
              <Button type="primary" onClick={() => add(true)}>
                {t('添加订阅', 'Subscribe')}
              </Button>
            ) : (
              <Alert
                type="info"
                title={t(
                  '请先在服务端配置回调地址和密钥。',
                  'Configure a webhook and signing secret on the server first.'
                )}
              />
            )}
          </div>
          <Table
            rowKey={(v) => v.event + '/' + v.target}
            loading={directory.loading}
            dataSource={directory.data?.subscriptions}
            scroll={{ x: 480 }}
            size="middle"
            pagination={false}
            columns={[
              { title: t('事件', 'Event'), render: (_, v) => title(v.event) },
              { title: t('接收方', 'Receiver'), render: (_, v) => (
                <div>{v.target}
                  {!available(v) && <div className="yk-muted">{t('事件或接收方未配置', 'Event or receiver unavailable')}</div>}
                </div>
              ) },
              {
                title: t('启用', 'Enabled'),
                render: (_, v) => (
                  <Switch
                    aria-label={title(v.event) + ' · ' + v.target}
                    disabled={!v.enabled && !available(v)}
                    checked={v.enabled}
                    loading={busy}
                    onChange={(enabled) => void save({ ...v, enabled })}
                  />
                ),
              },
            ]}
          />
          {adding && (
            <Modal
              title={t('添加订阅', 'Subscribe')}
              open
              footer={null}
              onCancel={() => add(false)}
            >
              <Form
                layout="vertical"
                onFinish={(v) =>
                  void save({ ...v, enabled: true, revision: 0 })
                }
              >
                <Form.Item
                  name="event"
                  label={t('事件', 'Event')}
                  rules={[{ required: true }]}
                >
                  <Select
                    showSearch={{ optionFilterProp: 'label' }}
                    options={options}
                  />
                </Form.Item>
                <Form.Item
                  name="target"
                  label={t('接收方', 'Receiver')}
                  rules={[{ required: true }]}
                >
                  <Select
                    options={directory.data?.targets.map((value) => ({
                      value,
                      label: value,
                    }))}
                  />
                </Form.Item>
                <Button type="primary" htmlType="submit" loading={busy}>
                  {t('保存', 'Save')}
                </Button>
              </Form>
            </Modal>
          )}
        </>
      )}
    </section>
  );
}
