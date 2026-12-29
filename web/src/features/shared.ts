import type { Client, Session, SiteFeatures } from '../../../sdk/typescript/src';
import type { Lang } from '../system';

export const tenantKey = /^\/t\/([a-z][a-z0-9_]{1,39})(?:\/|$)/.exec(location.pathname)?.[1] ?? '';
export const basePath = tenantKey ? '/t/' + tenantKey : '';

export interface FeatureProps {
  page: string;
  openStartup?: () => void;
  params?: Readonly<URLSearchParams>;
  features?: SiteFeatures;
  client: Client;
  session: Session;
  lang: Lang;
  can: (permission: string) => boolean;
  reload: () => Promise<void>;
  call: <T>(path: string, body?: unknown, method?: string) => Promise<T>;
}

export function timezones() {
  return [
    ...new Set([
      'UTC',
      Intl.DateTimeFormat().resolvedOptions().timeZone,
      'Asia/Shanghai',
      ...(Intl.supportedValuesOf?.('timeZone') ?? []),
    ]),
  ];
}
