import { Button, Empty, Flex, Input, Popconfirm, Select, Spin, Tag, Typography } from 'antd';
import { useState } from 'react';
import type { DesignerHome, DesignerWidget } from '../../../../sdk/typescript/src';
import { LoadError, tr, useAction, useLoad } from '../../system/shared';
import type { FeatureProps } from '../shared';
import { Dashboard } from './Charts';
import { names, shifted } from './model';
import { useDashboardRefresh } from './refresh';
import './designer.css';

const slot = (v: Pick<DesignerWidget, 'kind' | 'key' | 'chart'>) => [v.kind, v.key, v.chart].join('/');

function Workspace({
  role,
  data,
  client,
  session,
  lang,
  reload,
}: Pick<FeatureProps, 'client' | 'session' | 'lang'> & {
  role: string;
  data: DesignerHome;
  reload: () => void;
}) {
  const t = tr(lang);
  const task = useAction(lang);
  const [draft, edit] = useState<DesignerWidget[]>();
  const list = draft ?? data.widgets;
  const [drag, start] = useState(-1);
  const labels: Record<string, string> = {
    ...names(lang),
    chart: t('图表', 'Chart'),
    menu: t('快捷入口', 'Shortcut'),
  };
  const designer = session.menus.find((m) => m.component === 'designer');
  const reportKeys = [
    ...new Set(data.widgets.filter((v) => v.kind === 'chart' && v.key).map((v) => v.key!)),
  ];
  const reports = useLoad(
    async () => {
      const result = await Promise.allSettled(
        reportKeys.map(async (key) => {
          const [doc, report] = await Promise.all([client.designerGet(key), client.designerReport(key)]);
          return { doc, report };
        }),
      );
      return result.flatMap((v) =>
        v.status === 'fulfilled' && v.value.doc.version === v.value.report.version ? [v.value] : [],
      );
    },
    reportKeys.join('/'),
    lang,
  );
  useDashboardRefresh(reports.reload, draft ? '' : reportKeys.join(','));
  function title(v: DesignerHome['choices'][number]) {
    const menu = v.kind === 'menu' && session.menus.find((m) => m.key === v.key);
    return menu && lang === 'en-US' && menu.titleEn ? menu.titleEn : v.title;
  }
  const choices = data.choices
    .filter((o) => !list.some((v) => slot(o) === slot(v)))
    .map((o) => ({ value: slot(o), label: labels[o.kind] + ' · ' + title(o) }));
  const patch = (i: number, v: Partial<DesignerWidget>) =>
    edit(list.map((w, j) => (i === j ? { ...w, ...v } : w)));
  function add(value: string) {
    const o = data.choices.find((c) => slot(c) === value);
    if (o)
      edit([...list, { kind: o.kind, key: o.key, chart: o.chart, width: o.kind === 'chart' ? 2 : 1 }]);
  }
  const save = (reset = false) =>
    void task.run(async () => {
      await client.designerHomeSave({ role, revision: data.revision, reset, widgets: reset ? [] : list });
      edit(undefined);
      reload();
    }, t('工作台布局已更新', 'Layout updated'));
  return (
    <div className="ds-stack">
      <Flex wrap align="center" gap="small">
        {data.inherited && <Tag>{t('沿用角色布局', 'Inherited from role')}</Tag>}
        {!draft ? (
          <>
            <Button type="primary" onClick={() => edit(data.widgets)}>
              {t('配置布局', 'Customize')}
            </Button>
            <Button onClick={reload}>{t('刷新', 'Refresh')}</Button>
            <Popconfirm
              title={
                role
                  ? t('清空角色默认布局？', 'Clear this role’s layout?')
                  : t('清空个人设置并恢复默认布局？', 'Reset to the default layout?')
              }
              onConfirm={() => save(true)}
            >
              <Button type="text" disabled={task.busy}>
                {t('恢复默认', 'Reset')}
              </Button>
            </Popconfirm>
          </>
        ) : (
          <>
            <Select
              showSearch={{ optionFilterProp: 'label' }}
              value={null}
              options={choices}
              aria-label={t('添加组件', 'Add widget')}
              placeholder={t('添加组件', 'Add widget')}
              style={{ width: 300, maxWidth: '100%' }}
              onChange={add}
              disabled={list.length >= 16 || task.busy}
            />
            <Button
              disabled={list.length >= 16 || task.busy}
              onClick={() => edit([...list, { kind: 'note', note: '', width: 1 }])}
            >
              {t('添加便签', 'Add note')}
            </Button>
            <Button
              type="primary"
              disabled={task.busy || list.some((v) => v.kind === 'note' && !v.note?.trim())}
              onClick={() => save()}
            >
              {t('保存布局', 'Save layout')}
            </Button>
            <Button disabled={task.busy} onClick={() => edit(undefined)}>
              {t('取消', 'Cancel')}
            </Button>
          </>
        )}
      </Flex>
      {draft && (
        <Typography.Text type="secondary">
          {t(
            '拖动卡片或用箭头排序。最多 16 个组件，图表最多来自 6 张报表。',
            'Drag cards or use the arrows. Up to 16 widgets from 6 reports.',
          )}
        </Typography.Text>
      )}
      {!list.length && (
        <Empty description={t('暂无组件，点击配置布局开始添加。', 'Choose Customize to add widgets.')} />
      )}
      <div className="ds-grid">
        {list.map((v, i) => {
          const choice = data.choices.find((c) => slot(c) === slot(v));
          const target = v.kind === 'menu' ? session.menus.find((m) => m.key === v.key) : designer;
          const href = target
            ? '#' + target.path + (v.kind === 'menu' ? '' : '?doc=' + encodeURIComponent(v.key ?? ''))
            : undefined;
          const found = reports.data?.find((r) => r.doc.key === v.key);
          const chart = found?.doc.charts?.find((c) => c.key === v.chart);
          return (
            <section
              className="ds-panel"
              key={slot(v) + i}
              style={{ gridColumn: 'span ' + v.width }}
              draggable={!!draft}
              onDragStart={() => start(i)}
              onDragEnd={() => start(-1)}
              onDragOver={(e) => {
                if (draft && drag >= 0) e.preventDefault();
              }}
              onDrop={(e) => {
                if (draft && drag >= 0) {
                  e.preventDefault();
                  edit(shifted(list, drag, i));
                  start(-1);
                }
              }}
            >
              {draft && (
                <Flex wrap gap="small">
                  <Select
                    size="small"
                    aria-label={t('占用列数', 'Width')}
                    value={v.width}
                    onChange={(width) => patch(i, { width })}
                    options={[1, 2, 3].map((value) => ({ value, label: value + t(' 列', ' cols') }))}
                  />
                  <Button
                    size="small"
                    aria-label={t('前移', 'Earlier')}
                    disabled={!i}
                    onClick={() => edit(shifted(list, i, i - 1))}
                  >
                    ←
                  </Button>
                  <Button
                    size="small"
                    aria-label={t('后移', 'Later')}
                    disabled={i === list.length - 1}
                    onClick={() => edit(shifted(list, i, i + 1))}
                  >
                    →
                  </Button>
                  <Button
                    size="small"
                    danger
                    type="text"
                    onClick={() => edit(list.filter((_, j) => j !== i))}
                  >
                    {t('移除', 'Remove')}
                  </Button>
                </Flex>
              )}
              {v.kind === 'note' ? (
                draft ? (
                  <Input.TextArea
                    maxLength={300}
                    aria-label={t('便签内容', 'Note')}
                    autoSize={{ minRows: 2, maxRows: 8 }}
                    value={v.note}
                    onChange={(e) => patch(i, { note: e.target.value })}
                  />
                ) : (
                  <div className="ds-text">{v.note}</div>
                )
              ) : (
                <>
                  <Typography.Text type="secondary">{labels[v.kind]}</Typography.Text>
                  <a className="ds-caption" href={draft ? undefined : href}>
                    {choice ? title(choice) : v.key}
                  </a>
                  {!draft &&
                    v.kind === 'chart' &&
                    (found && chart ? (
                      <Dashboard
                        doc={{ ...found.doc, charts: [{ ...chart, width: 3 }] }}
                        report={found.report}
                        lang={lang}
                      />
                    ) : reports.loading ? (
                      <Spin />
                    ) : (
                      <Typography.Text type="secondary">
                        {t(
                          '统计暂不可用，请打开报表复核。',
                          'Chart unavailable. Open the report to check.',
                        )}
                      </Typography.Text>
                    ))}
                </>
              )}
            </section>
          );
        })}
      </div>
    </div>
  );
}

export default function Workbench({ client, session, lang }: FeatureProps) {
  const [role, setRole] = useState('');
  const t = tr(lang);
  const data = useLoad(() => client.designerHome({ role }), role, lang);
  return (
    <div className="ds-stack">
      <Flex align="center" wrap gap="small">
        {session.owner && data.data && (
          <Select
            aria-label={t('配置对象', 'Layout for')}
            style={{ width: 240, maxWidth: '100%' }}
            options={[
              { value: '', label: t('我的工作台', 'My workspace') },
              ...data.data.roles.map((o) => ({
                value: o.value,
                label: t('角色默认 · ', 'Role · ') + o.label,
              })),
            ]}
            value={role}
            onChange={setRole}
          />
        )}
        {role && (
          <Typography.Text type="secondary">
            {t(
              '角色成员只能看到各自有权访问的入口和数据。',
              'Each member only sees authorized shortcuts and data.',
            )}
          </Typography.Text>
        )}
      </Flex>
      <LoadError request={data} lang={lang} />
      {data.loading ? (
        <Spin />
      ) : (
        data.data && (
          <Workspace
            key={role}
            role={role}
            data={data.data}
            client={client}
            session={session}
            lang={lang}
            reload={data.reload}
          />
        )
      )}
    </div>
  );
}
