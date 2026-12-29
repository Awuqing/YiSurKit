import { useState } from 'react';
import { Select, Table } from 'antd';
import { useLoad, date, tr, LoadError } from '../../system/feedback';
import { pageSize } from '../../system/region';
import type { Role } from '../../../../sdk/typescript/src';
import type { FeatureProps } from '../shared';
import { People } from '../People';

type Props = Pick<FeatureProps, 'client' | 'lang'>;
export function Changes({ lang, client }: Props) {
  const t = tr(lang);
  const [page, move] = useState(1);
  const [member, select] = useState('');
  const q = useLoad(
    () =>
      client.orgChanges({
        userId: member || undefined,
        offset: (page - 1) * pageSize,
        limit: pageSize,
      }),
    JSON.stringify([member, page]),
    lang
  );
  const names: Record<string, string> = {
    role: t('主角色', 'Primary role'),
    unit: t('主部门', 'Department'),
    post: t('岗位', 'Position'),
    group: t('用户组', 'Group'),
    lead: t('部门负责人', 'Lead'),
  };
  return (
    <div className="yk-stack">
      <div style={{ width: 'min(100%,360px)' }}>
        <People
          client={client}
          lang={lang}
          allowDisabled
          value={member || undefined}
          onChange={(v) => {
            select(String(v || ''));
            move(1);
          }}
        />
      </div>
      <LoadError request={q} lang={lang} />
      <Table
        loading={q.loading}
        dataSource={q.data?.items}
        rowKey="id"
        scroll={{ x: 740 }}
        pagination={{
          current: page,
          pageSize,
          total: q.data?.total,
          onChange: move,
          showSizeChanger: false,
          hideOnSinglePage: true,
        }}
        columns={[
          { title: t('时间', 'Time'), render: (_, v) => date(v.at, lang) },
          { title: t('用户', 'User'), dataIndex: 'name' },
          {
            title: t('变更项', 'Change'),
            render: (_, v) => names[v.kind] || v.kind,
          },
          { title: t('原值', 'Before'), render: (_, v) => v.before || '—' },
          { title: t('新值', 'After'), render: (_, v) => v.after || '—' },
          { title: t('操作人', 'Changed by'), dataIndex: 'editor' },
        ]}
      />
    </div>
  );
}
export function Impact({ lang, client, roles }: Props & { roles: Role[] }) {
  const t = tr(lang);
  const [key, choose] = useState<string>();
  const [page, move] = useState(1);
  const q = useLoad(
    () =>
      key
        ? client.roleImpact(key, {
            offset: (page - 1) * pageSize,
            limit: pageSize,
          })
        : Promise.resolve(undefined),
    JSON.stringify([page, key]),
    lang
  );
  return (
    <div className="yk-stack">
      <div className="yk-toolbar">
        <Select
          aria-label={t('要核对的角色', 'Role to review')}
          style={{ width: 'min(100%,320px)' }}
          showSearch={{ optionFilterProp: 'label' }}
          placeholder={t('选择角色', 'Choose a role')}
          options={roles.map((r) => ({ value: r.key, label: r.name }))}
          value={key}
          onChange={(v) => {
            choose(v);
            move(1);
          }}
        />
        {q.data && (
          <span>
            {t('关联在用账号', 'Active accounts')} {q.data.total}
          </span>
        )}
      </div>
      <LoadError request={q} lang={lang} />
      {key && (
        <Table
          rowKey="userId"
          loading={q.loading}
          scroll={{ x: 460 }}
          dataSource={q.data?.items}
          pagination={{
            current: page,
            pageSize,
            total: q.data?.total,
            onChange: move,
            showSizeChanger: false,
            hideOnSinglePage: true,
          }}
          columns={[
            { title: t('用户', 'User'), dataIndex: 'name' },
            { title: t('部门', 'Department'), render: (_, v) => v.unit || '—' },
            {
              title: t('授权方式', 'Access'),
              render: (_, v) =>
                v.primary
                  ? t('主角色', 'Primary')
                  : t('附加或继承', 'Grant or inheritance'),
            },
          ]}
        />
      )}
    </div>
  );
}
