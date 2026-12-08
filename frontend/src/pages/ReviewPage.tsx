import React, { useEffect, useMemo, useState } from 'react';
import {
  AssignmentDetail,
  L3CheckItem,
  SubmissionDetail,
} from '../api/client';
import { EmptyState } from '../components/EmptyState';
import { ReviewMode } from '../types';

type QueueFilter = 'all' | 'pending' | 'confirmed';
type CenterView = 'image' | 'ocr';

interface ReviewPageProps {
  detail: AssignmentDetail | null;
  reviewQueue: SubmissionDetail[];
  reviewIdx: number;
  onSelectReviewIdx: (idx: number) => void;
  reviewMode: ReviewMode;
  onChangeReviewMode: (mode: ReviewMode) => void;
  scoreEdits: Record<number, number>;
  scoreDrafts: Record<number, string>;
  onScoreDraftChange: (questionId: number, maxScore: number, rawDraft: string) => void;
  onScoreDraftBlur: (questionId: number, fallbackScore: number) => void;
  checklistEdits: Record<number, L3CheckItem[]>;
  onToggleL3Check: (questionId: number, itemId: string, maxScore: number) => void;
  teacherComment: string;
  onTeacherCommentChange: (value: string) => void;
  onConfirmCurrent: () => Promise<void>;
  busy: boolean;
  onGoOverview: () => void;
  onGoUpload: () => void;
}

/** 将二进制串中的错位索引渲染为红色高亮片段。 */
function renderHighlightedBits(bits: string, mismatchIndices: number[]): React.ReactNode {
  if (!bits) return <span className="text-slate-400">--</span>;
  const badSet = new Set(mismatchIndices);
  return bits.split('').map((ch, idx) =>
    badSet.has(idx) ? (
      <span key={idx} className="rounded bg-rose-100 px-0.5 font-bold text-rose-700">
        {ch}
      </span>
    ) : (
      <span key={idx}>{ch}</span>
    ),
  );
}

export function ReviewPage({
  detail,
  reviewQueue,
  reviewIdx,
  onSelectReviewIdx,
  reviewMode,
  onChangeReviewMode,
  scoreEdits,
  scoreDrafts,
  onScoreDraftChange,
  onScoreDraftBlur,
  checklistEdits,
  onToggleL3Check,
  teacherComment,
  onTeacherCommentChange,
  onConfirmCurrent,
  busy,
  onGoOverview,
  onGoUpload,
}: ReviewPageProps): React.ReactElement {
  const [queueFilter, setQueueFilter] = useState<QueueFilter>('all');
  const [pageIdx, setPageIdx] = useState(0);
  const [zoom, setZoom] = useState(100);
  const [centerView, setCenterView] = useState<CenterView>('image');
  const [l3Idx, setL3Idx] = useState(0);

  const safeIdx = reviewQueue[reviewIdx] ? reviewIdx : 0;
  const currentSub = reviewQueue[safeIdx] ?? null;
  const isPendingOcr = currentSub?.review_status === 'pending_ocr';
  const canConfirm =
    Boolean(currentSub) &&
    !isPendingOcr &&
    (currentSub?.question_grades.length ?? 0) > 0;

  // 切换学生时重置页码、缩放和 L3 题索引
  useEffect(() => {
    setPageIdx(0);
    setZoom(100);
    setL3Idx(0);
    if (currentSub && currentSub.pages.length === 0) {
      setCenterView('ocr');
    } else {
      setCenterView('image');
    }
  }, [currentSub?.id]);

  const l3Grades = useMemo(
    () =>
      (currentSub?.question_grades ?? []).filter(
        (g) => g.capability_tier === 'L3_CIRCUIT_DRAWING',
      ),
    [currentSub],
  );

  // 如果当前任务没有 L3 题，自动回退整卷模式
  useEffect(() => {
    if (reviewMode === 'diagram' && l3Grades.length === 0) {
      onChangeReviewMode('paper');
    }
  }, [l3Grades.length, onChangeReviewMode, reviewMode]);

  const filteredQueue = useMemo(() => {
    return reviewQueue
      .map((item, originalIdx) => ({ item, originalIdx }))
      .filter(({ item }) => {
        if (queueFilter === 'pending') return item.review_status !== 'teacher_confirmed';
        if (queueFilter === 'confirmed') return item.review_status === 'teacher_confirmed';
        return true;
      });
  }, [queueFilter, reviewQueue]);

  // 复核台快捷键：仅在整卷模式且非输入元素聚焦时，按 Enter 确认终审并切换下一份
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (reviewMode !== 'paper' || !canConfirm || busy) return;
      const el = e.target as HTMLElement | null;
      const tag = el?.tagName;
      if (
        tag === 'INPUT' ||
        tag === 'TEXTAREA' ||
        tag === 'SELECT' ||
        tag === 'BUTTON' ||
        el?.isContentEditable
      ) {
        return;
      }
      if (e.key === 'Enter') {
        e.preventDefault();
        void onConfirmCurrent();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [busy, canConfirm, onConfirmCurrent, reviewMode]);

  if (!detail) {
    return (
      <div className="p-6">
        <EmptyState
          title="尚未选择作业任务"
          description="请先在任务总览中新建或选择一个作业任务，再进入人工复核。"
          actionLabel="前往任务总览"
          onAction={onGoOverview}
        />
      </div>
    );
  }

  if (!currentSub) {
    return (
      <div className="p-6">
        <EmptyState
          title="暂无可复核的答卷"
          description="当前作业还没有学生提交记录，请先前往「收图与初评」上传学生答卷。"
          actionLabel="前往收图与初评"
          onAction={onGoUpload}
        />
      </div>
    );
  }

  const activePage = currentSub.pages[pageIdx] ?? currentSub.pages[0] ?? null;
  const activeL3Grade = l3Grades[Math.min(l3Idx, Math.max(0, l3Grades.length - 1))] ?? null;
  const currentTotal = Number(
    Object.values(scoreEdits)
      .reduce((acc, v) => acc + v, 0)
      .toFixed(1),
  );

  return (
    <div className="flex h-[calc(100vh-4rem)] flex-col overflow-hidden bg-slate-50">
      {/* 顶部紧凑工具栏 */}
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-3 border-b border-slate-200 bg-white px-5 py-2.5">
        <div className="flex flex-wrap items-center gap-3">
          <span className="text-sm font-medium text-slate-700">
            终审进度：
            <strong className="text-slate-900">
              {detail.confirmed_count} / {detail.submitted_count}
            </strong>{' '}
            份
          </span>

          {l3Grades.length > 0 && (
            <div className="flex items-center rounded-lg border border-slate-200 bg-slate-100 p-0.5">
              <button
                type="button"
                onClick={() => onChangeReviewMode('paper')}
                className={`rounded-md px-3 py-1 text-sm font-medium transition ${
                  reviewMode === 'paper'
                    ? 'bg-white text-indigo-700 shadow-sm'
                    : 'text-slate-600 hover:text-slate-900'
                }`}
              >
                整卷复核
              </button>
              <button
                type="button"
                onClick={() => onChangeReviewMode('diagram')}
                className={`rounded-md px-3 py-1 text-sm font-medium transition ${
                  reviewMode === 'diagram'
                    ? 'bg-white text-indigo-700 shadow-sm'
                    : 'text-slate-600 hover:text-slate-900'
                }`}
              >
                画图题对照
              </button>
            </div>
          )}

          {reviewMode === 'diagram' && l3Grades.length > 1 && (
            <select
              aria-label="切换画图题"
              value={l3Idx}
              onChange={(e) => setL3Idx(Number(e.target.value))}
              className="rounded-lg border border-slate-300 bg-white px-2.5 py-1 text-sm text-slate-800"
            >
              {l3Grades.map((g, i) => (
                <option key={g.question_id} value={i}>
                  {g.question_no} · {g.question_title}
                </option>
              ))}
            </select>
          )}
        </div>

        {reviewMode === 'paper' && (
          <span className="text-xs text-slate-500">快捷键：Enter 确认终审并切换下一份</span>
        )}
      </div>

      {/* 主体工作区：独立滚动 */}
      {reviewMode === 'paper' ? (
        <div className="grid min-h-0 flex-1 grid-cols-[240px_1fr_440px] gap-4 overflow-hidden p-4 xl:grid-cols-[250px_1fr_480px]">
          {/* 左栏：学生队列 */}
          <div className="flex min-h-0 flex-col overflow-hidden rounded-xl border border-slate-200 bg-white">
            <div className="shrink-0 border-b border-slate-200 p-3">
              <div className="mb-2 text-sm font-semibold text-slate-800">
                复核队列 ({filteredQueue.length})
              </div>
              <div className="grid grid-cols-3 gap-1 rounded-lg bg-slate-100 p-0.5 text-xs">
                {(
                  [
                    { id: 'all', label: '全部' },
                    { id: 'pending', label: '待复核' },
                    { id: 'confirmed', label: '已确认' },
                  ] as const
                ).map((tab) => (
                  <button
                    key={tab.id}
                    type="button"
                    onClick={() => setQueueFilter(tab.id)}
                    className={`rounded-md py-1 font-medium transition ${
                      queueFilter === tab.id
                        ? 'bg-white text-indigo-700 shadow-sm'
                        : 'text-slate-600 hover:text-slate-900'
                    }`}
                  >
                    {tab.label}
                  </button>
                ))}
              </div>
            </div>

            <div className="flex-1 space-y-2 overflow-y-auto p-3">
              {filteredQueue.length === 0 ? (
                <div className="py-8 text-center text-sm text-slate-400">暂无匹配学生</div>
              ) : (
                filteredQueue.map(({ item: s, originalIdx }) => {
                  const selected = originalIdx === safeIdx;
                  const confirmed = s.review_status === 'teacher_confirmed';
                  return (
                    <button
                      key={s.id}
                      type="button"
                      onClick={() => onSelectReviewIdx(originalIdx)}
                      className={`w-full rounded-lg border p-3 text-left transition ${
                        selected
                          ? 'border-indigo-600 bg-indigo-50/70'
                          : 'border-slate-200 bg-white hover:bg-slate-50'
                      }`}
                    >
                      <div className="flex items-center justify-between gap-2 text-sm font-semibold text-slate-900">
                        <span className="truncate">{s.student_name}</span>
                        <span className={confirmed ? 'text-emerald-700' : 'text-amber-700'}>
                          {confirmed ? `${s.final_total} 分` : `${s.ai_draft_total} 分`}
                        </span>
                      </div>
                      <div className="mt-1 flex items-center justify-between gap-2 text-xs text-slate-500">
                        <span className="truncate">{s.student_no}</span>
                        <span
                          className={`shrink-0 rounded-full px-2 py-0.5 font-medium ${
                            confirmed
                              ? 'bg-emerald-100 text-emerald-700'
                              : 'bg-amber-100 text-amber-800'
                          }`}
                        >
                          {confirmed ? '已确认' : '待复核'}
                        </span>
                      </div>
                    </button>
                  );
                })
              )}
            </div>
          </div>

          {/* 中栏：学生答卷原图 / OCR 视图 */}
          <div className="flex min-h-0 flex-col overflow-hidden rounded-xl border border-slate-200 bg-white">
            <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-slate-200 px-4 py-3">
              <h2 className="text-base font-semibold text-slate-900">
                {currentSub.student_name} ({currentSub.student_no})
              </h2>

              <div className="flex flex-wrap items-center gap-2">
                {currentSub.pages.length > 1 && centerView === 'image' && (
                  <div className="flex items-center gap-1">
                    {currentSub.pages.map((p, idx) => (
                      <button
                        key={p.asset_id}
                        type="button"
                        onClick={() => setPageIdx(idx)}
                        className={`rounded-md px-2 py-1 text-xs font-medium ${
                          idx === pageIdx
                            ? 'bg-indigo-600 text-white'
                            : 'border border-slate-300 bg-white text-slate-700 hover:bg-slate-50'
                        }`}
                      >
                        第 {idx + 1} 页
                      </button>
                    ))}
                  </div>
                )}

                {centerView === 'image' && activePage && (
                  <div className="flex items-center rounded-lg border border-slate-300 bg-white text-xs">
                    <button
                      type="button"
                      aria-label="缩小"
                      onClick={() => setZoom((z) => Math.max(50, z - 25))}
                      className="px-2 py-1 text-slate-700 hover:bg-slate-100"
                    >
                      -
                    </button>
                    <button
                      type="button"
                      onClick={() => setZoom(100)}
                      className="border-x border-slate-200 px-2 py-1 font-medium text-slate-700 hover:bg-slate-100"
                    >
                      {zoom}%
                    </button>
                    <button
                      type="button"
                      aria-label="放大"
                      onClick={() => setZoom((z) => Math.min(250, z + 25))}
                      className="px-2 py-1 text-slate-700 hover:bg-slate-100"
                    >
                      +
                    </button>
                    <a
                      href={activePage.archive_url || activePage.preview_url}
                      target="_blank"
                      rel="noreferrer"
                      className="border-l border-slate-200 px-2 py-1 text-indigo-600 hover:bg-slate-100"
                    >
                      原图
                    </a>
                  </div>
                )}

                <div className="flex rounded-lg border border-slate-200 bg-slate-100 p-0.5 text-xs">
                  <button
                    type="button"
                    onClick={() => setCenterView('image')}
                    className={`rounded-md px-2.5 py-1 font-medium ${
                      centerView === 'image'
                        ? 'bg-white text-indigo-700 shadow-sm'
                        : 'text-slate-600'
                    }`}
                  >
                    答卷图
                  </button>
                  <button
                    type="button"
                    onClick={() => setCenterView('ocr')}
                    className={`rounded-md px-2.5 py-1 font-medium ${
                      centerView === 'ocr'
                        ? 'bg-white text-indigo-700 shadow-sm'
                        : 'text-slate-600'
                    }`}
                  >
                    OCR 原文
                  </button>
                </div>
              </div>
            </div>

            <div className="flex-1 overflow-auto bg-slate-100/70 p-4">
              {centerView === 'image' && activePage?.preview_url ? (
                <div className="flex justify-center">
                  <img
                    src={activePage.preview_url}
                    alt={`${currentSub.student_name} 答卷第 ${pageIdx + 1} 页`}
                    style={{ width: `${zoom}%` }}
                    className="max-w-none rounded-lg border border-slate-200 bg-white shadow-sm"
                  />
                </div>
              ) : (
                <div className="space-y-3">
                  {currentSub.question_grades.map((g) => (
                    <div
                      key={g.id}
                      className="rounded-lg border border-slate-200 bg-white p-4"
                    >
                      <div className="mb-2 text-sm font-semibold text-slate-900">
                        {g.question_no} · {g.question_title}
                      </div>
                      <pre className="whitespace-pre-wrap font-mono text-sm leading-relaxed text-slate-700">
                        {g.extracted_content_json.ocr_text || '暂无 OCR 识别文本'}
                      </pre>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>

          {/* 右栏：逐题打分与粘性确认栏 */}
          <div className="flex min-h-0 flex-col overflow-hidden rounded-xl border border-slate-200 bg-white">
            <div className="flex-1 space-y-3 overflow-y-auto p-4">
              {currentSub.question_grades.map((g) => (
                <div
                  key={g.id}
                  className={`rounded-xl border p-4 ${
                    g.needs_attention
                      ? 'border-amber-300 bg-amber-50/40'
                      : 'border-slate-200 bg-slate-50/60'
                  }`}
                >
                  <div className="flex items-start justify-between gap-3">
                    <div className="min-w-0">
                      <div className="text-sm font-semibold text-slate-900">
                        {g.question_no} · {g.question_title}
                      </div>
                      {g.needs_attention && g.attention_reason && (
                        <div className="mt-0.5 text-xs font-medium text-amber-700">
                          {g.attention_reason}
                        </div>
                      )}
                    </div>
                    <div className="flex shrink-0 items-center gap-1.5 text-sm font-semibold text-indigo-700">
                      <input
                        type="number"
                        min={0}
                        max={g.max_score}
                        step="0.5"
                        aria-label={`${g.question_no}得分`}
                        value={scoreDrafts[g.question_id] ?? String(g.final_score)}
                        onChange={(e) =>
                          onScoreDraftChange(g.question_id, g.max_score, e.target.value)
                        }
                        onBlur={() => onScoreDraftBlur(g.question_id, g.final_score)}
                        className="w-16 rounded-md border border-slate-300 bg-white px-2 py-1 text-center text-sm font-semibold text-slate-900 focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
                      />
                      <span className="text-slate-500">/ {g.max_score}</span>
                    </div>
                  </div>

                  {g.feedback && (
                    <p className="mt-2 text-sm leading-relaxed text-slate-600">{g.feedback}</p>
                  )}

                  {g.capability_tier === 'L3_CIRCUIT_DRAWING' && (
                    <div className="mt-2.5">
                      <button
                        type="button"
                        onClick={() => {
                          const found = l3Grades.findIndex(
                            (item) => item.question_id === g.question_id,
                          );
                          if (found >= 0) setL3Idx(found);
                          onChangeReviewMode('diagram');
                        }}
                        className="rounded-md border border-indigo-200 bg-indigo-50 px-2.5 py-1 text-xs font-medium text-indigo-700 hover:bg-indigo-100"
                      >
                        打开双图对照与清单
                      </button>
                    </div>
                  )}

                  {/* L2 竖式逐位验算表（可横向滚动） */}
                  {g.verifier_diff_json?.step_diffs &&
                    g.verifier_diff_json.step_diffs.length > 0 && (
                      <div className="mt-3 overflow-x-auto rounded-lg border border-amber-200 bg-white">
                        <table className="w-full min-w-[420px] border-collapse font-mono text-xs">
                          <thead>
                            <tr className="border-b border-amber-200 bg-amber-50 text-amber-900">
                              <th className="px-2.5 py-1.5 text-left font-semibold">轮次</th>
                              <th className="px-2.5 py-1.5 text-left font-semibold">操作</th>
                              <th className="px-2.5 py-1.5 text-left font-semibold">学生结果</th>
                              <th className="px-2.5 py-1.5 text-left font-semibold">标准值</th>
                              <th className="px-2.5 py-1.5 text-left font-semibold">判定</th>
                            </tr>
                          </thead>
                          <tbody className="divide-y divide-slate-100">
                            {g.verifier_diff_json.step_diffs.map((st) => (
                              <tr
                                key={st.step}
                                className={st.status === 'independent_error' ? 'bg-rose-50/70' : ''}
                              >
                                <td className="whitespace-nowrap px-2.5 py-1.5">第{st.step}轮</td>
                                <td className="whitespace-nowrap px-2.5 py-1.5">{st.operation}</td>
                                <td className="whitespace-nowrap px-2.5 py-1.5">
                                  {renderHighlightedBits(st.student_shifted_p, st.mismatch_indices)}{' '}
                                  | {st.student_shifted_q}
                                </td>
                                <td className="whitespace-nowrap px-2.5 py-1.5">
                                  {st.expected_shifted_p} | {st.expected_shifted_q}
                                </td>
                                <td className="whitespace-nowrap px-2.5 py-1.5 font-sans">
                                  {st.status === 'exact_match' && (
                                    <span className="text-emerald-700">准确</span>
                                  )}
                                  {st.status === 'carry_over_exempt' && (
                                    <span className="rounded bg-blue-100 px-1.5 py-0.5 text-blue-700">
                                      连带免扣
                                    </span>
                                  )}
                                  {st.status === 'independent_error' && (
                                    <span className="rounded bg-rose-100 px-1.5 py-0.5 font-semibold text-rose-700">
                                      错位 -{st.deducted_points}
                                    </span>
                                  )}
                                </td>
                              </tr>
                            ))}
                          </tbody>
                        </table>
                      </div>
                    )}
                </div>
              ))}

              <div className="pt-1">
                <label
                  htmlFor="teacher-comment-input"
                  className="mb-1.5 block text-sm font-medium text-slate-700"
                >
                  教师评语
                </label>
                <textarea
                  id="teacher-comment-input"
                  rows={2}
                  maxLength={2000}
                  value={teacherComment}
                  onChange={(e) => onTeacherCommentChange(e.target.value)}
                  placeholder="可选：填写订正建议或评分说明"
                  className="w-full rounded-lg border border-slate-300 px-3 py-2 text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
                />
              </div>
            </div>

            {/* 粘性底部确认栏 */}
            <div className="flex shrink-0 flex-col gap-1.5 border-t border-slate-200 bg-white px-4 py-3">
              {isPendingOcr && (
                <p className="text-xs text-amber-700">请先在收图页执行批量初评后再终审</p>
              )}
              <div className="flex items-center justify-between">
                <div className="text-sm text-slate-700">
                  终审总分：
                  <strong className="text-lg font-bold text-indigo-700">{currentTotal}</strong> /{' '}
                  {detail.total_score}
                </div>
                <button
                  type="button"
                  onClick={() => void onConfirmCurrent()}
                  disabled={busy || !canConfirm}
                  className="rounded-lg bg-emerald-600 px-4 py-2 text-sm font-semibold text-white hover:bg-emerald-700 disabled:cursor-not-allowed disabled:opacity-50"
                >
                  确认终审并切换下一份
                </button>
              </div>
            </div>
          </div>
        </div>
      ) : (
        /* L3 画图题双图对照模式 */
        <div className="grid min-h-0 flex-1 grid-cols-1 gap-4 overflow-hidden p-4 lg:grid-cols-[1fr_1fr_380px]">
          <div className="flex min-h-0 flex-col overflow-hidden rounded-xl border border-slate-200 bg-white">
            <div className="shrink-0 border-b border-slate-200 px-4 py-3 text-sm font-semibold text-slate-900">
              标准参考图{activeL3Grade ? ` · ${activeL3Grade.question_no}` : ''}
            </div>
            <div className="flex-1 overflow-auto p-4">
              {activeL3Grade?.reference_image_url ? (
                <img
                  src={activeL3Grade.reference_image_url}
                  alt="标准参考图"
                  className="w-full rounded-lg border border-slate-200 object-contain"
                />
              ) : (
                <div className="flex h-full min-h-[200px] items-center justify-center rounded-lg border border-dashed border-slate-300 bg-slate-50 p-6 text-center text-sm text-slate-500">
                  暂未上传标准参考图，可在「题目与标准」页面上传。
                </div>
              )}
            </div>
          </div>

          <div className="flex min-h-0 flex-col overflow-hidden rounded-xl border border-slate-200 bg-white">
            <div className="shrink-0 border-b border-slate-200 px-4 py-3 text-sm font-semibold text-slate-900">
              学生手绘图 · {currentSub.student_name}
            </div>
            <div className="flex-1 overflow-auto p-4">
              {activeL3Grade?.cropped_diagram_url ? (
                <img
                  src={activeL3Grade.cropped_diagram_url}
                  alt="学生手绘图"
                  className="w-full rounded-lg border border-slate-200 object-contain"
                />
              ) : (
                <div className="rounded-lg border border-slate-200 bg-slate-50 p-4 font-mono text-sm text-slate-700">
                  {activeL3Grade?.extracted_content_json.ocr_text || '暂无裁切图像'}
                </div>
              )}
            </div>
          </div>

          <div className="flex min-h-0 flex-col overflow-hidden rounded-xl border border-slate-200 bg-white">
            <div className="shrink-0 border-b border-slate-200 px-4 py-3 text-sm font-semibold text-slate-900">
              采分核查清单
            </div>
            <div className="flex-1 space-y-2.5 overflow-y-auto p-4">
              {activeL3Grade &&
                (checklistEdits[activeL3Grade.question_id] || []).map((item) => (
                  <label
                    key={item.id}
                    className={`flex cursor-pointer items-start gap-2.5 rounded-lg border p-3 text-sm transition ${
                      item.checked
                        ? 'border-emerald-300 bg-emerald-50/60'
                        : 'border-slate-200 bg-white hover:bg-slate-50'
                    }`}
                  >
                    <input
                      type="checkbox"
                      checked={item.checked}
                      onChange={() =>
                        onToggleL3Check(
                          activeL3Grade.question_id,
                          item.id,
                          activeL3Grade.max_score,
                        )
                      }
                      className="mt-1 h-4 w-4 rounded border-slate-300 text-emerald-600 focus:ring-emerald-500"
                    />
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center justify-between gap-2 font-semibold text-slate-900">
                        <span>{item.label}</span>
                        <span className="shrink-0 text-indigo-700">+{item.points} 分</span>
                      </div>
                      <div className="mt-0.5 text-xs text-slate-600">
                        {item.reason || item.desc}
                      </div>
                    </div>
                  </label>
                ))}
            </div>
            {activeL3Grade && (
              <div className="flex shrink-0 items-center justify-between border-t border-slate-200 bg-white px-4 py-3">
                <span className="text-sm font-semibold text-slate-900">
                  本题得分：{scoreEdits[activeL3Grade.question_id] ?? activeL3Grade.final_score} /{' '}
                  {activeL3Grade.max_score}
                </span>
                <button
                  type="button"
                  onClick={() => onChangeReviewMode('paper')}
                  className="rounded-lg bg-indigo-600 px-3.5 py-1.5 text-sm font-medium text-white hover:bg-indigo-700"
                >
                  返回整卷复核
                </button>
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
