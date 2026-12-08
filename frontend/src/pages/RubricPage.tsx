import React, { useEffect, useMemo, useState } from 'react';
import {
  Button,
  Card,
  Empty,
  Input,
  InputNumber,
  Popconfirm,
  Select,
  Switch,
  Upload,
} from 'antd';
import { UploadOutlined, PlusOutlined, DeleteOutlined, ThunderboltOutlined } from '@ant-design/icons';
import type {
  AssignmentDetail,
  ChecklistItemDraft,
  QuestionItem,
  QuestionPayload,
  RubricAnalyzePayload,
  RubricAnalyzeResult,
} from '../api/client';
import { EmptyState } from '../components/EmptyState';
import { TIER_OPTIONS, getTierLabel } from '../types';

/** 常见满分预设与「自定义」哨兵值：优先下拉选择，特殊情况再手动输入。 */
const MAX_SCORE_PRESETS = [5, 10, 15, 20, 25, 30];
const CUSTOM = '__custom__';

interface RubricPageProps {
  detail: AssignmentDetail | null;
  selectedQuestionIdx: number;
  onSelectQuestionIdx: (idx: number) => void;
  busy: boolean;
  onCreateQuestion: (payload: QuestionPayload) => Promise<boolean>;
  onUpdateQuestion: (questionId: number, payload: QuestionPayload) => Promise<void>;
  onDeleteQuestion: (questionId: number, title: string) => Promise<void>;
  onReverseRubric: (
    question: QuestionItem,
    file: File,
    overrides?: Partial<QuestionPayload>,
  ) => Promise<void>;
  onAnalyzeRubric: (payload: RubricAnalyzePayload) => Promise<RubricAnalyzeResult | null>;
  onClearReferenceImage: (question: QuestionItem) => Promise<void>;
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
  standard_answer: string;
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
    standard_answer: q.standard_answer || '',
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
    standard_answer: '',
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
  onAnalyzeRubric,
  onClearReferenceImage,
  onGoOverview,
}: RubricPageProps): React.ReactElement {
  const [creatingNew, setCreatingNew] = useState(false);
  const [form, setForm] = useState<QuestionFormState | null>(null);
  const [formError, setFormError] = useState('');
  const [analyzing, setAnalyzing] = useState(false);
  const [analyzeNote, setAnalyzeNote] = useState('');
  // 「自定义」下拉模式：显式选过之后保持手写输入，
  // 不因为输入的数值恰好等于某个预置项（如 10 分）就自动跳回下拉。
  const [customScoreMode, setCustomScoreMode] = useState(false);
  const [customQuestionNoMode, setCustomQuestionNoMode] = useState(false);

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
    setAnalyzeNote('');
    if (activeQuestion) {
      const next = questionToForm(activeQuestion);
      setForm(next);
      setCustomScoreMode(!MAX_SCORE_PRESETS.map(String).includes(next.max_score));
      const count = Math.max(detail.questions.length + 1, 12);
      const candidates = Array.from({ length: count }, (_, i) => `第 ${i + 1} 题`);
      setCustomQuestionNoMode(!candidates.includes(next.question_no));
    } else {
      setForm(null);
      setCustomScoreMode(false);
      setCustomQuestionNoMode(false);
    }
  }, [detail, activeQuestion, creatingNew]);

  // 题号下拉候选：至少覆盖到「下一题」，保证新增题目时可直接选。
  const questionNoOptions = useMemo(() => {
    const count = Math.max((detail?.questions.length ?? 0) + 1, 12);
    return Array.from({ length: count }, (_, i) => {
      const no = `第 ${i + 1} 题`;
      return { value: no, label: no };
    });
  }, [detail?.questions.length]);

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
    const blank = makeBlankForm(detail.questions.length + 1);
    setForm(blank);
    setCustomScoreMode(!MAX_SCORE_PRESETS.map(String).includes(blank.max_score));
    setCustomQuestionNoMode(false);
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

  const handleUpdateChecklistItem = (idx: number, patch: Partial<ChecklistItemDraft>) => {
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

  // 一键删除：清空当前采分核查清单（纯本地表单操作，随「保存修改」生效）。
  const handleClearChecklist = () => {
    if (!form) return;
    setForm({ ...form, checklist_items_json: [] });
    setAnalyzeNote('');
  };

  // 一键 AI 分析采分点：题目/标准答案/（可选）参考图 → 推导清单回填编辑器（不落库，随保存生效）。
  const handleAnalyzeChecklist = async () => {
    if (!form || analyzing) return;
    const title = form.title.trim();
    const std = form.standard_answer.trim();
    if (!title && !std && !form.reference_image_id) {
      setFormError('请先填写题目标题或标准答案（或上传参考图），再点「AI 分析采分点」');
      return;
    }
    setFormError('');
    setAnalyzing(true);
    try {
      const res = await onAnalyzeRubric({
        question_no: form.question_no.trim(),
        title,
        capability_tier: form.capability_tier,
        max_score: Number(form.max_score) || 0,
        custom_prompt: form.custom_prompt,
        standard_answer: std,
        reference_image_id: form.reference_image_id,
        checklist_items_json: form.checklist_items_json,
      });
      if (res) {
        setForm((prev) =>
          prev ? { ...prev, checklist_items_json: res.checklist_items } : prev,
        );
        setAnalyzeNote(res.note);
      }
    } finally {
      setAnalyzing(false);
    }
  };

  const handleSave = async () => {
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
      standard_answer: form.standard_answer,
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
      {/* 左侧题目列表：题目多时列表内部滚动，卡片 sticky 跟随视口，不撑破布局 */}
      <Card
        bordered
        style={{ borderRadius: 14 }}
        className="w-full shrink-0 lg:sticky lg:top-20 lg:w-72"
        bodyStyle={{ padding: 16 }}
        title={<span>题目列表 ({detail.questions.length})</span>}
        extra={
          <Button size="small" type="primary" icon={<PlusOutlined />} disabled={busy} onClick={handleStartNew}>
            新增题目
          </Button>
        }
      >
        {detail.questions.length === 0 ? (
          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无题目，请点击上方「+ 新增题目」" />
        ) : (
          <div className="space-y-2 lg:max-h-[calc(100vh-12rem)] lg:overflow-y-auto lg:pr-1">
            {detail.questions.map((q, idx) => {
              const selected = !creatingNew && idx === safeQuestionIdx;
              return (
                <div
                  key={q.id}
                  className={`rounded-xl border transition ${
                    selected
                      ? 'border-indigo-600 bg-indigo-50/70'
                      : 'border-slate-200 bg-white hover:bg-slate-50'
                  }`}
                >
                  <Button
                    block
                    type="text"
                    onClick={() => handleSelectExisting(idx)}
                    className={`!h-auto !justify-start !px-3 !py-3 !text-left ${
                      selected ? 'border-indigo-600' : ''
                    }`}
                  >
                    <div className="w-full">
                      <div className="flex items-center justify-between text-sm font-semibold text-slate-900">
                        <span>{q.question_no}</span>
                        <span className="text-indigo-700">{q.max_score} 分</span>
                      </div>
                      <div className="mt-1 text-sm text-slate-600">{q.title}</div>
                      <div className="mt-1.5 flex items-center justify-between">
                        <span className="rounded-md bg-slate-100 px-2 py-0.5 text-xs text-slate-600">
                          {getTierLabel(q.capability_tier)}
                        </span>
                      </div>
                    </div>
                  </Button>
                  <div className="flex justify-end border-t border-slate-100 px-3 py-1.5">
                    <Button
                      type="text"
                      size="small"
                      danger
                      disabled={busy}
                      onClick={() => void onDeleteQuestion(q.id, q.title)}
                    >
                      删除题目
                    </Button>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </Card>

      {/* 右侧完整题目编辑器 */}
      <Card bordered style={{ borderRadius: 14 }} className="min-w-0 flex-1" bodyStyle={{ padding: 24 }}>
        {!form ? (
          <EmptyState
            title="请选择或新增一道题目"
            description="选中左侧题目以编辑评分标准与采分核查清单，或点击新增题目。"
            actionLabel="+ 新增题目"
            onAction={handleStartNew}
          />
        ) : (
          <div className="space-y-6">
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
                  <Button
                    onClick={() => {
                      setCreatingNew(false);
                      setFormError('');
                    }}
                  >
                    取消
                  </Button>
                )}
                <Button type="primary" loading={busy} onClick={() => void handleSave()}>
                  {creatingNew ? '创建题目' : '保存修改'}
                </Button>
              </div>
            </div>

            {formError && <p className="text-sm text-rose-600">{formError}</p>}

            {/* 基础信息 */}
            <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-4">
              <div>
                <label className="mb-1 block text-sm font-medium text-slate-700">题号</label>
                <Select
                  className="w-full"
                  value={customQuestionNoMode ? CUSTOM : form.question_no}
                  onChange={(v: string) => {
                    if (v === CUSTOM) {
                      setCustomQuestionNoMode(true);
                    } else {
                      setCustomQuestionNoMode(false);
                      setForm({ ...form, question_no: v });
                    }
                  }}
                  options={[
                    ...questionNoOptions,
                    { value: CUSTOM, label: '其他（手动输入）' },
                  ]}
                />
                {customQuestionNoMode && (
                  <Input
                    className="mt-2"
                    value={form.question_no}
                    onChange={(e) => setForm({ ...form, question_no: e.target.value })}
                    placeholder="请输入题号，如 第 1 题"
                    aria-label="自定义题号"
                  />
                )}
              </div>
              <div className="md:col-span-2">
                <label className="mb-1 block text-sm font-medium text-slate-700">题目标题</label>
                <Input
                  value={form.title}
                  onChange={(e) => setForm({ ...form, title: e.target.value })}
                  placeholder="例如：Cache 直接映射地址结构与容量计算"
                />
              </div>
              <div>
                <label className="mb-1 block text-sm font-medium text-slate-700">满分</label>
                <Select<number | string>
                  className="w-full"
                  value={customScoreMode ? CUSTOM : Number(form.max_score)}
                  onChange={(v) => {
                    if (v === CUSTOM) {
                      setCustomScoreMode(true);
                    } else {
                      setCustomScoreMode(false);
                      setForm({ ...form, max_score: String(v) });
                    }
                  }}
                  options={[
                    ...MAX_SCORE_PRESETS.map((s) => ({ value: s, label: `${s} 分` })),
                    { value: CUSTOM, label: '自定义' },
                  ]}
                />
                {customScoreMode ? (
                  <InputNumber
                    className="mt-2 w-full"
                    min={1}
                    max={1000}
                    step={0.5}
                    value={form.max_score === '' ? null : Number(form.max_score)}
                    onChange={(v) => setForm({ ...form, max_score: v === null ? '' : String(v) })}
                    aria-label="自定义满分"
                  />
                ) : null}
              </div>
            </div>

            <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
              <div>
                <label className="mb-1 block text-sm font-medium text-slate-700">题型分级</label>
                <Select
                  className="w-full"
                  value={form.capability_tier}
                  onChange={(v: string) => setForm({ ...form, capability_tier: v })}
                  options={TIER_OPTIONS.map((opt) => ({ value: opt.value, label: opt.label }))}
                />
              </div>
              <div className="flex items-center justify-between rounded-xl border border-slate-200 px-3 py-2 text-sm font-medium text-slate-700">
                <span>将图示 / 过程步骤作为采分点</span>
                <Switch
                  checked={form.diagram_as_scoring_point}
                  onChange={(checked) => setForm({ ...form, diagram_as_scoring_point: checked })}
                />
              </div>
            </div>

            {/* 自定义评分说明 */}
            <div>
              <label className="mb-1 block text-sm font-medium text-slate-700">自定义评分说明</label>
              <Input.TextArea
                rows={3}
                value={form.custom_prompt}
                onChange={(e) => setForm({ ...form, custom_prompt: e.target.value })}
                placeholder="可选：补充等效表达容错规则、扣分细则或参考答案要点"
              />
            </div>

            {/* 标准答案（选填，语义判分对照） */}
            <div>
              <label className="mb-1 block text-sm font-medium text-slate-700">标准答案（选填，语义判分对照）</label>
              <Input.TextArea
                rows={3}
                value={form.standard_answer}
                onChange={(e) => setForm({ ...form, standard_answer: e.target.value })}
                placeholder="教师手写的标准答案要点；LLM 语义精修对照与复核台展示。"
              />
            </div>

            {/* 标准参考图上传、替换与删除 */}
            {!creatingNew && activeQuestion && (
              <div className="rounded-xl border border-slate-200 bg-slate-50 p-4">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div>
                    <h3 className="text-sm font-semibold text-slate-900">标准参考图</h3>
                    <p className="text-xs text-slate-500">
                      {activeQuestion.reference_image_url
                        ? '可重新上传替换当前参考图，也可删除；采分核查清单与验算配置保持不变'
                        : '上传/替换参考图不会改动采分核查清单；点「AI 分析采分点」由参考图+题目+标准答案推导'}
                    </p>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <Upload
                      accept="image/*"
                      showUploadList={false}
                      disabled={busy}
                      beforeUpload={(file) => {
                        // 带上当前表单里尚未保存的编辑内容，避免上传参考图时被旧题目数据覆盖
                        void onReverseRubric(activeQuestion, file as File, {
                          order_index: form.order_index,
                          question_no: form.question_no.trim(),
                          title: form.title.trim(),
                          capability_tier: form.capability_tier,
                          max_score: Number(form.max_score),
                          diagram_as_scoring_point: form.diagram_as_scoring_point,
                          custom_prompt: form.custom_prompt,
                          standard_answer: form.standard_answer,
                          checklist_items_json: form.checklist_items_json,
                        });
                        return false;
                      }}
                    >
                      <Button icon={<UploadOutlined />} disabled={busy} type="primary" ghost>
                        {activeQuestion.reference_image_url ? '替换参考图' : '上传标准参考图'}
                      </Button>
                    </Upload>
                    {activeQuestion.reference_image_url && (
                      <Popconfirm
                        title="删除标准参考图"
                        description="删除后不会自动恢复，采分核查清单会保留。"
                        okText="删除"
                        cancelText="取消"
                        okButtonProps={{ danger: true }}
                        onConfirm={() => void onClearReferenceImage(activeQuestion)}
                      >
                        <Button danger icon={<DeleteOutlined />} disabled={busy}>
                          删除标准图
                        </Button>
                      </Popconfirm>
                    )}
                  </div>
                </div>
                {activeQuestion.reference_image_url && (
                  <div className="mt-4 flex justify-center rounded-xl border border-slate-200 bg-white p-3">
                    <img
                      src={activeQuestion.reference_image_url}
                      alt="本题标准参考图"
                      className="max-h-[420px] w-auto rounded-lg object-contain"
                    />
                  </div>
                )}
              </div>
            )}

            {/* 采分核查清单 */}
            <div>
              <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                <div className="min-w-0">
                  <h3 className="text-sm font-semibold text-slate-900">
                    采分核查清单 ({form.checklist_items_json.length})
                  </h3>
                  <p className="text-xs text-slate-500">
                    支持增删改各项采分要点及分值；或点「AI 分析采分点」由题目/标准答案/参考图一键推导
                  </p>
                  {analyzeNote && (
                    <p className="mt-1 text-xs font-medium text-indigo-700">{analyzeNote}</p>
                  )}
                </div>
                <div className="flex shrink-0 items-center gap-2">
                  <Button
                    icon={<ThunderboltOutlined />}
                    loading={analyzing}
                    disabled={busy}
                    onClick={() => void handleAnalyzeChecklist()}
                    title="由题目、标准答案与（已上传）标准参考图一键推导采分核查清单"
                  >
                    AI 分析采分点
                  </Button>
                  <Button icon={<PlusOutlined />} onClick={handleAddChecklistItem}>
                    添加采分点
                  </Button>
                  {form.checklist_items_json.length > 0 && (
                    <Popconfirm
                      title="一键删除全部采分点"
                      description="清空当前采分核查清单；可手动重新添加，或点「AI 分析采分点」一键推导。"
                      okText="删除"
                      cancelText="取消"
                      okButtonProps={{ danger: true }}
                      onConfirm={handleClearChecklist}
                    >
                      <Button danger icon={<DeleteOutlined />}>
                        一键删除
                      </Button>
                    </Popconfirm>
                  )}
                </div>
              </div>

              {form.checklist_items_json.length === 0 ? (
                <Empty
                  image={Empty.PRESENTED_IMAGE_SIMPLE}
                  description="暂无采分核查项，可手动添加，或点「AI 分析采分点」由题目/标准答案/参考图一键推导。"
                />
              ) : (
                <div className="space-y-2.5">
                  {form.checklist_items_json.map((item, idx) => (
                    <div
                      key={item.id || idx}
                      className="grid grid-cols-1 gap-2.5 rounded-xl border border-slate-200 bg-slate-50 p-3 md:grid-cols-[1.2fr_2fr_90px_148px_auto] md:items-center"
                    >
                      <Input
                        value={item.label}
                        onChange={(e) => handleUpdateChecklistItem(idx, { label: e.target.value })}
                        placeholder="采分点名称"
                      />
                      <Input
                        value={item.desc}
                        onChange={(e) => handleUpdateChecklistItem(idx, { desc: e.target.value })}
                        placeholder="判定说明"
                      />
                      <InputNumber
                        min={0}
                        max={1000}
                        step={0.5}
                        value={item.points}
                        onChange={(v) => handleUpdateChecklistItem(idx, { points: Number(v) || 0 })}
                        aria-label="分值"
                        className="w-full"
                      />
                      <Select
                        value={item.mode}
                        onChange={(v: string) => handleUpdateChecklistItem(idx, { mode: v })}
                        aria-label="核查方式"
                        options={[
                          { value: 'ai_precheck', label: 'AI 预检' },
                          { value: 'human_visual', label: '人工目视核查' },
                          { value: 'code_verify', label: '代码确定性验算' },
                          { value: 'l1_semantic', label: '语义要点核查' },
                        ]}
                      />
                      <Button
                        danger
                        type="text"
                        icon={<DeleteOutlined />}
                        onClick={() => handleRemoveChecklistItem(idx)}
                      >
                        删除
                      </Button>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>
        )}
      </Card>
    </div>
  );
}
