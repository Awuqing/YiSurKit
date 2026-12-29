import { useEffect, useState } from 'react';
import {
  Button,
  Checkbox,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Tabs,
  Tag,
} from 'antd';
import type {
  Notice,
  NoticeRule,
  NoticeSettings,
} from '../../../../sdk/typescript/src';
import { timezones, type FeatureProps } from '../shared';
import {
  date,
  LoadError,
  pageSize,
  Rows,
  useAction,
  useLoad,
} from '../../system/shared';
import { block, emitInbox, languages, summary } from './ui';
import { Announcements, Deliveries } from './Manage';
import Templates from './Templates';
import { PushDevices } from './Devices';
import Channels from './Channels';

function Inbox({ client, lang }: FeatureProps) {
  const { t, text, priority } = summary(lang);
  const { run, busy } = useAction(lang);
  const [selected, set] = useState<string[]>([]);
  const [view, show] = useState<Notice>();
  const [filter, query] = useState({
    word: '',
    kind: '',
    mode: 'all',
    page: 1,
  });
  const archived = filter.mode === 'archive';
  const rows = useLoad(
    () =>
      client.inbox({
        word: filter.word,
        kind: filter.kind,
        unread: filter.mode === 'unread',
        archived,
        limit: pageSize,
        offset: (filter.page - 1) * pageSize,
      }),
    JSON.stringify(filter),
    lang,
  );
  const change = (v: Partial<typeof filter>) => {
    query({ ...filter, page: 1, ...v });
    set([]);
  };
  const reload = rows.reload;
  useEffect(() => {
    const refresh = () => {
      set([]);
      reload();
    };
    window.addEventListener('kit:inbox-changed', refresh);
    return () => window.removeEventListener('kit:inbox-changed', refresh);
  }, [reload]);
  const mark = (id: string, action: string) =>
    void run(async () => {
      await client.markNotice(id, {
        action,
        ...(id === 'batch' ? { ids: selected } : {}),
      });
      set([]);
      show(undefined);
      reload();
      emitInbox();
    }, t('消息已更新', 'Inbox updated'));
  const open = (v: Notice) => {
    show(v);
    if (!v.readAt)
      void run(async () => {
        await client.markNotice(v.id, { action: 'read' });
        reload();
        emitInbox();
      });
  };
  const check = (row: Notice) => (
    <Checkbox
      aria-label={t('选择', 'Select') + ' ' + row.subject}
      checked={selected.includes(row.id)}
      onChange={(e) =>
        set(
          e.target.checked
            ? [...selected, row.id]
            : selected.filter((x) => x !== row.id),
        )
      }
    />
  );
  const subject = (v: Notice) => (
    <Space wrap size="small">
      {v.pinned && <Tag color="blue">{t('置顶', 'Pinned')}</Tag>}
      {!v.readAt && <Tag color="processing">{t('未读', 'Unread')}</Tag>}
      {v.priority > 0 && (
        <Tag color={v.priority === 2 ? 'red' : 'orange'}>
          {priority[v.priority]}
        </Tag>
      )}
      <Button
        style={{
          maxWidth: '100%',
          height: 'auto',
          ...block,
          textAlign: 'start',
        }}
        type="link"
        onClick={() => open(v)}
      >
        {v.subject}
      </Button>
    </Space>
  );
  const actions = (v: Notice) => (
    <div className="yk-actions">
      {v.confirm && !v.confirmedAt ? (
        <Button disabled={busy} type="link" onClick={() => open(v)}>
          {t('查看并确认', 'Review')}
        </Button>
      ) : (
        <>
          {v.confirmedAt > 0 && (
            <Tag color="green">{t('已确认', 'Confirmed')}</Tag>
          )}
          {v.readAt > 0 && !v.confirmedAt && (
            <Button
              disabled={busy}
              type="link"
              onClick={() => mark(v.id, 'unread')}
            >
              {t('标为未读', 'Mark unread')}
            </Button>
          )}
          <Button
            type="link"
            disabled={busy}
            onClick={() => mark(v.id, archived ? 'restore' : 'archive')}
          >
            {archived ? t('恢复', 'Restore') : t('移除', 'Remove')}
          </Button>
        </>
      )}
    </div>
  );
  return (
    <>
      <div className="yk-toolbar">
        <Select
          aria-label={t('查看范围', 'View')}
          value={filter.mode}
          options={[
            { label: t('全部消息', 'All messages'), value: 'all' },
            { label: t('仅未读', 'Unread only'), value: 'unread' },
            { label: t('已移除', 'Removed'), value: 'archive' },
          ]}
          onChange={(mode) => change({ mode })}
        />
        <Input.Search
          allowClear
          onSearch={(kind) => change({ kind: kind.trim() })}
          placeholder={t('分类标识', 'Category key')}
          maxLength={64}
        />
        <Input.Search
          allowClear
          onSearch={(word) => change({ word: word.trim() })}
          placeholder={t('搜索标题或正文', 'Search messages')}
          maxLength={128}
        />
        <Button onClick={reload}>{t('刷新', 'Refresh')}</Button>
        <Button
          disabled={!selected.length || busy}
          onClick={() => mark('batch', 'read')}
        >
          {t('选中已读', 'Mark selected read')}
        </Button>
        {!archived && (
          <Button
            className="yk-end"
            disabled={busy}
            onClick={() => mark('all', 'read')}
          >
            {t('全部已读', 'Mark all read')}
          </Button>
        )}
      </div>
      <LoadError lang={lang} request={rows} />
      <Rows<Notice>
        lang={lang}
        rows={rows.data?.items}
        total={rows.data?.total}
        loading={rows.loading}
        page={filter.page}
        onChange={(page) => change({ page })}
        rowKey={(v) => v.id}
        columns={[
          {
            width: 48,
            title: (
              <Checkbox
                aria-label={t('选择本页', 'Select page')}
                checked={
                  selected.length > 0 &&
                  selected.length === rows.data?.items.length
                }
                onChange={(e) =>
                  set(
                    e.target.checked
                      ? rows.data?.items.map((v) => v.id) ?? []
                      : [],
                  )
                }
              />
            ),
            render: (_, v) => check(v),
          },
          { title: t('消息', 'Message'), render: (_, v) => subject(v) },
          {
            title: t('分类', 'Category'),
            width: 130,
            render: (_, v) => text(v.kind),
          },
          {
            title: t('收到时间', 'Received'),
            width: 190,
            render: (_, v) => date(v.createdAt, lang),
          },
          {
            title: t('操作', 'Actions'),
            width: 210,
            render: (_, v) => actions(v),
          },
        ]}
        compact={(v) => (
          <>
            <div className="yk-split">
              {check(v)}
              {text(v.kind)} · {date(v.createdAt, lang)}
            </div>
            {subject(v)}
            {actions(v)}
          </>
        )}
      />
      {view && (
        <Modal
          open
          title={view.subject}
          onCancel={() => show(undefined)}
          footer={
            <Space>
              {/^\/[A-Za-z][A-Za-z0-9_-]*(\/[A-Za-z0-9_-]+)*(\?(id|alert|incident)=[A-Za-z0-9_-][A-Za-z0-9_.-]{0,127})?$/.test(
                view.target,
              ) && (
                <Button href={'#' + view.target}>
                  {t('打开关联页面', 'Open related page')}
                </Button>
              )}
              {view.confirm && !view.confirmedAt ? (
                <Button
                  type="primary"
                  loading={busy}
                  onClick={() => mark(view.id, 'confirm')}
                >
                  {t('确认已阅', 'Acknowledge')}
                </Button>
              ) : (
                <Button onClick={() => show(undefined)}>
                  {t('关闭', 'Close')}
                </Button>
              )}
            </Space>
          }
        >
          <p className="yk-muted">
            {text(view.kind)} · {date(view.createdAt, lang)}
          </p>
          <p style={block}>{view.body}</p>
          {!!view.expiresAt && (
            <p>
              {t('有效至', 'Expires')} {date(view.expiresAt, lang)}
            </p>
          )}
        </Modal>
      )}
    </>
  );
}

function Preferences({ client, lang, session }: FeatureProps) {
  const { t, text, options } = summary(lang);
  const { run, busy } = useAction(lang);
  const pref = useLoad(() => client.noticePreferences(), 'settings', lang);
  const data = pref.data;
  const personal = data?.reportChannels ?? [];
  const reports =
    session.menus.some((m) => m.key === 'designer') && personal.length > 0;
  return (
    <>
      <LoadError lang={lang} request={pref} />
      {data && (
        <Form<NoticeSettings>
          layout="vertical"
          key={data.settings.revision}
          initialValues={data.settings}
          onFinish={(v) =>
            void run(async () => {
              await client.saveNoticePreferences({
                ...v,
                revision: data.settings.revision,
                rules: (v.rules ?? []).map((r) => ({
                  ...r,
                  channels: (r.channels ?? []).filter(
                    (k) => r.kind !== 'designer' || personal.includes(k),
                  ),
                })),
              });
              pref.reload();
            }, t('偏好已保存', 'Preferences saved'))
          }
        >
          <div className="yk-dialog-grid">
            <Form.Item
              label={t('通知语言', 'Language')}
              name="language"
              rules={[{ required: true }]}
            >
              <Select options={languages} />
            </Form.Item>
            <Form.Item
              label={t('时区', 'Time zone')}
              name="timezone"
              rules={[{ required: true }]}
            >
              <Select
                showSearch={{ optionFilterProp: 'label' }}
                options={timezones().map((value) => ({ value, label: value }))}
              />
            </Form.Item>
            <Form.Item label={t('免打扰开始', 'Quiet from')} name="quietStart">
              <Input type="time" />
            </Form.Item>
            <Form.Item label={t('免打扰结束', 'Quiet until')} name="quietEnd">
              <Input type="time" />
            </Form.Item>
          </div>
          <p className="yk-muted">
            {t(
              '分类填 * 表示默认规则。清空渠道可关闭该分类。普通和重要通知延迟到免打扰结束后发送，紧急通知可立即发送。账号安全提醒始终保留。',
              'Use * for the default rule. Clear channels to mute a category. Urgent messages can bypass quiet hours. Security alerts stay enabled.',
            )}
          </p>
          <Form.List name="rules">
            {(fields, { add, remove }) => (
              <>
                <Form.Item noStyle shouldUpdate>
                  {({ getFieldValue }) => {
                    const rules: NoticeRule[] = getFieldValue('rules') ?? [];
                    const defaults =
                      rules.find((r) => r?.kind === '*')?.channels ?? [];
                    return (
                      <>
                        {fields.map(({ name, key }) => {
                          const report = rules[name]?.kind === 'designer';
                          return (
                            <div className="yk-toolbar" key={key}>
                              <Form.Item
                                label={t('分类', 'Category')}
                                name={[name, 'kind']}
                                rules={[{ required: true }]}
                                getValueProps={(value) =>
                                  report
                                    ? {
                                        value: text('designer'),
                                        readOnly: true,
                                      }
                                    : { value }
                                }
                              >
                                <Input placeholder="*" />
                              </Form.Item>
                              <Form.Item
                                label={
                                  report
                                    ? t('额外提醒', 'Additional reminders')
                                    : t('接收渠道', 'Channels')
                                }
                                name={[name, 'channels']}
                                style={{ flex: '1 1 240px', minWidth: 0 }}
                                getValueProps={(value?: string[]) => ({
                                  value: report
                                    ? value?.filter((k) => personal.includes(k))
                                    : value,
                                })}
                                extra={
                                  report
                                    ? t(
                                        '站内摘要请在报表中管理。',
                                        'Manage inbox digests in the report.',
                                      )
                                    : undefined
                                }
                              >
                                <Select
                                  mode="multiple"
                                  allowClear
                                  options={options(
                                    report ? personal : data.available,
                                  )}
                                />
                              </Form.Item>
                              <Button onClick={() => remove(name)}>
                                {t('移除规则', 'Remove rule')}
                              </Button>
                            </div>
                          );
                        })}
                        <Button onClick={() => add({ channels: ['inbox'] })}>
                          {t('添加规则', 'Add rule')}
                        </Button>
                        {reports &&
                          !rules.some((r) => r?.kind === 'designer') && (
                            <Button
                              type="link"
                              onClick={() =>
                                add({
                                  kind: 'designer',
                                  channels: defaults.filter((k) =>
                                    personal.includes(k),
                                  ),
                                })
                              }
                            >
                              {t('添加报表提醒', 'Add report reminders')}
                            </Button>
                          )}
                      </>
                    );
                  }}
                </Form.Item>
              </>
            )}
          </Form.List>
          <p>
            {t('安全邮箱', 'Recovery email')} ·{' '}
            {data.mailReady
              ? t('已验证', 'Verified')
              : t('未验证', 'Not verified')}
          </p>
          {(data.available.includes('sms') ||
            data.available.includes('push')) && (
            <p className="yk-muted">
              {t(
                '新增接收设备前请在五分钟内用验证码登录。留空保留当前绑定。',
                'Verify with a code within five minutes of linking a device. Leave blank to keep existing links.',
              )}
            </p>
          )}
          {data.available.includes('sms') && (
            <>
              <Form.Item
                name="phone"
                label={t('账号已验证手机号', 'Verified phone')}
              >
                <Input autoComplete="tel" />
              </Form.Item>
              {data.phoneReady && (
                <Form.Item name="clearPhone" valuePropName="checked">
                  <Checkbox>
                    {t('移除短信接收号码', 'Remove linked number')}
                  </Checkbox>
                </Form.Item>
              )}
            </>
          )}
          {data.pushReady && (
            <>
              <Form.Item
                name="pushToken"
                label={t('默认设备推送标识', 'Default push token')}
              >
                <Input.Password autoComplete="off" />
              </Form.Item>
              {data.pushReady && (
                <Form.Item name="clearPush" valuePropName="checked">
                  <Checkbox>{t('移除移动设备', 'Remove device')}</Checkbox>
                </Form.Item>
              )}
            </>
          )}
          <Button type="primary" htmlType="submit" loading={busy}>
            {t('保存偏好', 'Save preferences')}
          </Button>
        </Form>
      )}
      {data &&
        (data.available.includes('push') || data.devices?.length > 0) && (
          <PushDevices
            devices={data.devices ?? []}
            client={client}
            lang={lang}
            enabled={data.available.includes('push')}
            changed={pref.reload}
          />
        )}
    </>
  );
}

export default function Messages(props: FeatureProps) {
  const { t } = summary(props.lang);
  const [tab, setTab] = useState(
    props.params?.get('tab') === 'preferences' ? 'preferences' : 'inbox',
  );
  const [id, choose] = useState('');
  const openDeliveries = (id: string) => {
    choose(id);
    setTab('deliveries');
  };
  const manage = props.can('messages.send');
  return (
    <div className="yk-panel">
      <Tabs
        activeKey={tab}
        onChange={(key) => {
          setTab(key);
          choose('');
        }}
        items={[
          { key: 'inbox', label: t('收件箱', 'Inbox') },
          { key: 'preferences', label: t('通知偏好', 'Preferences') },
          ...(manage
            ? [
                { key: 'publish', label: t('公告管理', 'Announcements') },
                { key: 'templates', label: t('通知模板', 'Templates') },
                { key: 'deliveries', label: t('投递记录', 'Delivery log') },
                {
                  key: 'channels',
                  label: t('渠道与签名', 'Channels and signatures'),
                },
              ]
            : []),
        ]}
      />
      {tab === 'inbox' ? (
        <Inbox {...props} />
      ) : tab === 'preferences' ? (
        <Preferences {...props} />
      ) : (
        manage &&
        (tab === 'channels' ? (
          <Channels {...props} />
        ) : tab === 'templates' ? (
          <Templates {...props} />
        ) : tab === 'publish' ? (
          <Announcements {...props} deliveries={openDeliveries} />
        ) : (
          <Deliveries {...props} id={id} clear={() => choose('')} />
        ))
      )}
    </div>
  );
}
