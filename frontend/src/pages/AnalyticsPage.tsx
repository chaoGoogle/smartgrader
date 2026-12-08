import React from 'react';
import { AnalyticsResponse, AssignmentDetail } from '../api/client';
import { EmptyState } from '../components/EmptyState';
import { getTierLabel } from '../types';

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

  return (
    <div className="space-y-6">
      {/* 导出状态与操作栏 */}
      <div
        className={`flex flex-wrap items-center justify-between gap-4 rounded-xl border px-5 py-4 ${
          summary.can_publish_official
            ? 'border-emerald-200 bg-emerald-50 text-emerald-900'
            : 'border-amber-200 bg-amber-50 text-amber-900'
        }`}
      >
        <div className="text-sm font-medium">
          {summary.can_publish_official
            ? '全部答卷已复核，可导出正式成绩表'
            : `尚有 ${summary.pending_review_count} 份待复核，完成后解锁正式成绩表`}
        </div>
        <div className="flex flex-wrap items-center gap-2.5">
          {!summary.can_publish_official && summary.pending_review_count > 0 && (
            <button
              type="button"
              onClick={onGoReview}
              className="rounded-lg border border-amber-300 bg-white px-3.5 py-2 text-sm font-medium text-amber-900 hover:bg-amber-100"
            >
              继续复核
            </button>
          )}
          <a
            href={`/api/assignments/${summary.id}/export?official=false`}
            className="rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50"
          >
            导出草案 (.xlsx)
          </a>
          {summary.can_publish_official ? (
            <a
              href={`/api/assignments/${summary.id}/export?official=true`}
              className="rounded-lg bg-emerald-600 px-4 py-2 text-sm font-medium text-white hover:bg-emerald-700"
            >
              导出正式成绩表 (.xlsx)
            </a>
          ) : (
            <button
              type="button"
              disabled
              className="cursor-not-allowed rounded-lg bg-slate-300 px-4 py-2 text-sm font-medium text-slate-500"
            >
              导出正式成绩表 (.xlsx)
            </button>
          )}
        </div>
      </div>

      {/* KPI 摘要 + 复核进度条 */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <div className="rounded-xl border border-slate-200 bg-white p-5">
          <div className="text-sm font-medium text-slate-500">班级均分（已终审）</div>
          <div className="mt-2 text-2xl font-bold text-indigo-700">
            {confirmed_avg_score} <span className="text-sm font-normal text-slate-500">/ {summary.total_score}</span>
          </div>
        </div>
        <div className="rounded-xl border border-slate-200 bg-white p-5">
          <div className="text-sm font-medium text-slate-500">已终审 / 已提交</div>
          <div className="mt-2 text-2xl font-bold text-slate-900">
            {summary.confirmed_count} / {summary.submitted_count}
          </div>
        </div>
        <div className="rounded-xl border border-slate-200 bg-white p-5">
          <div className="text-sm font-medium text-slate-500">待复核份数</div>
          <div className="mt-2 text-2xl font-bold text-amber-600">{summary.pending_review_count}</div>
        </div>
        <div className="rounded-xl border border-slate-200 bg-white p-5">
          <div className="flex items-center justify-between text-sm font-medium text-slate-500">
            <span>复核完成率</span>
            <span className="font-semibold text-slate-800">{progressPct}%</span>
          </div>
          <div className="mt-3 h-2.5 w-full overflow-hidden rounded-full bg-slate-100">
            <div
              className="h-full rounded-full bg-emerald-500 transition-all"
              style={{ width: `${progressPct}%` }}
            />
          </div>
        </div>
      </div>

      {/* 逐题得分统计 */}
      <div className="rounded-xl border border-slate-200 bg-white">
        <div className="border-b border-slate-200 px-5 py-4">
          <h2 className="text-base font-semibold text-slate-900">逐题得分统计</h2>
        </div>
        {question_stats.length === 0 ? (
          <div className="px-6 py-10 text-center text-sm text-slate-500">暂无题目统计数据</div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-sm">
              <thead>
                <tr className="border-b border-slate-200 bg-slate-50 text-slate-600">
                  <th className="px-5 py-3 font-medium">题号</th>
                  <th className="px-4 py-3 font-medium">题目与题型</th>
                  <th className="px-4 py-3 font-medium">平均分 / 满分</th>
                  <th className="px-4 py-3 font-medium">得分率</th>
                  <th className="px-5 py-3 font-medium">讲评建议</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-200">
                {question_stats.map((qs) => (
                  <tr key={qs.question_id} className="hover:bg-slate-50/70">
                    <td className="px-5 py-3 font-semibold text-slate-900">{qs.question_no}</td>
                    <td className="px-4 py-3">
                      <div className="font-medium text-slate-900">{qs.title}</div>
                      <div className="text-xs text-slate-500">
                        {getTierLabel(qs.capability_tier)}
                      </div>
                    </td>
                    <td className="px-4 py-3 text-slate-700">
                      {qs.avg_score} / {qs.max_score}
                    </td>
                    <td className="px-4 py-3 font-semibold text-indigo-700">
                      {qs.score_rate_pct}%
                    </td>
                    <td className="px-5 py-3 text-slate-600">{qs.advice}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {/* 学生成绩明细表 */}
      <div className="rounded-xl border border-slate-200 bg-white">
        <div className="border-b border-slate-200 px-5 py-4">
          <h2 className="text-base font-semibold text-slate-900">
            学生成绩明细 ({student_rows.length})
          </h2>
        </div>
        {student_rows.length === 0 ? (
          <div className="px-6 py-10 text-center text-sm text-slate-500">暂无学生成绩记录</div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-sm">
              <thead>
                <tr className="border-b border-slate-200 bg-slate-50 text-slate-600">
                  <th className="px-5 py-3 font-medium">学号</th>
                  <th className="px-4 py-3 font-medium">姓名</th>
                  <th className="px-4 py-3 font-medium">初评总分</th>
                  <th className="px-4 py-3 font-medium">终审总分</th>
                  <th className="px-5 py-3 font-medium">复核状态</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-200">
                {student_rows.map((row) => {
                  const confirmed = row.review_status === 'teacher_confirmed';
                  return (
                    <tr key={row.submission_id} className="hover:bg-slate-50/70">
                      <td className="px-5 py-3 font-mono text-slate-700">{row.student_no}</td>
                      <td className="px-4 py-3 font-medium text-slate-900">{row.student_name}</td>
                      <td className="px-4 py-3 text-slate-700">{row.ai_draft_total}</td>
                      <td className="px-4 py-3 font-semibold text-slate-900">
                        {row.final_total !== null ? row.final_total : '--'}
                      </td>
                      <td className="px-5 py-3">
                        {confirmed ? (
                          <span className="rounded-full bg-emerald-100 px-2.5 py-0.5 text-xs font-medium text-emerald-700">
                            已终审
                          </span>
                        ) : (
                          <span className="rounded-full bg-amber-100 px-2.5 py-0.5 text-xs font-medium text-amber-800">
                            待复核
                          </span>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  );
}
