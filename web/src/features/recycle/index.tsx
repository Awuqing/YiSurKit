import { useState } from 'react';
import { Button, Popconfirm, Select, Space, Tag, Tabs } from 'antd';
import ArchivePage, { useRetention } from './Archive';
import type { Recycled } from '../../../../sdk/typescript/src';
import {
  date,
  LoadError,
  pageSize,
  Rows,
  tr,
  useAction,
  useLoad,
} from '../../system/shared';
import type { FeatureProps } from '../shared';

export default function Recycle(props: FeatureProps) {
  const [view, choose] = useState('removed');
  const t = tr(props.lang);
  const q = useRetention(props);
  const hasRules = !!q.data?.items.length;
  const hasRecords = hasRules || !!q.data?.hasArchives;
  return (
    <section className="yk-panel">
      <LoadError request={q} lang={props.lang} />
      {hasRecords && (
        <Tabs
          activeKey={view}
          onChange={choose}
          items={[
            { key: 'removed', label: t('回收记录', 'Recycle bin') },
            { key: 'archive', label: t('业务归档', 'Archives') },
            ...(hasRules
              ? [{ key: 'policy', label: t('保留规则', 'Retention') }]
              : []),
          ]}
        />
      )}
      {view === 'removed' || !hasRecords ? (
        <Removed {...props} />
      ) : (
        <ArchivePage
          q={q}
          key={view}
          {...props}
          rulesOnly={view === 'policy'}
        />
      )}
    </section>
  );
}
function Removed({ client, lang }: FeatureProps) {
  const t = tr(lang);
  const labels: Record<string, string> = {
    '': t('全部类型', 'All types'),
    record: t('业务记录', 'Records'),
    article: t('文章', 'Articles'),
    file: t('文件', 'Files'),
  };
  const [kind, change] = useState('');
  const [page, move] = useState(1);
  const { run, busy } = useAction(lang);
  const q = useLoad(
    () =>
      client.recycleList({
        kind,
        limit: pageSize,
        offset: (page - 1) * pageSize,
      }),
    kind + ':' + page,
    lang
  );
  const handle = (item: Recycled, purge = false) =>
    run(
      async () => {
        if (purge)
          await client.purgeRecycled(item.kind, item.id, {
            revision: item.revision,
            confirm: item.id,
          });
        else
          await client.restoreRecycled(item.kind, item.id, {
            revision: item.revision,
          });
        if (page > 1 && q.data?.items.length === 1) move(page - 1);
        else q.reload();
      },
      purge ? t('已永久删除', 'Permanently deleted') : t('已恢复', 'Restored')
    );
  const actions = (item: Recycled) => (
    <Space size={0} wrap>
      <Button type="link" disabled={busy} onClick={() => void handle(item)}>
        {item.kind === 'article'
          ? t('恢复为草稿', 'Restore as draft')
          : t('恢复', 'Restore')}
      </Button>
      <Popconfirm
        title={t(
          '永久删除后无法恢复，继续吗？',
          'Delete permanently? This cannot be undone.'
        )}
        description={item.title}
        okText={t('确认永久删除', 'Delete permanently')}
        okButtonProps={{ danger: true }}
        onConfirm={() => handle(item, true)}
      >
        <Button type="link" danger disabled={busy}>
          {t('永久删除', 'Delete permanently')}
        </Button>
      </Popconfirm>
    </Space>
  );
  return (
    <>
      <div className="yk-toolbar">
        <Select
          value={kind}
          style={{ minWidth: 150 }}
          aria-label={t('类型', 'Type')}
          options={['', ...(q.data?.kinds ?? [])].map((value) => ({
            value,
            label: labels[value] || value,
          }))}
          onChange={(value) => {
            change(value);
            move(1);
          }}
        />
        <Button className="yk-end" onClick={q.reload} loading={q.loading}>
          {t('刷新', 'Refresh')}
        </Button>
      </div>
      <LoadError request={q} lang={lang} />
      <Rows<Recycled>
        lang={lang}
        rowKey={(v) => v.kind + '/' + v.id}
        rows={q.data?.items}
        total={q.data?.total}
        page={page}
        onChange={move}
        loading={q.loading}
        columns={[
          {
            title: t('名称', 'Name'),
            dataIndex: 'title',
            render: (_, v) => <span className="yk-id-full">{v.title}</span>,
          },
          { title: t('类型', 'Type'), render: (_, v) => labels[v.kind] },
          {
            title: t('移入时间', 'Removed'),
            render: (_, v) => date(v.deletedAt, lang),
          },
          { title: t('操作', 'Actions'), render: (_, v) => actions(v) },
        ]}
        compact={(v) => (
          <>
            <div className="yk-split">
              <Tag>{labels[v.kind]}</Tag>
              {date(v.deletedAt, lang)}
            </div>
            <div className="yk-id-full">{v.title}</div>
            {actions(v)}
          </>
        )}
      />
    </>
  );
}
