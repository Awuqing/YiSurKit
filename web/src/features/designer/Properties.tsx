import { Button, Checkbox, Flex, Input, InputNumber, Select, Typography } from 'antd';
import type {
  DesignerCatalog,
  DesignerChart,
  DesignerField,
  DesignerOption,
} from '../../../../sdk/typescript/src';
import { LoadError, tr, useLoad, type Lang } from '../../system/shared';
import { aggregates, numeric, options, selection, type Basic } from './model';
type Common = Basic & { catalog: DesignerCatalog };
const full = { width: '100%' };
function useColumns(client: Basic['client'], source: string | undefined, lang: Lang) {
  return useLoad(
    () => (source ? client.designerColumns({ source }) : Promise.resolve({ items: [] })),
    source ?? '',
    lang,
  );
}
function sources(catalog: DesignerCatalog) {
  return catalog.sources.map((s) => ({
    value: s.key,
    label: s.title + ' · ' + s.key,
  }));
}
export function Roles({
  catalog,
  lang,
  label,
  value,
  change,
  field,
}: Pick<Common, 'catalog' | 'lang'> & {
  label: string;
  value?: string[];
  change: (v: string[]) => void;
  field?: boolean;
}) {
  const t = tr(lang);
  return (
    <label>
      {label}
      <Select
        mode="multiple"
        style={full}
        aria-label={label}
        maxTagCount="responsive"
        allowClear
        value={value ?? []}
        onChange={change}
        placeholder={field ? t('沿用表单授权', 'Inherit access') : t('仅设计者', 'Author only')}
        options={[{ value: '*', label: t('所有登录用户', 'All signed-in users') }, ...catalog.roles]}
      />
    </label>
  );
}
function Size({ width, lang, change }: { width?: number; lang: Lang; change: (v: number) => void }) {
  const label = tr(lang)('占用宽度', 'Width');
  return (
    <label>
      {label}
      <Select
        style={full}
        value={width || 3}
        onChange={change}
        aria-label={label}
        options={[
          { value: 1, label: '1 / 3' },
          { value: 2, label: '2 / 3' },
          { value: 3, label: '3 / 3' },
        ]}
      />
    </label>
  );
}
function Choices({
  field,
  lang,
  change,
}: {
  field: DesignerField;
  lang: Lang;
  change: (options: DesignerOption[]) => void;
}) {
  const t = tr(lang);
  const list = field.options ?? [];
  const edit = (i: number, patch: Partial<DesignerOption>) =>
    change(list.map((v, j) => (i === j ? { ...v, ...patch } : v)));
  return (
    <>
      {list.map((v, i) => (
        <Flex key={i} gap="small" align="center" wrap>
          <Input
            className="ds-short"
            placeholder={t('选项值', 'Value')}
            maxLength={100}
            value={v.value}
            onChange={(e) => edit(i, { value: e.target.value })}
          />
          <Input
            className="ds-short"
            placeholder={t('显示名称', 'Label')}
            maxLength={100}
            value={v.label}
            onChange={(e) => edit(i, { label: e.target.value })}
          />
          {(field.kind === 'tree' || field.parent) && (
            <Input
              className="ds-short"
              placeholder={t('上级值', 'Parent')}
              value={v.parent ?? ''}
              maxLength={100}
              onChange={(e) => edit(i, { parent: e.target.value })}
            />
          )}
          <Button size="small" onClick={() => change(list.filter((_, j) => i !== j))}>
            {t('移除', 'Remove')}
          </Button>
        </Flex>
      ))}
      <Button size="small" onClick={() => change([...list, { label: '', value: '' }])}>
        {t('增加选项', 'Add option')}
      </Button>
    </>
  );
}
export function FieldProperties({
  client,
  lang,
  catalog,
  field: f,
  before,
  change,
}: Common & {
  field: DesignerField;
  before: DesignerField[];
  change: (v: Partial<DesignerField>) => void;
}) {
  const t = tr(lang);
  const columns = useColumns(client, f.source, lang);
  const choices = before.map((v) => ({ value: v.key, label: v.label }));
  const numbers = before.filter(numeric).map((v) => ({ value: v.key, label: v.label }));
  return (
    <div className="ds-props">
      <label>
        {t('字段标题', 'Field label')}
        <Input value={f.label} onChange={(e) => change({ label: e.target.value })} maxLength={60} />
      </label>
      <label>
        {t('字段标识', 'Key')}
        <Input value={f.key} onChange={(e) => change({ key: e.target.value })} maxLength={40} />
      </label>
      <Size width={f.width} lang={lang} change={(width) => change({ width })} />
      {f.kind === 'formula' ? (
        <>
          <label>
            {t('左侧数值', 'Left value')}
            <Select style={full} value={f.left} options={numbers} onChange={(left) => change({ left })} />
          </label>
          <label>
            {t('运算符', 'Operator')}
            <Select
              style={full}
              value={f.operator}
              options={['+', '-', '*', '/'].map((value) => ({
                value,
                label: value,
              }))}
              onChange={(operator) => change({ operator })}
            />
          </label>
          <label>
            {t('右侧数值', 'Right value')}
            <Select style={full} value={f.right} options={numbers} onChange={(right) => change({ right })} />
          </label>
        </>
      ) : (
        <>
          <label>
            {t('填写提示', 'Help text')}
            <Input value={f.hint ?? ''} onChange={(e) => change({ hint: e.target.value })} maxLength={120} />
          </label>
          {f.kind !== 'file' && (
            <label>
              {t('默认值', 'Default')}
              <Input
                value={f.initial ?? ''}
                onChange={(e) => change({ initial: e.target.value })}
                maxLength={256}
              />
            </label>
          )}
          <Flex wrap gap="middle">
            <Checkbox checked={!!f.required} onChange={(e) => change({ required: e.target.checked })}>
              {t('必填', 'Required')}
            </Checkbox>
            <Checkbox checked={!!f.readOnly} onChange={(e) => change({ readOnly: e.target.checked })}>
              {t('只读', 'Read only')}
            </Checkbox>
          </Flex>
        </>
      )}
      {numeric(f) && (
        <Flex gap="small">
          <Input
            placeholder={t('最小值', 'Minimum')}
            value={f.min ?? ''}
            onChange={(e) => change({ min: e.target.value })}
          />
          <Input
            placeholder={t('最大值', 'Maximum')}
            value={f.max ?? ''}
            onChange={(e) => change({ max: e.target.value })}
          />
        </Flex>
      )}
      {['text', 'textarea', 'rich'].includes(f.kind) && (
        <>
          <label>
            {t('最多字符', 'Length limit')}
            <InputNumber
              style={full}
              value={f.limit || undefined}
              precision={0}
              min={1}
              max={4096}
              placeholder="4096"
              onChange={(v) => change({ limit: v ?? undefined })}
            />
          </label>
          <Select
            allowClear
            placeholder={t('格式校验', 'Validate format')}
            style={full}
            value={f.format || undefined}
            onChange={(format) => change({ format })}
            options={[
              { value: 'email', label: t('邮箱', 'Email') },
              { value: 'phone', label: t('手机号', 'Mobile phone') },
            ]}
          />
          <Input
            placeholder={t('自定义正则表达式（完整匹配）', 'Custom pattern (full match)')}
            maxLength={200}
            value={f.pattern ?? ''}
            onChange={(e) => change({ pattern: e.target.value })}
          />
        </>
      )}
      {selection(f) && (
        <>
          <label>
            {t('数据源', 'Options source')}
            <Select
              style={full}
              allowClear
              aria-label={t('数据源', 'Options source')}
              placeholder={t('手动维护', 'Manual')}
              value={f.source || undefined}
              onChange={(source) =>
                change({
                  source,
                  options: [],
                  labelKey: undefined,
                  parentKey: undefined,
                })
              }
              options={sources(catalog)}
            />
          </label>
          <LoadError request={columns} lang={lang} />
          {f.source && (
            <Select
              aria-label={t('显示字段', 'Display field')}
              placeholder={t('显示字段', 'Display field')}
              style={full}
              loading={columns.loading}
              value={f.labelKey}
              options={columns.data?.items}
              onChange={(labelKey) => change({ labelKey })}
            />
          )}
          <Select
            allowClear
            style={full}
            aria-label={t('级联上级字段', 'Cascade parent')}
            placeholder={t('级联上级字段', 'Cascade parent')}
            value={f.parent || undefined}
            onChange={(parent) => change({ parent, parentKey: undefined })}
            options={before.filter(selection).map((v) => ({ value: v.key, label: v.label }))}
          />
          {f.source && (f.parent || f.kind === 'tree') && (
            <label>
              {t('上级关联列', 'Parent column')}
              <Select
                style={full}
                aria-label={t('上级关联列', 'Parent column')}
                allowClear
                loading={columns.loading}
                value={f.parentKey || undefined}
                placeholder={
                  columns.data?.items.some((o) => o.value === 'parent' || (f.parent && o.value === 'unit'))
                    ? t('自动识别', 'Automatic')
                    : f.parent
                    ? t('选择存放上级编号的列', 'Select the parent ID column')
                    : t('不分层', 'Flat list')
                }
                options={columns.data?.items.filter((o) => o.value !== 'id')}
                onChange={(parentKey) => change({ parentKey })}
              />
            </label>
          )}
          {!f.source && <Choices lang={lang} field={f} change={(options) => change({ options })} />}
        </>
      )}
      {!!before.length && (
        <details>
          <summary>{t('联动规则', 'Conditions')}</summary>
          <div className="ds-props">
            <Select
              allowClear
              placeholder={t('当指定字段等于下值时显示', 'Show when field equals…')}
              options={choices}
              value={f.showIf}
              onChange={(showIf) => change({ showIf })}
            />
            {f.showIf && (
              <Input
                placeholder={t('显示条件值', 'Show value')}
                value={f.showValue ?? ''}
                onChange={(e) => change({ showValue: e.target.value })}
              />
            )}
            <Select
              allowClear
              placeholder={t('当指定字段等于下值时必填', 'Require when field equals…')}
              options={choices}
              value={f.requireIf}
              onChange={(requireIf) => change({ requireIf })}
            />
            {f.requireIf && (
              <Input
                value={f.requireValue ?? ''}
                placeholder={t('必填条件值', 'Required value')}
                onChange={(e) => change({ requireValue: e.target.value })}
              />
            )}
          </div>
        </details>
      )}
      <details>
        <summary>{t('字段权限', 'Field access')}</summary>
        <div className="ds-props">
          <Roles
            field
            label={t('可见角色', 'Read roles')}
            catalog={catalog}
            lang={lang}
            value={f.readers}
            change={(readers) => change({ readers })}
          />
          {f.kind !== 'formula' && (
            <Roles
              field
              label={t('可填写角色', 'Write roles')}
              catalog={catalog}
              lang={lang}
              value={f.writers}
              change={(writers) => change({ writers })}
            />
          )}
        </div>
      </details>
    </div>
  );
}
export function ChartProperties({
  client,
  lang,
  catalog,
  chart: v,
  change,
}: Common & {
  chart: DesignerChart;
  change: (v: Partial<DesignerChart>) => void;
}) {
  const t = tr(lang);
  const columns = useColumns(client, v.source, lang);
  const fields = columns.data?.items ?? [];
  const numericFilter = fields.some((x) => x.value === v.filter && x.numeric);
  const comparisons = [
    ['eq', t('等于', 'Equals')],
    ['neq', t('不等于', 'Differs')],
    ['contains', t('包含', 'Contains')],
    ['empty', t('为空', 'Empty')],
    ['not_empty', t('不为空', 'Not empty')],
    ...(numericFilter
      ? [
          ['gt', t('大于', 'Greater')],
          ['gte', t('大于等于', 'At least')],
          ['lt', t('小于', 'Less')],
          ['lte', t('小于等于', 'At most')],
          ['between', t('区间（含边界）', 'Between (inclusive)')],
        ]
      : []),
  ];
  return (
    <div className="ds-props">
      <label>
        {t('图表标题', 'Chart title')}
        <Input value={v.title} maxLength={60} onChange={(e) => change({ title: e.target.value })} />
      </label>
      {v.kind === 'note' ? (
        <label>
          {t('说明文字', 'Note text')}
          <Input.TextArea
            maxLength={600}
            value={v.body}
            autoSize={{ minRows: 4, maxRows: 12 }}
            onChange={(e) => change({ body: e.target.value })}
          />
        </label>
      ) : (
        <>
          <label>
            {t('数据源', 'Data source')}
            <Select
              style={full}
              aria-label={t('数据源', 'Data source')}
              placeholder={t('选择授权数据集', 'Choose dataset')}
              value={v.source || undefined}
              onChange={(source) =>
                change({
                  source,
                  group: undefined,
                  field: undefined,
                  filter: undefined,
                  equals: undefined,
                  compare: undefined,
                  second: undefined,
                })
              }
              options={sources(catalog).filter((x) => !x.value.startsWith('dictionary:'))}
            />
          </label>
          <LoadError request={columns} lang={lang} />
          {v.kind !== 'metric' && (
            <label>
              {t('分组字段', 'Group by')}
              <Select
                style={full}
                loading={columns.loading}
                value={v.group}
                onChange={(group) => change({ group })}
                options={fields}
              />
            </label>
          )}
          <label>
            {t('统计规则', 'Aggregation')}
            <Select
              style={full}
              value={v.aggregate}
              options={options(aggregates, lang)}
              onChange={(aggregate) => change({ aggregate, field: undefined })}
            />
          </label>
          {v.aggregate !== 'count' && (
            <label>
              {t('数值字段', 'Value')}
              <Select
                style={full}
                options={fields.filter((f) => f.numeric)}
                value={v.field}
                onChange={(field) => change({ field })}
              />
            </label>
          )}
          <label>
            {t('筛选条件', 'Filter')}
            <Select
              style={full}
              allowClear
              placeholder={t('不过滤', 'No filter')}
              value={v.filter}
              options={fields}
              onChange={(filter) =>
                change({
                  filter,
                  equals: undefined,
                  compare: undefined,
                  second: undefined,
                })
              }
            />
          </label>
          {v.filter && (
            <>
              <Select
                aria-label={t('比较方式', 'Compare')}
                value={v.compare ?? 'eq'}
                options={comparisons.map(([value, label]) => ({
                  value,
                  label,
                }))}
                onChange={(compare) => change({ compare, equals: undefined, second: undefined })}
              />
              {!['empty', 'not_empty'].includes(v.compare ?? '') && (
                <Input
                  maxLength={85}
                  value={v.equals ?? ''}
                  placeholder={
                    v.compare === 'between' ? t('下限', 'Lower bound') : t('筛选值', 'Filter value')
                  }
                  onChange={(e) => change({ equals: e.target.value })}
                />
              )}
              {v.compare === 'between' && (
                <Input
                  value={v.second ?? ''}
                  maxLength={24}
                  placeholder={t('上限', 'Upper bound')}
                  onChange={(e) => change({ second: e.target.value })}
                />
              )}
            </>
          )}
        </>
      )}
      <Size lang={lang} width={v.width} change={(width) => change({ width })} />
      {!['metric', 'table', 'note'].includes(v.kind) && (
        <label>
          {t('图表高度（px）', 'Chart height (px)')}
          <InputNumber
            min={160}
            max={600}
            value={v.height || 230}
            precision={0}
            onChange={(n) => change({ height: n ?? 230 })}
          />
        </label>
      )}
      <Typography.Text type="secondary">
        {t(
          '预览和发布后均按访问者的实时数据权限统计。',
          'Preview and published charts respect the current viewer’s data access.',
        )}
      </Typography.Text>
    </div>
  );
}
