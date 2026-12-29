import { useState } from 'react';
import {
  Alert,
  Button,
  Checkbox,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Space,
  Switch,
  Tag,
} from 'antd';
import {
  newKey,
  type Announcement,
  type AnnouncementInput,
  type NoticeDelivery,
  type NoticeTemplate,
} from '../../../../sdk/typescript/src';
import type { FeatureProps } from '../shared';
import {
  date,
  LoadError,
  pageSize,
  Rows,
  useAction,
  useLoad,
} from '../../system/shared';
import { block, emitInbox, keyRule, summary } from './ui';

const stamp = (v: string) => (v ? Math.floor(new Date(v).getTime() / 1000) : 0);
type Compose = Omit<AnnouncementInput, 'sendAt' | 'expiresAt' | 'values'> & {
  sendAt: string;
  expiresAt: string;
  parameters?: Record<string, string>;
};

function Editor({
  client,
  lang,
  close,
  saved,
}: FeatureProps & { close: () => void; saved: (id: string) => void }) {
  const { t, options, priority } = summary(lang);
  const [event] = useState(newKey);
  const { run, busy } = useAction(lang);
  const pref = useLoad(() => client.noticePreferences(), 'channels', lang);
  const [word, search] = useState('');
  const [choice, remember] = useState<NoticeTemplate>();
  const templates = useLoad(
    () => client.noticeCatalog({ word, limit: 200 }),
    word,
    lang,
  );
  const routes = useLoad(() => client.noticeChannels(), 'senders', lang);
  const published = templates.data?.items ?? [];
  const [form] = Form.useForm<Compose>();
  const audience = Form.useWatch('audience', form);
  const selected = Form.useWatch('template', form);
  const channels: string[] = Form.useWatch('channels', form) ?? [];
  const template =
    selected && choice?.key === selected
      ? choice
      : published.find((v) => v.key === selected);
  const alternate =
    routes.data?.items
      .filter(
        (v) =>
          v.backup &&
          channels.includes(v.channel) &&
          ['email', 'sms'].includes(v.channel),
      )
      .map((v) => v.channel) ?? [];
  const scheduled = Form.useWatch('sendAt', form);
  const delayed = Form.useWatch('delaySeconds', form);
  const [pending, confirm] = useState<AnnouncementInput>();
  const publish = () =>
    void run(async () => {
      if (!pending) return;
      const v = await client.publishNotice(pending);
      emitInbox();
      saved(v.id);
    }, t('通知已保存', 'Notification saved'));
  return (
    <Modal
      open
      width={720}
      title={t('发布公告', 'Publish announcement')}
      onCancel={close}
      okText={t('检查并发布', 'Review and publish')}
      onOk={() => form.submit()}
      okButtonProps={{ disabled: busy || !pref.data || !templates.data }}
    >
      <LoadError request={pref} lang={lang} />
      <LoadError request={routes} lang={lang} />
      <LoadError request={templates} lang={lang} />
      <Form<Compose>
        form={form}
        layout="vertical"
        initialValues={{
          audience: 'self',
          kind: 'notice',
          channels: ['inbox'],
          priority: 0,
        }}
        onFinish={({ parameters, sendAt, expiresAt, ...v }) => {
          confirm({
            ...v,
            eventId: event,
            preferBackup: v.preferBackup?.filter((channel) =>
              alternate.includes(channel),
            ),
            sendAt: stamp(sendAt),
            expiresAt: stamp(expiresAt),
            kind: template?.kind ?? v.kind,
            ...(template
              ? {
                  version: template.version,
                  values: template.variables?.map((name) => ({
                    name,
                    value: parameters?.[name] ?? '',
                  })),
                }
              : {}),
            ...(v.audience === 'self' || v.audience === 'all'
              ? { recipients: undefined }
              : {}),
          });
        }}
      >
        <div className="yk-dialog-grid">
          <Form.Item
            name="audience"
            label={t('接收对象', 'Audience')}
            rules={[{ required: true }]}
          >
            <Select
              options={options([
                'self',
                'all',
                'user',
                'role',
                'unit',
                'group',
              ])}
            />
          </Form.Item>
          <Form.Item
            name="channels"
            label={t('渠道', 'Channels')}
            rules={[{ required: true }]}
          >
            <Select
              mode="multiple"
              options={options(pref.data?.available ?? ['inbox'])}
            />
          </Form.Item>
        </div>
        {alternate.length > 0 && (
          <Form.Item
            name="preferBackup"
            preserve={false}
            label={t(
              '优先使用备用账号（失败时切换至主账号）',
              'Use a backup account first, then the primary on failure',
            )}
          >
            <Checkbox.Group options={options(alternate)} />
          </Form.Item>
        )}
        {audience && audience !== 'self' && audience !== 'all' && (
          <Form.Item
            name="recipients"
            label={
              audience === 'user'
                ? t('用户编号', 'User IDs')
                : t('角色、部门或组标识', 'Role, department or group keys')
            }
            preserve={false}
            rules={[{ required: true }]}
          >
            <Select
              open={false}
              mode="tags"
              tokenSeparators={[' ', ',', '，']}
              placeholder={t(
                '输入后回车，可粘贴多个编号',
                'Type or paste IDs and press Enter',
              )}
            />
          </Form.Item>
        )}
        <Form.Item name="template" label={t('通知模板', 'Template')}>
          <Select
            allowClear
            showSearch={{
              filterOption: false,
              onSearch: (value) => search(value.slice(0, 80)),
            }}
            loading={templates.loading}
            onChange={(key) => {
              remember(published.find((v) => v.key === key));
              search('');
            }}
            placeholder={t(
              '直接撰写或搜索模板标识',
              'Write directly or search by template key',
            )}
            options={published.map((v) => ({
              value: v.key,
              label: v.key + ' · v' + v.version,
            }))}
          />
        </Form.Item>
        {template ? (
          <>
            <p className="yk-muted">
              {template.subject} · {template.kind}
            </p>
            {template.variables?.map((name) => (
              <Form.Item
                key={name}
                label={name}
                name={['parameters', name]}
                rules={[{ required: true }]}
                preserve={false}
              >
                <Input maxLength={512} />
              </Form.Item>
            ))}
          </>
        ) : (
          <>
            <Form.Item
              name="kind"
              label={t('分类标识', 'Category key')}
              rules={[keyRule]}
            >
              <Input placeholder="notice" />
            </Form.Item>
            <Form.Item
              name="subject"
              label={t('消息标题', 'Subject')}
              preserve={false}
              rules={[{ required: true, whitespace: true }]}
            >
              <Input maxLength={160} />
            </Form.Item>
            <Form.Item
              name="body"
              label={t('消息正文', 'Message content')}
              preserve={false}
              rules={[{ required: true, whitespace: true }]}
            >
              <Input.TextArea rows={4} maxLength={8192} />
            </Form.Item>
          </>
        )}
        <div className="yk-dialog-grid">
          <Form.Item name="priority" label={t('优先级', 'Priority')}>
            <Select
              options={priority.map((label, value) => ({ label, value }))}
            />
          </Form.Item>
          <Form.Item name="target" label={t('关联页面', 'Related page')}>
            <Input placeholder="/jobs?id=…" maxLength={255} />
          </Form.Item>
          {channels.includes('inbox') && (
            <>
              <Form.Item name="pinned" valuePropName="checked" preserve={false}>
                <Checkbox>{t('置顶', 'Pin')}</Checkbox>
              </Form.Item>
              <Form.Item
                name="confirm"
                valuePropName="checked"
                preserve={false}
              >
                <Checkbox>
                  {t('需要接收人确认', 'Require acknowledgement')}
                </Checkbox>
              </Form.Item>
            </>
          )}
          {channels.includes('email') && (
            <>
              <Form.Item name="html" valuePropName="checked" preserve={false}>
                <Checkbox>{t('HTML 邮件', 'HTML email')}</Checkbox>
              </Form.Item>
              <Form.Item
                name="attachment"
                label={t(
                  '我的附件文件编号（最多 2 MiB）',
                  'My file ID (up to 2 MiB)',
                )}
                preserve={false}
              >
                <Input />
              </Form.Item>
            </>
          )}
        </div>
        <details className="yk-change">
          <summary>
            {t('定时、周期和告警合并', 'Scheduling and alert suppression')}
          </summary>
          <div className="yk-dialog-grid">
            <Form.Item
              name="sendAt"
              label={t('发送时间（留空立即发送）', 'Send at (blank for now)')}
            >
              <Input type="datetime-local" disabled={!!delayed} />
            </Form.Item>
            <Form.Item
              name="delaySeconds"
              label={t(
                '延迟秒数（与指定时间二选一）',
                'Delay in seconds instead of a date',
              )}
            >
              <InputNumber
                min={0}
                max={31622400}
                precision={0}
                disabled={!!scheduled}
              />
            </Form.Item>
            <Form.Item name="expiresAt" label={t('有效期至', 'Expires at')}>
              <Input type="datetime-local" />
            </Form.Item>
            <Form.Item
              name="interval"
              label={t(
                '重复间隔（秒，至少 60）',
                'Repeat interval in seconds (min 60)',
              )}
            >
              <InputNumber min={60} precision={0} />
            </Form.Item>
            <Form.Item
              name="repeat"
              label={t('额外发送次数', 'Additional sends')}
            >
              <InputNumber min={1} max={365} precision={0} />
            </Form.Item>
            <Form.Item name="alertKey" label={t('告警标识', 'Alert key')}>
              <Input placeholder="disk_space" />
            </Form.Item>
            <Form.Item
              name="suppressSeconds"
              label={t('合并时长（秒）', 'Suppress for (seconds)')}
            >
              <InputNumber min={0} max={86400} precision={0} />
            </Form.Item>
            <Form.Item name="recovered" valuePropName="checked">
              <Checkbox>{t('发送恢复通知', 'Send recovery notice')}</Checkbox>
            </Form.Item>
          </div>
        </details>
      </Form>
      {pending && (
        <Modal
          open
          title={t('确认发布', 'Confirm publication')}
          confirmLoading={busy}
          onCancel={() => confirm(undefined)}
          okText={t('确认发送', 'Send notification')}
          onOk={publish}
        >
          <p>{template?.subject ?? pending.subject}</p>
          <p>
            {options([pending.audience])[0].label} ·{' '}
            {options(pending.channels)
              .map((v) => v.label)
              .join(' / ')}
          </p>
          {pending.recipients && (
            <p style={block}>{pending.recipients.join(', ')}</p>
          )}
          <p>
            {pending.delaySeconds
              ? t('延迟 ', 'Delay ') + pending.delaySeconds + ' s'
              : pending.sendAt
              ? date(pending.sendAt, lang)
              : t('立即发送', 'Send now')}
          </p>
          <Alert
            showIcon
            type="warning"
            title={t(
              '外部渠道已接收的消息无法撤回。',
              'Messages already accepted by external services cannot be recalled.',
            )}
          />
        </Modal>
      )}
    </Modal>
  );
}

export function Announcements(
  props: FeatureProps & { deliveries: (id: string) => void },
) {
  const { client, lang, deliveries } = props;
  const { t, status, text } = summary(lang);
  const [editing, edit] = useState(false);
  const { run, busy } = useAction(lang);
  const [page, setPage] = useState(1);
  const rows = useLoad(
    () =>
      client.announcements({ limit: pageSize, offset: (page - 1) * pageSize }),
    String(page),
    lang,
  );
  const counts = (a: Announcement) => (
    <div>
      {t('已读', 'Read')} {a.read}/{a.sent} · {t('已确认', 'Confirmed')}{' '}
      {a.confirmed} · {t('待确认', 'Pending')} {a.unconfirmed}
      {a.merged > 0 && ' · ' + t('已合并', 'Merged') + ' ' + a.merged}
    </div>
  );
  const actions = (a: Announcement) => (
    <div className="yk-actions">
      <Button type="link" onClick={() => deliveries(a.id)}>
        {t('投递详情', 'Delivery details')}
      </Button>
      {a.state !== 'recalled' && (
        <Popconfirm
          title={t(
            '撤回站内信并取消未发送任务？',
            'Recall internal messages and cancel pending deliveries?',
          )}
          onConfirm={() =>
            void run(async () => {
              await client.recallNotice(a.id);
              emitInbox();
              rows.reload();
            })
          }
        >
          <Button type="link" danger disabled={busy}>
            {t('撤回', 'Recall')}
          </Button>
        </Popconfirm>
      )}
    </div>
  );
  return (
    <>
      <div className="yk-toolbar">
        <Button onClick={rows.reload}>{t('刷新', 'Refresh')}</Button>
        <Button type="primary" className="yk-end" onClick={() => edit(true)}>
          {t('发布公告', 'Publish announcement')}
        </Button>
      </div>
      <LoadError request={rows} lang={lang} />
      <Rows<Announcement>
        lang={lang}
        rows={rows.data?.items}
        total={rows.data?.total}
        loading={rows.loading}
        page={page}
        onChange={setPage}
        rowKey={(v) => v.id}
        columns={[
          { title: t('公告', 'Subject'), dataIndex: 'subject', ellipsis: true },
          {
            title: t('对象与渠道', 'Audience'),
            render: (_, a) => (
              <>
                {text(a.audience)}
                <div className="yk-muted">
                  {a.channels.map(text).join(' / ')}
                </div>
              </>
            ),
          },
          {
            title: t('发布状态', 'Status'),
            render: (_, a) => (
              <>
                {status(a.state)}
                <div>{date(a.nextAt || a.createdAt, lang)}</div>
              </>
            ),
          },
          {
            title: t('站内阅读与确认', 'Inbox progress'),
            render: (_, a) => counts(a),
          },
          { title: t('操作', 'Actions'), render: (_, a) => actions(a) },
        ]}
        compact={(a) => (
          <>
            <p style={block}>
              {a.subject} {status(a.state)}
            </p>
            <div>{date(a.nextAt || a.createdAt, lang)}</div>
            {counts(a)}
            {actions(a)}
          </>
        )}
      />
      {editing && (
        <Editor
          {...props}
          close={() => edit(false)}
          saved={(id) => {
            edit(false);
            deliveries(id);
          }}
        />
      )}
    </>
  );
}
export function Deliveries({
  client,
  lang,
  id,
  clear,
}: FeatureProps & { id: string; clear: () => void }) {
  const { t, text, status, options } = summary(lang);
  const { run, busy } = useAction(lang);
  const [filter, set] = useState({
    page: 1,
    state: '',
    channel: '',
    unconfirmed: false,
  });
  const [view, open] = useState<NoticeDelivery>();
  const [cost, price] = useState(0);
  const change = (q: Partial<typeof filter>) =>
    set({ ...filter, page: 1, ...q });
  const rows = useLoad(
    () =>
      client.noticeDeliveries({
        noticeId: id,
        state: filter.state,
        channel: filter.channel,
        unconfirmed: filter.unconfirmed,
        limit: pageSize,
        offset: (filter.page - 1) * pageSize,
      }),
    JSON.stringify([filter, id]),
    lang,
  );
  const detail = (v: NoticeDelivery) => (
    <Button
      type="link"
      onClick={() => {
        open(v);
        price(0);
      }}
    >
      {t('查看记录', 'View log')}
    </Button>
  );
  const update = (action: string) =>
    void run(async () => {
      await client.updateDelivery(view!.id, { action, costMicros: cost });
      rows.reload();
      open(undefined);
    }, t('记录已更新', 'Updated'));
  const delivered =
    rows.data?.stats
      .filter((r) => r.state === 'delivered')
      .reduce((n, r) => n + r.count, 0) ?? 0;
  const failed =
    rows.data?.stats
      .filter((r) => r.state === 'failed')
      .reduce((n, r) => n + r.count, 0) ?? 0;
  const attempted = rows.data?.stats.reduce((n, r) => n + r.attempts, 0) ?? 0;
  const submitted =
    rows.data?.stats
      .filter((r) => r.state === 'submitted')
      .reduce((n, r) => n + r.count, 0) ?? 0;
  const rate = (n: number) =>
    rows.data?.total ? ((n * 100) / rows.data.total).toFixed(1) + '%' : '—';
  return (
    <>
      <div className="yk-toolbar">
        {id && (
          <Button
            onClick={() => {
              clear();
              change({});
            }}
          >
            {t('查看全部公告', 'All announcements')}
          </Button>
        )}
        <Select
          aria-label={t('状态', 'Status')}
          value={filter.state}
          options={[
            { value: '', label: t('全部状态', 'All states') },
            ...options([
              'waiting',
              'queued',
              'sending',
              'submitted',
              'delivered',
              'unknown',
              'failed',
              'skipped',
              'canceled',
            ]),
          ]}
          onChange={(state) => change({ state })}
        />
        <Select
          aria-label={t('渠道', 'Channels')}
          value={filter.channel}
          options={[
            { value: '', label: t('全部渠道', 'All channels') },
            ...options([
              'inbox',
              'email',
              'sms',
              'push',
              'webhook',
              'wecom',
              'feishu',
              'dingtalk',
            ]),
          ]}
          onChange={(channel) => change({ channel })}
        />
        <Checkbox
          checked={filter.unconfirmed}
          onChange={(e) => change({ unconfirmed: e.target.checked })}
        >
          {t('仅待确认人员', 'Pending acknowledgements')}
        </Checkbox>
        <Button onClick={rows.reload}>{t('刷新', 'Refresh')}</Button>
      </div>
      <LoadError lang={lang} request={rows} />
      {rows.data && (
        <details className="yk-change">
          <summary>
            {t('发送尝试', 'Send attempts')} {attempted} ·{' '}
            {t('已提交待回执', 'Awaiting receipt')} {submitted} ·{' '}
            {t('筛选结果中已送达占比', 'Delivered share')} {rate(delivered)} ·{' '}
            {t('失败占比', 'Failed share')} {rate(failed)}
          </summary>
          {rows.data.stats.map((s) => (
            <div className="yk-toolbar" key={s.channel + s.state}>
              {text(s.channel)}
              {status(s.state)}
              {s.count} · {t('累计耗时', 'Time')} {s.durationMs} ms ·{' '}
              {t('费用', 'Cost')} {(s.costMicros / 1e6).toFixed(6)}
              {s.receipts > 0 && (
                <span>
                  {t('收到回执', 'Receipts')} {s.receipts} ·{' '}
                  {t('平均回执耗时', 'Mean receipt delay')}{' '}
                  {(s.receiptSeconds / s.receipts).toFixed(1)} s
                </span>
              )}
            </div>
          ))}
        </details>
      )}
      <Rows<NoticeDelivery>
        lang={lang}
        rows={rows.data?.items}
        total={rows.data?.total}
        loading={rows.loading}
        page={filter.page}
        onChange={(page) => change({ page })}
        rowKey={(v) => v.id}
        columns={[
          { title: t('消息', 'Message'), dataIndex: 'subject', ellipsis: true },
          {
            title: t('接收人', 'Recipient'),
            render: (_, v) => v.name || v.userId,
          },
          { title: t('渠道', 'Channel'), render: (_, v) => text(v.channel) },
          { title: t('状态', 'Status'), render: (_, v) => status(v.state) },
          {
            title: t('实际或计划时间', 'Sent or scheduled'),
            render: (_, v) => date(v.sentAt || v.dueAt, lang),
          },
          { title: t('操作', 'Actions'), render: (_, v) => detail(v) },
        ]}
        compact={(v) => (
          <>
            <p style={block}>{v.subject}</p>
            <div>
              {v.name} · {text(v.channel)} {status(v.state)}
            </div>
            {detail(v)}
          </>
        )}
      />
      {view && (
        <Modal
          open
          title={view.subject}
          onCancel={() => open(undefined)}
          footer={null}
        >
          <p>
            {view.name} · {text(view.channel)} · {status(view.state)}{' '}
            {text(view.reason)}
          </p>
          <p style={block}>{view.body}</p>
          {view.deviceId && (
            <p>
              {t('推送设备编号', 'Push device ID')} {view.deviceId}
            </p>
          )}
          <p>
            {t('尝试次数', 'Attempts')} {view.attempts} · {view.route} ·{' '}
            {view.durationMs} ms
          </p>
          {view.receiptAt ? (
            <p>
              {t('回执时间', 'Received')} {date(view.receiptAt, lang)} ·{' '}
              {t('累计费用', 'Total cost')} {(view.costMicros / 1e6).toFixed(6)}
            </p>
          ) : null}
          <p>
            {t('已读时间', 'Read')} {date(view.readAt, lang)} ·{' '}
            {t('确认时间', 'Confirmed')} {date(view.confirmedAt, lang)}
          </p>
          {['unknown', 'submitted'].includes(view.state) && (
            <>
              <Alert
                type="warning"
                title={t(
                  '仅在核对真实渠道回执后更新投递结果。',
                  'Only update after verifying the provider receipt.',
                )}
              />
              <p>
                {t('费用（微单位）', 'Cost (millionths)')}{' '}
                <InputNumber
                  min={0}
                  max={1e12}
                  precision={0}
                  value={cost}
                  onChange={(v) => price(v ?? 0)}
                />
              </p>
              <Space wrap>
                <Button disabled={busy} onClick={() => update('delivered')}>
                  {t('记录送达', 'Record delivery')}
                </Button>
                <Button disabled={busy} onClick={() => update('failed')}>
                  {t('记录失败', 'Record failure')}
                </Button>
              </Space>
            </>
          )}
          {view.state === 'failed' && view.reason !== 'template' && (
            <Popconfirm
              title={t('确认重新投递本条消息？', 'Resend this message?')}
              onConfirm={() => update('resend')}
            >
              <Button disabled={busy}>{t('手工补发', 'Resend')}</Button>
            </Popconfirm>
          )}
        </Modal>
      )}
    </>
  );
}
