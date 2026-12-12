import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Button, Card, Checkbox, Empty, Form, Input, InputNumber, Modal, Popconfirm, Select, Table, Tag } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { AssignmentSummary, RosterEntry } from '../api/client';
import { GlassButton, GlassCard } from '../components/liquid-glass';
import { PageId } from '../types';
import { buildGradeClassTree, formatRosterText, parseRosterText, preserveRosterNotes } from '../utils/roster';

/** 常见课程与满分预设：本课程「计算机组成与结构」置顶为默认，特殊情况再手动输入。 */
const DEFAULT_COURSE = '计算机组成与结构';
const COURSE_PRESETS = [DEFAULT_COURSE, '计算机组成原理', '数据结构', '操作系统', '计算机网络'];
const CUSTOM = '__custom__';

interface OverviewPageProps {
  assignments: AssignmentSummary[];
  activeId: number | null;
  busy: boolean;
  onCreateAssignment: (payload: {
    title: string;
    course_name: string;
    total_score: number;
    roster?: RosterEntry[];
    roster_json?: RosterEntry[];
    with_examples?: boolean;
  }) => Promise<boolean>;
  onUpdateAssignment: (
    assignmentId: number,
    payload: {
      title?: string;
      course_name?: string;
      total_score?: number;
      roster_json?: RosterEntry[];
    },
  ) => Promise<boolean>;
  onDeleteAssignment: (assignmentId: number, title: string) => Promise<void>;
  onOpenAssignment: (assignmentId: number, targetPage: PageId) => Promise<void>;
}

const kpiCard = (
  label: string,
  value: React.ReactNode,
  tone = 'text-slate-900',
  stageClass = 'lg-kpi-stage-blue',
) => (
  <div className={`${stageClass} rounded-[30px] p-1.5`}>
    <GlassCard blur={4} tint={0.8} className="p-5">
      <div className="text-sm font-medium text-slate-600">{label}</div>
      <div className={`mt-2 text-2xl font-bold tracking-tight ${tone}`}>{value}</div>
    </GlassCard>
  </div>
);

export function OverviewPage({
  assignments,
  activeId,
  busy,
  onCreateAssignment,
  onUpdateAssignment,
  onDeleteAssignment,
  onOpenAssignment,
}: OverviewPageProps): React.ReactElement {
  const [modalOpen, setModalOpen] = useState(false);
  const [editingId, setEditingId] = useState<number | null>(null);
  const [title, setTitle] = useState('');
  const [courseSelect, setCourseSelect] = useState<string | undefined>(DEFAULT_COURSE);
  const [courseCustom, setCourseCustom] = useState('');
  const [scoreSelect, setScoreSelect] = useState<number | typeof CUSTOM>(100);
  const [scoreCustom, setScoreCustom] = useState<number | null>(100);
  const [formError, setFormError] = useState('');
  const [rosterText, setRosterText] = useState('');
  // 新建任务默认附带计组经典 4 题模板（CISC/RISC · Cache · 原码一位乘 · 图 3.13）
  const [withExamples, setWithExamples] = useState(true);
  const mountedRef = useRef(true);
  const submittingRef = useRef(false);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const kpis = useMemo(() => {
    const submitted = assignments.reduce((acc, a) => acc + a.submitted_count, 0);
    const pending = assignments.reduce((acc, a) => acc + a.pending_review_count, 0);
    const confirmed = assignments.reduce((acc, a) => acc + a.confirmed_count, 0);
    return { totalTasks: assignments.length, submitted, pending, confirmed };
  }, [assignments]);

  const courseOptions = useMemo(() => {
    const set = new Set<string>(COURSE_PRESETS);
    for (const a of assignments) {
      const name = a.course_name.trim();
      if (name) set.add(name);
    }
    return Array.from(set).map((c) => ({ value: c, label: c }));
  }, [assignments]);

  const closeModal = () => {
    setModalOpen(false);
    setEditingId(null);
    setFormError('');
    setTitle('');
    setCourseSelect(DEFAULT_COURSE);
    setCourseCustom('');
    setScoreSelect(100);
    setScoreCustom(100);
    setRosterText('');
    setWithExamples(true);
  };

  const openCreate = () => {
    closeModal();
    setModalOpen(true);
  };

  // 编辑现有任务：把已有标题/课程/满分回填到同一弹窗
  const openEdit = useCallback(
    (a: AssignmentSummary) => {
      setEditingId(a.id);
      setTitle(a.title);
      const known = courseOptions.find((o) => o.value === a.course_name.trim());
      if (known) {
        setCourseSelect(a.course_name.trim());
        setCourseCustom('');
      } else if (a.course_name.trim()) {
        setCourseSelect(CUSTOM);
        setCourseCustom(a.course_name.trim());
      } else {
        setCourseSelect(undefined);
        setCourseCustom('');
      }
      const presetScore = [100, 50, 20, 10].includes(a.total_score);
      if (presetScore) {
        setScoreSelect(a.total_score);
      } else {
        setScoreSelect(CUSTOM);
        setScoreCustom(a.total_score);
      }
      // 回填现有学生名单（含年级、班级），避免编辑任务时丢弃分类信息
      setRosterText(formatRosterText(a.roster_json ?? []));
      setFormError('');
      setModalOpen(true);
    },
    [courseOptions],
  );

  const handleSubmit = async () => {
    if (busy || submittingRef.current) return;
    const cleanedTitle = title.trim();
    const cleanedCourse =
      (courseSelect === CUSTOM ? courseCustom.trim() : (courseSelect ?? '').trim()) || '未分类课程';
    const score = scoreSelect === CUSTOM ? Number(scoreCustom) : Number(scoreSelect);
    if (!cleanedTitle) {
      setFormError('请输入作业名称');
      return;
    }
    if (!Number.isFinite(score) || score <= 0 || score > 1000) {
      setFormError('满分需在 1 ~ 1000 之间');
      return;
    }
    setFormError('');
    submittingRef.current = true;
    try {
      const existingRoster =
        editingId !== null
          ? (assignments.find((a) => a.id === editingId)?.roster_json ?? [])
          : [];
      const roster = preserveRosterNotes(parseRosterText(rosterText), existingRoster);
      const payload = {
        title: cleanedTitle,
        course_name: cleanedCourse,
        total_score: score,
        roster_json: roster,
        with_examples: editingId === null ? withExamples : undefined,
      };
      const ok =
        editingId !== null
          ? await onUpdateAssignment(editingId, payload)
          : await onCreateAssignment(payload);
      if (ok && mountedRef.current) {
        closeModal();
      }
    } finally {
      submittingRef.current = false;
    }
  };

  const statusTag = (a: AssignmentSummary) => {
    if (a.submitted_count === 0) return <Tag color="default">待收图</Tag>;
    if (a.can_publish_official) return <Tag color="success">可导出正式成绩</Tag>;
    return <Tag color="warning">{a.pending_review_count} 份待复核</Tag>;
  };

  const columns = useMemo<ColumnsType<AssignmentSummary>>(
    () => [
      {
        title: '作业名称',
        dataIndex: 'title',
        key: 'title',
        render: (_v, a) => {
          const tree = buildGradeClassTree(a.roster_json ?? []);
          return (
            <div>
              <div className="font-semibold text-slate-900">{a.title}</div>
              <div className="text-xs text-slate-600">
                {a.course_name} · 满分 {a.total_score} 分
                {tree.hasClassification && (
                  <span className="ml-2 text-indigo-700">
                    {tree.grades.length > 0 ? tree.grades.join(' / ') : ''}
                    {tree.allClasses.length > 0
                      ? `${tree.grades.length > 0 ? ' · ' : ''}${tree.allClasses.length} 个班`
                      : ''}
                  </span>
                )}
              </div>
            </div>
          );
        },
      },
      {
        title: '题目数',
        dataIndex: 'question_count',
        key: 'question_count',
        render: (v: number) => `${v} 题`,
      },
      {
        title: '已提交',
        key: 'submitted',
        render: (_v, a) =>
          a.roster_count > 0 ? `${a.submitted_count} / ${a.roster_count} 份` : `${a.submitted_count} 份`,
      },
      {
        title: '终审进度',
        key: 'confirmed',
        render: (_v, a) => `${a.confirmed_count} / ${a.submitted_count} 份`,
      },
      { title: '状态', key: 'status', render: (_v, a) => statusTag(a) },
      {
        title: '操作',
        key: 'actions',
        align: 'right',
        render: (_v, a) => (
          <div className="flex items-center justify-end gap-2">
            <Button size="small" disabled={busy} onClick={() => openEdit(a)}>
              编辑
            </Button>
            <Button size="small" disabled={busy} onClick={() => void onOpenAssignment(a.id, 'rubric')}>
              配置题目
            </Button>
            <Button size="small" disabled={busy} onClick={() => void onOpenAssignment(a.id, 'upload')}>
              收图
            </Button>
            <Button size="small" type="primary" disabled={busy} onClick={() => void onOpenAssignment(a.id, 'review')}>
              复核
            </Button>
            <Popconfirm
              title={`确认删除作业「${a.title}」？`}
              description={`该操作将永久删除本作业的全部 ${a.question_count} 道题目与 ${a.submitted_count} 份学生答卷成绩，无法恢复。`}
              okText="确认删除"
              cancelText="取消"
              disabled={busy}
              okButtonProps={{ danger: true, disabled: busy }}
              onConfirm={() => void onDeleteAssignment(a.id, a.title)}
            >
              <Button size="small" danger disabled={busy}>
                删除
              </Button>
            </Popconfirm>
          </div>
        ),
      },
    ],
    [busy, onDeleteAssignment, onOpenAssignment, openEdit],
  );

  return (
    <div className="space-y-6">
      {/* 4 个真实 KPI 指标卡 */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
        {kpiCard('任务总数', kpis.totalTasks, 'text-slate-900', 'lg-kpi-stage-blue')}
        {kpiCard('已提交份数', kpis.submitted, 'text-slate-900', 'lg-kpi-stage-cyan')}
        {kpiCard('待复核份数', kpis.pending, 'text-amber-800', 'lg-kpi-stage-amber')}
        {kpiCard('已终审份数', kpis.confirmed, 'text-emerald-800', 'lg-kpi-stage-emerald')}
      </div>

      {/* 作业任务列表 */}
      <Card
        styles={{ body: { padding: 0 } }}
        title={
          <div>
            <div className="text-base font-semibold text-slate-900">作业任务列表</div>
            <div className="mt-0.5 text-sm font-normal text-slate-600">
              按步骤配置题目、上传答卷并完成人工复核
            </div>
          </div>
        }
        extra={
          <GlassButton
            material="tinted"
            size="md"
            className="bg-[#3291ff] text-white"
            disabled={busy}
            onClick={openCreate}
          >
            + 新建任务
          </GlassButton>
        }
      >
        {assignments.length === 0 ? (
          <div className="px-6 py-12 text-center">
            <Empty description="暂无作业任务，点击「+ 新建任务」开始使用" />
            <div className="mt-4 flex justify-center">
              <GlassButton
                material="tinted"
                size="md"
                className="bg-[#3291ff] text-white"
                disabled={busy}
                onClick={openCreate}
              >
                + 新建任务
              </GlassButton>
            </div>
          </div>
        ) : (
          <OverviewFilterableTable
            assignments={assignments}
            activeId={activeId}
            columns={columns}
          />
        )}
      </Card>

      {/* 新建任务模态框 */}
      <Modal
        open={modalOpen}
        title={editingId !== null ? '编辑作业任务' : '新建作业任务'}
        onCancel={() => {
          if (!busy) closeModal();
        }}
        onOk={() => void handleSubmit()}
        okText={editingId !== null ? '保存修改' : '创建任务'}
        cancelText="取消"
        confirmLoading={busy}
        destroyOnHidden
      >
        <Form layout="vertical" className="mt-2">
          <Form.Item label="作业名称" required>
            <Input
              id="new-task-title"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder="例如：计算机组成与结构第 3 次课后作业"
              allowClear
            />
          </Form.Item>
          <Form.Item label="所属课程">
            <Select
              value={courseSelect}
              onChange={setCourseSelect}
              placeholder="请选择课程"
              options={[...courseOptions, { value: CUSTOM, label: '其他（手动输入）' }]}
              allowClear
            />
            {courseSelect === CUSTOM && (
              <Input
                className="mt-2"
                value={courseCustom}
                onChange={(e) => setCourseCustom(e.target.value)}
                placeholder="请输入课程名称"
                aria-label="自定义课程名称"
              />
            )}
          </Form.Item>
          <Form.Item label="作业满分">
            <Select<number | string>
              value={scoreSelect}
              onChange={(v) => setScoreSelect(v as number | typeof CUSTOM)}
              options={[
                ...[100, 50, 20, 10].map((s) => ({ value: s, label: `${s} 分` })),
                { value: CUSTOM, label: '自定义' },
              ]}
            />
            {scoreSelect === CUSTOM && (
              <InputNumber
                className="mt-2 w-full"
                min={1}
                max={1000}
                value={scoreCustom}
                onChange={(v) => setScoreCustom(v)}
                aria-label="自定义满分"
              />
            )}
          </Form.Item>
          {editingId === null && (
            <Form.Item>
              <Checkbox
                checked={withExamples}
                onChange={(e) => setWithExamples(e.target.checked)}
              >
                附带计组经典示例题（CISC/RISC · Cache 直接映射 · 原码一位乘 · 图 3.13，共 4 题）
              </Checkbox>
            </Form.Item>
          )}
          <Form.Item
            label="学生名单（选填导入，每行：学号,姓名[,年级,班级]）"
          >
            <Input.TextArea
              rows={4}
              value={rosterText}
              onChange={(e) => setRosterText(e.target.value)}
              placeholder={"202601,张小明,2024级,计科1班\n202602,王雨桐,2024级,计科2班"}
            />
          </Form.Item>
          {formError && <p className="text-sm text-rose-600">{formError}</p>}
        </Form>
      </Modal>
    </div>
  );
}

function OverviewFilterableTable({
  assignments,
  activeId,
  columns,
}: {
  assignments: AssignmentSummary[];
  activeId: number | null;
  columns: ColumnsType<AssignmentSummary>;
}): React.ReactElement {
  const [keyword, setKeyword] = useState('');
  const [courseFilter, setCourseFilter] = useState<string>('ALL');
  const [statusFilter, setStatusFilter] = useState<'ALL' | 'PENDING' | 'READY' | 'EMPTY'>('ALL');

  const courseOptions = useMemo(() => {
    const unique = Array.from(new Set(assignments.map((a) => a.course_name).filter(Boolean)));
    return [{ value: 'ALL', label: '全部课程' }, ...unique.map((c) => ({ value: c, label: c }))];
  }, [assignments]);

  useEffect(() => {
    if (courseFilter !== 'ALL' && !courseOptions.some((o) => o.value === courseFilter)) {
      setCourseFilter('ALL');
    }
  }, [courseFilter, courseOptions]);

  const filtered = useMemo(() => {
    const q = keyword.trim().toLowerCase();
    return assignments.filter((a) => {
      if (courseFilter !== 'ALL' && a.course_name !== courseFilter) return false;
      if (statusFilter === 'READY' && !a.can_publish_official) return false;
      if (statusFilter === 'PENDING' && !(a.submitted_count > 0 && a.pending_review_count > 0)) return false;
      if (statusFilter === 'EMPTY' && a.submitted_count > 0) return false;
      if (!q) return true;
      return (
        a.title.toLowerCase().includes(q) ||
        a.course_name.toLowerCase().includes(q)
      );
    });
  }, [assignments, courseFilter, keyword, statusFilter]);

  return (
    <div>
      <div className="flex flex-wrap items-center gap-2.5 border-b border-slate-100 px-4 py-3">
        <Input
          allowClear
          size="small"
          placeholder="搜索作业标题或课程名…"
          aria-label="搜索作业任务"
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
          className="w-56"
        />
        <Select
          size="small"
          aria-label="按课程筛选"
          value={courseFilter}
          onChange={setCourseFilter}
          options={courseOptions}
          className="w-44"
        />
        <Select
          size="small"
          aria-label="按状态筛选"
          value={statusFilter}
          onChange={setStatusFilter}
          options={[
            { value: 'ALL', label: '全部状态' },
            { value: 'PENDING', label: '待复核' },
            { value: 'READY', label: '可导出正式成绩' },
            { value: 'EMPTY', label: '待收图' },
          ]}
          className="w-36"
        />
        <span className="ml-auto text-xs text-slate-500">
          显示 {filtered.length} / {assignments.length} 个任务
        </span>
      </div>
      <Table
        rowKey="id"
        size="middle"
        columns={columns}
        dataSource={filtered}
        pagination={
          filtered.length > 10
            ? { pageSize: 10, showSizeChanger: false, showTotal: (t) => `共 ${t} 个作业任务` }
            : false
        }
        rowClassName={(a) => (a.id === activeId ? 'bg-indigo-50/50' : '')}
        scroll={{ x: 900 }}
      />
    </div>
  );
}
