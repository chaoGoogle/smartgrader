import React, { useMemo, useState } from 'react';
import { AssignmentSummary } from '../api/client';
import { PageId } from '../types';

interface OverviewPageProps {
  assignments: AssignmentSummary[];
  activeId: number | null;
  busy: boolean;
  onCreateAssignment: (payload: {
    title: string;
    course_name: string;
    total_score: number;
  }) => Promise<boolean>;
  onSeedDemo: () => Promise<void>;
  onDeleteAssignment: (assignmentId: number, title: string) => Promise<void>;
  onOpenAssignment: (assignmentId: number, targetPage: PageId) => Promise<void>;
}

export function OverviewPage({
  assignments,
  activeId,
  busy,
  onCreateAssignment,
  onSeedDemo,
  onDeleteAssignment,
  onOpenAssignment,
}: OverviewPageProps): React.ReactElement {
  const [modalOpen, setModalOpen] = useState(false);
  const [title, setTitle] = useState('');
  const [courseName, setCourseName] = useState('');
  const [totalScore, setTotalScore] = useState('100');
  const [formError, setFormError] = useState('');

  const kpis = useMemo(() => {
    const submitted = assignments.reduce((acc, a) => acc + a.submitted_count, 0);
    const pending = assignments.reduce((acc, a) => acc + a.pending_review_count, 0);
    const confirmed = assignments.reduce((acc, a) => acc + a.confirmed_count, 0);
    return {
      totalTasks: assignments.length,
      submitted,
      pending,
      confirmed,
    };
  }, [assignments]);

  const handleSubmitCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    const cleanedTitle = title.trim();
    const cleanedCourse = courseName.trim() || '未分类课程';
    const score = Number(totalScore);
    if (!cleanedTitle) {
      setFormError('请输入作业名称');
      return;
    }
    if (!Number.isFinite(score) || score <= 0 || score > 1000) {
      setFormError('满分需在 1 ~ 1000 之间');
      return;
    }
    setFormError('');
    const ok = await onCreateAssignment({
      title: cleanedTitle,
      course_name: cleanedCourse,
      total_score: score,
    });
    if (ok) {
      setTitle('');
      setCourseName('');
      setTotalScore('100');
      setModalOpen(false);
    }
  };

  return (
    <div className="space-y-6">
      {/* 4 个真实 KPI 指标卡 */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <div className="rounded-xl border border-slate-200 bg-white p-5">
          <div className="text-sm font-medium text-slate-500">任务总数</div>
          <div className="mt-2 text-2xl font-bold text-slate-900">{kpis.totalTasks}</div>
        </div>
        <div className="rounded-xl border border-slate-200 bg-white p-5">
          <div className="text-sm font-medium text-slate-500">已提交份数</div>
          <div className="mt-2 text-2xl font-bold text-slate-900">{kpis.submitted}</div>
        </div>
        <div className="rounded-xl border border-slate-200 bg-white p-5">
          <div className="text-sm font-medium text-slate-500">待复核份数</div>
          <div className="mt-2 text-2xl font-bold text-amber-600">{kpis.pending}</div>
        </div>
        <div className="rounded-xl border border-slate-200 bg-white p-5">
          <div className="text-sm font-medium text-slate-500">已终审份数</div>
          <div className="mt-2 text-2xl font-bold text-emerald-600">{kpis.confirmed}</div>
        </div>
      </div>

      {/* 作业任务列表 */}
      <div className="rounded-xl border border-slate-200 bg-white">
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-200 px-5 py-4">
          <div>
            <h2 className="text-base font-semibold text-slate-900">作业任务列表</h2>
            <p className="mt-0.5 text-sm text-slate-500">按步骤配置题目、上传答卷并完成人工复核</p>
          </div>
          <div className="flex items-center gap-2.5">
            <button
              type="button"
              disabled={busy}
              onClick={() => void onSeedDemo()}
              className="rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50 disabled:opacity-50"
            >
              导入 408 示例
            </button>
            <button
              type="button"
              disabled={busy}
              onClick={() => setModalOpen(true)}
              className="rounded-lg bg-indigo-600 px-4 py-2 text-sm font-medium text-white hover:bg-indigo-700 disabled:opacity-50"
            >
              + 新建任务
            </button>
          </div>
        </div>

        {assignments.length === 0 ? (
          <div className="px-6 py-14 text-center">
            <p className="text-sm text-slate-500">暂无作业任务，可新建任务或导入 408 示例任务开始使用。</p>
            <div className="mt-4 flex justify-center gap-3">
              <button
                type="button"
                disabled={busy}
                onClick={() => setModalOpen(true)}
                className="rounded-lg bg-indigo-600 px-4 py-2 text-sm font-medium text-white hover:bg-indigo-700 disabled:opacity-50"
              >
                + 新建任务
              </button>
              <button
                type="button"
                disabled={busy}
                onClick={() => void onSeedDemo()}
                className="rounded-lg border border-slate-300 bg-white px-4 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50 disabled:opacity-50"
              >
                导入 408 示例
              </button>
            </div>
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-sm">
              <thead>
                <tr className="border-b border-slate-200 bg-slate-50 text-slate-600">
                  <th className="px-5 py-3 font-medium">作业名称</th>
                  <th className="px-4 py-3 font-medium">题目数</th>
                  <th className="px-4 py-3 font-medium">已提交</th>
                  <th className="px-4 py-3 font-medium">终审进度</th>
                  <th className="px-4 py-3 font-medium">状态</th>
                  <th className="px-5 py-3 text-right font-medium">操作</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-200">
                {assignments.map((a) => {
                  const isActive = a.id === activeId;
                  return (
                    <tr
                      key={a.id}
                      className={isActive ? 'bg-indigo-50/40' : 'hover:bg-slate-50/70'}
                    >
                      <td className="px-5 py-3.5">
                        <div className="font-semibold text-slate-900">{a.title}</div>
                        <div className="text-xs text-slate-500">
                          {a.course_name} · 满分 {a.total_score} 分
                        </div>
                      </td>
                      <td className="px-4 py-3.5 text-slate-700">{a.question_count} 题</td>
                      <td className="px-4 py-3.5 text-slate-700">
                        {a.roster_count > 0
                          ? `${a.submitted_count} / ${a.roster_count} 份`
                          : `${a.submitted_count} 份`}
                      </td>
                      <td className="px-4 py-3.5 text-slate-700">
                        {a.confirmed_count} / {a.submitted_count} 份
                      </td>
                      <td className="px-4 py-3.5">
                        {a.submitted_count === 0 ? (
                          <span className="inline-flex rounded-full bg-slate-100 px-2.5 py-0.5 text-xs font-medium text-slate-600">
                            待收图
                          </span>
                        ) : a.can_publish_official ? (
                          <span className="inline-flex rounded-full bg-emerald-100 px-2.5 py-0.5 text-xs font-medium text-emerald-700">
                            可导出正式成绩
                          </span>
                        ) : (
                          <span className="inline-flex rounded-full bg-amber-100 px-2.5 py-0.5 text-xs font-medium text-amber-800">
                            {a.pending_review_count} 份待复核
                          </span>
                        )}
                      </td>
                      <td className="px-5 py-3.5">
                        <div className="flex items-center justify-end gap-2">
                          <button
                            type="button"
                            onClick={() => void onOpenAssignment(a.id, 'rubric')}
                            className="rounded-md border border-slate-300 bg-white px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50"
                          >
                            配置题目
                          </button>
                          <button
                            type="button"
                            onClick={() => void onOpenAssignment(a.id, 'upload')}
                            className="rounded-md border border-slate-300 bg-white px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50"
                          >
                            收图
                          </button>
                          <button
                            type="button"
                            onClick={() => void onOpenAssignment(a.id, 'review')}
                            className="rounded-md bg-indigo-600 px-2.5 py-1 text-xs font-medium text-white hover:bg-indigo-700"
                          >
                            复核
                          </button>
                          <button
                            type="button"
                            disabled={busy}
                            onClick={() => void onDeleteAssignment(a.id, a.title)}
                            className="rounded-md border border-rose-200 bg-white px-2.5 py-1 text-xs font-medium text-rose-600 hover:bg-rose-50 disabled:opacity-50"
                          >
                            删除
                          </button>
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {/* 新建任务模态框 */}
      {modalOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-900/50 p-4">
          <div className="w-full max-w-md rounded-xl bg-white p-6 shadow-xl">
            <div className="flex items-center justify-between border-b border-slate-200 pb-3">
              <h3 className="text-base font-semibold text-slate-900">新建作业任务</h3>
              <button
                type="button"
                onClick={() => setModalOpen(false)}
                className="text-sm text-slate-400 hover:text-slate-600"
              >
                关闭
              </button>
            </div>
            <form onSubmit={(e) => void handleSubmitCreate(e)} className="mt-4 space-y-4">
              <div>
                <label htmlFor="new-task-title" className="mb-1 block text-sm font-medium text-slate-700">
                  作业名称
                </label>
                <input
                  id="new-task-title"
                  value={title}
                  onChange={(e) => setTitle(e.target.value)}
                  placeholder="例如：数据结构第 3 次课后作业"
                  className="w-full rounded-lg border border-slate-300 px-3 py-2 text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
                  required
                />
              </div>
              <div>
                <label htmlFor="new-task-course" className="mb-1 block text-sm font-medium text-slate-700">
                  所属课程
                </label>
                <input
                  id="new-task-course"
                  value={courseName}
                  onChange={(e) => setCourseName(e.target.value)}
                  placeholder="例如：计算机组成原理"
                  className="w-full rounded-lg border border-slate-300 px-3 py-2 text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
                />
              </div>
              <div>
                <label htmlFor="new-task-score" className="mb-1 block text-sm font-medium text-slate-700">
                  作业满分
                </label>
                <input
                  id="new-task-score"
                  type="number"
                  min={1}
                  max={1000}
                  step="1"
                  value={totalScore}
                  onChange={(e) => setTotalScore(e.target.value)}
                  className="w-full rounded-lg border border-slate-300 px-3 py-2 text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
                />
              </div>
              {formError && <p className="text-sm text-rose-600">{formError}</p>}
              <div className="flex justify-end gap-2 pt-2">
                <button
                  type="button"
                  onClick={() => setModalOpen(false)}
                  className="rounded-lg border border-slate-300 bg-white px-4 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50"
                >
                  取消
                </button>
                <button
                  type="submit"
                  disabled={busy}
                  className="rounded-lg bg-indigo-600 px-4 py-2 text-sm font-medium text-white hover:bg-indigo-700 disabled:opacity-50"
                >
                  创建任务
                </button>
              </div>
            </form>
          </div>
        </div>
      )}
    </div>
  );
}
