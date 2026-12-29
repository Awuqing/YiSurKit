import { Button, Empty, Flex, Input, Popconfirm, Spin, Tabs, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import type { DesignerDocument, DesignerItem } from '../../../../sdk/typescript/src';
import { date, LoadError, tr, useAction, useLoad } from '../../system/shared';
import type { FeatureProps } from '../shared';
import { names } from './model';
import { Editor } from './Editor';
import { Display } from './Runtime';
import './designer.css';

export default function Designer({ client, lang, can, session, params }: FeatureProps) {
  const t = tr(lang);
  const name = names(lang);
  const task = useAction(lang);
  const data = useLoad(() => client.designerCatalog(), 'design', lang);
  const [tab, select] = useState('all');
  const [term, filter] = useState('');
  const [doc, edit] = useState<DesignerDocument>();
  const [current, open] = useState<DesignerItem>();
  const catalog = data.data;
  const linked = params?.get('doc') || params?.get('id');
  useEffect(() => {
    if (!linked || !catalog) return;
    const found = catalog.items.find((v) => v.key === linked && v.version > 0 && v.state !== 'disabled');
    if (found) {
      edit(undefined);
      open(found);
    }
  }, [linked, catalog]);
  function close() {
    if (linked) location.hash = location.hash.split('?')[0];
    open(undefined);
    edit(undefined);
    data.reload();
  }
  if (data.error) return <LoadError request={data} lang={lang} />;
  if (!catalog) return <Spin />;
  if (doc) return <Editor source={doc} catalog={catalog} client={client} lang={lang} close={close} />;
  if (current)
    return (
      <Display
        key={current.key}
        catalog={catalog}
        messagePath={session.menus.find((m) => m.key === 'messages')?.path}
        canUpload={can('files')}
        media={session.menus.some((m) => m.key === 'oxs_media')}
        item={current}
        client={client}
        lang={lang}
        close={close}
      />
    );
  const create = (kind: string) =>
    edit({ kind, key: '', title: '', scope: 'self', version: 0, revision: 0, fields: [], charts: [] });
  const pin = (key: string) =>
    void task.run(async () => {
      const keys = catalog.favorites.includes(key)
        ? catalog.favorites.filter((k) => k !== key)
        : [key, ...catalog.favorites];
      await client.designerFavorites({ keys });
      data.reload();
    });
  const list = catalog.items.filter(
    (x) =>
      (tab === 'all' ||
        x.kind === tab ||
        (tab === 'mine' && x.canEdit) ||
        (tab === 'favorites' && catalog.favorites.includes(x.key))) &&
      (x.title + ' ' + x.key).toLowerCase().includes(term.trim().toLowerCase()),
  );
  const priority = (k: string) => (catalog.favorites.includes(k) ? catalog.favorites.indexOf(k) : 100);
  list.sort((a, b) => priority(a.key) - priority(b.key));
  const build = can('designer.build');
  return (
    <div className="ds-stack">
      <Flex gap="small" wrap align="center">
        <Input.Search
          className="ds-search"
          allowClear
          placeholder={t('按名称或标识查找', 'Search name or key')}
          value={term}
          onChange={(e) => filter(e.target.value)}
        />
        <Button onClick={data.reload}>{t('刷新', 'Refresh')}</Button>
        {build && (
          <>
            <Button className="ds-end" onClick={() => create('report')}>
              {t('新建报表', 'New report')}
            </Button>
            <Button type="primary" onClick={() => create('form')}>
              {t('新建表单', 'New form')}
            </Button>
          </>
        )}
      </Flex>
      <Tabs
        activeKey={tab}
        onChange={select}
        items={[
          { key: 'all', label: t('工作台', 'Workspace') },
          { key: 'favorites', label: t('我的常用', 'Favorites') },
          { key: 'form', label: name.form },
          { key: 'report', label: name.report },
          ...(build ? [{ key: 'mine', label: t('我的设计', 'My designs') }] : []),
        ]}
      />
      {!list.length && <Empty description={t('暂无匹配的表单或报表', 'No matching forms or reports')} />}
      <div className="ds-catalog">
        {list.map((v) => (
          <section key={v.key} className="ds-panel">
            <Flex align="center" wrap gap="small">
              <Tag>{name[v.kind]}</Tag>
              <Typography.Text type="secondary">
                {name[v.state]} · v{v.version}
              </Typography.Text>
              <Button
                className="ds-end"
                type="text"
                size="small"
                disabled={task.busy}
                onClick={() => pin(v.key)}
              >
                {catalog.favorites.includes(v.key) ? t('取消常用', 'Unpin') : t('设为常用', 'Pin')}
              </Button>
            </Flex>
            <div className="ds-caption">{v.title}</div>
            <Typography.Text type="secondary">
              {v.key} · {date(v.modified, lang)}
            </Typography.Text>
            <Flex wrap gap="small">
              {v.version > 0 && v.state !== 'disabled' && (
                <Button onClick={() => open(v)}>
                  {v.canSubmit ? t('填写与记录', 'Fill and review') : t('查看', 'View')}
                </Button>
              )}
              {v.canEdit && (
                <Button
                  disabled={task.busy}
                  onClick={() =>
                    void task.run(async () => edit(await client.designerGet(v.key, { draft: true })))
                  }
                >
                  {t('设计', 'Edit')}
                </Button>
              )}
              {v.canEdit && v.version > 0 && v.state !== 'disabled' && (
                <Popconfirm
                  title={t(
                    '停用后将停止访问和订阅，保留数据。',
                    'Disable access and subscriptions while retaining data?',
                  )}
                  onConfirm={() =>
                    void task.run(async () => {
                      await client.designerChange(v.key, { action: 'disable', revision: v.revision });
                      data.reload();
                    })
                  }
                >
                  <Button danger type="text">
                    {t('停用', 'Disable')}
                  </Button>
                </Popconfirm>
              )}
            </Flex>
          </section>
        ))}
      </div>
    </div>
  );
}
