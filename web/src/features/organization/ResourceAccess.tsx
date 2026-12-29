import { useEffect, useState } from 'react';
import {
  Button,
  DatePicker,
  Form,
  Input,
  Modal,
  Popconfirm,
  Select,
  Tag,
} from 'antd';
import { PlusOutlined } from '@ant-design/icons';
import type { Dayjs } from 'dayjs';
import type {
  Role,
  ResourceGrant,
  ResourceGrantInput,
  ResourceKind,
} from '../../../../sdk/typescript/src';
import {
  Rows,
  LoadError,
  date,
  pageSize,
  tr,
  useAction,
  useLoad,
} from '../../system/shared';
import type { FeatureProps } from '../shared';
import { People } from '../People';

type Props = Pick<FeatureProps, 'client' | 'lang'>;
function FileChoice({
  client,
  lang,
  id,
  onChange,
  value,
}: Props & { id?: string; value?: string; onChange?: (v: string) => void }) {
  const t = tr(lang);
  const [word, search] = useState('');
  const [filter, apply] = useState('');
  useEffect(() => {
    const h = setTimeout(() => apply(word.trim()), 250);
    return () => clearTimeout(h);
  }, [word]);
  const q = useLoad(
    () => client.grantableFiles({ name: filter, limit: 50 }),
    filter,
    lang
  );
  return (
    <>
      <LoadError request={q} lang={lang} />
      <Select
        id={id}
        value={value}
        onChange={onChange}
        showSearch={{ filterOption: false, onSearch: search }}
        placeholder={t('输入文件名查找', 'Find by file name')}
        loading={q.loading}
        options={q.data?.items.map((f) => ({
          value: f.id,
          label: f.name + ' · ' + f.id.slice(-8),
        }))}
      />
    </>
  );
}

export default function ResourceAccess({
  client,
  lang,
  roles,
}: Props & { roles: Role[] }) {
  const t = tr(lang);
  const [page, move] = useState(1);
  const [type, filter] = useState<string>();
  const [editing, edit] = useState(false);
  const [form] = Form.useForm();
  const { run, busy } = useAction(lang);
  const q = useLoad(
    () =>
      client.resourceGrants({
        offset: (page - 1) * pageSize,
        limit: pageSize,
        kind: type,
      }),
    JSON.stringify([type, page]),
    lang
  );
  const [kind, pick] = useState('file');
  const [subject, change] = useState('user');
  const def = (key: string) => q.data?.kinds.find((k) => k.key === key);
  const label = (k: ResourceKind) =>
    k.key === 'file' ? t('文件', 'File') : k.name;
  const kinds = q.data?.kinds.map((k) => ({ label: label(k), value: k.key }));
  const actions = (k?: ResourceKind) =>
    k?.actions.map((a) => ({
      label: k.key === 'file' ? t('查看和下载', 'View and download') : a.name,
      value: a.key,
    }));
  const name = (v: ResourceGrant) =>
    actions(def(v.kind))?.find((a) => a.value === v.action)?.label || v.action;
  const state = (v: ResourceGrant) => {
    const now = Date.now() / 1000;
    return !def(v.kind) ? (
      <Tag>{t('模块已停用', 'Module disabled')}</Tag>
    ) : v.ends && v.ends <= now ? (
      <Tag>{t('已到期', 'Expired')}</Tag>
    ) : v.starts > now ? (
      <Tag>{t('未开始', 'Scheduled')}</Tag>
    ) : null;
  };
  const recipient = (v: ResourceGrant) =>
    (v.subject === 'role' ? t('主角色', 'Primary role') : t('用户', 'User')) +
    ' · ' +
    v.recipient;
  const until = (v: ResourceGrant) =>
    v.ends ? date(v.ends, lang) : t('长期有效', 'No expiration');
  const revoke = (v: ResourceGrant) => (
    <Popconfirm
      title={t('确定撤销这项授权吗？', 'Revoke this grant?')}
      onConfirm={() =>
        run(async () => {
          await client.revokeResource(v.id);
          if (page > 1 && q.data?.items.length === 1) move(page - 1);
          else q.reload();
        }, t('授权已撤销', 'Access revoked'))
      }
    >
      <Button size="small" type="link" danger disabled={busy}>
        {t('撤销', 'Revoke')}
      </Button>
    </Popconfirm>
  );
  return (
    <>
      <div className="yk-toolbar">
        <Button
          type="primary"
          icon={<PlusOutlined />}
          disabled={!q.data}
          onClick={() => {
            pick(type || 'file');
            change('user');
            edit(true);
          }}
        >
          {t('新增资源授权', 'Grant access')}
        </Button>
        {(kinds?.length || 0) > 1 && (
          <Select
            style={{ minWidth: 160 }}
            allowClear
            value={type}
            onChange={(k) => {
              filter(k);
              move(1);
            }}
            placeholder={t('全部类型', 'All types')}
            options={kinds}
          />
        )}
      </div>
      <LoadError request={q} lang={lang} />
      <Rows<ResourceGrant>
        lang={lang}
        rows={q.data?.items}
        loading={q.loading}
        rowKey={(v) => v.id}
        page={page}
        onChange={move}
        total={q.data?.total}
        columns={[
          {
            title: t('资源', 'Resource'),
            render: (_, v) => (
              <>
                <span title={v.resourceId}>{v.name}</span> {state(v)}
                <div className="yk-muted">
                  {def(v.kind) ? label(def(v.kind)!) : v.kind} · {name(v)}
                </div>
              </>
            ),
          },
          { title: t('授权对象', 'Recipient'), render: (_, v) => recipient(v) },
          {
            title: t('生效时间', 'From'),
            render: (_, v) => date(v.starts, lang),
          },
          { title: t('到期时间', 'Until'), render: (_, v) => until(v) },
          { title: t('原因', 'Reason'), dataIndex: 'reason' },
          { title: t('操作', 'Actions'), render: (_, v) => revoke(v) },
        ]}
        compact={(v) => (
          <>
            <div>
              {v.name} {state(v)}
            </div>
            <div>
              {recipient(v)} · {name(v)}
            </div>
            <div className="yk-muted">
              {date(v.starts, lang)} — {until(v)} · {v.reason}
            </div>
            {revoke(v)}
          </>
        )}
      />
      {editing && (
        <Modal
          open
          title={t('新增资源授权', 'Grant access')}
          onCancel={() => edit(false)}
          onOk={() => form.submit()}
          confirmLoading={busy}
          okText={t('确认授权', 'Grant')}
        >
          <Form
            layout="vertical"
            form={form}
            preserve={false}
            clearOnDestroy
            initialValues={{
              kind,
              subject,
              action: actions(def(kind))?.[0]?.value,
            }}
            onFinish={(
              v: ResourceGrantInput & { start?: Dayjs; end?: Dayjs }
            ) =>
              void run(async () => {
                await client.grantResource({
                  kind: v.kind,
                  action: v.action,
                  resourceId: v.resourceId,
                  subject: v.subject,
                  subjectId: v.subjectId,
                  starts: v.start?.unix() || 0,
                  ends: v.end?.unix() || 0,
                  reason: v.reason,
                });
                edit(false);
                filter(undefined);
                move(1);
                q.reload();
              }, t('已授权', 'Access granted'))
            }
          >
            <Form.Item
              name="kind"
              label={t('资源类型', 'Type')}
              hidden={kinds?.length === 1}
            >
              <Select
                options={kinds}
                onChange={(k) => {
                  pick(k);
                  form.setFieldsValue({
                    resourceId: undefined,
                    action: actions(def(k))?.[0]?.value,
                  });
                }}
              />
            </Form.Item>
            <Form.Item
              name="resourceId"
              label={
                kind === 'file'
                  ? t('选择文件', 'Choose file')
                  : t('资源编号', 'Resource ID')
              }
              rules={[{ required: true, whitespace: true }]}
              extra={
                kind === 'file'
                  ? t(
                      '仅可选按数据范围访问的文件。替换内容后需重新授权。',
                      'Only normal files are eligible. Changed content needs a new grant.'
                    )
                  : undefined
              }
            >
              {kind === 'file' ? (
                <FileChoice client={client} lang={lang} />
              ) : (
                <Input maxLength={128} />
              )}
            </Form.Item>
            <Form.Item
              name="action"
              label={t('允许操作', 'Action')}
              rules={[{ required: true }]}
            >
              <Select
                options={actions(def(kind))}
                disabled={def(kind)?.actions.length === 1}
              />
            </Form.Item>
            <Form.Item name="subject" label={t('授权给', 'Grant to')}>
              <Select
                options={[
                  { value: 'user', label: t('用户', 'User') },
                  { value: 'role', label: t('主角色', 'Primary role') },
                ]}
                onChange={(k) => {
                  change(k);
                  form.resetFields(['subjectId']);
                }}
              />
            </Form.Item>
            <Form.Item
              name="subjectId"
              label={
                subject === 'user'
                  ? t('选择用户', 'Choose user')
                  : t('选择角色', 'Choose role')
              }
              rules={[{ required: true }]}
            >
              {subject === 'user' ? (
                <People client={client} lang={lang} />
              ) : (
                <Select
                  showSearch={{ optionFilterProp: 'label' }}
                  options={roles.map((r) => ({ value: r.key, label: r.name }))}
                />
              )}
            </Form.Item>
            <div className="yk-actions">
              <Form.Item name="start" label={t('生效时间', 'From')}>
                <DatePicker
                  showTime
                  placeholder={t('立即生效', 'Immediately')}
                />
              </Form.Item>
              <Form.Item
                name="end"
                label={t('到期时间', 'Until')}
                dependencies={['start']}
                rules={[
                  ({ getFieldValue }) => ({
                    validator(_, v?: Dayjs) {
                      return !v ||
                        v.unix() >
                          Math.max(
                            Date.now() / 1000,
                            getFieldValue('start')?.unix() || 0
                          )
                        ? Promise.resolve()
                        : Promise.reject(
                            new Error(
                              t(
                                '请选择晚于生效时间的未来时间',
                                'Choose a later time'
                              )
                            )
                          );
                    },
                  }),
                ]}
              >
                <DatePicker
                  showTime
                  placeholder={t('长期有效', 'No expiration')}
                />
              </Form.Item>
            </div>
            <Form.Item
              name="reason"
              label={t('授权原因', 'Reason')}
              rules={[{ required: true, whitespace: true }]}
            >
              <Input maxLength={240} />
            </Form.Item>
          </Form>
        </Modal>
      )}
    </>
  );
}
