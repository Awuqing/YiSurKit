import { Empty, Flex, Table, Typography, theme } from 'antd';
import type { DesignerDocument, DesignerReport, DesignerPoint } from '../../../../sdk/typescript/src';
import { tr, type Lang } from '../../system/shared';
import { names, span } from './model';

function value(n: number) {
  return new Intl.NumberFormat(undefined, { maximumFractionDigits: 6 }).format(n);
}
function Graphic({
  kind,
  title,
  points,
  height,
}: {
  kind: string;
  title: string;
  points: DesignerPoint[];
  height: number;
}) {
  const { token } = theme.useToken();
  const palette = [
    token.colorPrimary,
    token.colorSuccess,
    token.colorWarning,
    token.colorError,
    token.purple,
    token.cyan,
  ];
  const series = points.map((p) => p.value);
  const lo = Math.min(0, ...series);
  const hi = Math.max(0, ...series);
  const y = (v: number) => 192 - ((v - lo) * 166) / Math.max(1e-12, hi - lo);
  const x = (i: number) => 50 + ((i + 0.5) * 390) / points.length;
  const w = Math.min(50, 300 / points.length);
  const poly = points.map((p, i) => x(i) + ',' + y(p.value)).join(' ');
  const total = series.reduce((sum, v) => sum + v, 0);
  let offset = 0;
  if (kind === 'pie' && total <= 0) return <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} />;
  return (
    <svg width="100%" height={height} viewBox="0 0 470 234" role="img" aria-label={title}>
      {kind === 'pie' ? (
        <>
          {points.map((p, i) => {
            const part = (100 * p.value) / total;
            const start = offset;
            offset += part;
            return (
              <circle
                key={p.group}
                cx={123}
                cy={115}
                r={75}
                fill="none"
                stroke={palette[i % palette.length]}
                strokeWidth={46}
                pathLength={100}
                strokeDasharray={part + ' ' + (100 - part)}
                strokeDashoffset={-start}
                transform="rotate(-90 123 115)"
              >
                <title>{p.group + ' · ' + value(p.value)}</title>
              </circle>
            );
          })}
          <text x={123} y={121} fontSize={17} textAnchor="middle" fill={token.colorText}>
            {value(total)}
          </text>
          {points.slice(0, 7).map((p, i) => (
            <g key={p.group} transform={'translate(240 ' + (30 + i * 28) + ')'}>
              <rect width={11} height={11} fill={palette[i % palette.length]} />
              <text x={18} y={10} fontSize={13} fill={token.colorText}>
                {p.group.slice(0, 11) + ' · ' + value(p.value)}
              </text>
            </g>
          ))}
        </>
      ) : (
        <>
          {[hi, (hi + lo) / 2, lo]
            .filter((v, i, a) => a.indexOf(v) === i)
            .map((v) => (
              <g key={v}>
                <line x1={47} y1={y(v)} x2={442} y2={y(v)} stroke={token.colorBorderSecondary} />
                <text x={43} y={y(v) + 4} fontSize={11} fill={token.colorTextSecondary} textAnchor="end">
                  {Number(v.toPrecision(3)).toLocaleString(undefined, { notation: 'compact' })}
                </text>
              </g>
            ))}
          <path d={'M47 ' + y(0) + ' H442'} fill="none" stroke={token.colorBorder} />
          {kind === 'area' && (
            <polygon
              points={x(0) + ',' + y(0) + ' ' + poly + ' ' + x(points.length - 1) + ',' + y(0)}
              fill={token.colorPrimary}
              fillOpacity={0.13}
            />
          )}
          {['area', 'line'].includes(kind) && (
            <polyline points={poly} stroke={token.colorPrimary} strokeWidth={2} fill="none" />
          )}
          {points.map((p, i) => (
            <g key={p.group}>
              <title>{p.group + ' · ' + value(p.value)}</title>
              {kind === 'bar' ? (
                <rect
                  x={x(i) - w / 2}
                  y={Math.min(y(0), y(p.value))}
                  width={w}
                  height={Math.abs(y(0) - y(p.value))}
                  fill={token.colorPrimary}
                />
              ) : (
                <circle
                  cx={x(i)}
                  cy={y(p.value)}
                  r={kind === 'scatter' ? 5 : 3}
                  fill={token.colorPrimary}
                />
              )}
              {i % Math.max(1, Math.ceil(points.length / 5)) === 0 && (
                <text x={x(i)} y={217} fontSize={11} fill={token.colorTextSecondary} textAnchor="middle">
                  {p.group.slice(0, 9)}
                </text>
              )}
            </g>
          ))}
        </>
      )}
    </svg>
  );
}

export function Dashboard({
  doc,
  report,
  lang,
}: {
  doc: DesignerDocument;
  report: DesignerReport;
  lang: Lang;
}) {
  const t = tr(lang);
  return (
    <div className="ds-grid">
      {(doc.charts ?? []).map((v) => {
        if (v.kind === 'note')
          return (
            <section key={v.key} className="ds-panel" style={span(v)}>
              <div>{v.title}</div>
              <div className="ds-text">{v.body}</div>
            </section>
          );
        const series = report.charts?.find((x) => x.key === v.key);
        const points = series?.points ?? [];
        const table = (
          <Table
            size="small"
            dataSource={points}
            rowKey="group"
            pagination={{ pageSize: 6, hideOnSinglePage: true, showSizeChanger: false }}
            columns={[
              { title: t('分组', 'Group'), dataIndex: 'group' },
              { title: t('样本', 'Rows'), dataIndex: 'count' },
              { title: names(lang)[v.aggregate], render: (_, p) => value(p.value) },
            ]}
          />
        );
        return (
          <section key={v.key} className="ds-panel" style={span(v)}>
            <Flex wrap gap="small" align="center" justify="space-between">
              <div>{v.title}</div>
              <Typography.Text type="secondary">
                {series?.total ?? 0} {t('条', 'rows')}
              </Typography.Text>
            </Flex>
            {!points.length ? (
              <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} />
            ) : v.kind === 'metric' ? (
              <div className="ds-metric">{value(points[0].value)}</div>
            ) : v.kind === 'table' ? (
              table
            ) : (
              <>
                <Graphic kind={v.kind} title={v.title} points={points} height={v.height || 230} />
                <details>
                  <summary>{t('查看明细', 'View values')}</summary>
                  {table}
                </details>
              </>
            )}
          </section>
        );
      })}
    </div>
  );
}
