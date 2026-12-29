import { BellOutlined } from '@ant-design/icons';
import { Badge, Button } from 'antd';
import { useEffect, useState } from 'react';
import { tr } from '../system/feedback';
import { basePath, type FeatureProps } from './shared';

export function InboxBell({
  client,
  lang,
  path,
  policyVersion,
  reload,
}: Pick<FeatureProps, 'client' | 'lang' | 'reload'> & {
  path?: string;
  policyVersion?: string;
}) {
  const messages = !!path;
  const t = tr(lang),
    [unread, count] = useState(0);
  useEffect(() => {
    let lastPolicy = policyVersion;
    const sessionChanged = () =>
      void reload()
        .then(() => window.dispatchEvent(new Event('kit:settings')))
        .catch(() => undefined);
    let active = true,
      last: number | undefined,
      revision = 0;
    const publish = (n: number) => {
      if (!active || !Number.isSafeInteger(n) || n < 0) return;
      const changed = last !== undefined && last !== n;
      last = n;
      count(n);
      if (changed) window.dispatchEvent(new Event('kit:inbox-changed'));
    };
    const refresh = async () => {
      if (!messages) return;
      const id = ++revision;
      try {
        const data = await client.noticeCount();
        if (id === revision) publish(data.unread);
      } catch {
        /* 断线时等待下一轮同步。 */
      }
    };
    let events: EventSource | undefined;
    if (!basePath && 'EventSource' in window) {
      events = new EventSource(messages ? '/v1/events' : '/v1/session/changes');
      events.onmessage = (e) => {
        try {
          const data = JSON.parse(e.data);
          revision++;
          if (
            active &&
            data.policyVersion &&
            data.policyVersion !== lastPolicy
          ) {
            lastPolicy = data.policyVersion;
            sessionChanged();
          }
          publish(data.unread);
        } catch {
          void refresh();
        }
      };
      events.onerror = () => {
        if (active) sessionChanged();
        if (last === undefined) void refresh();
      };
    } else {
      void refresh();
    }
    const timer = setInterval(() => {
      if (!document.hidden && events?.readyState !== 1) void refresh();
    }, 30000);
    window.addEventListener('kit:inbox', refresh);
    return () => {
      active = false;
      events?.close();
      clearInterval(timer);
      window.removeEventListener('kit:inbox', refresh);
    };
  }, [client, messages, reload]);
  if (!path) return null;
  return (
    <Badge count={unread} overflowCount={99} size="small" offset={[-5, 4]}>
      <Button
        type="text"
        icon={<BellOutlined />}
        aria-label={t('消息中心，未读 ', 'Inbox, unread ') + unread}
        onClick={() => {
          location.hash = path;
        }}
      />
    </Badge>
  );
}
