import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Alert, Card, Empty, Input, Progress, Select, Table, Tag } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import {
  AnalyticsCOTypeStat,
  AnalyticsPipelineStats,
  AnalyticsResponse,
  AnalyticsTierStat,
  AssignmentDetail,
  downloadAssignmentExcel,
  fetchAnalytics,
} from '../api/client';
import { EmptyState } from '../components/EmptyState';
import { GlassButton, GlassCard } from '../components/liquid-glass';
import { getTierLabel } from '../types';
import { classifyScoreLevel, getScoreRateTone, SCORE_LEVEL_STYLE } from '../utils/scoreColors';
import {
  buildGradeClassTree,
  buildRosterMap,
  formatStudentClassLabel,
} from '../utils/roster';
import {
  CO_TYPE_TEACHING_ADVICE,
  PIPELINE_STAGE_META,
  PIPELINE_STAGE_ORDER,
  getAnalysisStrategyMeta,
  getCOErrorTagLabel,
  getCOTypeMeta,
  type COQuestionType,
} from '../utils/coProfiles';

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
  const [scopedTierStats, setScopedTierStats] = useState<AnalyticsTierStat[] | null>(null);
  const [scopedCOTypeStats, setScopedCOTypeStats] = useState<AnalyticsCOTypeStat[] | null>(null);
  const [scopedPipelineStats, setScopedPipelineStats] = useState<AnalyticsPipelineStats | null>(null);
  const [distViewMode, setDistViewMode] = useState<'co_type' | 'tier'>('co_type');
  const [activeDistFilter, setActiveDistFilter] = useState<{
    kind: 'co_type' | 'tier';
    value: string;
    label: string;
  } | null>(null);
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
    setScopedTierStats(null);
    setScopedCOTypeStats(null);
    setScopedPipelineStats(null);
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
    setActiveDistFilter(null);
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
        render: (_v, qs) => {
          const meta = getAnalysisStrategyMeta(
            qs.capability_tier,
            qs.verifier_plugin,
            qs.co_question_type,
          );
          return (
            <div>
              <div className="font-medium text-slate-900">{qs.title}</div>
              <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-xs text-slate-600">
                <span>{getTierLabel(qs.capability_tier)}</span>
                <Tag color={meta.color} className="!mr-0 !text-[11px] !leading-4" title={meta.strategyLabel}>
                  {meta.badge}
                </Tag>
              </div>
            </div>
          );
        },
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
      setScopedTierStats(null);
      setScopedCOTypeStats(null);
      setScopedPipelineStats(null);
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
        setScopedTierStats(res.co_tier_stats ?? null);
        setScopedCOTypeStats(res.co_type_stats ?? null);
        setScopedPipelineStats(res.pipeline_stats ?? null);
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

  // 按计组能力分级汇总（优先使用后端 co_tier_stats，无返回时按总满分加权前端兜底聚合）
  const displayedTierStats: AnalyticsTierStat[] = (() => {
    const raw = scopedTierStats ?? analytics.co_tier_stats;
    if (raw && raw.length > 0) return raw;
    const buckets = new Map<
      string,
      { questionCount: number; gradedCount: number; scoreSum: number; maxSum: number; weakCount: number }
    >();
    for (const qs of displayedQuestionStats) {
      const b = buckets.get(qs.capability_tier) ?? {
        questionCount: 0,
        gradedCount: 0,
        scoreSum: 0,
        maxSum: 0,
        weakCount: 0,
      };
      b.questionCount += 1;
      if ((qs.graded_count ?? 0) > 0) {
        b.gradedCount += 1;
        b.scoreSum += qs.avg_score * (qs.graded_count || 1);
        b.maxSum += qs.max_score * (qs.graded_count || 1);
        if (qs.score_rate_pct < 70) b.weakCount += 1;
      }
      buckets.set(qs.capability_tier, b);
    }
    return [...buckets.entries()].map(([tier, b]) => ({
      capability_tier: tier,
      question_count: b.questionCount,
      graded_question_count: b.gradedCount,
      avg_score_rate_pct: b.maxSum > 0 ? Math.round((b.scoreSum / b.maxSum) * 1000) / 10 : 0,
      weak_count: b.weakCount,
    }));
  })();

  // 按 14 类计组细分题型汇总（优先使用后端 co_type_stats，无返回时按总满分加权前端兜底聚合）
  const displayedCOTypeStats: AnalyticsCOTypeStat[] = (() => {
    const raw = scopedCOTypeStats ?? analytics.co_type_stats;
    if (raw && raw.length > 0) return raw;
    const buckets = new Map<
      string,
      { questionCount: number; gradedCount: number; scoreSum: number; maxSum: number; weakCount: number }
    >();
    for (const qs of displayedQuestionStats) {
      if (!qs.co_question_type) continue;
      const b = buckets.get(qs.co_question_type) ?? {
        questionCount: 0,
        gradedCount: 0,
        scoreSum: 0,
        maxSum: 0,
        weakCount: 0,
      };
      b.questionCount += 1;
      if ((qs.graded_count ?? 0) > 0) {
        b.gradedCount += 1;
        b.scoreSum += qs.avg_score * (qs.graded_count || 1);
        b.maxSum += qs.max_score * (qs.graded_count || 1);
        if (qs.score_rate_pct < 70) b.weakCount += 1;
      }
      buckets.set(qs.co_question_type, b);
    }
    return [...buckets.entries()].map(([coType, b]) => ({
      co_question_type: coType,
      question_count: b.questionCount,
      graded_question_count: b.gradedCount,
      avg_score_rate_pct: b.maxSum > 0 ? Math.round((b.scoreSum / b.maxSum) * 1000) / 10 : 0,
      weak_question_count: b.weakCount,
      top_error_tags: [],
    }));
  })();

  const displayedPipelineStats = scopedPipelineStats ?? analytics.pipeline_stats ?? null;

  // 针对薄弱 CO 题型生成数据驱动的教学讲评建议
  const weakCOTypeRecommendations = displayedCOTypeStats
    .filter((cs) => cs.graded_question_count > 0 && (cs.avg_score_rate_pct < 70 || cs.weak_question_count > 0))
    .sort((a, b) => a.avg_score_rate_pct - b.avg_score_rate_pct)
    .map((cs) => {
      const coMeta = getCOTypeMeta(cs.co_question_type);
      const tagStats =
        Array.isArray(cs.error_tag_stats) && cs.error_tag_stats.length > 0
          ? cs.error_tag_stats.slice(0, 3)
          : (cs.top_error_tags ?? []).slice(0, 3).map((tag) => ({ tag, count: 0, rate_pct: 0 }));
      const baseAdvice =
        CO_TYPE_TEACHING_ADVICE[coMeta.value as COQuestionType] || CO_TYPE_TEACHING_ADVICE.general;
      const topLabels = tagStats.map((t) => getCOErrorTagLabel(t.tag)).filter(Boolean);
      const adviceText =
        topLabels.length > 0
          ? `高频错因集中在「${topLabels.join('」「')}」。${baseAdvice}`
          : baseAdvice;
      return {
        coType: cs.co_question_type,
        coMeta,
        avgRate: cs.avg_score_rate_pct,
        weakCount: cs.weak_question_count,
        questionCount: cs.question_count,
        tagStats,
        adviceText,
      };
    });

  // 若暂无 14 类细分题型数据则自动回退到按能力分级视图
  const effectiveDistMode: 'co_type' | 'tier' =
    distViewMode === 'co_type' && displayedCOTypeStats.length > 0 ? 'co_type' : 'tier';

  // 点击分布卡片后联动筛选下方逐题统计表
  const filteredQuestionStats = activeDistFilter
    ? displayedQuestionStats.filter((qs) =>
        activeDistFilter.kind === 'co_type'
          ? (qs.co_question_type || 'general') === activeDistFilter.value
          : qs.capability_tier === activeDistFilter.value,
      )
    : displayedQuestionStats;

  // 汇总存在高频失分采分点的题目列表
  const questionsWithMissedPoints = displayedQuestionStats.filter(
    (qs) => Array.isArray(qs.top_missed_points) && qs.top_missed_points.length > 0,
  );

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

      {/* 按计组题型与分析策略分布（使用 data-co-rate-level，绝不复用逐题 data-score-rate-level 选择器） */}
      {(displayedTierStats.length > 0 || displayedCOTypeStats.length > 0) && (
        <Card
          title="按计组题型与分析策略分布"
          extra={
            displayedCOTypeStats.length > 0 && displayedTierStats.length > 0 ? (
              <div className="inline-flex items-center rounded-lg border border-slate-200 bg-slate-100/80 p-0.5 text-xs">
                <button
                  type="button"
                  onClick={() => {
                    setDistViewMode('co_type');
                    setActiveDistFilter(null);
                  }}
                  className={`rounded-md px-2.5 py-1 font-medium transition ${
                    effectiveDistMode === 'co_type'
                      ? 'bg-white text-indigo-700 shadow-sm'
                      : 'text-slate-600 hover:text-slate-900'
                  }`}
                >
                  按 14 类计组题型
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setDistViewMode('tier');
                    setActiveDistFilter(null);
                  }}
                  className={`rounded-md px-2.5 py-1 font-medium transition ${
                    effectiveDistMode === 'tier'
                      ? 'bg-white text-indigo-700 shadow-sm'
                      : 'text-slate-600 hover:text-slate-900'
                  }`}
                >
                  按能力分级
                </button>
              </div>
            ) : null
          }
        >
          {effectiveDistMode === 'co_type' ? (
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4">
              {displayedCOTypeStats.map((cs) => {
                const coMeta = getCOTypeMeta(cs.co_question_type);
                const hasGraded = cs.graded_question_count > 0;
                const tone = hasGraded ? getScoreRateTone(cs.avg_score_rate_pct) : null;
                const isSelected =
                  activeDistFilter?.kind === 'co_type' &&
                  activeDistFilter.value === cs.co_question_type;
                return (
                  <button
                    key={cs.co_question_type}
                    type="button"
                    onClick={() =>
                      setActiveDistFilter((prev) =>
                        prev?.kind === 'co_type' && prev.value === cs.co_question_type
                          ? null
                          : {
                              kind: 'co_type',
                              value: cs.co_question_type,
                              label: coMeta.label,
                            },
                      )
                    }
                    className={`w-full rounded-xl border p-3.5 text-left transition ${
                      isSelected
                        ? 'border-indigo-400 bg-indigo-50/70 ring-2 ring-indigo-200'
                        : 'border-slate-200 bg-slate-50/70 hover:border-indigo-300 hover:bg-white'
                    }`}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-sm font-semibold text-slate-900">{coMeta.label}</span>
                      <Tag color={coMeta.color} className="!mr-0 !text-[11px]">
                        {cs.co_question_type}
                      </Tag>
                    </div>
                    <div className="mt-1 text-xs text-slate-600">{coMeta.analysisModeDesc}</div>
                    <div className="mt-2.5 flex items-center justify-between gap-2 text-xs">
                      <span className="text-slate-600">
                        共 <strong className="text-slate-900">{cs.question_count}</strong> 题
                        {cs.weak_question_count > 0 && (
                          <span className="ml-1.5 font-medium text-rose-700">
                            · 薄弱 {cs.weak_question_count} 题
                          </span>
                        )}
                      </span>
                      {hasGraded && tone ? (
                        <span
                          data-co-rate-level={tone.level}
                          className={`inline-block rounded-md border px-2 py-0.5 text-xs font-semibold ${tone.badgeClass}`}
                        >
                          均率 {cs.avg_score_rate_pct}%
                        </span>
                      ) : (
                        <span
                          data-co-rate-level="neutral"
                          className="inline-block rounded-md border border-slate-200 bg-slate-100 px-2 py-0.5 text-xs font-semibold text-slate-500"
                        >
                          均率 --
                        </span>
                      )}
                    </div>
                    {Array.isArray(cs.error_tag_stats) && cs.error_tag_stats.length > 0 ? (
                      <div className="mt-2 space-y-1.5 border-t border-slate-200/70 pt-2">
                        {cs.error_tag_stats.slice(0, 3).map((st) => (
                          <div key={st.tag} className="space-y-0.5">
                            <div className="flex items-center justify-between gap-2 text-[11px]">
                              <span className="truncate font-medium text-rose-800" title={getCOErrorTagLabel(st.tag)}>
                                {getCOErrorTagLabel(st.tag)}
                              </span>
                              <span className="shrink-0 font-mono text-[10px] text-slate-600">
                                {st.count}次 · {st.rate_pct}%
                              </span>
                            </div>
                            <div className="h-1.5 w-full overflow-hidden rounded-full bg-rose-100">
                              <div
                                className="h-full rounded-full bg-rose-500 transition-all"
                                style={{ width: `${Math.min(100, Math.max(4, st.rate_pct))}%` }}
                              />
                            </div>
                          </div>
                        ))}
                      </div>
                    ) : (
                      Array.isArray(cs.top_error_tags) &&
                      cs.top_error_tags.length > 0 && (
                        <div className="mt-2 flex flex-wrap gap-1 border-t border-slate-200/70 pt-2">
                          {cs.top_error_tags.map((tag) => (
                            <Tag key={tag} color="volcano" className="!mr-0 !text-[10px]">
                              {getCOErrorTagLabel(tag)}
                            </Tag>
                          ))}
                        </div>
                      )
                    )}
                  </button>
                );
              })}
            </div>
          ) : (
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4">
              {displayedTierStats.map((ts) => {
                const meta = getAnalysisStrategyMeta(ts.capability_tier);
                const gradedCount =
                  ts.graded_question_count !== undefined
                    ? ts.graded_question_count
                    : displayedQuestionStats.filter(
                        (q) => q.capability_tier === ts.capability_tier && (q.graded_count ?? 0) > 0,
                      ).length;
                const hasGraded = gradedCount > 0;
                const tone = hasGraded ? getScoreRateTone(ts.avg_score_rate_pct) : null;
                const isSelected =
                  activeDistFilter?.kind === 'tier' &&
                  activeDistFilter.value === ts.capability_tier;
                return (
                  <button
                    key={ts.capability_tier}
                    type="button"
                    onClick={() =>
                      setActiveDistFilter((prev) =>
                        prev?.kind === 'tier' && prev.value === ts.capability_tier
                          ? null
                          : {
                              kind: 'tier',
                              value: ts.capability_tier,
                              label: getTierLabel(ts.capability_tier),
                            },
                      )
                    }
                    className={`w-full rounded-xl border p-3.5 text-left transition ${
                      isSelected
                        ? 'border-indigo-400 bg-indigo-50/70 ring-2 ring-indigo-200'
                        : 'border-slate-200 bg-slate-50/70 hover:border-indigo-300 hover:bg-white'
                    }`}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-sm font-semibold text-slate-900">
                        {getTierLabel(ts.capability_tier)}
                      </span>
                      <Tag color={meta.color} className="!mr-0 !text-[11px]">
                        {meta.badge}
                      </Tag>
                    </div>
                    <div className="mt-1 text-xs text-slate-600">{meta.strategyLabel}</div>
                    <div className="mt-2.5 flex items-center justify-between gap-2 text-xs">
                      <span className="text-slate-600">
                        共 <strong className="text-slate-900">{ts.question_count}</strong> 题
                        {ts.weak_count > 0 && (
                          <span className="ml-1.5 font-medium text-rose-700">
                            · 薄弱 {ts.weak_count} 题
                          </span>
                        )}
                      </span>
                      {hasGraded && tone ? (
                        <span
                          data-co-rate-level={tone.level}
                          className={`inline-block rounded-md border px-2 py-0.5 text-xs font-semibold ${tone.badgeClass}`}
                        >
                          均率 {ts.avg_score_rate_pct}%
                        </span>
                      ) : (
                        <span
                          data-co-rate-level="neutral"
                          className="inline-block rounded-md border border-slate-200 bg-slate-100 px-2 py-0.5 text-xs font-semibold text-slate-500"
                        >
                          均率 --
                        </span>
                      )}
                    </div>
                  </button>
                );
              })}
            </div>
          )}
        </Card>
      )}

      {/* 批改流水线健康度卡片（校验器命中率、3 阶段分布、降级率与 Top 降级原因） */}
      {displayedPipelineStats && displayedPipelineStats.total_graded_count > 0 && (
        <Card
          title="批改流水线健康度"
          extra={
            <span className="text-xs text-slate-500">
              统计样本 {displayedPipelineStats.total_graded_count} 条批改记录
            </span>
          }
        >
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
            <div className="grid grid-cols-2 gap-3 lg:col-span-4">
              <div className="rounded-xl border border-emerald-200/80 bg-emerald-50/50 p-3.5">
                <div className="text-xs font-medium text-emerald-800">校验器命中率</div>
                <div className="mt-1.5 text-2xl font-bold text-emerald-900">
                  {displayedPipelineStats.verifier_hit_rate_pct}%
                </div>
                <div className="mt-1 text-[11px] text-slate-600">
                  命中 {displayedPipelineStats.verifier_hit_count} / 总计{' '}
                  {displayedPipelineStats.total_graded_count}
                </div>
              </div>
              <div className="rounded-xl border border-amber-200/80 bg-amber-50/50 p-3.5">
                <div className="text-xs font-medium text-amber-800">语义降级率</div>
                <div className="mt-1.5 text-2xl font-bold text-amber-900">
                  {displayedPipelineStats.fallback_rate_pct}%
                </div>
                <div className="mt-1 text-[11px] text-slate-600">
                  降级 {displayedPipelineStats.fallback_count} 条
                </div>
              </div>
            </div>

            <div className="space-y-2 rounded-xl border border-slate-200/80 bg-slate-50/60 p-3.5 lg:col-span-5">
              <div className="text-xs font-semibold text-slate-700">各阶段执行分布</div>
              <div className="space-y-2">
                {PIPELINE_STAGE_ORDER.map((stageKey) => {
                  const stageMeta = PIPELINE_STAGE_META[stageKey];
                  const cnt = displayedPipelineStats.stage_counts?.[stageKey] ?? 0;
                  const pct =
                    displayedPipelineStats.total_graded_count > 0
                      ? Math.round((cnt / displayedPipelineStats.total_graded_count) * 1000) / 10
                      : 0;
                  return (
                    <div key={stageKey} className="space-y-0.5">
                      <div className="flex items-center justify-between gap-2 text-xs">
                        <div className="flex items-center gap-1.5">
                          <Tag color={stageMeta.color} className="!mr-0 !text-[11px]">
                            {stageMeta.label}
                          </Tag>
                        </div>
                        <span className="font-mono text-[11px] text-slate-600">
                          {cnt} 条（{pct}%）
                        </span>
                      </div>
                      <div className="h-1.5 w-full overflow-hidden rounded-full bg-slate-200">
                        <div
                          className="h-full rounded-full bg-indigo-500 transition-all"
                          style={{ width: `${Math.min(100, cnt > 0 ? Math.max(3, pct) : 0)}%` }}
                        />
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>

            <div className="rounded-xl border border-slate-200/80 bg-slate-50/60 p-3.5 lg:col-span-3">
              <div className="text-xs font-semibold text-slate-700">主要降级原因</div>
              {Array.isArray(displayedPipelineStats.top_fallback_reasons) &&
              displayedPipelineStats.top_fallback_reasons.length > 0 ? (
                <ul className="mt-2 space-y-1.5">
                  {displayedPipelineStats.top_fallback_reasons.map((item, idx) => (
                    <li
                      key={`${item.reason}-${idx}`}
                      className="flex items-start justify-between gap-2 rounded-lg border border-amber-200/70 bg-white px-2.5 py-1.5 text-xs"
                    >
                      <span className="text-slate-700">{item.reason}</span>
                      <Tag color="warning" className="!mr-0 shrink-0 !text-[11px]">
                        {item.count} 次
                      </Tag>
                    </li>
                  ))}
                </ul>
              ) : (
                <div className="mt-3 text-xs text-slate-500">当前无验算器降级记录，运行稳定。</div>
              )}
            </div>
          </div>
        </Card>
      )}

      {/* 薄弱计组题型数据驱动教学讲评建议 */}
      {weakCOTypeRecommendations.length > 0 && (
        <Card title="薄弱题型教学讲评建议（数据驱动）">
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            {weakCOTypeRecommendations.map((rec) => (
              <div
                key={rec.coType}
                className="rounded-xl border border-amber-200/80 bg-amber-50/35 p-3.5 space-y-2"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <Tag color={rec.coMeta.color} className="!mr-0">
                      {rec.coMeta.label}
                    </Tag>
                    <span className="text-xs text-slate-600">
                      薄弱 {rec.weakCount} / {rec.questionCount} 题
                    </span>
                  </div>
                  <span className="font-mono text-xs font-semibold text-rose-700">
                    加权得分率 {rec.avgRate}%
                  </span>
                </div>
                <p className="text-xs leading-relaxed text-slate-700">{rec.adviceText}</p>
              </div>
            ))}
          </div>
        </Card>
      )}

      {/* 逐题得分统计 */}
      <Card
        styles={{ body: { padding: 0 } }}
        title={
          <div className="flex flex-wrap items-center gap-2">
            <span>逐题得分统计</span>
            <Tag color={statsScope === 'confirmed' ? 'green' : 'blue'} className="!mr-0">
              {statsScope === 'confirmed' ? '仅已终审口径' : '全部已评口径'}
            </Tag>
            {activeDistFilter && (
              <Tag
                color="indigo"
                closable
                onClose={() => setActiveDistFilter(null)}
                className="!mr-0"
              >
                筛选：{activeDistFilter.label}
              </Tag>
            )}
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
        {filteredQuestionStats.length === 0 ? (
          <div className="px-6 py-10">
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description={activeDistFilter ? `筛选「${activeDistFilter.label}」下暂无题目` : '暂无题目统计数据'}
            />
          </div>
        ) : (
          <Table
            rowKey="question_id"
            size="middle"
            loading={scopeLoading}
            pagination={false}
            columns={questionColumns}
            dataSource={filteredQuestionStats}
            scroll={{ x: 820 }}
          />
        )}
      </Card>

      {/* 高频失分知识点（薄弱采分点） */}
      {questionsWithMissedPoints.length > 0 && (
        <Card title="高频失分知识点（薄弱采分点）">
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            {questionsWithMissedPoints.map((qs) => (
              <div
                key={qs.question_id}
                className="rounded-xl border border-rose-200/80 bg-rose-50/30 p-3.5"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-sm font-semibold text-slate-900">
                    {qs.question_no} · {qs.title}
                  </span>
                  <div className="flex items-center gap-1.5">
                    {qs.needs_attention_count ? (
                      <Tag color="warning" className="!mr-0 !text-[11px]">
                        需关注 {qs.needs_attention_count} 人
                      </Tag>
                    ) : null}
                    {qs.teacher_adjusted_count ? (
                      <Tag color="geekblue" className="!mr-0 !text-[11px]">
                        人工改分 {qs.teacher_adjusted_count} 人
                      </Tag>
                    ) : null}
                  </div>
                </div>
                <ul className="mt-2 space-y-1.5">
                  {(qs.top_missed_points ?? []).map((mp, idx) => (
                    <li
                      key={`${qs.question_id}-${mp.label}-${idx}`}
                      className="flex items-center justify-between gap-2 rounded-lg border border-rose-100 bg-white px-2.5 py-1.5 text-xs"
                    >
                      <span className="truncate font-medium text-slate-800" title={mp.label}>
                        {mp.label}
                      </span>
                      <span className="shrink-0 font-semibold text-rose-700">
                        失分 {mp.miss_count}/{mp.total_count}（{mp.miss_rate_pct}%）
                      </span>
                    </li>
                  ))}
                </ul>
              </div>
            ))}
          </div>
        </Card>
      )}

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
