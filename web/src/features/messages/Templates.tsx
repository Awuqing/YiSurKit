import { useState } from 'react';
import {
  Alert,
  Button,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Switch,
  Popconfirm,
} from 'antd';
import { newKey, type NoticeTest } from '../../../../sdk/typescript/src';
import type {
  NoticeTemplate,
  NoticeValue,
  NoticeVariant,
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
import { block, keyRule, languages, summary, emitInbox, reportKey } from './ui';

function Editor({
  client,
  lang,
  item,
  close,
  saved,
}: FeatureProps & {
  item: NoticeTemplate;
  close: () => void;
  saved: () => void;
}) {
  const { t, options, text } = summary(lang);
  const { run, busy } = useAction(lang);
  const [form] = Form.useForm<NoticeTemplate>();
  const vars: string[] = Form.useWatch('variables', form) ?? [];
  const report = item.key === reportKey;
  const [args, values] = useState<Record<string, string>>({});
  const [language, locale] = useState(lang);
  const [channel, choose] = useState('inbox');
  const [preview, render] = useState<NoticeVariant>();
  const [sample, prepare] = useState<NoticeTest>();
  const [sent, record] = useState('');
  const result = useLoad(
    () =>
      sent
        ? client.noticeDeliveries({ noticeId: sent })
        : Promise.resolve(undefined),
    sent,
    lang,
  );
  const pref = useLoad(() => client.noticePreferences(), 'test', lang);
  const channels = options([
    'inbox',
    'email',
    'sms',
    'push',
    'webhook',
    'wecom',
    'dingtalk',
    'feishu',
  ]);
  const required = [{ required: true, whitespace: true }];
  return (
    <Modal
      width={720}
      open
      title={
        report
          ? t('报表提醒模板', 'Report reminder template')
          : item.key
          ? t('创建新版本', 'New version')
          : t('新建模板', 'New template')
      }
      onCancel={close}
      okText={t('保存版本', 'Save version')}
      onOk={() => form.submit()}
      confirmLoading={busy}
    >
      <Form<NoticeTemplate>
        form={form}
        initialValues={item}
        layout="vertical"
        onValuesChange={() => render(undefined)}
        onFinish={(v) =>
          void run(async () => {
            await client.saveNoticeTemplate({ ...v, version: item.version });
            saved();
          }, t('版本已保存', 'Version saved'))
        }
      >
        {report && (
          <p className="yk-muted">
            {t(
              '只填写提醒查看收件箱的文字，无需变量。短信渠道需为新发布的版本绑定签名和模板。',
              'Use plain reminder text without variables. Bind an SMS signature and template to each new published version.',
            )}
          </p>
        )}
        <div className="yk-dialog-grid">
          <Form.Item
            hidden={report}
            name="key"
            label={t('模板标识', 'Template key')}
            rules={[keyRule]}
          >
            <Input disabled={!!item.key} placeholder="weekly_summary" />
          </Form.Item>
          <Form.Item
            hidden={report}
            name="kind"
            label={t('分类标识', 'Category key')}
            rules={[keyRule]}
          >
            <Input placeholder="notice" />
          </Form.Item>
        </div>
        <Form.Item
          hidden={report}
          name="variables"
          label={t('变量名称', 'Variables')}
          extra={t(
            '用双花括号插入变量，如 {{title}}。{{user}} 自动填入接收人名称。',
            'Use {{title}} for a variable. {{user}} inserts the recipient name.',
          )}
        >
          <Select mode="tags" tokenSeparators={[',', ' ']} open={false} />
        </Form.Item>
        <Form.Item
          name="subject"
          label={t('默认标题', 'Default subject')}
          rules={required}
        >
          <Input maxLength={160} />
        </Form.Item>
        <Form.Item
          name="body"
          label={t('默认正文', 'Default content')}
          rules={required}
        >
          <Input.TextArea rows={3} maxLength={8192} />
        </Form.Item>
        <Form.List name="variants">
          {(fields, { add, remove }) => (
            <>
              {fields.map(({ key, name }) => (
                <div className="yk-change" key={key}>
                  <div className="yk-dialog-grid">
                    <Form.Item
                      label={t('语言', 'Language')}
                      name={[name, 'language']}
                    >
                      <Select
                        allowClear
                        placeholder={t('任意语言', 'All languages')}
                        options={languages}
                      />
                    </Form.Item>
                    <Form.Item
                      label={t('渠道', 'Channel')}
                      name={[name, 'channel']}
                    >
                      <Select
                        allowClear
                        placeholder={t('任意渠道', 'All channels')}
                        options={channels}
                      />
                    </Form.Item>
                  </div>
                  <Form.Item
                    label={t('专用标题', 'Variant subject')}
                    name={[name, 'subject']}
                    rules={required}
                  >
                    <Input maxLength={160} />
                  </Form.Item>
                  <Form.Item
                    label={t('专用正文', 'Variant body')}
                    name={[name, 'body']}
                    rules={required}
                  >
                    <Input.TextArea rows={2} />
                  </Form.Item>
                  <Button onClick={() => remove(name)}>
                    {t('移除版本内容', 'Remove variant')}
                  </Button>
                </div>
              ))}
              <Button onClick={() => add({})}>
                {t('添加语言或渠道内容', 'Add language or channel variant')}
              </Button>
            </>
          )}
        </Form.List>
        <Form.Item
          valuePropName="checked"
          name="published"
          label={t(
            '保存后发布（关闭则保存草稿）',
            'Publish on save (off saves a draft)',
          )}
        >
          <Switch />
        </Form.Item>
      </Form>
      <div className="yk-toolbar">
        <Select
          aria-label={t('预览语言', 'Preview language')}
          options={languages}
          value={language}
          onChange={(v) => {
            locale(v);
            render(undefined);
          }}
        />
        <Select
          aria-label={t('预览渠道', 'Preview channel')}
          value={channel}
          options={channels}
          onChange={(v) => {
            choose(v);
            render(undefined);
          }}
        />
        {vars.map((k) => (
          <Input
            key={k}
            aria-label={k}
            placeholder={k}
            value={args[k] ?? ''}
            onChange={(e) => {
              values({ ...args, [k]: e.target.value });
              render(undefined);
            }}
          />
        ))}
        <Button
          disabled={busy}
          onClick={async () => {
            const v = await form.validateFields().catch(() => null);
            if (v)
              void run(async () => {
                const values: NoticeValue[] = vars.map((name) => ({
                  name,
                  value: args[name] ?? '',
                }));
                const inputs = {
                  template: { ...v, version: item.version },
                  language,
                  channel,
                  values,
                };
                render(await client.previewNotice(inputs));
                prepare({ ...inputs, eventId: newKey() });
                record('');
              });
          }}
        >
          {t('预览内容', 'Preview')}
        </Button>
      </div>
      {preview && (
        <Alert
          type="info"
          title={preview.subject}
          description={<span style={block}>{preview.body}</span>}
        />
      )}
      {preview && sample && (
        <div className="yk-toolbar">
          {sent ? (
            <>
              <LoadError request={result} lang={lang} />
              <span>
                {t('试发结果', 'Test result')} ·{' '}
                {result.data?.items.map((v) => text(v.state)).join(' · ') ||
                  '—'}
              </span>
              <Button onClick={result.reload}>
                {t('刷新结果', 'Refresh')}
              </Button>
            </>
          ) : (
            <Popconfirm
              title={t(
                '只试发给本人，仍遵守通知偏好，外部渠道可能计费。',
                'Send only to yourself, subject to preferences and any external charges?',
              )}
              okText={t('确认试发', 'Confirm test')}
              onConfirm={() =>
                void run(async () => {
                  const a = await client.testNotice(sample);
                  record(a.id);
                  emitInbox();
                })
              }
            >
              <Button
                disabled={busy || !pref.data?.available.includes(channel)}
              >
                {t('试发给我', 'Send test to me')}
              </Button>
            </Popconfirm>
          )}
          {!sent && pref.data && !pref.data.available.includes(channel) && (
            <span className="yk-muted">
              {t('此渠道尚未配置', 'Channel not configured')}
            </span>
          )}
        </div>
      )}
    </Modal>
  );
}

export default function Templates(props: FeatureProps) {
  const { client, lang } = props;
  const { t, text } = summary(lang);
  const { run, busy } = useAction(lang);
  const [page, setPage] = useState(1);
  const [item, edit] = useState<NoticeTemplate>();
  const rows = useLoad(
    () =>
      client.noticeTemplates({
        limit: pageSize,
        offset: (page - 1) * pageSize,
      }),
    String(page),
    lang,
  );
  const prepareReminder = () =>
    void run(async () => {
      const versions = await client.noticeTemplateVersions(reportKey, {
        limit: 1,
      });
      const current = versions.items.at(0);
      edit({
        subject: current?.subject ?? '报表已更新',
        body: current?.body ?? '你订阅的报表已生成，请登录后前往收件箱查看。',
        variants: current
          ? current.variants
          : [
              {
                language: 'en-US',
                subject: 'Report ready',
                body: 'A scheduled report is available. Sign in and open your inbox to view it.',
              },
            ],
        key: reportKey,
        kind: 'designer',
        variables: [],
        version: current?.headVersion ?? current?.version ?? 0,
        published: false,
      });
    });
  const action = (v: NoticeTemplate) => {
    const latest = v.headVersion ?? v.version;
    return (
      <Button
        type="link"
        disabled={!latest}
        onClick={() => edit({ ...v, version: latest, published: false })}
      >
        {latest === v.version
          ? t('编辑新版本', 'Edit version')
          : t('恢复为新版本', 'Restore as new')}
      </Button>
    );
  };
  return (
    <>
      <div className="yk-toolbar">
        <span className="yk-muted">
          {t(
            '编辑时预览内容即可试发给本人。发布后可用于公告。',
            'Preview and test drafts before publishing them for announcements.',
          )}
        </span>
        <Space className="yk-end">
          {props.session.menus.some((m) => m.key === 'designer') && (
            <Button loading={busy} onClick={prepareReminder}>
              {t('报表提醒模板', 'Report reminder template')}
            </Button>
          )}
          <Button
            type="primary"
            onClick={() =>
              edit({
                key: '',
                version: 0,
                kind: 'notice',
                subject: '',
                body: '',
                published: false,
              })
            }
          >
            {t('新建模板', 'New template')}
          </Button>
        </Space>
      </div>
      <LoadError lang={lang} request={rows} />
      <Rows<NoticeTemplate>
        lang={lang}
        rows={rows.data?.items}
        total={rows.data?.total}
        loading={rows.loading}
        page={page}
        onChange={setPage}
        rowKey={(v) => v.key + ':' + v.version}
        columns={[
          { title: t('模板标识', 'Key'), dataIndex: 'key' },
          { title: t('分类', 'Category'), render: (_, v) => text(v.kind) },
          { title: t('标题', 'Subject'), dataIndex: 'subject', ellipsis: true },
          {
            title: t('版本', 'Version'),
            render: (_, v) =>
              'v' +
              v.version +
              ' · ' +
              (v.published ? t('已发布', 'Published') : t('草稿', 'Draft')),
          },
          {
            title: t('保存时间', 'Saved'),
            render: (_, v) => date(v.createdAt ?? 0, lang),
          },
          { title: t('操作', 'Actions'), render: (_, v) => action(v) },
        ]}
        compact={(v) => (
          <>
            <Space>
              {v.key}
              {'v' + v.version}
              {v.published ? t('已发布', 'Published') : t('草稿', 'Draft')}
            </Space>
            <p>{v.subject}</p>
            {action(v)}
          </>
        )}
      />
      {item && (
        <Editor
          {...props}
          item={item}
          close={() => edit(undefined)}
          saved={() => {
            edit(undefined);
            setPage(1);
            rows.reload();
          }}
        />
      )}
    </>
  );
}
