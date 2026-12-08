import React, { useEffect, useMemo, useState } from 'react';
import { Button, Card, Checkbox, Empty, Input, InputNumber, Segmented, Select, Table, Tag } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { AssignmentDetail, L2StepDiff, L3CheckItem, SubmissionDetail } from '../api/client';
import { EmptyState } from '../components/EmptyState';
import { ReviewMode } from '../types';

type QueueFilter = 'all' | 'pending' | 'confirmed';
type CenterView = 'image' | 'ocr';
type StepDiff = L2StepDiff;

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

const stepDiffColumns: ColumnsType<StepDiff> = [
  { title: '轮次', dataIndex: 'step', key: 'step', render: (v: number) => `第${v}轮` },
  { title: '操作', dataIndex: 'operation', key: 'operation' },
  {
    title: '学生结果',
    key: 'student',
    render: (_v, st) => (
      <>
        {renderHighlightedBits(st.student_shifted_p, st.mismatch_indices)} | {st.student_shifted_q}
      </>
    ),
  },
  {
    title: '标准值',
    key: 'expected',
    render: (_v, st) => `${st.expected_shifted_p} | ${st.expected_shifted_q}`,
  },
  {
    title: '判定',
    key: 'status',
    render: (_v, st) => {
      if (st.status === 'exact_match') return <span className="text-emerald-700">准确</span>;
      if (st.status === 'carry_over_exempt') return <Tag color="blue">连带免扣</Tag>;
      return <Tag color="error">错位 -{st.deducted_points}</Tag>;
    },
  },
];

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
    Boolean(currentSub) && !isPendingOcr && (currentSub?.question_grades.length ?? 0) > 0;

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
      (currentSub?.question_grades ?? []).filter((g) => g.capability_tier === 'L3_CIRCUIT_DRAWING'),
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
            <Segmented
              size="small"
              value={reviewMode}
              onChange={(v) => onChangeReviewMode(v as ReviewMode)}
              options={[
                { label: '整卷复核', value: 'paper' },
                { label: '画图题对照', value: 'diagram' },
              ]}
            />
          )}

          {reviewMode === 'diagram' && l3Grades.length > 1 && (
            <Select
              aria-label="切换画图题"
              size="small"
              value={l3Idx}
              onChange={(v: number) => setL3Idx(v)}
              style={{ minWidth: 220 }}
              options={l3Grades.map((g, i) => ({
                value: i,
                label: `${g.question_no} · ${g.question_title}`,
              }))}
            />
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
          <Card
            bordered
            style={{ borderRadius: 14 }}
            bodyStyle={{ padding: 0, display: 'flex', flexDirection: 'column', minHeight: 0 }}
            className="!flex !min-h-0 !flex-col overflow-hidden"
          >
            <div className="shrink-0 border-b border-slate-200 p-3">
              <div className="mb-2 text-sm font-semibold text-slate-800">
                复核队列 ({filteredQueue.length})
              </div>
              <Segmented
                block
                size="small"
                value={queueFilter}
                onChange={(v) => setQueueFilter(v as QueueFilter)}
                options={[
                  { label: '全部', value: 'all' },
                  { label: '待复核', value: 'pending' },
                  { label: '已确认', value: 'confirmed' },
                ]}
              />
            </div>

            <div className="flex-1 space-y-2 overflow-y-auto p-3">
              {filteredQueue.length === 0 ? (
                <div className="py-8 text-center text-sm text-slate-400">暂无匹配学生</div>
              ) : (
                filteredQueue.map(({ item: s, originalIdx }) => {
                  const selected = originalIdx === safeIdx;
                  const confirmed = s.review_status === 'teacher_confirmed';
                  return (
                    <Button
                      key={s.id}
                      block
                      type="text"
                      onClick={() => onSelectReviewIdx(originalIdx)}
                      className={`!h-auto !justify-start !rounded-xl !border !p-3 !text-left ${
                        selected
                          ? '!border-indigo-600 !bg-indigo-50/70'
                          : '!border-slate-200 !bg-white hover:!bg-slate-50'
                      }`}
                    >
                      <div className="w-full">
                        <div className="flex items-center justify-between gap-2 text-sm font-semibold text-slate-900">
                          <span className="truncate">{s.student_name}</span>
                          <span className={confirmed ? 'text-emerald-700' : 'text-amber-700'}>
                            {confirmed ? `${s.final_total} 分` : `${s.ai_draft_total} 分`}
                          </span>
                        </div>
                        <div className="mt-1 flex items-center justify-between gap-2 text-xs text-slate-500">
                          <span className="truncate">{s.student_no}</span>
                          <Tag color={confirmed ? 'success' : 'warning'} className="!mr-0">
                            {confirmed ? '已确认' : '待复核'}
                          </Tag>
                        </div>
                      </div>
                    </Button>
                  );
                })
              )}
            </div>
          </Card>

          {/* 中栏：学生答卷原图 / OCR 视图 */}
          <Card
            bordered
            style={{ borderRadius: 14 }}
            bodyStyle={{ padding: 0, display: 'flex', flexDirection: 'column', minHeight: 0 }}
            className="!flex !min-h-0 !flex-col overflow-hidden"
          >
            <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-slate-200 px-4 py-3">
              <h2 className="text-base font-semibold text-slate-900">
                {currentSub.student_name} ({currentSub.student_no})
              </h2>

              <div className="flex flex-wrap items-center gap-2">
                {currentSub.pages.length > 1 && centerView === 'image' && (
                  <div className="flex items-center gap-1">
                    {currentSub.pages.map((p, idx) => (
                      <Button
                        key={p.asset_id}
                        size="small"
                        type={idx === pageIdx ? 'primary' : 'default'}
                        onClick={() => setPageIdx(idx)}
                      >
                        第 {idx + 1} 页
                      </Button>
                    ))}
                  </div>
                )}

                {centerView === 'image' && activePage && (
                  <div className="flex items-center rounded-xl border border-slate-300 bg-white text-xs">
                    <Button size="small" type="text" aria-label="缩小" onClick={() => setZoom((z) => Math.max(50, z - 25))}>
                      -
                    </Button>
                    <Button size="small" type="text" className="font-medium" onClick={() => setZoom(100)}>
                      {zoom}%
                    </Button>
                    <Button size="small" type="text" aria-label="放大" onClick={() => setZoom((z) => Math.min(250, z + 25))}>
                      +
                    </Button>
                    <Button
                      size="small"
                      type="link"
                      href={activePage.archive_url || activePage.preview_url}
                      target="_blank"
                    >
                      原图
                    </Button>
                  </div>
                )}

                <Segmented
                  size="small"
                  value={centerView}
                  onChange={(v) => setCenterView(v as CenterView)}
                  options={[
                    { label: '答卷图', value: 'image' },
                    { label: 'OCR 原文', value: 'ocr' },
                  ]}
                />
              </div>
            </div>

            <div className="flex-1 overflow-auto bg-slate-100/70 p-4">
              {centerView === 'image' && activePage?.preview_url ? (
                <div className="flex justify-center">
                  <img
                    src={activePage.preview_url}
                    alt={`${currentSub.student_name} 答卷第 ${pageIdx + 1} 页`}
                    style={{ width: `${zoom}%` }}
                    className="max-w-none rounded-xl border border-slate-200 bg-white shadow-sm"
                  />
                </div>
              ) : (
                <div className="space-y-3">
                  {currentSub.question_grades.map((g) => (
                    <Card key={g.id} bordered style={{ borderRadius: 12 }} bodyStyle={{ padding: 16 }}>
                      <div className="mb-2 text-sm font-semibold text-slate-900">
                        {g.question_no} · {g.question_title}
                      </div>
                      <pre className="whitespace-pre-wrap font-mono text-sm leading-relaxed text-slate-700">
                        {g.extracted_content_json.ocr_text || '暂无 OCR 识别文本'}
                      </pre>
                      {(() => {
                        const std = detail?.questions.find((x) => x.id === g.question_id)?.standard_answer;
                        return std ? (
                          <div className="mt-2 rounded-lg border border-indigo-200 bg-indigo-50/60 px-3 py-2">
                            <div className="text-xs font-semibold text-indigo-700">标准答案</div>
                            <pre className="whitespace-pre-wrap font-mono text-xs leading-relaxed text-slate-700">{std}</pre>
                          </div>
                        ) : null;
                      })()}
                    </Card>
                  ))}
                </div>
              )}
            </div>
          </Card>

          {/* 右栏：逐题打分与粘性确认栏 */}
          <Card
            bordered
            style={{ borderRadius: 14 }}
            bodyStyle={{ padding: 0, display: 'flex', flexDirection: 'column', minHeight: 0 }}
            className="!flex !min-h-0 !flex-col overflow-hidden"
          >
            <div className="flex-1 space-y-3 overflow-y-auto p-4">
              {currentSub.question_grades.map((g) => (
                <div
                  key={g.id}
                  className={`rounded-2xl border p-4 ${
                    g.needs_attention ? 'border-amber-300 bg-amber-50/40' : 'border-slate-200 bg-slate-50/60'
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
                      <Input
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
                        className="!w-20 text-center font-semibold"
                      />
                      <span className="text-slate-500">/ {g.max_score}</span>
                    </div>
                  </div>

                  {g.feedback && <p className="mt-2 text-sm leading-relaxed text-slate-600">{g.feedback}</p>}

                  {g.capability_tier === 'L3_CIRCUIT_DRAWING' && (
                    <div className="mt-2.5">
                      <Button
                        size="small"
                        type="primary"
                        ghost
                        onClick={() => {
                          const found = l3Grades.findIndex((item) => item.question_id === g.question_id);
                          if (found >= 0) setL3Idx(found);
                          onChangeReviewMode('diagram');
                        }}
                      >
                        打开双图对照与清单
                      </Button>
                    </div>
                  )}

                  {/* L2 竖式逐位验算表（可横向滚动） */}
                  {g.verifier_diff_json?.step_diffs && g.verifier_diff_json.step_diffs.length > 0 && (
                    <div className="mt-3 overflow-x-auto rounded-xl border border-amber-200 bg-white">
                      <Table
                        rowKey="step"
                        size="small"
                        pagination={false}
                        columns={stepDiffColumns}
                        dataSource={g.verifier_diff_json.step_diffs}
                        className="min-w-[420px] font-mono text-xs"
                        rowClassName={(st) => (st.status === 'independent_error' ? 'bg-rose-50/70' : '')}
                      />
                    </div>
                  )}
                </div>
              ))}

              <div className="pt-1">
                <label htmlFor="teacher-comment-input" className="mb-1.5 block text-sm font-medium text-slate-700">
                  教师评语
                </label>
                <Input.TextArea
                  id="teacher-comment-input"
                  rows={2}
                  maxLength={2000}
                  value={teacherComment}
                  onChange={(e) => onTeacherCommentChange(e.target.value)}
                  placeholder="可选：填写订正建议或评分说明"
                />
              </div>
            </div>

            {/* 粘性底部确认栏 */}
            <div className="flex shrink-0 flex-col gap-1.5 border-t border-slate-200 bg-white px-4 py-3">
              {isPendingOcr && <p className="text-xs text-amber-700">请先在收图页执行批量初评后再终审</p>}
              <div className="flex items-center justify-between">
                <div className="text-sm text-slate-700">
                  终审总分：
                  <strong className="text-lg font-bold text-indigo-700">{currentTotal}</strong> /{' '}
                  {detail.total_score}
                </div>
                <Button
                  type="primary"
                  onClick={() => void onConfirmCurrent()}
                  disabled={busy || !canConfirm}
                  loading={busy}
                  style={{ background: canConfirm ? '#059669' : undefined }}
                >
                  确认终审并切换下一份
                </Button>
              </div>
            </div>
          </Card>
        </div>
      ) : (
        /* L3 画图题双图对照模式 */
        <div className="grid min-h-0 flex-1 grid-cols-1 gap-4 overflow-hidden p-4 lg:grid-cols-[1fr_1fr_380px]">
          <Card
            bordered
            style={{ borderRadius: 14 }}
            bodyStyle={{ padding: 0, display: 'flex', flexDirection: 'column', minHeight: 0 }}
            className="!flex !min-h-0 !flex-col overflow-hidden"
            title={`标准参考图${activeL3Grade ? ` · ${activeL3Grade.question_no}` : ''}`}
          >
            <div className="flex-1 overflow-auto p-4">
              {activeL3Grade?.reference_image_url ? (
                <img
                  src={activeL3Grade.reference_image_url}
                  alt="标准参考图"
                  className="w-full rounded-xl border border-slate-200 object-contain"
                />
              ) : (
                <Empty
                  image={Empty.PRESENTED_IMAGE_SIMPLE}
                  description="暂未上传标准参考图，可在「题目与标准」页面上传。"
                />
              )}
            </div>
          </Card>

          <Card
            bordered
            style={{ borderRadius: 14 }}
            bodyStyle={{ padding: 0, display: 'flex', flexDirection: 'column', minHeight: 0 }}
            className="!flex !min-h-0 !flex-col overflow-hidden"
            title={`学生手绘图 · ${currentSub.student_name}`}
          >
            <div className="flex-1 overflow-auto p-4">
              {activeL3Grade?.cropped_diagram_url ? (
                <img
                  src={activeL3Grade.cropped_diagram_url}
                  alt="学生手绘图"
                  className="w-full rounded-xl border border-slate-200 object-contain"
                />
              ) : (
                <div className="rounded-xl border border-slate-200 bg-slate-50 p-4 font-mono text-sm text-slate-700">
                  {activeL3Grade?.extracted_content_json.ocr_text || '暂无裁切图像'}
                </div>
              )}
            </div>
          </Card>

          <Card
            bordered
            style={{ borderRadius: 14 }}
            bodyStyle={{ padding: 0, display: 'flex', flexDirection: 'column', minHeight: 0 }}
            className="!flex !min-h-0 !flex-col overflow-hidden"
            title="采分核查清单"
          >
            <div className="flex-1 space-y-2.5 overflow-y-auto p-4">
              {activeL3Grade &&
                (checklistEdits[activeL3Grade.question_id] || []).map((item) => (
                  <div
                    key={item.id}
                    className={`flex items-start gap-2.5 rounded-xl border p-3 text-sm transition ${
                      item.checked
                        ? 'border-emerald-300 bg-emerald-50/60'
                        : 'border-slate-200 bg-white'
                    }`}
                  >
                    <Checkbox
                      checked={item.checked}
                      onChange={() =>
                        onToggleL3Check(activeL3Grade.question_id, item.id, activeL3Grade.max_score)
                      }
                      className="mt-1"
                    />
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center justify-between gap-2 font-semibold text-slate-900">
                        <span>{item.label}</span>
                        <span className="shrink-0 text-indigo-700">+{item.points} 分</span>
                      </div>
                      <div className="mt-0.5 text-xs text-slate-600">{item.reason || item.desc}</div>
                    </div>
                  </div>
                ))}
            </div>
            {activeL3Grade && (
              <div className="flex shrink-0 items-center justify-between border-t border-slate-200 bg-white px-4 py-3">
                <span className="text-sm font-semibold text-slate-900">
                  本题得分：{scoreEdits[activeL3Grade.question_id] ?? activeL3Grade.final_score} /{' '}
                  {activeL3Grade.max_score}
                </span>
                <Button type="primary" onClick={() => onChangeReviewMode('paper')}>
                  返回整卷复核
                </Button>
              </div>
            )}
          </Card>
        </div>
      )}
    </div>
  );
}
