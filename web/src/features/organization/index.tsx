import { useState } from 'react';
import {
  Button,
  DatePicker,
  Drawer,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Select,
  Switch,
  Table,
  Tabs,
  Tag,
} from 'antd';
import { PlusOutlined } from '@ant-design/icons';
import type { Dayjs } from 'dayjs';
import {
  newKey,
  type OrgTeam,
  type RoleGrant,
  type Role,
  type FieldRule,
} from '../../../../sdk/typescript/src';
import {
  Rows,
  LoadError,
  allRoles,
  date,
  entryKey,
  namedRules,
  pageSize,
  tr,
  useAction,
  useLoad,
} from '../../system/shared';
import type { FeatureProps } from '../shared';
import { People } from '../People';
import Handover from './Handover';
import ResourceAccess from './ResourceAccess';
import { Changes, Impact } from './Relations';

function Teams({ client, lang }: FeatureProps) {
  const t = tr(lang);
  const kinds: Record<string, string> = {
    post: t('岗位', 'Positions'),
    group: t('用户组', 'Groups'),
    lead: t('部门负责人', 'Department leads'),
    handover: t('工作交接', 'Handover'),
    changes: t('调岗记录', 'Changes'),
  };
  const [kind, choose] = useState('post');
  const [edit, set] = useState<OrgTeam>();
  const [word, filter] = useState('');
  const { busy, run } = useAction(lang);
  const q = useLoad(
    async () => {
      const [teams, units, users] = await Promise.all([
        client.orgTeams(),
        client.units(),
        client.users({ limit: 200 }),
      ]);
      return { teams: teams.items, units: units.items, users: users.items };
    },
    'teams',
    lang
  );
  const items = q.data?.teams.filter(
    (v) =>
      v.kind === kind &&
      v.name.toLowerCase().includes(word.trim().toLowerCase())
  );
  const units = q.data?.units.map((u) => ({
    value: u.key,
    label: u.name,
    disabled: !u.enabled,
  }));
  const unit = (k: string) => units?.find((u) => u.value === k)?.label || '—';
  const blank = () =>
    set({
      kind,
      key: 'team_' + newKey().replaceAll('-', '').slice(0, 16),
      name: '',
      leader: '',
      unit: '',
      enabled: true,
      position: 0,
      revision: 0,
      members: [],
    });
  const actions = (v: OrgTeam) => (
    <div className="yk-actions">
      <Button type="link" onClick={() => set(v)}>
        {t('编辑', 'Edit')}
      </Button>
      <Popconfirm
        title={t(
          '移除后关联授权将一并撤销，继续吗？',
          'Remove this entry and its grants?'
        )}
        onConfirm={() =>
          run(async () => {
            await client.deleteOrgTeam(v.key, { revision: v.revision });
            q.reload();
          })
        }
      >
        <Button type="link" danger>
          {t('移除', 'Remove')}
        </Button>
      </Popconfirm>
    </div>
  );
  const leader = (v: OrgTeam) =>
    q.data?.users.find((u) => u.id === v.leader)?.name || v.leader || '—';
  const newLabel =
    kind === 'post'
      ? t('新增岗位', 'New position')
      : kind === 'group'
      ? t('新增用户组', 'New group')
      : t('指定负责人', 'Assign lead');
  return (
    <section className="yk-panel">
      <Tabs
        items={Object.entries(kinds).map(([key, label]) => ({ key, label }))}
        activeKey={kind}
        onChange={(k) => {
          if (kind === 'handover') q.reload();
          choose(k);
          filter('');
        }}
      />
      {kind === 'changes' ? (
        <Changes lang={lang} client={client} />
      ) : kind === 'handover' ? (
        <Handover client={client} lang={lang} />
      ) : (
        <>
          <div className="yk-toolbar">
            <Input
              placeholder={t('搜索名称', 'Search by name')}
              value={word}
              allowClear
              onChange={(e) => filter(e.target.value)}
            />
            <Button
              icon={<PlusOutlined />}
              className="yk-end"
              type="primary"
              onClick={blank}
            >
              {newLabel}
            </Button>
          </div>
          <LoadError request={q} lang={lang} />
          <Rows<OrgTeam>
            lang={lang}
            rowKey={(v) => v.key}
            rows={items}
            loading={q.loading}
            columns={[
              { title: t('名称', 'Name'), dataIndex: 'name' },
              {
                title: t('所属部门', 'Department'),
                render: (_, v) => unit(v.unit),
              },
              { title: t('负责人', 'Lead'), render: (_, v) => leader(v) },
              {
                title: t('成员', 'Members'),
                render: (_, v) => v.members.length,
              },
              {
                title: t('状态', 'Status'),
                render: (_, v) =>
                  v.enabled ? t('启用', 'Active') : t('停用', 'Disabled'),
              },
              { title: t('操作', 'Actions'), render: (_, v) => actions(v) },
            ]}
            compact={(v) => (
              <>
                <div className="yk-split">
                  {v.name}
                  <span>
                    {v.members.length} {t('人', 'people')}
                  </span>
                </div>
                <div className="yk-muted">
                  {unit(v.unit)} · {leader(v)}
                </div>
                {actions(v)}
              </>
            )}
          />
          {edit && (
            <Drawer
              title={
                edit.revision ? t('编辑', 'Edit') + ' · ' + edit.name : newLabel
              }
              open
              size={460}
              onClose={() => set(undefined)}
              extra={
                <Button
                  type="primary"
                  htmlType="submit"
                  form="team-entry"
                  loading={busy}
                >
                  {t('保存', 'Save')}
                </Button>
              }
            >
              <Form
                id="team-entry"
                layout="vertical"
                initialValues={{
                  ...edit,
                  unit: edit.unit || undefined,
                  leader: edit.leader || undefined,
                }}
                onFinish={(v: OrgTeam) =>
                  void run(async () => {
                    await client.saveOrgTeam(edit.key, {
                      ...edit,
                      ...v,
                      leader: v.leader || '',
                      unit: v.unit || '',
                      members: v.members || [],
                    });
                    q.reload();
                    set(undefined);
                  }, t('已保存', 'Saved'))
                }
              >
                <Form.Item
                  name="name"
                  label={t('名称', 'Name')}
                  rules={namedRules}
                >
                  <Input maxLength={64} />
                </Form.Item>
                <Form.Item
                  name="unit"
                  label={t('所属部门', 'Department')}
                  rules={[{ required: kind === 'lead' }]}
                >
                  <Select
                    allowClear
                    options={units}
                    showSearch={{ optionFilterProp: 'label' }}
                  />
                </Form.Item>
                <Form.Item
                  name="leader"
                  label={t('负责人', 'Lead')}
                  rules={[{ required: kind === 'lead' }]}
                >
                  <People client={client} lang={lang} />
                </Form.Item>
                {kind !== 'lead' && (
                  <Form.Item name="members" label={t('成员', 'Members')}>
                    <People multiple client={client} lang={lang} />
                  </Form.Item>
                )}
                <div className="yk-fields">
                  <Form.Item name="position" label={t('排序', 'Order')}>
                    <InputNumber min={0} max={100000} precision={0} />
                  </Form.Item>
                  <Form.Item
                    name="enabled"
                    valuePropName="checked"
                    label={t('启用', 'Active')}
                  >
                    <Switch />
                  </Form.Item>
                </div>
              </Form>
            </Drawer>
          )}
        </>
      )}
    </section>
  );
}

function FieldEditor({
  role,
  client,
  lang,
}: { role: Role } & Pick<FeatureProps, 'client' | 'lang'>) {
  const t = tr(lang);
  const q = useLoad(() => client.fieldRules(role.key), role.key, lang);
  const { run, busy } = useAction(lang);
  const fields: Record<string, string> = {
    email: t('邮箱', 'Email'),
    name: t('姓名', 'Name'),
    phone: t('手机号', 'Phone'),
    account: t('账号', 'Username'),
  };
  const options = [
    { value: 'visible', label: t('显示', 'Show') },
    { value: 'masked', label: t('部分隐藏', 'Mask') },
    { value: 'hidden', label: t('隐藏', 'Hide') },
  ];
  return (
    <>
      <LoadError request={q} lang={lang} />
      {q.data && (
        <Form
          key={role.key}
          layout="vertical"
          initialValues={{
            items: Object.keys(fields).map(
              (field) =>
                q.data?.items.find((v) => v.field === field) || {
                  mode: 'visible',
                  editable: true,
                  export: true,
                }
            ),
          }}
          onFinish={({ items }: { items: FieldRule[] }) =>
            void run(async () => {
              await client.saveFieldRules(role.key, {
                items: items.map((v, i) => ({
                  ...v,
                  field: Object.keys(fields)[i],
                  role: role.key,
                })),
              });
              q.reload();
            }, t('字段权限已保存', 'Field permissions saved'))
          }
        >
          <Table
            size="middle"
            pagination={false}
            rowKey={(key) => key}
            dataSource={Object.keys(fields)}
            columns={[
              {
                title: t('用户字段', 'User field'),
                render: (_, key) => fields[key],
              },
              {
                title: t('列表显示', 'Display'),
                render: (_, key, i) => (
                  <Form.Item name={['items', i, 'mode']} noStyle>
                    <Select
                      aria-label={fields[key]}
                      options={options}
                      style={{ width: 128 }}
                    />
                  </Form.Item>
                ),
              },
              {
                title: t('允许修改', 'Edit'),
                render: (_, key, i) => (
                  <Form.Item
                    name={['items', i, 'editable']}
                    valuePropName="checked"
                    noStyle
                  >
                    <Switch disabled={key === 'phone'} />
                  </Form.Item>
                ),
              },
              {
                title: t('允许导出', 'Export'),
                render: (_, key, i) => (
                  <Form.Item
                    name={['items', i, 'export']}
                    valuePropName="checked"
                    noStyle
                  >
                    <Switch aria-label={t('导出', 'Export ') + fields[key]} />
                  </Form.Item>
                ),
              },
            ]}
            scroll={{ x: 480 }}
          />
          <Button
            type="primary"
            htmlType="submit"
            loading={busy}
            style={{ marginTop: 16 }}
          >
            {t('保存权限', 'Save rules')}
          </Button>
        </Form>
      )}
    </>
  );
}

function Grants({ client, lang }: FeatureProps) {
  const t = tr(lang);
  const [page, move] = useState(1);
  const [editing, edit] = useState(false);
  const [view, select] = useState('grants');
  const [subject, change] = useState('user');
  const [role, choose] = useState<Role>();
  const [who, preview] = useState('');
  const [copy, setCopy] = useState<Role>();
  const [form] = Form.useForm();
  const { run, busy } = useAction(lang);
  const q = useLoad(
    async () => {
      const [teams, units, roles, perms, users] = await Promise.all([
        client.orgTeams(),
        client.units(),
        allRoles(client),
        client.permissions(),
        client.users({ limit: 200 }),
      ]);
      return {
        teams: teams.items,
        units: units.items,
        roles,
        perms,
        users: users.items,
      };
    },
    'options',
    lang
  );
  const grants = useLoad(
    () => client.roleGrants({ offset: (page - 1) * pageSize, limit: pageSize }),
    String(page),
    lang
  );
  const report = useLoad(
    () => (who ? client.accessPreview(who) : Promise.resolve(undefined)),
    who,
    lang
  );
  const types: Record<string, string> = {
    user: t('用户', 'User'),
    role: t('角色继承', 'Role'),
    unit: t('部门', 'Department'),
    team: t('岗位或用户组', 'Position or group'),
  };
  const roles = q.data?.roles ?? [];
  const roleName = (k: string) => roles.find((v) => v.key === k)?.name || k;
  const options = (kind: string) => {
    const v = q.data;
    if (!v) return [];
    if (kind === 'user')
      return v.users.map((u) => ({ label: u.name, value: u.id }));
    const items =
      kind === 'role'
        ? roles.filter((r) => !v.perms.builtins.includes(r.key))
        : kind === 'team'
        ? v.teams
        : v.units;
    return items.map((u) => ({ label: u.name, value: u.key }));
  };
  const subjectName = (v: RoleGrant) =>
    options(v.subject).find((u) => u.value === v.subjectId)?.label ||
    v.subjectId;
  const revoke = (v: RoleGrant) => (
    <Popconfirm
      title={t('撤销这项授权？', 'Withdraw this grant?')}
      onConfirm={() =>
        run(async () => {
          await client.withdrawGrant(v.id);
          grants.reload();
          report.reload();
        })
      }
    >
      <Button danger type="link">
        {t('撤销', 'Revoke')}
      </Button>
    </Popconfirm>
  );
  const scope: Record<string, string> = {
    all: t('全部', 'All'),
    tree: t('本部门及下级', 'Department tree'),
    unit: t('本部门', 'Department'),
    self: t('本人', 'Self'),
    custom: t('指定部门', 'Selected departments'),
  };
  const unitName = (k: string) =>
    q.data?.units.find((v) => v.key === k)?.name || k;
  const permName = (k: string) =>
    q.data?.perms.items.find((v) => v.key === k)?.name || k;
  return (
    <section className="yk-panel">
      <Tabs
        activeKey={view}
        onChange={select}
        items={[
          { key: 'grants', label: t('附加授权', 'Grants') },
          { key: 'resources', label: t('资源授权', 'Resource access') },
          { key: 'fields', label: t('字段权限', 'Field access') },
          { key: 'preview', label: t('权限预览', 'Preview') },
          { key: 'impact', label: t('角色影响范围', 'Role impact') },
        ]}
      />
      <LoadError request={q} lang={lang} />
      {view === 'resources' ? (
        <ResourceAccess client={client} lang={lang} roles={roles} />
      ) : view === 'impact' ? (
        <Impact lang={lang} client={client} roles={roles} />
      ) : view === 'preview' ? (
        <>
          <div className="yk-toolbar">
            <div style={{ width: 'min(100%,360px)' }}>
              <People
                value={who}
                onChange={(id) => preview(String(id || ''))}
                client={client}
                lang={lang}
              />
            </div>
          </div>
          <LoadError request={report} lang={lang} />
          {report.data && (
            <div className="yk-stack">
              <div className="yk-actions">
                <span>
                  {t('主角色', 'Main role')} · {report.data.role.name}
                </span>
                {report.data.grants.map((v) => (
                  <Tag key={v.id + v.units.join(',')}>
                    {subjectName(v)} → {roleName(v.role)}
                  </Tag>
                ))}
              </div>
              <Table
                size="middle"
                rowKey="action"
                pagination={{ pageSize: 12, hideOnSinglePage: true }}
                dataSource={report.data.actions}
                columns={[
                  {
                    title: t('操作', 'Operation'),
                    render: (_, v) => permName(v.action),
                  },
                  {
                    title: t('数据范围', 'Data scope'),
                    render: (_, v) =>
                      [scope[v.scope], ...v.units.map(unitName)].join(' · '),
                  },
                ]}
              />
            </div>
          )}
        </>
      ) : view === 'fields' ? (
        <>
          <div className="yk-toolbar">
            <Select
              placeholder={t('选择角色', 'Select role')}
              style={{ minWidth: 200 }}
              value={role?.key}
              options={roles
                .filter((v) => v.key !== 'admin')
                .map((r) => ({ label: r.name, value: r.key }))}
              onChange={(k) => choose(roles.find((v) => v.key === k))}
            />
            {role && (
              <Button onClick={() => setCopy(role)}>
                {t('复制角色', 'Copy role')}
              </Button>
            )}
          </div>
          {role && <FieldEditor role={role} lang={lang} client={client} />}
        </>
      ) : (
        <>
          <div className="yk-toolbar">
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                change('user');
                edit(true);
              }}
            >
              {t('新增授权', 'Add grant')}
            </Button>
          </div>
          <LoadError request={grants} lang={lang} />
          <Rows<RoleGrant>
            lang={lang}
            rows={grants.data?.items}
            loading={grants.loading}
            rowKey={(v) => v.id}
            page={page}
            onChange={move}
            total={grants.data?.total}
            columns={[
              {
                title: t('授权对象', 'Subject'),
                render: (_, v) => (
                  <>
                    {subjectName(v)}
                    <div className="yk-muted">{types[v.subject]}</div>
                  </>
                ),
              },
              {
                title: t('获得角色', 'Role'),
                render: (_, v) => roleName(v.role),
              },
              {
                title: t('生效时间', 'From'),
                render: (_, v) => date(v.starts, lang),
              },
              {
                title: t('到期时间', 'Until'),
                render: (_, v) =>
                  v.ends ? date(v.ends, lang) : t('长期有效', 'No expiration'),
              },
              { title: t('原因', 'Reason'), dataIndex: 'reason' },
              { title: t('操作', 'Actions'), render: (_, v) => revoke(v) },
            ]}
            compact={(v) => (
              <>
                <div>
                  {subjectName(v)} → {roleName(v.role)}
                </div>
                <div className="yk-muted">{v.reason}</div>
                {revoke(v)}
              </>
            )}
          />
        </>
      )}
      {editing && (
        <Modal
          open
          title={t('新增授权', 'Add grant')}
          onCancel={() => edit(false)}
          onOk={() => form.submit()}
          confirmLoading={busy}
        >
          <Form
            form={form}
            layout="vertical"
            preserve={false}
            initialValues={{ subject: 'user' }}
            onFinish={(v: RoleGrant & { start?: Dayjs; end?: Dayjs }) =>
              void run(async () => {
                await client.grantRole({
                  id: '',
                  subject: v.subject,
                  subjectId: v.subjectId,
                  role: v.role,
                  reason: v.reason,
                  starts: v.start?.unix() ?? 0,
                  ends: v.end?.unix() ?? 0,
                  units: v.units || [],
                });
                edit(false);
                grants.reload();
                report.reload();
              }, t('已授权', 'Access granted'))
            }
          >
            <Form.Item label={t('授权给', 'Grant to')} name="subject">
              <Select
                options={Object.entries(types).map(([value, label]) => ({
                  value,
                  label,
                }))}
                onChange={(k) => {
                  change(k);
                  form.resetFields(['subjectId', 'units']);
                }}
              />
            </Form.Item>
            <Form.Item
              label={t('授权对象', 'Subject')}
              name="subjectId"
              rules={[{ required: true }]}
            >
              {subject === 'user' ? (
                <People client={client} lang={lang} />
              ) : (
                <Select
                  options={options(subject)}
                  showSearch={{ optionFilterProp: 'label' }}
                />
              )}
            </Form.Item>
            <Form.Item
              label={t('获得角色', 'Role to grant')}
              name="role"
              rules={[{ required: true }]}
            >
              <Select
                options={roles
                  .filter((r) => r.key !== 'admin')
                  .map((r) => ({ value: r.key, label: r.name }))}
              />
            </Form.Item>
            {subject !== 'role' && (
              <Form.Item
                label={t('限定部门', 'Limit to departments')}
                name="units"
              >
                <Select
                  mode="multiple"
                  allowClear
                  options={options('unit')}
                  placeholder={t(
                    '沿用角色的数据范围',
                    'Use the role’s data scope'
                  )}
                />
              </Form.Item>
            )}
            <div className="yk-fields">
              <Form.Item label={t('生效时间', 'Starts')} name="start">
                <DatePicker showTime placeholder={t('立即', 'Now')} />
              </Form.Item>
              <Form.Item label={t('到期时间', 'Expires')} name="end">
                <DatePicker showTime placeholder={t('长期有效', 'Never')} />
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
      {copy && (
        <Modal
          open
          footer={null}
          title={t('复制角色', 'Copy role')}
          onCancel={() => setCopy(undefined)}
        >
          <Form
            layout="vertical"
            onFinish={(v) =>
              void run(async () => {
                const created = await client.copyRole(copy.key, {
                  key: entryKey('role'),
                  name: v.name,
                });
                choose(created);
                setCopy(undefined);
                q.reload();
              })
            }
          >
            <Form.Item
              label={t('新角色名称', 'Role name')}
              name="name"
              rules={namedRules}
            >
              <Input />
            </Form.Item>
            <Button type="primary" htmlType="submit" loading={busy}>
              {t('复制', 'Copy')}
            </Button>
          </Form>
        </Modal>
      )}
    </section>
  );
}
export default function Organization(props: FeatureProps) {
  return props.page === 'grants' ? <Grants {...props} /> : <Teams {...props} />;
}
