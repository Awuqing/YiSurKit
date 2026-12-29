import { useState } from 'react';
import {
  Button,
  Drawer,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Tag,
  Timeline,
  Alert,
  Spin,
} from 'antd';
import type { Ticket } from '../../../../sdk/typescript/src';
import {
  Rows,
  tr,
  useLoad,
  useAction,
  date,
  LoadError,
  pageSize,
} from '../../system/shared';
import { contents, download, limit, validName } from '../../resources/fileData';
import { People } from '../People';
import type { FeatureProps } from '../shared';
import { timestamp } from '../localTime';
import { PaperClipOutlined, ReloadOutlined } from '@ant-design/icons';

function labels(t: ReturnType<typeof tr>): Record<string, string> {
  return {
    open: t('待受理', 'Open'),
    processing: t('处理中', 'In progress'),
    waiting: t('待补充', 'Waiting'),
    resolved: t('已解决', 'Resolved'),
    closed: t('已关闭', 'Closed'),
    claim: t('认领', 'Claim'),
    reply: t('回复', 'Reply'),
    assign: t('分派', 'Assign'),
    handover: t('已转交', 'Handed over'),
    wait: t('请对方补充', 'Request details'),
    resolve: t('标记解决', 'Resolve'),
    close: t('关闭工单', 'Close ticket'),
    reopen: t('重新打开', 'Reopen'),
  };
}
function choices(values: Record<string, string>) {
  return Object.entries(values).map(([value, label]) => ({ value, label }));
}
function Attach({
  lang,
  onFile,
}: {
  lang: FeatureProps['lang'];
  onFile: (f?: File) => void;
}) {
  const [err, set] = useState(false);
  const t = tr(lang);
  return (
    <Form.Item
      label={t('附件，可选，最多 4 MB', 'Attachment, optional, up to 4 MB')}
      extra={t(
        '文件会保存在文件管理中，并共享给提单人和客服。',
        'Stored in Files and shared with the requester and support.'
      )}
    >
      <input
        type="file"
        style={{ maxWidth: '100%' }}
        onChange={(e) => {
          const f = e.target.files?.[0];
          if (f && (!f.size || f.size > limit || !validName(f.name))) {
            set(true);
            e.target.value = '';
            onFile();
            return;
          }
          set(false);
          onFile(f);
        }}
      />
      {err && (
        <Alert
          type="warning"
          title={t(
            '请选择文件名有效且不超过 4 MB 的非空文件',
            'Choose a valid, non-empty file up to 4 MB'
          )}
        />
      )}
    </Form.Item>
  );
}
function useAttachment(client: FeatureProps['client']) {
  const [file, select] = useState<File>(),
    [saved, set] = useState<string>();
  return {
    select: (f?: File) => {
      select(f);
      set(undefined);
    },
    send: async () => {
      if (!file || saved) return saved;
      const uploaded = await client.upload({
        name: file.name,
        data: await contents(file),
      });
      set(uploaded.id);
      return uploaded.id;
    },
  };
}
export default function Tickets(props: FeatureProps) {
  const { client, lang, can } = props;
  const t = tr(lang),
    states = labels(t),
    staff = can('tickets.manage');
  const [view, choose] = useState(staff ? 'all' : 'mine'),
    [page, move] = useState(1),
    [word, search] = useState(''),
    [state, filter] = useState<string>();
  const [selected, open] = useState<string>(),
    [creating, create] = useState(false);
  const values = {
    keyword: word,
    view,
    state,
    limit: pageSize,
    offset: (page - 1) * pageSize,
  };
  const q = useLoad(() => client.tickets(values), JSON.stringify(values), lang);
  const priority = [
    t('普通', 'Normal'),
    t('重要', 'High'),
    t('紧急', 'Urgent'),
  ];
  const { run, busy } = useAction(lang);
  const att = useAttachment(client);
  const subject = (v: Ticket) => (
    <Button
      type="link"
      style={{ paddingInline: 0, maxWidth: '100%' }}
      onClick={() => open(v.id)}
    >
      <span className="yk-ellipsis">{v.subject}</span>
    </Button>
  );
  const stateNode = (v: Ticket) => (
    <Space wrap size={4}>
      <Tag
        color={
          v.state === 'open'
            ? 'orange'
            : v.state === 'resolved'
            ? 'green'
            : undefined
        }
      >
        {states[v.state]}
      </Tag>
      {!!v.priority && (
        <Tag color={v.priority === 2 ? 'red' : 'gold'}>
          {priority[v.priority]}
        </Tag>
      )}
      {!!v.due &&
        v.due * 1000 <= Date.now() &&
        !['resolved', 'closed'].includes(v.state) && (
          <Tag color="red">{t('已逾期', 'Overdue')}</Tag>
        )}
    </Space>
  );
  return (
    <section className="yk-panel">
      <div className="yk-toolbar">
        <Button
          type="primary"
          onClick={() => {
            att.select();
            create(true);
          }}
        >
          {t('提交工单', 'New ticket')}
        </Button>
        {staff && (
          <Select
            value={view}
            onChange={(v) => {
              move(1);
              choose(v);
            }}
            style={{ minWidth: 154 }}
            options={choices({
              all: t('全部工单', 'All tickets'),
              unassigned: t('待分派', 'Unassigned'),
              assigned: t('分派给我', 'Assigned to me'),
              overdue: t('已逾期', 'Overdue'),
              mine: t('我提交的', 'My requests'),
            })}
          />
        )}
        <Select
          value={state}
          allowClear
          onChange={(v) => {
            move(1);
            filter(v);
          }}
          style={{ minWidth: 126 }}
          placeholder={t('全部状态', 'All states')}
          options={['open', 'processing', 'waiting', 'resolved', 'closed'].map(
            (value) => ({ value, label: states[value] })
          )}
        />
        <Input.Search
          style={{ maxWidth: 270 }}
          allowClear
          placeholder={t('搜索标题或工单号', 'Title or ticket ID')}
          onSearch={(v) => {
            move(1);
            search(v.trim());
          }}
        />
        <Button
          icon={<ReloadOutlined />}
          aria-label={t('刷新', 'Refresh')}
          onClick={q.reload}
        />
      </div>
      <LoadError request={q} lang={lang} />
      <Rows<Ticket>
        lang={lang}
        loading={q.loading}
        rows={q.data?.items}
        rowKey={(v) => v.id}
        total={q.data?.total}
        page={page}
        onChange={move}
        columns={[
          {
            title: t('标题', 'Subject'),
            render: (_, v) => (
              <>
                {subject(v)}
                <div className="yk-muted">{v.category}</div>
              </>
            ),
          },
          {
            title: t('状态', 'State'),
            width: 196,
            render: (_, v) => stateNode(v),
          },
          ...(staff
            ? [
                {
                  title: t('提单人', 'Requester'),
                  width: 112,
                  ellipsis: true,
                  dataIndex: 'ownerName',
                },
              ]
            : []),
          {
            title: t('处理人', 'Assigned to'),
            width: 114,
            ellipsis: true,
            render: (_, v) => v.agentName || t('待分派', 'Unassigned'),
          },
          {
            title: t('更新时间', 'Updated'),
            width: 165,
            render: (_, v) => date(v.updatedAt, lang),
          },
        ]}
        compact={(v) => (
          <>
            {subject(v)}
            {stateNode(v)}
            <div className="yk-muted">
              {v.agentName || t('待分派', 'Unassigned')} ·{' '}
              {date(v.updatedAt, lang)}
            </div>
          </>
        )}
      />
      {creating && (
        <Modal
          title={t('提交工单', 'New ticket')}
          open
          onCancel={() => create(false)}
          footer={null}
        >
          <Form
            layout="vertical"
            initialValues={{ category: t('使用咨询', 'Question'), priority: 0 }}
            onFinish={(v) =>
              void run(async () => {
                const ticket = await client.openTicket({
                  ...v,
                  fileId: await att.send(),
                });
                create(false);
                move(1);
                choose('mine');
                filter(undefined);
                search('');
                open(ticket.id);
                q.reload();
              }, t('工单已提交', 'Ticket created'))
            }
          >
            <Form.Item
              name="subject"
              label={t('标题', 'Title')}
              rules={[{ required: true, whitespace: true }]}
            >
              <Input maxLength={160} />
            </Form.Item>
            <div className="yk-fields">
              <Form.Item
                name="category"
                label={t('问题类型', 'Category')}
                rules={[{ required: true, whitespace: true }]}
              >
                <Input maxLength={64} />
              </Form.Item>
              <Form.Item name="priority" label={t('优先级', 'Priority')}>
                <Select
                  options={priority.map((label, value) => ({ label, value }))}
                />
              </Form.Item>
            </div>
            <Form.Item
              name="body"
              label={t('问题描述', 'Description')}
              rules={[{ required: true, whitespace: true }]}
            >
              <Input.TextArea rows={5} maxLength={8192} />
            </Form.Item>
            {can('files') && <Attach lang={lang} onFile={att.select} />}
            <Button htmlType="submit" type="primary" loading={busy}>
              {t('提交', 'Submit')}
            </Button>
          </Form>
        </Modal>
      )}
      {selected && (
        <Detail
          {...props}
          id={selected}
          close={() => open(undefined)}
          refresh={q.reload}
        />
      )}
    </section>
  );
}
function Detail(
  props: FeatureProps & { id: string; close: () => void; refresh: () => void }
) {
  const { id, client, lang, can, close, refresh } = props;
  const t = tr(lang),
    states = labels(t);
  const q = useLoad(() => client.ticketDetail(id), id, lang);
  const v = q.data?.ticket,
    staff = can('tickets.manage');
  const [action, set] = useState('');
  const { run, busy } = useAction(lang);
  const att = useAttachment(client);
  const done = v?.state === 'closed' || v?.state === 'resolved';
  const choices = done
    ? ['reopen', ...(v?.state === 'resolved' ? ['close'] : [])]
    : [
        'reply',
        ...(staff
          ? [
              ...(!v?.agent ? ['claim'] : []),
              ...(can('users.read') ? ['assign'] : []),
              'wait',
              'resolve',
            ]
          : []),
        'close',
      ];
  return (
    <Drawer
      open
      size={640}
      title={v?.subject || t('工单详情', 'Ticket')}
      onClose={close}
    >
      <LoadError request={q} lang={lang} />
      {q.loading && <Spin />}
      {v && (
        <div className="yk-stack">
          <Space wrap>
            <Tag>{states[v.state]}</Tag>
            {v.category}
            <Button type="link" size="small" onClick={q.reload}>
              {t('刷新', 'Refresh')}
            </Button>
          </Space>
          <div className="yk-muted" style={{ overflowWrap: 'anywhere' }}>
            #{v.id}
            <br />
            {v.ownerName} → {v.agentName || t('待分派', 'Unassigned')}
            {!!v.due && ' · ' + t('截止 ', 'Due ') + date(v.due, lang)}
          </div>
          <Timeline
            items={q.data?.history.map((e) => ({
              key: e.revision,
              content: (
                <div style={{ overflowWrap: 'anywhere' }}>
                  <div className="yk-muted">
                    {e.actorName} ·{' '}
                    {e.action === 'open'
                      ? t('提交', 'Opened')
                      : states[e.action]}{' '}
                    · {date(e.time, lang)}
                  </div>
                  {e.body && (
                    <div style={{ whiteSpace: 'pre-wrap' }}>{e.body}</div>
                  )}
                  {e.fileId && (
                    <Button
                      type="link"
                      icon={<PaperClipOutlined />}
                      style={{ maxWidth: '100%' }}
                      onClick={() =>
                        void run(async () => {
                          const file = await client.downloadTicketFile(
                            id,
                            e.fileId
                          );
                          download(file.file, file.data);
                        })
                      }
                    >
                      <span className="yk-ellipsis">{e.filename}</span>
                    </Button>
                  )}
                </div>
              ),
            }))}
          />
          <Space wrap>
            {choices.map((a) => (
              <Button
                key={a}
                type={a === 'reply' || a === 'reopen' ? 'primary' : 'default'}
                onClick={() => {
                  att.select();
                  set(a);
                }}
              >
                {states[a]}
              </Button>
            ))}
          </Space>
          {action && (
            <Modal
              open
              title={states[action]}
              onCancel={() => set('')}
              footer={null}
            >
              <Form
                layout="vertical"
                onFinish={(values) =>
                  void run(async () => {
                    await client.updateTicket(id, {
                      action,
                      revision: v.revision,
                      body: values.body,
                      agent: values.agent,
                      due: timestamp(values.due),
                      fileId: await att.send(),
                    });
                    set('');
                    q.reload();
                    refresh();
                  }, t('工单已更新', 'Ticket updated'))
                }
              >
                {action === 'assign' && (
                  <Form.Item
                    name="agent"
                    label={t('处理人', 'Assignee')}
                    rules={[{ required: true }]}
                  >
                    <People client={client} lang={lang} />
                  </Form.Item>
                )}
                {(action === 'claim' || action === 'assign') && (
                  <Form.Item
                    name="due"
                    label={t('截止时间，可选', 'Due date, optional')}
                  >
                    <Input type="datetime-local" />
                  </Form.Item>
                )}
                <Form.Item
                  name="body"
                  label={t('说明', 'Message')}
                  rules={[
                    {
                      required: ['reply', 'wait', 'resolve'].includes(action),
                      whitespace: true,
                    },
                  ]}
                >
                  <Input.TextArea rows={4} maxLength={8192} />
                </Form.Item>
                {can('files') && <Attach lang={lang} onFile={att.select} />}
                <Button htmlType="submit" type="primary" loading={busy}>
                  {t('确认', 'Confirm')}
                </Button>
              </Form>
            </Modal>
          )}
        </div>
      )}
    </Drawer>
  );
}
