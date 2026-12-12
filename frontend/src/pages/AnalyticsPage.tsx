import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Alert, Card, Empty, Input, Progress, Select, Table, Tag } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { AnalyticsResponse, AssignmentDetail, downloadAssignmentExcel, fetchAnalytics } from '../api/client';
import { EmptyState } from '../components/EmptyState';
import { GlassButton, GlassCard } from '../components/liquid-glass';
import { getTierLabel } from '../types';
import { classifyScoreLevel, getScoreRateTone, SCORE_LEVEL_STYLE } from '../utils/scoreColors';
import {
  buildGradeClassTree,
  buildRosterMap,
  formatStudentClassLabel,
} from '../utils/roster';

interface AnalyticsPageProps {
  detail: AssignmentDetail | null;
  analytics: AnalyticsResponse | null;
  onGoOverview: () => void;
  onGoReview: () => void;
}

export function AnalyticsPage({
  detail,
  analytics,
  onGoOverview,
  onGoReview,
}: AnalyticsPageProps): React.ReactElement {
  const [exporting, setExporting] = useState<'draft' | 'official' | null>(null);
  const [exportError, setExportError] = useState<string | null>(null);
  const [studentSearch, setStudentSearch] = useState('');
  const [studentStatusFilter, setStudentStatusFilter] = useState<string>('all');
  const [selectedGrade, setSelectedGrade] = useState<string>('all');
  const [selectedClass, setSelectedClass] = useState<string>('all');
  const [statsScope, setStatsScope] = useState<'all' | 'confirmed'>(analytics?.stats_scope ?? 'all');
  const [scopedStats, setScopedStats] = useState<AnalyticsResponse['question_stats'] | null>(null);
  const [scopeLoading, setScopeLoading] = useState(false);
  const mountedRef = useRef(true);
  const scopeReqSeqRef = useRef(0);
  const scopeAbortRef = useRef<AbortController | null>(null);
  const exportSeqRef = useRef(0);
  const activeDetailIdRef = useRef<number | undefined>(detail?.id);
  activeDetailIdRef.current = detail?.id;

  useEffect(() => {
    // 切换作业或刷新学情数据时取消在途的口径切换请求，避免过期响应覆盖当前数据
    scopeReqSeqRef.current += 1;
    scopeAbortRef.current?.abort();
    scopeAbortRef.current = null;
    setScopeLoading(false);
    setStatsScope(analytics?.stats_scope ?? 'all');
    setScopedStats(null);
  }, [analytics]);

  useEffect(() => {
    // 切换作业时重置导出状态、搜索与筛选条件，避免上一份作业的错误或筛选残留
    exportSeqRef.current += 1;
    setExporting(null);
    setExportError(null);
    setStudentSearch('');
    setStudentStatusFilter('all');
    setSelectedGrade('all');
    setSelectedClass('all');
  }, [detail?.id]);

  const rosterMap = useMemo(
    () => buildRosterMap(detail?.roster_json ?? []),
    [detail?.roster_json],
  );
  const gradeClassTree = useMemo(
    () => buildGradeClassTree(detail?.roster_json ?? []),
    [detail?.roster_json],
  );
  const availableClasses = useMemo(() => {
    if (selectedGrade === 'all') return gradeClassTree.allClasses;
    return gradeClassTree.classesByGrade[selectedGrade] ?? [];
  }, [gradeClassTree, selectedGrade]);

  useEffect(() => {
    if (selectedGrade !== 'all' && !gradeClassTree.grades.includes(selectedGrade)) {
      setSelectedGrade('all');
      setSelectedClass('all');
    } else if (selectedClass !== 'all' && !availableClasses.includes(selectedClass)) {
      setSelectedClass('all');
    }
  }, [gradeClassTree.grades, availableClasses, selectedGrade, selectedClass]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      scopeReqSeqRef.current += 1;
      exportSeqRef.current += 1;
      scopeAbortRef.current?.abort();
      scopeAbortRef.current = null;
    };
  }, []);

  const questionMaxSum = useMemo(
    () =>
      detail
        ? Math.round(detail.questions.reduce((acc, q) => acc + (q.max_score || 0), 0) * 10) / 10
        : 0,
    [detail],
  );
  const effectiveTotalScore =
    questionMaxSum > 0 ? questionMaxSum : (analytics?.summary.total_score ?? 0);

  const questionColumns = useMemo<ColumnsType<AnalyticsResponse['question_stats'][number]>>(
    () => [
      { title: '题号', dataIndex: 'question_no', key: 'question_no', render: (v: string) => <span className="font-semibold text-slate-900">{v}</span> },
      {
        title: '题目与题型',
        key: 'title',
        render: (_v, qs) => (
          <div>
            <div className="font-medium text-slate-900">{qs.title}</div>
            <div className="text-xs text-slate-600">{getTierLabel(qs.capability_tier)}</div>
          </div>
        ),
      },
      {
        title: '平均分 / 满分',
        key: 'avg',
        render: (_v, qs) =>
          qs.graded_count === 0 ? (
            <span className="text-slate-500">-- / {qs.max_score}</span>
          ) : (
            `${qs.avg_score} / ${qs.max_score}`
          ),
      },
      {
        title: '得分率',
        key: 'rate',
        render: (_v, qs) => {
          if (qs.graded_count === 0) {
            return <span className="text-xs text-slate-500">--</span>;
          }
          const tone = getScoreRateTone(qs.score_rate_pct);
          return (
            <span
              data-score-rate-level={tone.level}
              className={`inline-block rounded-md border px-2 py-0.5 text-xs font-semibold ${tone.badgeClass}`}
            >
              {qs.score_rate_pct}%
            </span>
          );
        },
      },
      { title: '讲评建议', dataIndex: 'advice', key: 'advice', render: (v: string) => <span className="text-slate-700">{v}</span> },
    ],
    [],
  );

  const studentColumns = useMemo<ColumnsType<AnalyticsResponse['student_rows'][number]>>(
    () => [
      { title: '学号', dataIndex: 'student_no', key: 'student_no', render: (v: string) => <span className="font-mono">{v}</span> },
      { title: '姓名', dataIndex: 'student_name', key: 'student_name', render: (v: string) => <span className="font-medium text-slate-900">{v}</span> },
      ...(gradeClassTree.hasClassification
        ? [
            {
              title: '年级 / 班级',
              key: 'grade_class',
              render: (_v: unknown, row: AnalyticsResponse['student_rows'][number]) => {
                const lbl = formatStudentClassLabel(rosterMap.get(row.student_no.trim().toLowerCase()));
                return lbl ? (
                  <Tag color="geekblue" className="!mr-0">
                    {lbl}
                  </Tag>
                ) : (
                  <span className="text-xs text-slate-400">未分类</span>
                );
              },
            },
          ]
        : []),
      {
        title: '初评总分',
        dataIndex: 'ai_draft_total',
        key: 'ai_draft_total',
        render: (v: number, row) => {
          if (row.review_status === 'pending_ocr' || row.review_status === 'ocr_failed') {
            return <span className="text-slate-500">--</span>;
          }
          const style = SCORE_LEVEL_STYLE[classifyScoreLevel(v, effectiveTotalScore)];
          return <span className={`font-semibold ${style.textClass}`}>{v}</span>;
        },
      },
      {
        title: '终审总分',
        key: 'final_total',
        render: (_v, row) => {
          if (row.final_total === null) return <span className="text-slate-600">--</span>;
          const style = SCORE_LEVEL_STYLE[classifyScoreLevel(row.final_total, effectiveTotalScore)];
          return <span className={`font-semibold ${style.textClass}`}>{row.final_total}</span>;
        },
      },
      {
        title: '复核状态',
        key: 'status',
        render: (_v, row) => {
          if (row.review_status === 'teacher_confirmed') return <Tag color="success">已终审</Tag>;
          if (row.review_status === 'pending_ocr') return <Tag>待初评</Tag>;
          if (row.review_status === 'ocr_failed') return <Tag color="error">OCR 失败</Tag>;
          return <Tag color="warning">待复核</Tag>;
        },
      },
    ],
    [effectiveTotalScore, gradeClassTree.hasClassification, rosterMap],
  );

  // 按年级 / 班级聚合对比统计（与 statsScope 统计口径保持一致）
  const classComparisonRows = useMemo(() => {
    if (!gradeClassTree.hasClassification) return [];
    const rows = analytics?.student_rows ?? [];
    const buckets = new Map<
      string,
      { key: string; grade: string; className: string; submitted: number; confirmed: number; scoreSum: number; scoreCnt: number }
    >();
    for (const r of rows) {
      const entry = rosterMap.get(r.student_no.trim().toLowerCase());
      const g = (entry?.grade ?? '').trim() || '未分年级';
      const c = (entry?.class_name ?? '').trim() || '未分班';
      const key = `${g}__${c}`;
      let b = buckets.get(key);
      if (!b) {
        b = { key, grade: g, className: c, submitted: 0, confirmed: 0, scoreSum: 0, scoreCnt: 0 };
        buckets.set(key, b);
      }
      b.submitted += 1;
      if (r.review_status === 'teacher_confirmed') {
        b.confirmed += 1;
        if (r.final_total !== null) {
          b.scoreSum += r.final_total;
          b.scoreCnt += 1;
        }
      } else if (statsScope !== 'confirmed' && r.review_status === 'ai_draft') {
        b.scoreSum += r.ai_draft_total;
        b.scoreCnt += 1;
      }
    }
    return [...buckets.values()].sort(
      (a, b) =>
        a.grade.localeCompare(b.grade, 'zh-CN', { numeric: true }) ||
        a.className.localeCompare(b.className, 'zh-CN', { numeric: true }),
    );
  }, [analytics?.student_rows, gradeClassTree.hasClassification, rosterMap, statsScope]);

  const classComparisonColumns = useMemo<
    ColumnsType<{ key: string; grade: string; className: string; submitted: number; confirmed: number; scoreSum: number; scoreCnt: number }>
  >(
    () => [
      { title: '年级', dataIndex: 'grade', key: 'grade' },
      { title: '班级', dataIndex: 'className', key: 'className', render: (v: string) => <span className="font-medium text-slate-900">{v}</span> },
      { title: '已提交', dataIndex: 'submitted', key: 'submitted', render: (v: number) => `${v} 份` },
      { title: '已终审', dataIndex: 'confirmed', key: 'confirmed', render: (v: number) => `${v} 份` },
      {
        title: statsScope === 'confirmed' ? '班级均分（仅已终审）' : '班级均分',
        key: 'avg',
        render: (_v, row) =>
          row.scoreCnt > 0 ? (
            <span className="font-semibold text-indigo-700">
              {(row.scoreSum / row.scoreCnt).toFixed(1)} / {effectiveTotalScore}
            </span>
          ) : (
            <span className="text-slate-400">--</span>
          ),
      },
    ],
    [effectiveTotalScore, statsScope],
  );

  const filteredStudentRows = useMemo(() => {
    const rows = analytics?.student_rows ?? [];
    const kw = studentSearch.trim().toLowerCase();
    return rows.filter((row) => {
      if (studentStatusFilter !== 'all' && row.review_status !== studentStatusFilter) {
        return false;
      }
      const entry = rosterMap.get(row.student_no.trim().toLowerCase());
      if (selectedGrade !== 'all' || selectedClass !== 'all') {
        if (selectedGrade !== 'all' && (entry?.grade ?? '').trim() !== selectedGrade) return false;
        if (selectedClass !== 'all' && (entry?.class_name ?? '').trim() !== selectedClass) return false;
      }
      if (kw) {
        const gradeStr = (entry?.grade ?? '').toLowerCase();
        const classStr = (entry?.class_name ?? '').toLowerCase();
        if (
          !row.student_no.toLowerCase().includes(kw) &&
          !row.student_name.toLowerCase().includes(kw) &&
          !gradeStr.includes(kw) &&
          !classStr.includes(kw)
        ) {
          return false;
        }
      }
      return true;
    });
  }, [analytics?.student_rows, studentSearch, studentStatusFilter, rosterMap, selectedGrade, selectedClass]);

  if (!detail || !analytics) {
    return (
      <EmptyState
        title="尚未选择作业任务"
        description="请先在任务总览中新建或选择一个作业任务，再查看学情统计与导出成绩。"
        actionLabel="前往任务总览"
        onAction={onGoOverview}
      />
    );
  }

  const { summary, confirmed_avg_score, question_stats, student_rows } = analytics;
  const totalScoreMismatch = questionMaxSum > 0 && Math.abs(questionMaxSum - summary.total_score) > 0.05;

  const handleExport = async (official: boolean) => {
    const reqSeq = ++exportSeqRef.current;
    const reqAssignmentId = summary.id;
    setExportError(null);
    setExporting(official ? 'official' : 'draft');
    try {
      await downloadAssignmentExcel(reqAssignmentId, official);
    } catch (err) {
      if (
        mountedRef.current &&
        reqSeq === exportSeqRef.current &&
        activeDetailIdRef.current === reqAssignmentId
      ) {
        setExportError((err as Error)?.message || '导出成绩表失败，请重试');
      }
    } finally {
      if (
        mountedRef.current &&
        reqSeq === exportSeqRef.current &&
        activeDetailIdRef.current === reqAssignmentId
      ) {
        setExporting(null);
      }
    }
  };
  const progressPct =
    summary.submitted_count > 0
      ? Math.round((summary.confirmed_count / summary.submitted_count) * 100)
      : 0;

  const handleScopeChange = async (nextScope: 'all' | 'confirmed') => {
    const prevScope = statsScope;
    const reqSeq = ++scopeReqSeqRef.current;
    scopeAbortRef.current?.abort();
    scopeAbortRef.current = null;

    setStatsScope(nextScope);
    if (nextScope === (analytics.stats_scope ?? 'all')) {
      setScopedStats(null);
      setScopeLoading(false);
      return;
    }

    const controller = new AbortController();
    scopeAbortRef.current = controller;
    setScopeLoading(true);
    try {
      const res = await fetchAnalytics(summary.id, controller.signal, nextScope);
      if (mountedRef.current && reqSeq === scopeReqSeqRef.current) {
        setScopedStats(res.question_stats);
      }
    } catch (err) {
      if (controller.signal.aborted || !mountedRef.current || reqSeq !== scopeReqSeqRef.current) {
        return;
      }
      // 请求失败时回滚口径显示，避免标签/选择器与实际表格数据口径不一致
      setStatsScope(prevScope);
      setExportError((err as Error)?.message || '切换统计口径失败，请重试');
    } finally {
      if (mountedRef.current && reqSeq === scopeReqSeqRef.current) {
        if (scopeAbortRef.current === controller) {
          scopeAbortRef.current = null;
        }
        setScopeLoading(false);
      }
    }
  };
  const displayedQuestionStats = scopedStats ?? question_stats;

  return (
    <div className="space-y-6">
      {exportError && (
        <Alert
          type="error"
          showIcon
          closable
          onClose={() => setExportError(null)}
          message={exportError}
        />
      )}
      {totalScoreMismatch && (
        <Alert
          type="info"
          showIcon
          message={`当前各题满分合计为 ${questionMaxSum} 分（与作业设定总分 ${summary.total_score} 分不一致），得分率与颜色等级已按实际题目满分 ${questionMaxSum} 分计算。`}
        />
      )}
      {/* 导出状态与操作栏 */}
      <Alert
        type={summary.can_publish_official ? 'success' : 'warning'}
        showIcon
        message={
          summary.can_publish_official
            ? '全部答卷已复核，可导出正式成绩表'
            : `尚有 ${summary.pending_review_count} 份待复核，完成后解锁正式成绩表`
        }
        action={
          <div className="flex flex-wrap items-center gap-2.5">
            {!summary.can_publish_official && summary.pending_review_count > 0 && (
              <GlassButton size="sm" onClick={onGoReview}>
                继续复核
              </GlassButton>
            )}
            <GlassButton
              size="sm"
              disabled={exporting !== null}
              onClick={() => void handleExport(false)}
            >
              {exporting === 'draft' ? '导出中…' : '导出草案 (.xlsx)'}
            </GlassButton>
            {summary.can_publish_official ? (
              <GlassButton
                material="tinted"
                size="sm"
                className="bg-[#3291ff] text-white"
                disabled={exporting !== null}
                onClick={() => void handleExport(true)}
              >
                {exporting === 'official' ? '导出中…' : '导出正式成绩表 (.xlsx)'}
              </GlassButton>
            ) : (
              <GlassButton
                material="tinted"
                size="sm"
                className="bg-[#3291ff] text-white"
                disabled
              >
                导出正式成绩表 (.xlsx)
              </GlassButton>
            )}
          </div>
        }
      />

      {/* KPI 摘要 + 复核进度条 */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <div className="lg-kpi-stage-blue rounded-[30px] p-1.5">
          <GlassCard blur={4} tint={0.8} className="h-full p-5">
            <div className="text-sm font-medium text-slate-600">班级均分（已终审）</div>
            <div
              className={`mt-2 text-2xl font-bold ${
                summary.confirmed_count > 0
                  ? SCORE_LEVEL_STYLE[classifyScoreLevel(confirmed_avg_score, effectiveTotalScore)].textClass
                  : 'text-slate-700'
              }`}
            >
              {confirmed_avg_score}{' '}
              <span className="text-sm font-normal text-slate-600">/ {effectiveTotalScore}</span>
            </div>
          </GlassCard>
        </div>
        <div className="lg-kpi-stage-cyan rounded-[30px] p-1.5">
          <GlassCard blur={4} tint={0.8} className="h-full p-5">
            <div className="text-sm font-medium text-slate-600">已终审 / 已提交</div>
            <div className="mt-2 text-2xl font-bold text-slate-900">
              {summary.confirmed_count} / {summary.submitted_count}
            </div>
          </GlassCard>
        </div>
        <div className="lg-kpi-stage-amber rounded-[30px] p-1.5">
          <GlassCard blur={4} tint={0.8} className="h-full p-5">
            <div className="text-sm font-medium text-slate-600">待复核份数</div>
            <div
              className={`mt-2 text-2xl font-bold ${
                summary.pending_review_count > 0 ? 'text-amber-800' : 'text-emerald-800'
              }`}
            >
              {summary.pending_review_count}
            </div>
          </GlassCard>
        </div>
        <div className="lg-kpi-stage-emerald rounded-[30px] p-1.5">
          <GlassCard blur={4} tint={0.8} className="h-full p-5">
            <div className="flex items-center justify-between text-sm font-medium text-slate-600">
              <span>复核完成率</span>
              <span className="font-semibold text-slate-800">{progressPct}%</span>
            </div>
            <Progress percent={progressPct} showInfo={false} strokeColor="#059669" className="mt-3" />
          </GlassCard>
        </div>
      </div>

      {/* 逐题得分统计 */}
      <Card
        styles={{ body: { padding: 0 } }}
        title={
          <div className="flex flex-wrap items-center gap-2">
            <span>逐题得分统计</span>
            <Tag color={statsScope === 'confirmed' ? 'green' : 'blue'} className="!mr-0">
              {statsScope === 'confirmed' ? '仅已终审口径' : '全部已评口径'}
            </Tag>
          </div>
        }
        extra={
          <Select<'all' | 'confirmed'>
            size="small"
            value={statsScope}
            loading={scopeLoading}
            onChange={(v) => void handleScopeChange(v)}
            aria-label="分题统计口径"
            className="!w-32"
            options={[
              { value: 'all', label: '全部已评' },
              { value: 'confirmed', label: '仅已终审' },
            ]}
          />
        }
      >
        {displayedQuestionStats.length === 0 ? (
          <div className="px-6 py-10">
            <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无题目统计数据" />
          </div>
        ) : (
          <Table
            rowKey="question_id"
            size="middle"
            loading={scopeLoading}
            pagination={false}
            columns={questionColumns}
            dataSource={displayedQuestionStats}
            scroll={{ x: 820 }}
          />
        )}
      </Card>

      {/* 按年级 / 班级成绩对比（存在年级/班级分类时展示） */}
      {gradeClassTree.hasClassification && classComparisonRows.length > 0 && (
        <Card styles={{ body: { padding: 0 } }} title="按年级 / 班级成绩对比">
          <Table
            rowKey="key"
            size="small"
            pagination={false}
            dataSource={classComparisonRows}
            columns={classComparisonColumns}
          />
        </Card>
      )}

      {/* 学生成绩明细表 */}
      <Card
        styles={{ body: { padding: 0 } }}
        title={`学生成绩明细 (${filteredStudentRows.length}/${student_rows.length})`}
        extra={
          student_rows.length > 0 ? (
            <div className="flex flex-wrap items-center gap-2">
              {gradeClassTree.hasClassification && gradeClassTree.grades.length > 0 && (
                <Select
                  size="small"
                  aria-label="学情按年级筛选"
                  value={selectedGrade}
                  onChange={(nextGrade: string) => {
                    setSelectedGrade(nextGrade);
                    if (nextGrade === 'all') {
                      setSelectedClass('all');
                    } else {
                      const allowed = gradeClassTree.classesByGrade[nextGrade] ?? [];
                      if (selectedClass !== 'all' && !allowed.includes(selectedClass)) {
                        setSelectedClass('all');
                      }
                    }
                  }}
                  className="!w-28"
                  options={[
                    { value: 'all', label: '全部年级' },
                    ...gradeClassTree.grades.map((g) => ({ value: g, label: g })),
                  ]}
                />
              )}
              {gradeClassTree.hasClassification && availableClasses.length > 0 && (
                <Select
                  size="small"
                  aria-label="学情按班级筛选"
                  value={selectedClass}
                  onChange={(v: string) => setSelectedClass(v)}
                  className="!w-32"
                  options={[
                    { value: 'all', label: selectedGrade === 'all' ? '全部班级' : `${selectedGrade}全部班` },
                    ...availableClasses.map((c) => ({ value: c, label: c })),
                  ]}
                />
              )}
              <Input
                size="small"
                allowClear
                value={studentSearch}
                onChange={(e) => setStudentSearch(e.target.value)}
                placeholder="搜索学号 / 姓名"
                aria-label="搜索学生成绩"
                className="!w-40"
              />
              <Select
                size="small"
                value={studentStatusFilter}
                onChange={(v: string) => setStudentStatusFilter(v)}
                aria-label="筛选复核状态"
                className="!w-28"
                options={[
                  { value: 'all', label: '全部状态' },
                  { value: 'teacher_confirmed', label: '已终审' },
                  { value: 'ai_draft', label: '待复核' },
                  { value: 'pending_ocr', label: '待初评' },
                  { value: 'ocr_failed', label: 'OCR 失败' },
                ]}
              />
            </div>
          ) : null
        }
      >
        {student_rows.length === 0 ? (
          <div className="px-6 py-10">
            <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无学生成绩记录" />
          </div>
        ) : (
          <Table
            rowKey="submission_id"
            size="middle"
            pagination={{ pageSize: 20, showSizeChanger: true, hideOnSinglePage: true }}
            columns={studentColumns}
            dataSource={filteredStudentRows}
            scroll={{ x: 760 }}
          />
        )}
      </Card>
    </div>
  );
}
