import { useEffect, useState } from 'react';
import type { PublicSite, SiteFeatures } from '../../../sdk/typescript/src';
import { setRegion } from '../system/region';
import type { FeatureProps } from './shared';

export type Display = {
  site?: PublicSite;
  features?: SiteFeatures;
  user?: string;
};
export function useDisplay(
  client: FeatureProps['client'],
  enabled: boolean,
  user: string | undefined,
  set: (v: Display) => void
) {
  useEffect(() => {
    if (!enabled) {
      setRegion();
      set({});
      return;
    }
    let active = true,
      round = 0;
    async function fetchOptions() {
      const n = ++round;
      try {
        const [site, features] = await Promise.all([
          client.publicSite(),
          user ? client.siteFeatures() : undefined,
        ]);
        if (!active || n !== round) return;
        setRegion(features?.preferences);
        set({ site, features, user });
      } catch {
        /* 站点更新期间继续使用最近一次成功加载的样式。 */
      }
    }
    setRegion();
    void fetchOptions();
    window.addEventListener('kit:settings', fetchOptions);
    const timer = setInterval(() => {
      if (!document.hidden) void fetchOptions();
    }, 45000);
    return () => {
      active = false;
      clearInterval(timer);
      window.removeEventListener('kit:settings', fetchOptions);
    };
  }, [client, enabled, user, set]);
}

export function useDark(mode?: string) {
  const [dark, set] = useState(
    () => matchMedia('(prefers-color-scheme: dark)').matches
  );
  useEffect(() => {
    const media = matchMedia('(prefers-color-scheme: dark)');
    const update = () => set(media.matches);
    media.addEventListener('change', update);
    return () => media.removeEventListener('change', update);
  }, []);
  return mode === 'dark' || (mode === 'auto' && dark);
}
