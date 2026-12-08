import React, { useEffect, useState } from 'react';
import {
  AssignmentDetail,
  ChecklistItemDraft,
  QuestionItem,
  QuestionPayload,
} from '../api/client';
import { EmptyState } from '../components/EmptyState';
import { TIER_OPTIONS, getTierLabel } from '../types';

interface RubricPageProps {
  detail: AssignmentDetail | null;
  selectedQuestionIdx: number;
  onSelectQuestionIdx: (idx: number) => void;
  busy: boolean;
  onCreateQuestion: (payload: QuestionPayload) => Promise<boolean>;
  onUpdateQuestion: (questionId: number, payload: QuestionPayload) => Promise<void>;
  onDeleteQuestion: (questionId: number, title: string) => Promise<void>;
  onReverseRubric: (question: QuestionItem, file: File) => Promise<void>;
  onGoOverview: () => void;
}

interface QuestionFormState {
  order_index: number;
  question_no: string;
  title: string;
  capability_tier: string;
  max_score: string;
  reference_image_id: number | null;
  diagram_as_scoring_point: boolean;
  verifier_plugin: string | null;
  verifier_params_json: Record<string, unknown>;
  checklist_items_json: ChecklistItemDraft[];
  custom_prompt: string;
}

function questionToForm(q: QuestionItem): QuestionFormState {
  return {
    order_index: q.order_index,
    question_no: q.question_no,
    title: q.title,
    capability_tier: q.capability_tier,
    max_score: String(q.max_score),
    reference_image_id: q.reference_image_id,
    diagram_as_scoring_point: q.diagram_as_scoring_point,
    verifier_plugin: q.verifier_plugin,
    verifier_params_json: q.verifier_params_json || {},
    checklist_items_json: (q.checklist_items_json || []).map((item) => ({ ...item })),
    custom_prompt: q.custom_prompt || '',
  };
}

function makeBlankForm(nextIndex: number): QuestionFormState {
  return {
    order_index: nextIndex,
    question_no: `第 ${nextIndex} 题`,
    title: '',
    capability_tier: 'L1_TEXT',
    max_score: '20',
    reference_image_id: null,
    diagram_as_scoring_point: false,
    verifier_plugin: null,
    verifier_params_json: {},
    checklist_items_json: [],
    custom_prompt: '',
  };
}

export function RubricPage({
  detail,
  selectedQuestionIdx,
  onSelectQuestionIdx,
  busy,
  onCreateQuestion,
  onUpdateQuestion,
  onDeleteQuestion,
  onReverseRubric,
  onGoOverview,
}: RubricPageProps): React.ReactElement {
  const [creatingNew, setCreatingNew] = useState(false);
  const [form, setForm] = useState<QuestionFormState | null>(null);
  const [formError, setFormError] = useState('');

  const safeQuestionIdx = detail
    ? Math.min(selectedQuestionIdx, Math.max(0, detail.questions.length - 1))
    : 0;
  const activeQuestion = detail ? (detail.questions[safeQuestionIdx] ?? null) : null;

  useEffect(() => {
    setCreatingNew(false);
    setFormError('');
  }, [detail?.id]);

  useEffect(() => {
    if (!detail) {
      setForm(null);
      setCreatingNew(false);
      return;
    }
    if (creatingNew) return;
    if (activeQuestion) {
      setForm(questionToForm(activeQuestion));
    } else {
      setForm(null);
    }
  }, [detail, activeQuestion, creatingNew]);

  if (!detail) {
    return (
      <EmptyState
        title="尚未选择作业任务"
        description="请先在任务总览中新建或选择一个作业任务，再配置题目与评分标准。"
        actionLabel="前往任务总览"
        onAction={onGoOverview}
      />
    );
  }

  const handleStartNew = () => {
    setCreatingNew(true);
    setFormError('');
    setForm(makeBlankForm(detail.questions.length + 1));
  };

  const handleSelectExisting = (idx: number) => {
    setCreatingNew(false);
    setFormError('');
    onSelectQuestionIdx(idx);
  };

  const handleAddChecklistItem = () => {
    if (!form) return;
    const nextIdx = form.checklist_items_json.length + 1;
    setForm({
      ...form,
      checklist_items_json: [
        ...form.checklist_items_json,
        {
          id: `item_${Date.now()}_${nextIdx}`,
          label: `采分点 ${nextIdx}`,
          desc: '',
          points: 5,
          mode: 'human_visual',
        },
      ],
    });
  };

  const handleUpdateChecklistItem = (
    idx: number,
    patch: Partial<ChecklistItemDraft>,
  ) => {
    if (!form) return;
    const next = form.checklist_items_json.map((item, i) =>
      i === idx ? { ...item, ...patch } : item,
    );
    setForm({ ...form, checklist_items_json: next });
  };

  const handleRemoveChecklistItem = (idx: number) => {
    if (!form) return;
    setForm({
      ...form,
      checklist_items_json: form.checklist_items_json.filter((_, i) => i !== idx),
    });
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!form) return;
    const qNo = form.question_no.trim();
    const qTitle = form.title.trim();
    const maxScore = Number(form.max_score);
    if (!qNo || !qTitle) {
      setFormError('题号与题目标题不能为空');
      return;
    }
    if (!Number.isFinite(maxScore) || maxScore <= 0 || maxScore > 1000) {
      setFormError('满分需在 1 ~ 1000 之间');
      return;
    }
    setFormError('');
    const payload: QuestionPayload = {
      order_index: form.order_index,
      question_no: qNo,
      title: qTitle,
      capability_tier: form.capability_tier,
      max_score: maxScore,
      reference_image_id: form.reference_image_id,
      diagram_as_scoring_point: form.diagram_as_scoring_point,
      verifier_plugin: form.verifier_plugin,
      verifier_params_json: form.verifier_params_json,
      checklist_items_json: form.checklist_items_json,
      custom_prompt: form.custom_prompt,
    };
    if (creatingNew) {
      const ok = await onCreateQuestion(payload);
      if (ok) {
        setCreatingNew(false);
      }
    } else if (activeQuestion) {
      await onUpdateQuestion(activeQuestion.id, payload);
    }
  };

  return (
    <div className="flex flex-col gap-5 lg:flex-row lg:items-start">
      {/* 左侧题目列表 */}
      <div className="w-full shrink-0 rounded-xl border border-slate-200 bg-white p-4 lg:w-72">
        <div className="mb-3 flex items-center justify-between">
          <h2 className="text-sm font-semibold text-slate-900">
            题目列表 ({detail.questions.length})
          </h2>
          <button
            type="button"
            disabled={busy}
            onClick={handleStartNew}
            className="rounded-lg bg-indigo-600 px-2.5 py-1.5 text-xs font-medium text-white hover:bg-indigo-700 disabled:opacity-50"
          >
            + 新增题目
          </button>
        </div>

        {detail.questions.length === 0 ? (
          <div className="rounded-lg border border-dashed border-slate-200 p-4 text-center text-sm text-slate-500">
            暂无题目，请点击上方「+ 新增题目」
          </div>
        ) : (
          <div className="space-y-2">
            {detail.questions.map((q, idx) => {
              const selected = !creatingNew && idx === safeQuestionIdx;
              return (
                <div
                  key={q.id}
                  className={`rounded-lg border transition ${
                    selected
                      ? 'border-indigo-600 bg-indigo-50/70'
                      : 'border-slate-200 bg-white hover:bg-slate-50'
                  }`}
                >
                  <button
                    type="button"
                    onClick={() => handleSelectExisting(idx)}
                    className={`w-full p-3 text-left ${
                      selected ? 'border-indigo-600' : ''
                    }`}
                  >
                    <div className="flex items-center justify-between text-sm font-semibold text-slate-900">
                      <span>{q.question_no}</span>
                      <span className="text-indigo-700">{q.max_score} 分</span>
                    </div>
                    <div className="mt-1 text-sm text-slate-600">{q.title}</div>
                    <div className="mt-1.5 flex items-center justify-between">
                      <span className="rounded bg-slate-100 px-2 py-0.5 text-xs text-slate-600">
                        {getTierLabel(q.capability_tier)}
                      </span>
                    </div>
                  </button>
                  <div className="flex justify-end border-t border-slate-100 px-3 py-1.5">
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() => void onDeleteQuestion(q.id, q.title)}
                      className="text-xs font-medium text-rose-600 hover:text-rose-700 disabled:opacity-50"
                    >
                      删除题目
                    </button>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>

      {/* 右侧完整题目编辑器 */}
      <div className="min-w-0 flex-1 rounded-xl border border-slate-200 bg-white p-6">
        {!form ? (
          <EmptyState
            title="请选择或新增一道题目"
            description="选中左侧题目以编辑评分标准与采分核查清单，或点击新增题目。"
            actionLabel="+ 新增题目"
            onAction={handleStartNew}
          />
        ) : (
          <form onSubmit={(e) => void handleSave(e)} className="space-y-6">
            <div className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-200 pb-4">
              <div>
                <h2 className="text-base font-semibold text-slate-900">
                  {creatingNew ? '新增题目' : `${activeQuestion?.question_no} · ${activeQuestion?.title}`}
                </h2>
                <p className="mt-0.5 text-sm text-slate-500">
                  配置题型分级、评分说明、标准参考图及采分核查清单
                </p>
              </div>
              <div className="flex items-center gap-2">
                {creatingNew && (
                  <button
                    type="button"
                    onClick={() => {
                      setCreatingNew(false);
                      setFormError('');
                    }}
                    className="rounded-lg border border-slate-300 bg-white px-3.5 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50"
                  >
                    取消
                  </button>
                )}
                <button
                  type="submit"
                  disabled={busy}
                  className="rounded-lg bg-indigo-600 px-4 py-2 text-sm font-medium text-white hover:bg-indigo-700 disabled:opacity-50"
                >
                  {creatingNew ? '创建题目' : '保存修改'}
                </button>
              </div>
            </div>

            {formError && (
              <div className="rounded-lg border border-rose-200 bg-rose-50 px-4 py-2.5 text-sm text-rose-700">
                {formError}
              </div>
            )}

            {/* 基础信息 */}
            <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-4">
              <div>
                <label className="mb-1 block text-sm font-medium text-slate-700">题号</label>
                <input
                  value={form.question_no}
                  onChange={(e) => setForm({ ...form, question_no: e.target.value })}
                  className="w-full rounded-lg border border-slate-300 px-3 py-2 text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
                  required
                />
              </div>
              <div className="md:col-span-2">
                <label className="mb-1 block text-sm font-medium text-slate-700">题目标题</label>
                <input
                  value={form.title}
                  onChange={(e) => setForm({ ...form, title: e.target.value })}
                  placeholder="例如：Cache 直接映射地址结构与容量计算"
                  className="w-full rounded-lg border border-slate-300 px-3 py-2 text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
                  required
                />
              </div>
              <div>
                <label className="mb-1 block text-sm font-medium text-slate-700">满分</label>
                <input
                  type="number"
                  min={1}
                  max={1000}
                  step="0.5"
                  value={form.max_score}
                  onChange={(e) => setForm({ ...form, max_score: e.target.value })}
                  className="w-full rounded-lg border border-slate-300 px-3 py-2 text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
                  required
                />
              </div>
            </div>

            <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
              <div>
                <label className="mb-1 block text-sm font-medium text-slate-700">题型分级</label>
                <select
                  value={form.capability_tier}
                  onChange={(e) => setForm({ ...form, capability_tier: e.target.value })}
                  className="w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
                >
                  {TIER_OPTIONS.map((opt) => (
                    <option key={opt.value} value={opt.value}>
                      {opt.label}
                    </option>
                  ))}
                </select>
              </div>
              <div className="flex items-end pb-2">
                <label className="flex cursor-pointer items-center gap-2.5 text-sm font-medium text-slate-700">
                  <input
                    type="checkbox"
                    checked={form.diagram_as_scoring_point}
                    onChange={(e) =>
                      setForm({ ...form, diagram_as_scoring_point: e.target.checked })
                    }
                    className="h-4 w-4 rounded border-slate-300 text-indigo-600 focus:ring-indigo-500"
                  />
                  将图示 / 过程步骤作为采分点
                </label>
              </div>
            </div>

            {/* 自定义评分说明 */}
            <div>
              <label className="mb-1 block text-sm font-medium text-slate-700">
                自定义评分说明
              </label>
              <textarea
                rows={3}
                value={form.custom_prompt}
                onChange={(e) => setForm({ ...form, custom_prompt: e.target.value })}
                placeholder="可选：补充等效表达容错规则、扣分细则或参考答案要点"
                className="w-full rounded-lg border border-slate-300 px-3 py-2 text-sm focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500"
              />
            </div>

            {/* 标准参考图上传与预览 */}
            {!creatingNew && activeQuestion && (
              <div className="rounded-xl border border-slate-200 bg-slate-50 p-4">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div>
                    <h3 className="text-sm font-semibold text-slate-900">标准参考图</h3>
                    <p className="text-xs text-slate-500">
                      上传参考图后将自动生成采分核查清单，并用于人工复核对照
                    </p>
                  </div>
                  <label className="cursor-pointer rounded-lg border border-indigo-200 bg-indigo-50 px-3.5 py-2 text-sm font-medium text-indigo-700 hover:bg-indigo-100">
                    上传参考图并生成清单
                    <input
                      type="file"
                      accept="image/*"
                      disabled={busy}
                      className="hidden"
                      onChange={(e) => {
                        const picked = e.target.files?.[0] ?? null;
                        e.target.value = '';
                        if (picked) {
                          void onReverseRubric(activeQuestion, picked);
                        }
                      }}
                    />
                  </label>
                </div>
                {activeQuestion.reference_image_url && (
                  <div className="mt-4 flex justify-center rounded-lg border border-slate-200 bg-white p-3">
                    <img
                      src={activeQuestion.reference_image_url}
                      alt="本题标准参考图"
                      className="max-h-[420px] w-auto rounded object-contain"
                    />
                  </div>
                )}
              </div>
            )}

            {/* 采分核查清单 */}
            <div>
              <div className="mb-3 flex items-center justify-between">
                <div>
                  <h3 className="text-sm font-semibold text-slate-900">
                    采分核查清单 ({form.checklist_items_json.length})
                  </h3>
                  <p className="text-xs text-slate-500">支持增删改各项采分要点及分值</p>
                </div>
                <button
                  type="button"
                  onClick={handleAddChecklistItem}
                  className="rounded-lg border border-slate-300 bg-white px-3 py-1.5 text-sm font-medium text-slate-700 hover:bg-slate-50"
                >
                  + 添加采分点
                </button>
              </div>

              {form.checklist_items_json.length === 0 ? (
                <div className="rounded-lg border border-dashed border-slate-200 p-5 text-center text-sm text-slate-500">
                  暂无采分核查项，可手动添加或上传标准参考图自动生成。
                </div>
              ) : (
                <div className="space-y-2.5">
                  {form.checklist_items_json.map((item, idx) => (
                    <div
                      key={item.id || idx}
                      className="grid grid-cols-1 gap-2.5 rounded-lg border border-slate-200 bg-slate-50 p-3 md:grid-cols-[1.2fr_2fr_90px_148px_auto] md:items-center"
                    >
                      <input
                        value={item.label}
                        onChange={(e) => handleUpdateChecklistItem(idx, { label: e.target.value })}
                        placeholder="采分点名称"
                        className="rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-sm"
                      />
                      <input
                        value={item.desc}
                        onChange={(e) => handleUpdateChecklistItem(idx, { desc: e.target.value })}
                        placeholder="判定说明"
                        className="rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-sm"
                      />
                      <input
                        type="number"
                        min={0}
                        max={1000}
                        step="0.5"
                        value={item.points}
                        onChange={(e) =>
                          handleUpdateChecklistItem(idx, { points: Number(e.target.value) || 0 })
                        }
                        aria-label="分值"
                        className="rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-sm"
                      />
                      <select
                        value={item.mode}
                        onChange={(e) => handleUpdateChecklistItem(idx, { mode: e.target.value })}
                        aria-label="核查方式"
                        className="rounded-md border border-slate-300 bg-white px-2 py-1.5 text-sm"
                      >
                        <option value="ai_precheck">AI 预检</option>
                        <option value="human_visual">人工目视核查</option>
                        <option value="code_verify">代码确定性验算</option>
                        <option value="l1_semantic">语义要点核查</option>
                      </select>
                      <button
                        type="button"
                        onClick={() => handleRemoveChecklistItem(idx)}
                        className="rounded-md px-2 py-1.5 text-xs font-medium text-rose-600 hover:bg-rose-50"
                      >
                        删除
                      </button>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </form>
        )}
      </div>
    </div>
  );
}
