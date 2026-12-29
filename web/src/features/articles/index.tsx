import { useState } from 'react';
import {
  Button,
  Drawer,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Switch,
  Tabs,
  Tag,
  Popconfirm,
} from 'antd';
import type {
  Article,
  ArticlePublication,
  ArticleVersion,
} from '../../../../sdk/typescript/src';
import {
  Rows,
  tr,
  useLoad,
  useAction,
  date,
  LoadError,
  pageSize,
} from '../../system/shared';
import type { FeatureProps } from '../shared';
import { localTime, timestamp } from '../localTime';

function labels(t: ReturnType<typeof tr>): Record<string, string> {
  return {
    draft: t('草稿', 'Draft'),
    submit: t('送审', 'Submit'),
    pending: t('待审核', 'In review'),
    scheduled: t('待发布', 'Scheduled'),
    published: t('已发布', 'Published'),
    archived: t('已下架', 'Withdrawn'),
    expired: t('已到期', 'Expired'),
    publish: t('发布', 'Publish'),
    withdraw: t('下架', 'Withdraw'),
    return: t('退回', 'Return'),
    restore: t('恢复草稿', 'Restore draft'),
    handover: t('交接', 'Handover'),
  };
}

export default function Articles(props: FeatureProps) {
  const { client, lang, can } = props;
  const t = tr(lang),
    states = labels(t);
  const recycle =
    props.session.owner &&
    props.session.menus.some((m) => m.component === 'recycle');
  const mayEdit = can('articles.edit'),
    review = can('articles.publish');
  const [view, switchView] = useState(mayEdit || review ? 'edit' : 'live');
  const [page, move] = useState(1),
    [state, filter] = useState<string>(),
    [word, search] = useState('');
  const [reading, read] = useState<Article>(),
    [editing, edit] = useState<Article | null>(),
    [publishing, publish] = useState<Article>(),
    [past, history] = useState<Article>();
  const editorial = view === 'edit' && (mayEdit || review);
  const query = {
    editorial,
    keyword: word,
    state: editorial ? state : undefined,
    limit: pageSize,
    offset: (page - 1) * pageSize,
  };
  const q = useLoad(() => client.articles(query), JSON.stringify(query), lang);
  const { busy, run } = useAction(lang);
  const open = (a: Article, editor = false) =>
    run(async () => {
      const full = await client.article(a.id, { editorial });
      if (editor) edit(full);
      else read(full);
    });
  const change = (
    row: Article,
    action: string,
    starts = 0,
    ends = 0,
    pinned = false
  ) =>
    run(async () => {
      const data: ArticlePublication = {
        revision: row.revision,
        action,
        starts,
        ends,
        pinned,
      };
      await client.publishArticle(row.id, data);
      publish(undefined);
      read(undefined);
      q.reload();
    }, t('文章状态已更新', 'Article updated'));
  const button = (a: Article) => (
    <Button
      type="link"
      onClick={() => void open(a)}
      style={{ maxWidth: '100%', paddingInline: 0 }}
    >
      <span className="yk-ellipsis">{a.title}</span>
    </Button>
  );
  const status = (a: Article) => (
    <Space size={4} wrap>
      {a.pinned && <Tag>{t('置顶', 'Pinned')}</Tag>}
      <Tag
        color={
          a.state === 'published'
            ? 'green'
            : a.state === 'pending'
            ? 'orange'
            : undefined
        }
      >
        {states[a.state]}
      </Tag>
    </Space>
  );
  const actions = (a: Article) => (
    <Space size={0} wrap>
      {mayEdit && (
        <Button type="link" onClick={() => void open(a, true)}>
          {t('编辑', 'Edit')}
        </Button>
      )}
      {review && (
        <Button type="link" onClick={() => publish(a)}>
          {a.state === 'published' || a.state === 'scheduled'
            ? t('调整发布', 'Schedule')
            : states.publish}
        </Button>
      )}
      {review && a.state === 'pending' && (
        <Button type="link" onClick={() => void change(a, 'return')}>
          {states.return}
        </Button>
      )}
      {review && !!a.published && (
        <Popconfirm
          title={t(
            '下架后读者将看不到此文，继续吗？',
            'Withdraw the published article?'
          )}
          onConfirm={() => change(a, 'withdraw')}
        >
          <Button type="link">{states.withdraw}</Button>
        </Popconfirm>
      )}
      <Button type="link" onClick={() => history(a)}>
        {t('历史', 'History')}
      </Button>
      {recycle && !a.published && a.state !== 'pending' && (
        <Popconfirm
          title={t('移到回收站？', 'Move to the recycle bin?')}
          okText={t('移入回收站', 'Move to bin')}
          onConfirm={() =>
            run(async () => {
              await client.recycleArticle(a.id, { revision: a.revision });
              read(undefined);
              if (q.data?.items.length === 1 && page > 1) move(page - 1);
              else q.reload();
            }, t('已移到回收站', 'Moved to the recycle bin'))
          }
        >
          <Button type="link" danger disabled={busy}>
            {t('删除', 'Delete')}
          </Button>
        </Popconfirm>
      )}
    </Space>
  );
  return (
    <section className="yk-panel">
      {(mayEdit || review) && (
        <Tabs
          activeKey={view}
          onChange={(v) => {
            switchView(v);
            move(1);
          }}
          items={[
            { key: 'edit', label: t('编辑管理', 'Manage') },
            { key: 'live', label: t('读者视图', 'Published') },
          ]}
        />
      )}
      <div className="yk-toolbar">
        {editorial && mayEdit && (
          <Button type="primary" onClick={() => edit(null)}>
            {t('写文章', 'New article')}
          </Button>
        )}
        {editorial && (
          <Select
            value={state}
            onChange={(v) => {
              move(1);
              filter(v);
            }}
            allowClear
            placeholder={t('全部状态', 'All states')}
            style={{ minWidth: 135 }}
            options={[
              'draft',
              'pending',
              'scheduled',
              'published',
              'archived',
              'expired',
            ].map((value) => ({ value, label: states[value] }))}
          />
        )}
        <Input.Search
          allowClear
          placeholder={t('搜索标题或摘要', 'Search title or summary')}
          style={{ maxWidth: 300 }}
          onSearch={(v) => {
            search(v.trim());
            move(1);
          }}
        />
      </div>
      <LoadError request={q} lang={lang} />
      <Rows<Article>
        lang={lang}
        loading={q.loading || busy}
        rowKey={(v) => v.id}
        rows={q.data?.items}
        page={page}
        total={q.data?.total}
        onChange={move}
        columns={[
          {
            title: t('标题', 'Title'),
            render: (_, a) => (
              <div>
                {button(a)}
                <div className="yk-ellipsis yk-muted">{a.summary}</div>
              </div>
            ),
          },
          {
            title: t('分类', 'Category'),
            dataIndex: 'category',
            width: 120,
            ellipsis: true,
          },
          {
            title: t('作者', 'Author'),
            dataIndex: 'authorName',
            width: 120,
            ellipsis: true,
          },
          {
            title: t('更新时间', 'Updated'),
            width: 164,
            render: (_, a) => date(a.updatedAt, lang),
          },
          ...(editorial
            ? [
                {
                  title: t('状态', 'State'),
                  width: 116,
                  render: (_: unknown, a: Article) => status(a),
                },
                {
                  title: t('操作', 'Actions'),
                  width: 270,
                  render: (_: unknown, a: Article) => actions(a),
                },
              ]
            : []),
        ]}
        compact={(a) => (
          <>
            {button(a)}
            <div className="yk-muted">
              {a.category} · {a.authorName} · {date(a.updatedAt, lang)}
            </div>
            {editorial && (
              <>
                {status(a)}
                {actions(a)}
              </>
            )}
          </>
        )}
      />
      {reading && (
        <Drawer
          title={reading.title}
          size={660}
          open
          onClose={() => read(undefined)}
          footer={editorial ? actions(reading) : undefined}
        >
          <div className="yk-stack">
            <div className="yk-muted">
              {reading.category} · {reading.authorName} ·{' '}
              {date(reading.updatedAt, lang)}
            </div>
            {reading.summary && <p>{reading.summary}</p>}
            <article
              style={{
                whiteSpace: 'pre-wrap',
                overflowWrap: 'anywhere',
                lineHeight: 1.8,
              }}
            >
              {reading.body}
            </article>
          </div>
        </Drawer>
      )}
      {editing !== undefined && (
        <Drawer
          title={
            editing ? t('编辑文章', 'Edit article') : t('写文章', 'New article')
          }
          open
          size={680}
          onClose={() => edit(undefined)}
        >
          <Form
            layout="vertical"
            initialValues={
              editing || { category: t('公告', 'News'), summary: '' }
            }
            onFinish={(v) =>
              void run(
                async () => {
                  await client.saveArticle({
                    id: editing?.id,
                    revision: editing?.revision || 0,
                    title: v.title.trim(),
                    category: v.category.trim(),
                    body: v.body,
                    summary: v.summary?.trim() || '',
                    action: v.submit ? 'submit' : 'draft',
                    starts: 0,
                    ends: 0,
                    pinned: false,
                  });
                  edit(undefined);
                  q.reload();
                },
                v.submit
                  ? t('已提交审核', 'Submitted')
                  : t('已保存草稿', 'Draft saved')
              )
            }
          >
            <Form.Item
              name="title"
              label={t('标题', 'Title')}
              rules={[{ required: true, whitespace: true }]}
            >
              <Input maxLength={160} />
            </Form.Item>
            <Form.Item
              name="category"
              label={t('分类', 'Category')}
              rules={[{ required: true, whitespace: true }]}
            >
              <Input maxLength={64} />
            </Form.Item>
            <Form.Item name="summary" label={t('摘要', 'Summary')}>
              <Input.TextArea rows={2} maxLength={400} />
            </Form.Item>
            <Form.Item
              name="body"
              label={t('正文', 'Body')}
              rules={[{ required: true, whitespace: true }]}
            >
              <Input.TextArea rows={11} maxLength={60000} />
            </Form.Item>
            <Form.Item
              name="submit"
              label={t('提交审核', 'Submit for review')}
              valuePropName="checked"
            >
              <Switch />
            </Form.Item>
            <Button htmlType="submit" type="primary" loading={busy}>
              {t('保存', 'Save')}
            </Button>
          </Form>
        </Drawer>
      )}
      {publishing && (
        <Modal
          title={t('发布文章', 'Publish article')}
          open
          onCancel={() => publish(undefined)}
          footer={null}
        >
          <Form
            layout="vertical"
            initialValues={{
              starts:
                publishing.starts > Date.now() / 1000
                  ? localTime(publishing.starts)
                  : '',
              ends:
                publishing.ends > Date.now() / 1000
                  ? localTime(publishing.ends)
                  : '',
              pinned: publishing.pinned,
            }}
            onFinish={(v) =>
              void change(
                publishing,
                'publish',
                timestamp(v.starts),
                timestamp(v.ends),
                !!v.pinned
              )
            }
          >
            <p>{publishing.title}</p>
            <div className="yk-fields">
              <Form.Item
                label={t('发布时间，留空立即发布', 'Start, blank for now')}
                name="starts"
              >
                <Input type="datetime-local" />
              </Form.Item>
              <Form.Item
                label={t('结束时间，留空长期有效', 'End, blank for no expiry')}
                name="ends"
              >
                <Input type="datetime-local" />
              </Form.Item>
            </div>
            <Form.Item
              label={t('置顶', 'Pin to top')}
              name="pinned"
              valuePropName="checked"
            >
              <Switch />
            </Form.Item>
            <Button htmlType="submit" type="primary" loading={busy}>
              {t('确认发布', 'Confirm publication')}
            </Button>
          </Form>
        </Modal>
      )}
      {past && (
        <History
          {...props}
          row={past}
          close={(reload) => {
            history(undefined);
            if (reload) {
              read(undefined);
              q.reload();
            }
          }}
        />
      )}
    </section>
  );
}
function History({
  client,
  lang,
  can,
  row,
  close,
}: FeatureProps & { row: Article; close: (reload?: boolean) => void }) {
  const t = tr(lang),
    states = labels(t);
  const [page, move] = useState(1);
  const q = useLoad(
    () =>
      client.articleHistory(row.id, {
        limit: pageSize,
        offset: (page - 1) * pageSize,
      }),
    row.id + ':' + page,
    lang
  );
  const { busy, run } = useAction(lang);
  const restore = (v: ArticleVersion) =>
    can('articles.edit') && v.revision < row.revision ? (
      <Popconfirm
        title={t('恢复为新草稿，保留已发布内容？', 'Restore as a new draft?')}
        onConfirm={() =>
          run(async () => {
            await client.restoreArticle(row.id, {
              revision: row.revision,
              version: v.revision,
            });
            close(true);
          }, t('已恢复为草稿', 'Draft restored'))
        }
      >
        <Button type="link">{states.restore}</Button>
      </Popconfirm>
    ) : null;
  return (
    <Drawer
      title={t('历史版本', 'Version history')}
      size={640}
      open
      onClose={() => close()}
    >
      <LoadError request={q} lang={lang} />
      <Rows<ArticleVersion>
        lang={lang}
        loading={q.loading || busy}
        width={560}
        rowKey={(v) => String(v.revision)}
        rows={q.data?.items}
        total={q.data?.total}
        page={page}
        onChange={move}
        columns={[
          {
            title: t('版本', 'Version'),
            render: (_, v) => '#' + v.revision + ' ' + states[v.action],
          },
          { title: t('操作人', 'By'), dataIndex: 'editor' },
          { title: t('时间', 'Time'), render: (_, v) => date(v.time, lang) },
          { title: '', render: (_, v) => restore(v) },
        ]}
        compact={(v) => (
          <>
            <div>
              #{v.revision} {v.title}
            </div>
            <div>
              {states[v.action]} · {v.editor} · {date(v.time, lang)}
            </div>
            {restore(v)}
          </>
        )}
      />
    </Drawer>
  );
}
