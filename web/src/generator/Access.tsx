import { Checkbox, Flex, Select, theme } from 'antd';
import type { GeneratorWorkspace, ModuleGrant } from '../../../sdk/typescript/src/generated';

interface Props {
  en: boolean;
  workspace: GeneratorWorkspace;
  parent?: string;
  bound: boolean;
  grants: ModuleGrant[];
  busy: boolean;
  setParent(value: string): void;
  setGrants(grants: ModuleGrant[]): void;
}

export function Access({ en, workspace, parent, bound, grants, busy, setParent, setGrants }: Props) {
  const { token } = theme.useToken();
  const location = en ? 'Menu folder' : '菜单目录';
  const roles = en ? 'Additional roles' : '授权角色';
  const root = en ? 'Top level' : '顶级菜单';
  const paths = new Map<string, string>();
  const folders = workspace.folders.map((item) => {
    const ancestors = paths.get(item.parent);
    const caption = en && item.titleEn ? item.titleEn : item.title;
    const label = ancestors ? ancestors + ' / ' + caption : caption;
    paths.set(item.key, label);
    return { label, value: item.key };
  });
  const available = workspace.roles.filter((item) => !bound || item.scope === 'all');
  const actions = [
    ['create', en ? 'Create' : '新增'],
    ['update', en ? 'Edit' : '编辑'],
    ['delete', en ? 'Delete' : '删除'],
  ];
  return (
    <div className="ys-gen-access" style={{ borderColor: token.colorBorderSecondary }}>
      <div className="ys-gen-targets">
        <div>
          <span>{location}</span>
          <Select
            aria-label={location}
            value={parent || ''}
            disabled={busy}
            style={{ width: '100%' }}
            showSearch={{ optionFilterProp: 'label' }}
            options={[{ value: '', label: root }, ...folders]}
            onChange={setParent}
          />
        </div>
        <div>
          <span>{roles}</span>
          <Select
            mode="multiple"
            aria-label={roles}
            value={grants.map((item) => item.role)}
            maxCount={64}
            disabled={busy}
            allowClear
            style={{ width: '100%' }}
            showSearch={{ optionFilterProp: 'label' }}
            placeholder={en ? 'Administrators only' : '仅管理员'}
            notFoundContent={
              bound
                ? en
                  ? 'No custom roles with full scope'
                  : '暂无全部数据范围的自定义角色'
                : en
                ? 'No matching custom roles'
                : '暂无匹配的自定义角色'
            }
            options={available.map((item) => ({ value: item.key, label: item.name }))}
            onChange={(keys: string[]) =>
              setGrants(
                keys.flatMap((role) => {
                  const target = available.find((item) => item.key === role);
                  if (!target) return [];
                  return [
                    grants.find((g) => g.role === role) ?? {
                      role,
                      actions: ['read'],
                      revision: target.revision,
                    },
                  ];
                }),
              )
            }
          />
        </div>
      </div>
      {grants.map((grant) => {
        const name = available.find((item) => item.key === grant.role)?.name || grant.role;
        return (
          <Flex key={grant.role} role="group" aria-label={name} align="center" wrap gap="middle">
            <span>{name}</span>
            <Checkbox disabled checked>
              {en ? 'View' : '查看'}
            </Checkbox>
            {actions.map(([action, label]) => (
              <Checkbox
                key={action}
                aria-label={name + ' ' + label}
                checked={grant.actions.includes(action)}
                disabled={busy}
                onChange={({ target }) =>
                  setGrants(
                    grants.map((g) =>
                      g.role !== grant.role
                        ? g
                        : {
                            ...g,
                            actions: target.checked
                              ? [...g.actions, action]
                              : g.actions.filter((v) => v !== action),
                          },
                    ),
                  )
                }
              >
                {label}
              </Checkbox>
            ))}
          </Flex>
        );
      })}
    </div>
  );
}
