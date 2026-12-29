import type { ReactNode } from 'react';
import ArrowDownOutlined from '@ant-design/icons/ArrowDownOutlined';
import ArrowUpOutlined from '@ant-design/icons/ArrowUpOutlined';
import DeleteOutlined from '@ant-design/icons/DeleteOutlined';
import { Button, Checkbox, Flex, Input, InputNumber, Select, theme } from 'antd';
import type { Field } from '../../../sdk/typescript/src/generated';
import { flags, kinds, validationProps } from './model';

interface Props {
  en: boolean;
  fields: Field[];
  onChange(fields: Field[]): void;
  bound: boolean;
  fixed: number;
  busy: boolean;
  invalid: ReturnType<typeof validationProps>;
  errorRow?: number;
  feedback: ReactNode;
}

export function Fields({
  en,
  fields,
  onChange,
  bound,
  fixed,
  busy,
  invalid,
  errorRow,
  feedback,
}: Props) {
  const { token } = theme.useToken();
  const border = { borderColor: token.colorBorderSecondary };
  const names = en
    ? {
        name: 'Field name',
        label: 'Display label',
        kind: 'Type',
        limit: 'Max length',
        required: 'Required',
        searchable: 'Searchable',
        unique: 'Unique',
      }
    : {
        name: '字段名',
        label: '显示名称',
        kind: '类型',
        limit: '最多字数',
        required: '必填',
        searchable: '可搜索',
        unique: '不重复',
      };
  const kindNames = en
    ? ['Text', 'Integer', 'Decimal', 'Yes/No', 'Date']
    : ['文本', '整数', '小数', '是或否', '日期'];
  const kindOptions = kinds.map((value, i) => ({
    value: String(value),
    label: kindNames[i],
    title: String(value),
  }));
  kindOptions.splice(1, 0, {
    value: 'multiline',
    label: en ? 'Long text' : '多行文本',
    title: 'multiline',
  });
  const display = en ? 'Show in list' : '列表显示';

  function changeField(index: number, delta: Partial<Field>) {
    onChange(fields.map((item, i) => (i === index ? { ...item, ...delta } : item)));
  }

  function move(index: number, offset: number) {
    const next = fields.slice();
    const other = index + offset;
    [next[index], next[other]] = [next[other], next[index]];
    onChange(next);
  }

  return (
    <>
      {' '}
      <div
        className="ys-gen-headings"
        style={{ color: token.colorTextSecondary, background: token.colorFillAlter }}
      >
        <span>{names.name}</span>
        <span>{names.label}</span>
        <span>{names.kind}</span>
        <span>{names.limit}</span>
        <span>{en ? 'Options' : '选项'}</span>
        <span>{en ? 'Actions' : '操作'}</span>
      </div>
      {fields.map((item, index) => {
        const row = index + 1;
        const locked = bound || index < fixed;
        const id = (text: string) => text + ' ' + row;
        const remove = id(en ? 'Remove field' : '移除字段');
        return (
          <div
            className="ys-gen-row"
            role="group"
            aria-label={id(en ? 'Field' : '字段')}
            key={index}
            style={border}
          >
            <label>
              <span>{names.name}</span>
              <Input
                {...invalid('name', index)}
                value={item.name}
                autoComplete="off"
                maxLength={40}
                disabled={busy || locked}
                aria-label={id(names.name)}
                placeholder="display_name"
                onChange={(e) => changeField(index, { name: e.target.value })}
              />
            </label>
            <label>
              <span>{names.label}</span>
              <Input
                {...invalid('label', index)}
                value={item.label}
                autoComplete="off"
                maxLength={60}
                disabled={busy}
                aria-label={id(names.label)}
                placeholder={en ? 'Item name' : '物品名称'}
                onChange={(e) => changeField(index, { label: e.target.value })}
              />
            </label>
            <div className="ys-gen-kind">
              <span>{names.kind}</span>
              <Select
                aria-label={id(names.kind)}
                disabled={busy || (locked && item.kind !== 'text')}
                style={{ width: '100%' }}
                value={item.multiline ? 'multiline' : item.kind}
                options={
                  locked
                    ? kindOptions.filter(
                        ({ value }) =>
                          value === item.kind || (item.kind === 'text' && value === 'multiline'),
                      )
                    : kindOptions
                }
                onChange={(next) => {
                  const kind = next === 'multiline' ? 'text' : next;
                  changeField(index, {
                    kind,
                    multiline: next === 'multiline',
                    maxLength: item.kind === kind ? item.maxLength : undefined,
                  });
                }}
              />
            </div>
            <div className="ys-gen-limit">
              {item.kind === 'text' && (
                <>
                  <span>{names.limit}</span>
                  <InputNumber
                    {...invalid('length', index)}
                    aria-label={id(names.limit)}
                    min={1}
                    max={4096}
                    precision={0}
                    placeholder="255"
                    style={{ width: '100%' }}
                    value={item.maxLength ?? null}
                    disabled={busy || locked}
                    onChange={(value) => changeField(index, { maxLength: value ?? undefined })}
                  />
                </>
              )}
            </div>
            <Flex className="ys-gen-flags" gap={6} wrap>
              {flags.map((key) => (
                <Checkbox
                  key={key}
                  checked={item[key]}
                  disabled={busy || ((bound || fixed > 0) && key !== 'searchable')}
                  aria-label={id(names[key])}
                  onChange={(e) => changeField(index, { [key]: e.target.checked })}
                >
                  {key === 'searchable'
                    ? en
                      ? 'Search'
                      : '搜索'
                    : key === 'unique' && !en
                    ? '唯一'
                    : names[key]}
                </Checkbox>
              ))}
              <Checkbox
                aria-label={id(display)}
                aria-invalid={invalid('list', index)['aria-invalid']}
                aria-describedby={invalid('list', index)['aria-describedby']}
                checked={!item.hidden}
                disabled={busy}
                onChange={(e) => changeField(index, { hidden: !e.target.checked })}
              >
                {en ? 'List' : '列表'}
              </Checkbox>
            </Flex>
            <Flex className="ys-gen-order" justify="end" gap={2}>
              <Button
                size="small"
                type="text"
                icon={<ArrowUpOutlined />}
                aria-label={id(en ? 'Move up' : '上移字段')}
                disabled={busy || index <= fixed}
                onClick={() => move(index, -1)}
              />
              <Button
                size="small"
                type="text"
                icon={<ArrowDownOutlined />}
                aria-label={id(en ? 'Move down' : '下移字段')}
                disabled={busy || index < fixed || index === fields.length - 1}
                onClick={() => move(index, 1)}
              />
              <Button
                size="small"
                type="text"
                icon={<DeleteOutlined />}
                aria-label={remove}
                title={remove}
                disabled={busy || index < fixed || fields.length === 1 || (bound && item.required)}
                onClick={() => onChange(fields.filter((_, i) => i !== index))}
              />
            </Flex>
            {errorRow === index && feedback}
          </div>
        );
      })}
    </>
  );
}
