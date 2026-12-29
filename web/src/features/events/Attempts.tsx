import { useState } from 'react';
import { Pagination, Tag } from 'antd';
import { LoadError, date, tr, useLoad } from '../../system/shared';
import type { FeatureProps } from '../shared';

export default function Attempts({ props, id }: { props: FeatureProps; id: string }) {
  const { client, lang, can } = props;
  const t = tr(lang);
  const [page, move] = useState(1);
  const attempts = useLoad(() => client.eventAttempts(id, { offset: (page - 1) * 8, limit: 8 }), id + '/' + page, lang);
  const names: Record<string, string> = {
    sent: t('处理成功', 'Delivered'), skipped: t('已跳过旧订阅', 'Obsolete subscription'),
    unavailable: t('接收方不可用', 'Unavailable'), rejected: t('回调未确认', 'Rejected'),
    failed: t('处理失败', 'Failed'), panic: t('处理器异常', 'Handler panic'),
    retry: t('人工重新投递', 'Manual retry'),
  };
  return (
    <div className="yk-stack">
      <LoadError request={attempts} lang={lang} />
      {attempts.data?.items.map((a) => (
        <div key={a.id}>
          <Tag color={a.result === 'sent' ? 'green' : ['retry', 'skipped'].includes(a.result) ? undefined : 'red'}>
            {a.result !== 'retry' && '#' + a.number + ' '}{names[a.result] ?? a.result}
          </Tag>
          {date(a.createdAt, lang)} {a.result !== 'retry' && ' · ' + a.durationMs + ' ms'} {a.status > 0 && ' · HTTP ' + a.status}
          {a.jobId && can('jobs.read') && <div>
            <a href={'#/jobs?id=' + encodeURIComponent(a.jobId)}>{t('查看关联任务', 'Open job')}</a>
          </div>}
        </div>
      ))}
      <Pagination hideOnSinglePage showSizeChanger={false} current={page} total={attempts.data?.total} pageSize={8} onChange={move} />
    </div>
  );
}
