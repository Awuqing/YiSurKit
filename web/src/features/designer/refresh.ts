import { useEffect } from 'react';
import { basePath } from '../shared';

// 同源提交仅广播刷新信号，统计内容始终由当前页面重新按权限获取。
export function useDashboardRefresh(reload: () => void, reports: string) {
  useEffect(() => {
    if (!reports) return;
    function refresh() {
      if (document.visibilityState === 'visible') reload();
    }
    const channel =
      typeof BroadcastChannel === 'undefined' ? null : new BroadcastChannel('kit-designer-refresh');
    let connected = false;
    let events: EventSource | undefined;
    if (!basePath && 'EventSource' in window) {
      events = new EventSource('/v1/designer/events?reports=' + encodeURIComponent(reports));
      events.onmessage = (e) => {
        if (e.data === 'refresh') refresh();
        connected = true;
      };
      events.onerror = () => {
        if (connected) refresh();
        connected = false;
      };
    }
    if (channel)
      channel.onmessage = () => {
        if (!connected) refresh();
      };
    document.addEventListener('visibilitychange', refresh);
    const timer = window.setInterval(refresh, 60000);
    return () => {
      channel?.close();
      events?.close();
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', refresh);
    };
  }, [reload, reports]);
}
