import type {
  DesignerChart,
  DesignerDocument,
  DesignerField,
  DesignerOption,
} from '../../../../sdk/typescript/src';
import { tr, type Lang } from '../../system/shared';
import type { FeatureProps } from '../shared';
export type Basic = Pick<FeatureProps, 'client' | 'lang'>;
export type SetValue = (key: string, value: string) => void;
export const types = [
  'text',
  'textarea',
  'number',
  'date',
  'select',
  'tree',
  'boolean',
  'file',
  'rich',
  'formula',
];
export const charts = ['metric', 'bar', 'line', 'area', 'scatter', 'pie', 'table', 'note'];
export const aggregates = ['count', 'sum', 'avg', 'min', 'max'];
export function names(lang: Lang): Record<string, string> {
  const t = tr(lang);
  return {
    form: t('表单', 'Form'),
    report: t('报表', 'Report'),
    draft: t('草稿', 'Draft'),
    published: t('已发布', 'Published'),
    changed: t('草稿有更新', 'Draft changed'),
    disabled: t('已停用', 'Disabled'),
    text: t('单行文本', 'Text'),
    textarea: t('多行文本', 'Paragraph'),
    number: t('数字', 'Number'),
    date: t('日期', 'Date'),
    select: t('选择器', 'Select'),
    tree: t('树形选择', 'Tree'),
    boolean: t('是非选择', 'Yes or no'),
    file: t('文件上传', 'File'),
    rich: t('富文本', 'Rich text'),
    formula: t('计算字段', 'Calculation'),
    note: t('说明卡', 'Note'),
    metric: t('指标卡', 'Metric'),
    bar: t('柱状图', 'Bars'),
    line: t('折线图', 'Line'),
    area: t('面积图', 'Area'),
    scatter: t('散点图', 'Scatter'),
    pie: t('饼图', 'Pie'),
    table: t('数据表格', 'Data table'),
    count: t('计数', 'Count'),
    sum: t('求和', 'Sum'),
    avg: t('平均值', 'Mean'),
    min: t('最小值', 'Minimum'),
    max: t('最大值', 'Maximum'),
  };
}
export const options = (values: string[], lang: Lang) =>
  values.map((value) => ({ value, label: names(lang)[value] }));
export function tree(items: DesignerOption[]) {
  type Node = { value: string; title: string; children: Node[] };
  const nodes = new Map(
    items.map((o) => [o.value, { value: o.value, title: o.label, children: [] } as Node]),
  );
  const roots: Node[] = [];
  for (const item of items) {
    const v = nodes.get(item.value)!;
    const parent = item.parent ? nodes.get(item.parent) : undefined;
    if (parent) parent.children.push(v);
    else roots.push(v);
  }
  return roots;
}
export const numeric = (f: DesignerField) => ['number', 'formula'].includes(f.kind);
export const selection = (f: DesignerField) => ['select', 'tree'].includes(f.kind);
export function derive(doc: DesignerDocument, raw: Record<string, string>) {
  const values: Record<string, string> = {};
  const visible: DesignerField[] = [];
  for (const f of doc.fields ?? []) {
    if (f.showIf && (values[f.showIf] ?? '') !== (f.showValue ?? '')) continue;
    let value = raw[f.key] ?? f.initial ?? '';
    if (f.kind === 'formula') {
      const left = values[f.left ?? ''],
        right = values[f.right ?? ''];
      const a = Number(left),
        b = Number(right);
      const n =
        f.operator === '+'
          ? a + b
          : f.operator === '-'
          ? a - b
          : f.operator === '*'
          ? a * b
          : b
          ? a / b
          : NaN;
      value = left && right && Number.isFinite(n) ? String(Number(n.toFixed(6))) : '';
    }
    if (
      f.parent &&
      (!values[f.parent] || !f.options?.some((o) => o.value === value && o.parent === values[f.parent!]))
    )
      value = '';
    values[f.key] = value;
    visible.push({
      ...f,
      required: f.required || (!!f.requireIf && (values[f.requireIf] ?? '') === (f.requireValue ?? '')),
    });
  }
  return { values, visible };
}
export function shifted<T>(list: T[], from: number, to: number) {
  const rows = list.slice();
  if (from < 0 || to < 0 || from >= list.length || to >= list.length || from === to) return rows;
  const [v] = rows.splice(from, 1);
  rows.splice(to, 0, v);
  return rows;
}
export const span = (item: DesignerChart | DesignerField) => ({
  gridColumn: 'span ' + (item.width || 3),
});
