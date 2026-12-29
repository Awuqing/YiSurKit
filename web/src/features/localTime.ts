export function localTime(seconds?: number) {
  if (!seconds) return '';
  const date = new Date(seconds * 1000);
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000)
    .toISOString()
    .slice(0, 16);
}
export function timestamp(local?: string) {
  return local ? Math.floor(new Date(local).getTime() / 1000) : 0;
}
