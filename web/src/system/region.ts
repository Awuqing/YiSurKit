import type { Preferences } from '../../../sdk/typescript/src';

let active: Preferences | undefined;
export let pageSize = 20;
export function setRegion(p?: Preferences) {
  active = p;
  pageSize = p?.pageSize || 20;
}
export function formatDate(seconds: number, lang: string) {
  if (!seconds) return '—';
  const zone = active?.timezone;
  const options: Intl.DateTimeFormatOptions = {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23',
  };
  if (zone) options.timeZone = zone;
  try {
    const fmt = new Intl.DateTimeFormat(lang, options);
    if (active?.dateFormat === 'iso') {
      const parts = Object.fromEntries(
        fmt.formatToParts(seconds * 1000).map((v) => [v.type, v.value])
      );
      return (
        parts.year +
        '-' +
        parts.month +
        '-' +
        parts.day +
        ' ' +
        parts.hour +
        ':' +
        parts.minute
      );
    }
    return fmt.format(seconds * 1000);
  } catch {
    return new Date(seconds * 1000).toISOString();
  }
}
export function visibleColumn(key: unknown) {
  return typeof key !== 'string' || !active?.hiddenColumns?.includes(key);
}
function numericLocale(lang: string) {
  return active?.numberFormat && active.numberFormat !== 'locale'
    ? active.numberFormat
    : lang;
}
export function formatNumber(value: number, lang: string) {
  return new Intl.NumberFormat(numericLocale(lang)).format(value);
}
export function formatCurrency(
  value: number,
  lang: string,
  currency = active?.currency || 'CNY'
) {
  return new Intl.NumberFormat(numericLocale(lang), {
    style: 'currency',
    currency,
  }).format(value);
}
export function hasRegion() {
  return Boolean(active?.timezone || active?.dateFormat === 'iso');
}
