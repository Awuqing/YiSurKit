import { Button, Table, Tag } from 'antd';
import { date, LoadError, tr, useLoad } from '../../system/feedback';
import type { FeatureProps } from '../shared';

export default function ConfigStatus({
  client,
  lang,
}: Pick<FeatureProps, 'client' | 'lang'>) {
  const t = tr(lang);
  const q = useLoad(() => client.configStatus(), 'sync', lang);
  const stage = q.data?.environment ?? '';
  const names: Record<string, string> = {
    development: '开发',
    test: '测试',
    staging: '预发布',
    production: '生产',
  };
  return (
    <div className="yk-stack">
      <div className="yk-toolbar">
        {q.data && (
          <span>
            {t(names[stage] || stage, stage)} · {t('配置版本', 'Revision')}{' '}
            {q.data.revision}
          </span>
        )}
        <Button onClick={q.reload} loading={q.loading}>
          {t('刷新', 'Refresh')}
        </Button>
      </div>
      <LoadError request={q} lang={lang} />
      <Table
        rowKey="id"
        dataSource={q.data?.nodes}
        loading={q.loading}
        scroll={{ x: 580 }}
        pagination={{ hideOnSinglePage: true }}
        columns={[
          {
            title: t('服务实例', 'Instance'),
            render: (_, v) => (v.current ? t('本机', 'This instance') : v.id),
          },
          {
            title: t('已读取版本', 'Observed revision'),
            dataIndex: 'revision',
          },
          {
            title: t('状态', 'State'),
            render: (_, v) =>
              !v.online ? (
                <Tag>{t('已离线', 'Offline')}</Tag>
              ) : v.revision === q.data?.revision ? (
                <Tag color="success">{t('已同步', 'Current')}</Tag>
              ) : (
                <Tag color="warning">{t('同步中', 'Pending')}</Tag>
              ),
          },
          {
            title: t('最后检查', 'Last checked'),
            render: (_, v) => date(v.observedAt, lang),
          },
        ]}
      />
    </div>
  );
}
