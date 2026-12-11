import React from 'react';
import { Alert, Card, Empty, Progress, Table, Tag } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { AnalyticsResponse, AssignmentDetail } from '../api/client';
import { EmptyState } from '../components/EmptyState';
import { GlassButton, GlassCard } from '../components/liquid-glass';
import { getTierLabel } from '../types';
import { classifyScoreLevel, getScoreRateTone, SCORE_LEVEL_STYLE } from '../utils/scoreColors';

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
  const progressPct =
    summary.submitted_count > 0
      ? Math.round((summary.confirmed_count / summary.submitted_count) * 100)
      : 0;

  const questionColumns: ColumnsType<(typeof question_stats)[number]> = [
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
    { title: '平均分 / 满分', key: 'avg', render: (_v, qs) => `${qs.avg_score} / ${qs.max_score}` },
    {
      title: '得分率',
      key: 'rate',
      render: (_v, qs) => {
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
  ];

  const studentColumns: ColumnsType<(typeof student_rows)[number]> = [
    { title: '学号', dataIndex: 'student_no', key: 'student_no', render: (v: string) => <span className="font-mono">{v}</span> },
    { title: '姓名', dataIndex: 'student_name', key: 'student_name', render: (v: string) => <span className="font-medium text-slate-900">{v}</span> },
    {
      title: '初评总分',
      dataIndex: 'ai_draft_total',
      key: 'ai_draft_total',
      render: (v: number) => {
        const style = SCORE_LEVEL_STYLE[classifyScoreLevel(v, summary.total_score)];
        return <span className={`font-semibold ${style.textClass}`}>{v}</span>;
      },
    },
    {
      title: '终审总分',
      key: 'final_total',
      render: (_v, row) => {
        if (row.final_total === null) return <span className="text-slate-600">--</span>;
        const style = SCORE_LEVEL_STYLE[classifyScoreLevel(row.final_total, summary.total_score)];
        return <span className={`font-semibold ${style.textClass}`}>{row.final_total}</span>;
      },
    },
    {
      title: '复核状态',
      key: 'status',
      render: (_v, row) =>
        row.review_status === 'teacher_confirmed' ? (
          <Tag color="success">已终审</Tag>
        ) : (
          <Tag color="warning">待复核</Tag>
        ),
    },
  ];

  return (
    <div className="space-y-6">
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
            <GlassButton size="sm" asChild>
              <a href={`/api/assignments/${summary.id}/export?official=false`}>
                导出草案 (.xlsx)
              </a>
            </GlassButton>
            {summary.can_publish_official ? (
              <GlassButton
                material="tinted"
                size="sm"
                className="bg-[#3291ff] text-white"
                asChild
              >
                <a href={`/api/assignments/${summary.id}/export?official=true`}>
                  导出正式成绩表 (.xlsx)
                </a>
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
                  ? SCORE_LEVEL_STYLE[classifyScoreLevel(confirmed_avg_score, summary.total_score)].textClass
                  : 'text-slate-700'
              }`}
            >
              {confirmed_avg_score}{' '}
              <span className="text-sm font-normal text-slate-600">/ {summary.total_score}</span>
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
      <Card styles={{ body: { padding: 0 } }} title="逐题得分统计">
        {question_stats.length === 0 ? (
          <div className="px-6 py-10">
            <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无题目统计数据" />
          </div>
        ) : (
          <Table
            rowKey="question_id"
            size="middle"
            pagination={false}
            columns={questionColumns}
            dataSource={question_stats}
            scroll={{ x: 820 }}
          />
        )}
      </Card>

      {/* 学生成绩明细表 */}
      <Card
        styles={{ body: { padding: 0 } }}
        title={`学生成绩明细 (${student_rows.length})`}
      >
        {student_rows.length === 0 ? (
          <div className="px-6 py-10">
            <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无学生成绩记录" />
          </div>
        ) : (
          <Table
            rowKey="submission_id"
            size="middle"
            pagination={false}
            columns={studentColumns}
            dataSource={student_rows}
            scroll={{ x: 760 }}
          />
        )}
      </Card>
    </div>
  );
}
