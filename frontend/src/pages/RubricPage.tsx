import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  Button,
  Card,
  Empty,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Progress,
  Select,
  Tag,
  Upload,
} from 'antd';
import { UploadOutlined, PlusOutlined, DeleteOutlined, ThunderboltOutlined } from '@ant-design/icons';
import {
  uploadHomeworkImage,
  type AssignmentDetail,
  type ChecklistItemDraft,
  type QuestionItem,
  type QuestionPayload,
  type RubricAnalyzePayload,
  type RubricAnalyzeResult,
} from '../api/client';
import { EmptyState } from '../components/EmptyState';
import { GlassButton } from '../components/liquid-glass';
import { Switch } from '../components/liquid-glass/controls/Switch';
import { TIER_OPTIONS, getTierLabel } from '../types';
import { slimImageBeforeUpload } from '../utils/imageSlimmer';
import {
  CO_QUESTION_TEMPLATES,
  CO_TYPE_OPTIONS,
  computeCachePreview,
  getAnalysisStrategyMeta,
  getCOTypeMeta,
  inferRecommendedPipeline,
  type COQuestionTemplate,
} from '../utils/coProfiles';

/** 常见满分预设与「自定义」哨兵值：优先下拉选择，特殊情况再手动输入。 */
const MAX_SCORE_PRESETS = [5, 10, 15, 20, 25, 30];
const CUSTOM = '__custom__';

const VALID_CHECKLIST_MODES = new Set(['ai_precheck', 'human_visual', 'code_verify', 'l1_semantic']);

function defaultChecklistMode(tier: string): string {
  switch (tier) {
    case 'L1_TEXT':
      return 'l1_semantic';
    case 'L1_DIAGRAM_CALC':
    case 'L2_BINARY_VERTICAL':
      return 'code_verify';
    case 'L3_CIRCUIT_DRAWING':
    default:
      return 'human_visual';
  }
}

function isVerifierCompatible(tier: string, plugin: string | null): boolean {
  if (!plugin) return true;
  if (tier === 'L1_DIAGRAM_CALC') {
    return (
      plugin === 'cache_direct_map' ||
      plugin === 'cache_set_assoc' ||
      plugin === 'memory_expansion' ||
      plugin === 'virtual_mem_paging' ||
      plugin === 'isa_addressing' ||
      plugin === 'ieee754_float' ||
      plugin === 'pipeline_perf'
    );
  }
  if (tier === 'L1_TEXT') {
    // 严格保持 cache_direct_map 在 L1_TEXT 下不兼容
    return (
      plugin === 'cache_set_assoc' ||
      plugin === 'memory_expansion' ||
      plugin === 'virtual_mem_paging' ||
      plugin === 'isa_addressing' ||
      plugin === 'ieee754_float' ||
      plugin === 'pipeline_perf'
    );
  }
  if (tier === 'L2_BINARY_VERTICAL') {
    return plugin === 'sign_mag_mul' || plugin === 'booth_mul' || plugin === 'restoring_div';
  }
  return false;
}

/** 判断指定计组细分题型是否与目标能力分级兼容，切换分级时用于清理过期标签。 */
function isCOTypeCompatibleWithTier(tier: string, coType: string): boolean {
  const key = coType.trim().toLowerCase();
  if (!key) return true;
  if (tier === 'L2_BINARY_VERTICAL') {
    return key === 'binary_vertical';
  }
  if (tier === 'L3_CIRCUIT_DRAWING') {
    return (
      key === 'circuit_timing' ||
      key === 'memory_expansion' ||
      key === 'datapath_control' ||
      key === 'general'
    );
  }
  if (tier === 'L1_TEXT') {
    return key !== 'binary_vertical' && key !== 'circuit_timing';
  }
  if (tier === 'L1_DIAGRAM_CALC') {
    return key !== 'binary_vertical';
  }
  return true;
}

/** 规范化提交保存前的验算器参数键名（将旧键名无损迁移为后端规范字段）。 */
function normalizeVerifierParamsForSave(
  plugin: string | null,
  params: Record<string, unknown>,
): Record<string, unknown> {
  if (!plugin) return {};
  const next = { ...(params || {}) };
  if (plugin === 'cache_set_assoc') {
    if (next.block_size_bytes === undefined && next.block_bytes !== undefined) {
      next.block_size_bytes = next.block_bytes;
    }
    if (next.cache_data_bytes === undefined && next.cache_bytes !== undefined) {
      next.cache_data_bytes = next.cache_bytes;
    }
    delete next.block_bytes;
    delete next.cache_bytes;
  } else if (plugin === 'memory_expansion') {
    if (next.target_word_bits === undefined && next.target_bits !== undefined) {
      next.target_word_bits = next.target_bits;
    }
    if (next.chip_word_bits === undefined && next.chip_bits !== undefined) {
      next.chip_word_bits = next.chip_bits;
    }
    if (next.base_address === undefined && next.base_addr_hex !== undefined) {
      next.base_address = next.base_addr_hex;
    }
    delete next.target_bits;
    delete next.chip_bits;
    delete next.base_addr_hex;
  }
  return next;
}

const VERIFIER_OPTIONS_BY_TIER: Record<string, Array<{ value: string; label: string }>> = {
  L1_TEXT: [
    { value: '', label: '不使用验算器（仅语义判分）' },
    { value: 'cache_set_assoc', label: 'Cache 组相联映射与命中率验算器 (cache_set_assoc)' },
    { value: 'memory_expansion', label: '主存字位扩展片数与地址范围验算器 (memory_expansion)' },
    { value: 'virtual_mem_paging', label: '虚拟存储器分页与页表验算器 (virtual_mem_paging)' },
    { value: 'isa_addressing', label: '指令格式与寻址方式验算器 (isa_addressing)' },
    { value: 'ieee754_float', label: 'IEEE 754 浮点数编码验算器 (ieee754_float)' },
    { value: 'pipeline_perf', label: '指令流水线性能与 CPI 验算器 (pipeline_perf)' },
  ],
  L1_DIAGRAM_CALC: [
    { value: '', label: '不使用验算器（仅语义判分）' },
    { value: 'cache_direct_map', label: 'Cache 直接映射地址与容量验算器 (cache_direct_map)' },
    { value: 'cache_set_assoc', label: 'Cache 组相联映射与命中率验算器 (cache_set_assoc)' },
    { value: 'memory_expansion', label: '主存字位扩展片数与地址范围验算器 (memory_expansion)' },
    { value: 'virtual_mem_paging', label: '虚拟存储器分页与页表验算器 (virtual_mem_paging)' },
    { value: 'isa_addressing', label: '指令格式与寻址方式验算器 (isa_addressing)' },
    { value: 'ieee754_float', label: 'IEEE 754 浮点数编码验算器 (ieee754_float)' },
    { value: 'pipeline_perf', label: '指令流水线性能与 CPI 验算器 (pipeline_perf)' },
  ],
  L2_BINARY_VERTICAL: [
    { value: '', label: '不使用验算器（仅语义判分）' },
    { value: 'sign_mag_mul', label: '原码一位乘逐位验算器 (sign_mag_mul)' },
    { value: 'booth_mul', label: '补码一位乘 Booth 算法验算器 (booth_mul)' },
    { value: 'restoring_div', label: '原码恢复余数 / 加减交替除验算器 (restoring_div)' },
  ],
};

function defaultVerifierParams(plugin: string | null): Record<string, unknown> {
  switch (plugin) {
    case 'cache_direct_map':
      return {
        main_mem_addr_bits: 32,
        words_per_block: 4,
        word_size_bits: 32,
        cache_data_words: 4096,
        write_back: true,
      };
    case 'cache_set_assoc':
      return {
        main_mem_addr_bits: 32,
        block_size_bytes: 64,
        cache_data_bytes: 32768,
        ways: 4,
        replacement_policy: 'LRU',
        write_back: true,
      };
    case 'memory_expansion':
      return {
        target_words: 65536,
        target_word_bits: 16,
        chip_words: 16384,
        chip_word_bits: 8,
        base_address: '0x0000',
      };
    case 'virtual_mem_paging':
      return {
        virtual_addr_bits: 32,
        physical_addr_bits: 24,
        page_size_bytes: 4096,
        pte_size_bytes: 4,
        page_table_levels: 1,
      };
    case 'isa_addressing':
      return {
        instruction_bits: 16,
        opcode_bits: 4,
        address_count: 1,
        addressing_mode: 'relative',
      };
    case 'ieee754_float':
      return { precision: 'single', direction: 'dec_to_ieee', input_value: '-12.625' };
    case 'pipeline_perf':
      return { stages: 5, instruction_count: 100, stall_cycles: 10 };
    case 'sign_mag_mul':
      return { x: '-0.1101', y: '0.1011', guard_bits: 2 };
    case 'booth_mul':
      return { x: '-0.1101', y: '0.1011' };
    case 'restoring_div':
      return { x: '-0.1011', y: '0.1101', mode: 'non_restoring' };
    default:
      return {};
  }
}

interface RubricPageProps {
  detail: AssignmentDetail | null;
  selectedQuestionIdx: number;
  onSelectQuestionIdx: (idx: number) => void;
  busy: boolean;
  aiAvailable?: boolean;
  aiUnavailableReason?: string;
  imageLosslessSlimEnabled?: boolean;
  onCreateQuestion: (payload: QuestionPayload) => Promise<boolean>;
  onUpdateQuestion: (questionId: number, payload: QuestionPayload) => Promise<boolean>;
  onDeleteQuestion: (questionId: number, title: string) => Promise<void>;
  onUploadReferenceImage?: (
    file: File,
    onProgress: (percent: number) => void,
    persistQuestion?: QuestionItem | null,
  ) => Promise<{ asset_id: number; preview_url: string } | null>;
  onReverseRubric?: (
    question: QuestionItem,
    file: File,
    overrides?: Partial<QuestionPayload>,
  ) => Promise<void>;
  onAnalyzeRubric: (payload: RubricAnalyzePayload) => Promise<RubricAnalyzeResult | null>;
  onClearReferenceImage: (question: QuestionItem) => Promise<boolean | void>;
  onGoOverview: () => void;
}

interface QuestionFormState {
  order_index: number;
  question_no: string;
  title: string;
  capability_tier: string;
  max_score: string;
  reference_image_id: number | null;
  reference_image_url: string | null;
  diagram_as_scoring_point: boolean;
  verifier_plugin: string | null;
  verifier_params_json: Record<string, unknown>;
  checklist_items_json: ChecklistItemDraft[];
  rubric_flags_json: Record<string, unknown>;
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
    reference_image_url: q.reference_image_url ?? null,
    diagram_as_scoring_point: q.diagram_as_scoring_point,
    verifier_plugin: q.verifier_plugin,
    verifier_params_json: q.verifier_params_json || {},
    checklist_items_json: (q.checklist_items_json || []).map((item) => ({ ...item })),
    rubric_flags_json: { ...(q.rubric_flags_json || {}) },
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
    reference_image_url: null,
    diagram_as_scoring_point: false,
    verifier_plugin: null,
    verifier_params_json: {},
    checklist_items_json: [],
    rubric_flags_json: {},
    custom_prompt: '',
    standard_answer: '',
  };
}

export function RubricPage({
  detail,
  selectedQuestionIdx,
  onSelectQuestionIdx,
  busy,
  aiAvailable = true,
  aiUnavailableReason = 'AI 服务未连通，请先在引擎设置检查连通性',
  imageLosslessSlimEnabled = true,
  onCreateQuestion,
  onUpdateQuestion,
  onDeleteQuestion,
  onUploadReferenceImage,
  onAnalyzeRubric,
  onClearReferenceImage,
  onGoOverview,
}: RubricPageProps): React.ReactElement {
  const [creatingNew, setCreatingNew] = useState(false);
  const [form, setForm] = useState<QuestionFormState | null>(null);
  const [formError, setFormError] = useState('');
  const [analyzing, setAnalyzing] = useState(false);
  const [analyzeNote, setAnalyzeNote] = useState('');
  const [refUploading, setRefUploading] = useState(false);
  const [refUploadPercent, setRefUploadPercent] = useState<number | null>(null);
  // 「自定义」下拉模式：显式选过之后保持手写输入，
  // 不因为输入的数值恰好等于某个预置项（如 10 分）就自动跳回下拉。
  const [customScoreMode, setCustomScoreMode] = useState(false);
  const [customQuestionNoMode, setCustomQuestionNoMode] = useState(false);
  const mountedRef = useRef(true);
  const refUploadTimerRef = useRef<number | null>(null);
  const checklistSeqRef = useRef(0);
  const analyzeSeqRef = useRef(0);
  const latestFormRef = useRef<QuestionFormState | null>(null);
  latestFormRef.current = form;

  const clearRefUploadTimer = () => {
    if (refUploadTimerRef.current !== null) {
      window.clearTimeout(refUploadTimerRef.current);
      refUploadTimerRef.current = null;
    }
  };

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      analyzeSeqRef.current += 1;
      clearRefUploadTimer();
    };
  }, []);

  const safeQuestionIdx = detail
    ? Math.min(selectedQuestionIdx, Math.max(0, detail.questions.length - 1))
    : 0;
  const activeQuestion = detail ? (detail.questions[safeQuestionIdx] ?? null) : null;
  const formContextKey = detail
    ? `${detail.id}:${creatingNew ? 'new' : (activeQuestion?.id ?? 'none')}`
    : 'empty';
  const formContextRef = useRef(formContextKey);
  formContextRef.current = formContextKey;
  const switchingLocked = busy || refUploading || analyzing;

  useEffect(() => {
    clearRefUploadTimer();
    analyzeSeqRef.current += 1;
    setAnalyzing(false);
    setCreatingNew(false);
    setFormError('');
    setRefUploading(false);
    setRefUploadPercent(null);
  }, [detail?.id]);

  useEffect(() => {
    if (!detail) {
      setForm(null);
      setCreatingNew(false);
      setRefUploading(false);
      setRefUploadPercent(null);
      return;
    }
    if (creatingNew) return;
    setAnalyzeNote('');
    setRefUploading(false);
    setRefUploadPercent(null);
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
    // 仅在切换任务 / 题目 / 新建态时初始化表单，避免参考图刷新覆盖未保存编辑
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [detail?.id, activeQuestion?.id, creatingNew]);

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

  const isDirty = (() => {
    if (!form) return false;
    if (creatingNew) {
      return (
        form.title.trim() !== '' ||
        form.standard_answer.trim() !== '' ||
        form.custom_prompt.trim() !== '' ||
        form.checklist_items_json.length > 0 ||
        form.reference_image_id !== null ||
        Object.keys(form.rubric_flags_json || {}).length > 0
      );
    }
    if (!activeQuestion) return false;
    const base = questionToForm(activeQuestion);
    const pickEditable = (f: QuestionFormState) => ({
      question_no: f.question_no,
      title: f.title,
      capability_tier: f.capability_tier,
      max_score: f.max_score,
      diagram_as_scoring_point: f.diagram_as_scoring_point,
      verifier_plugin: f.verifier_plugin,
      verifier_params_json: f.verifier_params_json,
      checklist_items_json: f.checklist_items_json,
      rubric_flags_json: f.rubric_flags_json,
      custom_prompt: f.custom_prompt,
      standard_answer: f.standard_answer,
    });
    return JSON.stringify(pickEditable(form)) !== JSON.stringify(pickEditable(base));
  })();

  const confirmIfDirty = (action: () => void) => {
    if (!isDirty) {
      action();
      return;
    }
    Modal.confirm({
      title: '当前题目存在未保存的修改',
      content: '切换题目或新建题目将放弃当前未保存的编辑内容，确定继续吗？',
      okText: '放弃修改并继续',
      cancelText: '留在此页',
      okButtonProps: { danger: true },
      onOk: action,
    });
  };

  const handleStartNew = () => {
    if (switchingLocked) return;
    confirmIfDirty(() => {
      setCreatingNew(true);
      setFormError('');
      const blank = makeBlankForm(detail.questions.length + 1);
      setForm(blank);
      setCustomScoreMode(!MAX_SCORE_PRESETS.map(String).includes(blank.max_score));
      setCustomQuestionNoMode(false);
    });
  };

  const handleSelectExisting = (idx: number) => {
    if (switchingLocked) return;
    if (!creatingNew && idx === safeQuestionIdx) return;
    confirmIfDirty(() => {
      setCreatingNew(false);
      setFormError('');
      onSelectQuestionIdx(idx);
    });
  };

  // 套用计组题型模板：一键填充题型分级、验算器插件、参数、采分清单与参考说明（纯本地表单，保存后生效）。
  const handleApplyTemplate = (tpl: COQuestionTemplate) => {
    if (!form || switchingLocked) return;
    setFormError('');
    setAnalyzeNote(`已套用「${tpl.name}」题型模板，请按需微调后点击保存`);
    setCustomScoreMode(!MAX_SCORE_PRESETS.map(String).includes(String(tpl.max_score)));
    setForm({
      ...form,
      title: tpl.title,
      capability_tier: tpl.capability_tier,
      max_score: String(tpl.max_score),
      diagram_as_scoring_point: tpl.diagram_as_scoring_point,
      verifier_plugin: tpl.verifier_plugin,
      verifier_params_json: { ...tpl.verifier_params_json },
      rubric_flags_json: tpl.rubric_flags_json ? { ...tpl.rubric_flags_json } : {},
      custom_prompt: tpl.custom_prompt,
      standard_answer: tpl.standard_answer,
      checklist_items_json: tpl.checklist_items_json.map((item) => ({ ...item })),
    });
  };

  const handleAddChecklistItem = () => {
    if (!form) return;
    const nextIdx = form.checklist_items_json.length + 1;
    const seq = ++checklistSeqRef.current;
    setForm({
      ...form,
      checklist_items_json: [
        ...form.checklist_items_json,
        {
          id: `item_${Date.now()}_${seq}`,
          label: `采分点 ${nextIdx}`,
          desc: '',
          points: 5,
          mode: defaultChecklistMode(form.capability_tier),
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
    const startContext = formContextKey;
    const seq = ++analyzeSeqRef.current;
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
      if (!mountedRef.current || seq !== analyzeSeqRef.current || !res || formContextRef.current !== startContext) {
        return;
      }
      const applyAnalyzed = () => {
        if (!mountedRef.current || seq !== analyzeSeqRef.current || formContextRef.current !== startContext) return;
        setForm((prev) =>
          prev ? { ...prev, checklist_items_json: res.checklist_items } : prev,
        );
        setAnalyzeNote(res.degraded ? `⚠️ 降级兜底结果：${res.note}` : res.note);
      };
      const latestChecklistLen = latestFormRef.current?.checklist_items_json.length ?? 0;
      if (res.degraded && latestChecklistLen > 0) {
        Modal.confirm({
          title: 'AI 分析已降级为兜底清单，是否覆盖当前采分点？',
          content: `${res.note || '当前 AI 模型未能返回有效结构化清单，系统生成了兜底采分项。'}覆盖将替换已有的 ${latestChecklistLen} 个采分点。`,
          okText: '仍要覆盖',
          cancelText: '保留现有清单',
          onOk: applyAnalyzed,
        });
      } else {
        applyAnalyzed();
      }
    } finally {
      if (mountedRef.current && seq === analyzeSeqRef.current) {
        setAnalyzing(false);
      }
    }
  };

  const handleReferenceImageUpload = async (file: File) => {
    if (!form || busy || refUploading) return;
    clearRefUploadTimer();
    const startContext = formContextKey;
    const targetQuestion = creatingNew ? null : activeQuestion;
    setFormError('');
    setRefUploading(true);
    setRefUploadPercent(0);
    const reportProgress = (p: number) => {
      if (mountedRef.current && formContextRef.current === startContext) {
        setRefUploadPercent(p);
      }
    };
    let succeeded = false;
    try {
      let res: { asset_id: number; preview_url: string } | null = null;
      if (onUploadReferenceImage) {
        res = await onUploadReferenceImage(file, reportProgress, targetQuestion);
      } else {
        let uploadFile = file;
        if (imageLosslessSlimEnabled) {
          try {
            const slim = await slimImageBeforeUpload(file, 2560);
            uploadFile = slim.file;
          } catch {
            uploadFile = file;
          }
        }
        const uploaded = await uploadHomeworkImage(uploadFile, reportProgress);
        res = { asset_id: uploaded.asset_id, preview_url: uploaded.preview_url };
      }
      if (res && mountedRef.current && formContextRef.current === startContext) {
        succeeded = true;
        setRefUploadPercent(100);
        setForm((prev) =>
          prev
            ? {
                ...prev,
                reference_image_id: res.asset_id,
                reference_image_url: res.preview_url,
              }
            : prev,
        );
      }
    } catch (err) {
      if (mountedRef.current && formContextRef.current === startContext) {
        setFormError((err as Error)?.message || '参考图上传失败');
      }
    } finally {
      if (mountedRef.current) {
        setRefUploading(false);
        clearRefUploadTimer();
        if (succeeded) {
          refUploadTimerRef.current = window.setTimeout(() => {
            refUploadTimerRef.current = null;
            if (mountedRef.current && formContextRef.current === startContext) {
              setRefUploadPercent(null);
            }
          }, 800);
        } else if (formContextRef.current === startContext) {
          setRefUploadPercent(null);
        }
      }
    }
  };

  const handleReferenceImageClear = async () => {
    if (!form || busy || refUploading) return;
    const startContext = formContextKey;
    if (creatingNew) {
      setForm((prev) =>
        prev ? { ...prev, reference_image_id: null, reference_image_url: null } : prev,
      );
      return;
    }
    if (!activeQuestion) return;
    const ok = await onClearReferenceImage(activeQuestion);
    if (ok !== false && formContextRef.current === startContext) {
      setForm((prev) =>
        prev ? { ...prev, reference_image_id: null, reference_image_url: null } : prev,
      );
    }
  };

  const parsedMaxScore = form ? Number(form.max_score) : 0;
  const hasValidMaxScore =
    Number.isFinite(parsedMaxScore) && parsedMaxScore > 0 && parsedMaxScore <= 1000;
  const checklistSum = form
    ? Number(
        form.checklist_items_json
          .reduce((acc, it) => acc + (Number(it.points) || 0), 0)
          .toFixed(1),
      )
    : 0;
  const sumExceedsMax = hasValidMaxScore && checklistSum > parsedMaxScore + 0.01;
  const sumDiffersFromMax =
    form !== null &&
    form.checklist_items_json.length > 0 &&
    hasValidMaxScore &&
    Math.abs(checklistSum - parsedMaxScore) > 0.01;

  const handleAlignPointsToMax = () => {
    if (!form || form.checklist_items_json.length === 0 || !hasValidMaxScore) return;
    const items = form.checklist_items_json;
    const target = Number(parsedMaxScore.toFixed(1));
    const rawWeights = items.map((it) => Math.max(0, Number(it.points) || 0));
    const currentSum = rawWeights.reduce((a, b) => a + b, 0);
    let prefix = 0;
    const aligned = items.map((item, idx) => {
      if (idx === items.length - 1) {
        return { ...item, points: Math.max(0, Number((target - prefix).toFixed(1))) };
      }
      const raw =
        currentSum > 0 ? (rawWeights[idx] / currentSum) * target : target / items.length;
      let pts = Math.max(0, Number(raw.toFixed(1)));
      if (prefix + pts > target) {
        pts = Math.max(0, Number((target - prefix).toFixed(1)));
      }
      prefix = Number((prefix + pts).toFixed(1));
      return { ...item, points: pts };
    });
    setForm({ ...form, checklist_items_json: aligned });
    setFormError('');
  };

  const handleSave = async () => {
    if (!form || busy) return;
    const qNo = form.question_no.trim();
    const qTitle = form.title.trim();
    const maxScore = Number(form.max_score);
    if (!qNo || !qTitle) {
      setFormError('题号与题目标题不能为空');
      return;
    }
    if (!Number.isFinite(maxScore) || maxScore <= 0 || maxScore > 1000) {
      setFormError('满分需大于 0 且不超过 1000');
      return;
    }
    let itemsTotal = 0;
    const normalizedItems: ChecklistItemDraft[] = [];
    for (const item of form.checklist_items_json) {
      const label = item.label.trim();
      if (!label) {
        setFormError('采分点名称不能为空');
        return;
      }
      const pts = Number(item.points);
      if (!Number.isFinite(pts) || pts < 0) {
        setFormError('采分点分值不能为负数');
        return;
      }
      itemsTotal += pts;
      normalizedItems.push({
        ...item,
        label,
        points: pts,
        mode: VALID_CHECKLIST_MODES.has(item.mode)
          ? item.mode
          : defaultChecklistMode(form.capability_tier),
      });
    }
    if (itemsTotal > maxScore + 0.01) {
      setFormError(`采分点分值合计（${itemsTotal.toFixed(1)}）不能超过题目满分（${maxScore}）`);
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
      verifier_params_json: normalizeVerifierParamsForSave(form.verifier_plugin, form.verifier_params_json),
      checklist_items_json: normalizedItems,
      rubric_flags_json: form.rubric_flags_json,
      custom_prompt: form.custom_prompt,
      standard_answer: form.standard_answer,
    };
    if (creatingNew) {
      const ok = await onCreateQuestion(payload);
      if (ok) {
        setCreatingNew(false);
      }
    } else if (activeQuestion) {
      const ok = await onUpdateQuestion(activeQuestion.id, payload);
      if (ok) {
        setForm((prev) =>
          prev
            ? {
                ...prev,
                question_no: qNo,
                title: qTitle,
                max_score: String(maxScore),
                checklist_items_json: normalizedItems,
              }
            : prev,
        );
      }
    }
  };

  const questionsMaxScoreSum = Number(
    detail.questions.reduce((acc, q) => acc + q.max_score, 0).toFixed(1),
  );

  return (
    <div className="flex flex-col gap-5 lg:flex-row lg:items-start">
      {/* 左侧题目列表：题目多时列表内部滚动，卡片 sticky 跟随视口，不撑破布局 */}
      <Card
        className="w-full shrink-0 lg:sticky lg:top-20 lg:w-72"
        styles={{ body: { padding: 16 } }}
        title={<span>题目列表 ({detail.questions.length})</span>}
        extra={
          <GlassButton
            size="sm"
            material="tinted"
            className="bg-[#3291ff] text-white"
            icon={<PlusOutlined />}
            iconPosition="start"
            disabled={switchingLocked}
            onClick={handleStartNew}
          >
            新增题目
          </GlassButton>
        }
      >
        {detail.questions.length > 0 && (
          <div
            className={`mb-2.5 flex items-center justify-between rounded-xl border px-2.5 py-1.5 text-xs ${
              Math.abs(questionsMaxScoreSum - detail.total_score) > 0.01
                ? 'border-amber-200 bg-amber-50/80 text-amber-800'
                : 'border-emerald-200 bg-emerald-50/70 text-emerald-800'
            }`}
          >
            <span>配分校验</span>
            <span className="font-semibold">
              {questionsMaxScoreSum} / {detail.total_score} 分
              {Math.abs(questionsMaxScoreSum - detail.total_score) > 0.01 ? '（不一致）' : ' ✓'}
            </span>
          </div>
        )}
        {detail.questions.length === 0 ? (
          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无题目，请点击上方「+ 新增题目」" />
        ) : (
          <div className="space-y-2 lg:max-h-[calc(100vh-12rem)] lg:overflow-y-auto lg:pr-1">
            {detail.questions.map((q, idx) => {
              const selected = !creatingNew && idx === safeQuestionIdx;
              return (
                <div
                  key={q.id}
                  className={`overflow-hidden rounded-2xl border transition ${
                    selected
                      ? 'border-[#3291ff] bg-blue-50/60 shadow-sm'
                      : 'border-slate-200/80 bg-white/80 hover:border-slate-300 hover:bg-white'
                  }`}
                >
                  <Button
                    block
                    type="text"
                    disabled={switchingLocked}
                    onClick={() => handleSelectExisting(idx)}
                    className="!h-auto !justify-start !rounded-none !border-0 !bg-transparent !px-3.5 !py-3 !text-left"
                  >
                    <div className="w-full">
                      <div className="flex items-center justify-between text-sm font-semibold text-slate-900">
                        <span>{q.question_no}</span>
                        <span className="text-indigo-700">{q.max_score} 分</span>
                      </div>
                      <div className="mt-1 text-sm text-slate-600">{q.title}</div>
                      <div className="mt-1.5 flex flex-wrap items-center gap-1">
                        <span className="rounded-md bg-slate-100 px-2 py-0.5 text-xs text-slate-600">
                          {getTierLabel(q.capability_tier)}
                        </span>
                        {(() => {
                          const explicitCO =
                            typeof q.rubric_flags_json?.co_question_type === 'string'
                              ? q.rubric_flags_json.co_question_type.trim()
                              : '';
                          const meta = getAnalysisStrategyMeta(
                            q.capability_tier,
                            q.verifier_plugin,
                            explicitCO || null,
                          );
                          const coMeta = explicitCO ? getCOTypeMeta(explicitCO) : null;
                          return (
                            <>
                              <Tag color={meta.color} className="!mr-0 !text-[11px] !leading-4">
                                {meta.badge}
                              </Tag>
                              {coMeta && coMeta.label !== meta.badge && (
                                <Tag color={coMeta.color} className="!mr-0 !text-[11px] !leading-4">
                                  {coMeta.label}
                                </Tag>
                              )}
                            </>
                          );
                        })()}
                      </div>
                    </div>
                  </Button>
                  <div className="flex justify-end border-t border-slate-100 px-3 py-1.5">
                    <Popconfirm
                      title={`确认删除题目「${q.question_no} · ${q.title}」？`}
                      description="删除后将同步清除所有学生在该题的批改记录并重算总分，操作不可恢复。"
                      okText="确认删除"
                      cancelText="取消"
                      okButtonProps={{ danger: true }}
                      disabled={switchingLocked}
                      onConfirm={() => void onDeleteQuestion(q.id, q.title)}
                    >
                      <Button
                        type="text"
                        size="small"
                        danger
                        disabled={switchingLocked}
                      >
                        删除题目
                      </Button>
                    </Popconfirm>
                  </div>
                </div>
              );
            })}
          </div>
        )}
        <div className="mt-3 flex items-center justify-between border-t border-slate-100 pt-2.5 text-xs">
          <span className="text-slate-600">各题满分合计</span>
          <span
            className={
              Math.abs(questionsMaxScoreSum - detail.total_score) > 0.01
                ? 'font-semibold text-amber-700'
                : 'font-semibold text-emerald-700'
            }
          >
            {questionsMaxScoreSum} / {detail.total_score} 分
          </span>
        </div>
      </Card>

      {/* 右侧完整题目编辑器 */}
      <Card className="min-w-0 flex-1" styles={{ body: { padding: 24 } }}>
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
                <p className="mt-0.5 text-sm text-slate-600">
                  配置题型分级、评分说明、标准参考图及采分核查清单
                </p>
              </div>
              <div className="flex items-center gap-2.5">
                {creatingNew && (
                  <GlassButton
                    size="md"
                    disabled={switchingLocked}
                    onClick={() => {
                      setCreatingNew(false);
                      setFormError('');
                    }}
                  >
                    取消
                  </GlassButton>
                )}
                <GlassButton
                  material="tinted"
                  size="md"
                  className="bg-[#3291ff] text-white"
                  disabled={busy || refUploading || analyzing}
                  onClick={() => void handleSave()}
                >
                  {busy ? '保存中…' : creatingNew ? '创建题目' : '保存修改'}
                </GlassButton>
              </div>
            </div>

            {/* 计组题型模板快捷按钮条（使用 Button 而非 Select，避免影响表单下拉控件索引） */}
            <div className="rounded-xl border border-slate-200/80 bg-slate-50/80 px-3.5 py-2.5">
              <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
                <span className="text-xs font-semibold text-slate-700">套用计组题型模板</span>
                <span className="text-[11px] text-slate-500">
                  一键填充题型分级、验算器参数与采分核查清单
                </span>
              </div>
              <div className="flex flex-wrap gap-1.5">
                {CO_QUESTION_TEMPLATES.map((tpl) => (
                  <Button
                    key={tpl.id}
                    size="small"
                    disabled={switchingLocked}
                    onClick={() => handleApplyTemplate(tpl)}
                  >
                    {tpl.shortLabel}
                  </Button>
                ))}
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
                  onChange={(v: string) => {
                    const keepVerifier = isVerifierCompatible(v, form.verifier_plugin);
                    const nextFlags = { ...(form.rubric_flags_json || {}) };
                    const curCO =
                      typeof nextFlags.co_question_type === 'string' ? nextFlags.co_question_type : '';
                    if (curCO && !isCOTypeCompatibleWithTier(v, curCO)) {
                      delete nextFlags.co_question_type;
                    }
                    setForm({
                      ...form,
                      capability_tier: v,
                      verifier_plugin: keepVerifier ? form.verifier_plugin : null,
                      verifier_params_json: keepVerifier ? form.verifier_params_json : {},
                      rubric_flags_json: nextFlags,
                    });
                  }}
                  options={TIER_OPTIONS.map((opt) => ({ value: opt.value, label: opt.label }))}
                />
              </div>
              <div className="flex items-center justify-between rounded-2xl border border-slate-200/80 bg-white/60 px-3.5 py-2 text-sm font-medium text-slate-700">
                <span>将图示 / 过程步骤作为采分点</span>
                <Switch
                  size="sm"
                  label=""
                  checked={form.diagram_as_scoring_point}
                  onChange={(checked) => setForm({ ...form, diagram_as_scoring_point: checked })}
                />
              </div>
            </div>

            {/* 计组细分题型配置（位于题型分级之后，保持 combobox 索引约定）与推荐分析管线预览 */}
            <div className="rounded-xl border border-slate-200/80 bg-slate-50/70 p-3.5 space-y-2.5">
              <div className="grid grid-cols-1 gap-3 md:grid-cols-2 md:items-end">
                <div>
                  <label className="mb-1 block text-xs font-medium text-slate-700">
                    计组细分题型（自动识别 / 14 类手动指定）
                  </label>
                  <Select
                    className="w-full"
                    value={String(form.rubric_flags_json?.co_question_type ?? '')}
                    onChange={(val: string) => {
                      const nextFlags = { ...(form.rubric_flags_json || {}) };
                      if (!val) {
                        delete nextFlags.co_question_type;
                      } else {
                        nextFlags.co_question_type = val;
                      }
                      setForm({ ...form, rubric_flags_json: nextFlags });
                    }}
                    options={[
                      { value: '', label: '自动识别（由插件与题干关键词综合判定）' },
                      ...CO_TYPE_OPTIONS.map((opt) => ({
                        value: opt.value,
                        label: `${opt.label} (${opt.value})`,
                      })),
                    ]}
                  />
                </div>
                {(() => {
                  const explicitCO =
                    typeof form.rubric_flags_json?.co_question_type === 'string'
                      ? form.rubric_flags_json.co_question_type
                      : '';
                  const pipeline = inferRecommendedPipeline(
                    form.capability_tier,
                    form.verifier_plugin,
                    explicitCO,
                  );
                  return (
                    <div className="rounded-lg border border-sky-200/80 bg-sky-50/70 px-3 py-2 text-xs text-slate-700">
                      <div className="flex flex-wrap items-center gap-1.5 font-medium text-sky-900">
                        <span>推荐分析管线</span>
                        <Tag color={pipeline.coTypeMeta.color} className="m-0">
                          {pipeline.coTypeMeta.label}
                        </Tag>
                        <Tag color="blue" className="m-0">
                          {pipeline.modeLabel}
                        </Tag>
                      </div>
                      <p className="mt-1 text-[11px] leading-relaxed text-slate-600">{pipeline.detail}</p>
                    </div>
                  );
                })()}
              </div>
            </div>

            {/* 程序验算器配置（L1_TEXT / L1_DIAGRAM_CALC / L2_BINARY_VERTICAL 可选） */}
            {(form.capability_tier === 'L1_TEXT' ||
              form.capability_tier === 'L1_DIAGRAM_CALC' ||
              form.capability_tier === 'L2_BINARY_VERTICAL') && (
              <div className="rounded-xl border border-indigo-100 bg-indigo-50/40 p-4 space-y-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <h3 className="text-sm font-semibold text-slate-900">程序验算器插件配置</h3>
                    <p className="text-xs text-slate-600">
                      启用确定性代码验算器后，系统会自动校验关键字段或逐位竖式步骤并给出精准扣分依据。
                    </p>
                  </div>
                </div>
                <div>
                  <label className="mb-1 block text-xs font-medium text-slate-700">验算器类型</label>
                  <Select
                    className="w-full"
                    value={form.verifier_plugin ?? ''}
                    onChange={(val: string) => {
                      const nextPlugin = val || null;
                      setForm({
                        ...form,
                        verifier_plugin: nextPlugin,
                        verifier_params_json:
                          nextPlugin === form.verifier_plugin
                            ? form.verifier_params_json
                            : defaultVerifierParams(nextPlugin),
                      });
                    }}
                    options={VERIFIER_OPTIONS_BY_TIER[form.capability_tier] || []}
                  />
                </div>

                {form.verifier_plugin === 'cache_direct_map' && (
                  <div className="space-y-3">
                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-5">
                      <div>
                        <label className="mb-1 block text-xs font-medium text-slate-700">主存地址位数</label>
                        <InputNumber
                          className="w-full"
                          min={4}
                          max={63}
                          value={Number(
                            form.verifier_params_json.main_mem_addr_bits ??
                              form.verifier_params_json.main_memory_addr_bits ??
                              32,
                          )}
                          onChange={(v) => {
                            const { main_memory_addr_bits: _stale, ...rest } = form.verifier_params_json;
                            setForm({
                              ...form,
                              verifier_params_json: {
                                ...rest,
                                main_mem_addr_bits: v ?? 32,
                              },
                            });
                          }}
                        />
                      </div>
                      <div>
                        <label className="mb-1 block text-xs font-medium text-slate-700">每块字数</label>
                        <InputNumber
                          className="w-full"
                          min={1}
                          value={Number(form.verifier_params_json.words_per_block ?? 4)}
                          onChange={(v) => {
                            const { main_memory_addr_bits: _stale, ...rest } = form.verifier_params_json;
                            setForm({
                              ...form,
                              verifier_params_json: {
                                ...rest,
                                words_per_block: v ?? 4,
                              },
                            });
                          }}
                        />
                      </div>
                      <div>
                        <label className="mb-1 block text-xs font-medium text-slate-700">字长 (bits)</label>
                        <InputNumber
                          className="w-full"
                          min={8}
                          value={Number(form.verifier_params_json.word_size_bits ?? 32)}
                          onChange={(v) => {
                            const { main_memory_addr_bits: _stale, ...rest } = form.verifier_params_json;
                            setForm({
                              ...form,
                              verifier_params_json: {
                                ...rest,
                                word_size_bits: v ?? 32,
                              },
                            });
                          }}
                        />
                      </div>
                      <div>
                        <label className="mb-1 block text-xs font-medium text-slate-700">Cache 数据区总字数</label>
                        <InputNumber
                          className="w-full"
                          min={1}
                          value={Number(form.verifier_params_json.cache_data_words ?? 4096)}
                          onChange={(v) => {
                            const { main_memory_addr_bits: _stale, ...rest } = form.verifier_params_json;
                            setForm({
                              ...form,
                              verifier_params_json: {
                                ...rest,
                                cache_data_words: v ?? 4096,
                              },
                            });
                          }}
                        />
                      </div>
                      <div className="flex flex-col justify-between">
                        <label className="mb-1 block text-xs font-medium text-slate-700">写回策略（含脏位）</label>
                        <div className="flex h-8 items-center">
                          <Switch
                            size="sm"
                            label=""
                            checked={Boolean(form.verifier_params_json.write_back ?? true)}
                            onChange={(checked) => {
                              const { main_memory_addr_bits: _stale, ...rest } = form.verifier_params_json;
                              setForm({
                                ...form,
                                verifier_params_json: {
                                  ...rest,
                                  write_back: checked,
                                },
                              });
                            }}
                          />
                        </div>
                      </div>
                    </div>
                    {/* Cache 参数实时预览条 */}
                    {(() => {
                      const preview = computeCachePreview(form.verifier_params_json);
                      return preview.ok ? (
                        <div className="flex flex-wrap items-center gap-2 rounded-lg border border-cyan-200 bg-cyan-50/70 px-3 py-2 font-mono text-xs text-cyan-950">
                          <span className="font-sans font-semibold text-cyan-800">实时验算预览</span>
                          <span>Tag={preview.tagBits}位</span>
                          <span>|</span>
                          <span>Index={preview.indexBits}位</span>
                          <span>|</span>
                          <span>Offset={preview.offsetBits}位</span>
                          <span>·</span>
                          <span>Tag项={preview.tagEntryBits}位</span>
                          <span>·</span>
                          <span className="font-semibold text-indigo-800">总容量={preview.totalKbitsLabel}</span>
                        </div>
                      ) : (
                        <div className="rounded-lg border border-rose-200 bg-rose-50/70 px-3 py-2 text-xs text-rose-700">
                          参数校验提示：{preview.error}
                        </div>
                      );
                    })()}
                  </div>
                )}

                {form.verifier_plugin === 'cache_set_assoc' && (
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-6">
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">主存地址位数</label>
                      <InputNumber
                        className="w-full"
                        min={4}
                        max={64}
                        precision={0}
                        value={Number(form.verifier_params_json.main_mem_addr_bits ?? 32)}
                        onChange={(v) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              main_mem_addr_bits: v ?? 32,
                            },
                          })
                        }
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">块大小 (Bytes)</label>
                      <InputNumber
                        className="w-full"
                        min={1}
                        precision={0}
                        value={Number(
                          form.verifier_params_json.block_size_bytes ??
                            form.verifier_params_json.block_bytes ??
                            64,
                        )}
                        onChange={(v) => {
                          const { block_bytes: _stale, ...rest } = form.verifier_params_json;
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...rest,
                              block_size_bytes: v ?? 64,
                            },
                          });
                        }}
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">Cache 容量 (Bytes)</label>
                      <InputNumber
                        className="w-full"
                        min={1}
                        precision={0}
                        value={Number(
                          form.verifier_params_json.cache_data_bytes ??
                            form.verifier_params_json.cache_bytes ??
                            32768,
                        )}
                        onChange={(v) => {
                          const { cache_bytes: _stale, ...rest } = form.verifier_params_json;
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...rest,
                              cache_data_bytes: v ?? 32768,
                            },
                          });
                        }}
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">相联度 / 路数 (ways)</label>
                      <InputNumber
                        className="w-full"
                        min={1}
                        precision={0}
                        value={Number(form.verifier_params_json.ways ?? 4)}
                        onChange={(v) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              ways: v ?? 4,
                            },
                          })
                        }
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">替换策略</label>
                      <Select
                        className="w-full"
                        value={String(form.verifier_params_json.replacement_policy ?? 'LRU')}
                        onChange={(v: string) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              replacement_policy: v,
                            },
                          })
                        }
                        options={[
                          { value: 'LRU', label: 'LRU（最近最少使用）' },
                          { value: 'FIFO', label: 'FIFO（先进先出）' },
                          { value: 'LFU', label: 'LFU（最不经常使用）' },
                        ]}
                      />
                    </div>
                    <div className="flex flex-col justify-between">
                      <label className="mb-1 block text-xs font-medium text-slate-700">写回策略（含脏位）</label>
                      <div className="flex h-8 items-center">
                        <Switch
                          size="sm"
                          label=""
                          checked={Boolean(form.verifier_params_json.write_back ?? true)}
                          onChange={(checked) =>
                            setForm({
                              ...form,
                              verifier_params_json: {
                                ...form.verifier_params_json,
                                write_back: checked,
                              },
                            })
                          }
                        />
                      </div>
                    </div>
                  </div>
                )}

                {form.verifier_plugin === 'memory_expansion' && (
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-5">
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">目标总字数</label>
                      <InputNumber
                        className="w-full"
                        min={1}
                        precision={0}
                        value={Number(form.verifier_params_json.target_words ?? 65536)}
                        onChange={(v) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              target_words: v ?? 65536,
                            },
                          })
                        }
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">目标字长 (bits)</label>
                      <InputNumber
                        className="w-full"
                        min={1}
                        precision={0}
                        value={Number(
                          form.verifier_params_json.target_word_bits ??
                            form.verifier_params_json.target_bits ??
                            16,
                        )}
                        onChange={(v) => {
                          const { target_bits: _stale, ...rest } = form.verifier_params_json;
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...rest,
                              target_word_bits: v ?? 16,
                            },
                          });
                        }}
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">单片字数</label>
                      <InputNumber
                        className="w-full"
                        min={1}
                        precision={0}
                        value={Number(form.verifier_params_json.chip_words ?? 16384)}
                        onChange={(v) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              chip_words: v ?? 16384,
                            },
                          })
                        }
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">单片位宽 (bits)</label>
                      <InputNumber
                        className="w-full"
                        min={1}
                        precision={0}
                        value={Number(
                          form.verifier_params_json.chip_word_bits ??
                            form.verifier_params_json.chip_bits ??
                            8,
                        )}
                        onChange={(v) => {
                          const { chip_bits: _stale, ...rest } = form.verifier_params_json;
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...rest,
                              chip_word_bits: v ?? 8,
                            },
                          });
                        }}
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">起始地址 (Hex)</label>
                      <Input
                        value={String(
                          form.verifier_params_json.base_address ??
                            form.verifier_params_json.base_addr_hex ??
                            '0x0000',
                        )}
                        placeholder="例如 0x0000"
                        onChange={(e) => {
                          const { base_addr_hex: _stale, ...rest } = form.verifier_params_json;
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...rest,
                              base_address: e.target.value,
                            },
                          });
                        }}
                      />
                    </div>
                  </div>
                )}

                {form.verifier_plugin === 'ieee754_float' && (
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">转换方向</label>
                      <Select
                        className="w-full"
                        value={String(form.verifier_params_json.direction ?? 'dec_to_ieee')}
                        onChange={(v: string) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              direction: v,
                            },
                          })
                        }
                        options={[
                          { value: 'dec_to_ieee', label: '十进制 → IEEE 754 编码' },
                          { value: 'ieee_to_dec', label: 'IEEE 754 编码 → 十进制真值' },
                        ]}
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">浮点精度</label>
                      <Select
                        className="w-full"
                        value={String(form.verifier_params_json.precision ?? 'single')}
                        onChange={(v: string) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              precision: v,
                            },
                          })
                        }
                        options={[
                          { value: 'single', label: '单精度 32 位 (single / float32)' },
                          { value: 'double', label: '双精度 64 位 (double / float64)' },
                        ]}
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">待转换数值（十进制或十六进制）</label>
                      <Input
                        value={String(form.verifier_params_json.input_value ?? '')}
                        placeholder="如 -12.625 或 0xC14A0000"
                        onChange={(e) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              input_value: e.target.value,
                            },
                          })
                        }
                      />
                    </div>
                  </div>
                )}

                {form.verifier_plugin === 'pipeline_perf' && (
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-5">
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">流水线段数 (stages)</label>
                      <InputNumber
                        className="w-full"
                        min={2}
                        max={32}
                        precision={0}
                        value={Number(form.verifier_params_json.stages ?? 5)}
                        onChange={(v) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              stages: v ?? 5,
                            },
                          })
                        }
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">指令条数 (instruction_count)</label>
                      <InputNumber
                        className="w-full"
                        min={1}
                        precision={0}
                        value={Number(form.verifier_params_json.instruction_count ?? 100)}
                        onChange={(v) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              instruction_count: v ?? 100,
                            },
                          })
                        }
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">停顿周期数 (stall_cycles)</label>
                      <InputNumber
                        className="w-full"
                        min={0}
                        precision={0}
                        value={Number(form.verifier_params_json.stall_cycles ?? 10)}
                        onChange={(v) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              stall_cycles: v ?? 0,
                            },
                          })
                        }
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">
                        时钟周期 ns (clock_cycle_ns)
                      </label>
                      <InputNumber
                        className="w-full"
                        min={0.01}
                        step={0.5}
                        placeholder="留空按最慢段计算"
                        value={
                          form.verifier_params_json.clock_cycle_ns !== undefined &&
                          form.verifier_params_json.clock_cycle_ns !== null &&
                          form.verifier_params_json.clock_cycle_ns !== ''
                            ? Number(form.verifier_params_json.clock_cycle_ns)
                            : null
                        }
                        onChange={(v) => {
                          const next = { ...form.verifier_params_json };
                          if (v === null || v === undefined) {
                            delete next.clock_cycle_ns;
                          } else {
                            next.clock_cycle_ns = v;
                          }
                          setForm({ ...form, verifier_params_json: next });
                        }}
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">
                        各段延迟 ns (stage_delays_ns)
                      </label>
                      <Input
                        placeholder="如 10,8,12,10,6"
                        value={
                          Array.isArray(form.verifier_params_json.stage_delays_ns)
                            ? (form.verifier_params_json.stage_delays_ns as unknown[]).join(',')
                            : ''
                        }
                        onChange={(e) => {
                          const raw = e.target.value.trim();
                          const next = { ...form.verifier_params_json };
                          if (!raw) {
                            delete next.stage_delays_ns;
                          } else {
                            const nums = raw
                              .split(/[,，\s]+/)
                              .map((s) => Number(s))
                              .filter((n) => Number.isFinite(n) && n > 0);
                            if (nums.length > 0) {
                              next.stage_delays_ns = nums;
                            } else {
                              delete next.stage_delays_ns;
                            }
                          }
                          setForm({ ...form, verifier_params_json: next });
                        }}
                      />
                    </div>
                  </div>
                )}

                {form.verifier_plugin === 'virtual_mem_paging' && (
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-5">
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">虚拟地址位数</label>
                      <InputNumber
                        className="w-full"
                        min={8}
                        max={64}
                        precision={0}
                        value={Number(form.verifier_params_json.virtual_addr_bits ?? 32)}
                        onChange={(v) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              virtual_addr_bits: v ?? 32,
                            },
                          })
                        }
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">物理地址位数</label>
                      <InputNumber
                        className="w-full"
                        min={8}
                        max={64}
                        precision={0}
                        value={Number(form.verifier_params_json.physical_addr_bits ?? 24)}
                        onChange={(v) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              physical_addr_bits: v ?? 24,
                            },
                          })
                        }
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">页面大小 (Bytes)</label>
                      <InputNumber
                        className="w-full"
                        min={16}
                        precision={0}
                        value={Number(form.verifier_params_json.page_size_bytes ?? 4096)}
                        onChange={(v) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              page_size_bytes: v ?? 4096,
                            },
                          })
                        }
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">页表项大小 (Bytes)</label>
                      <InputNumber
                        className="w-full"
                        min={1}
                        max={64}
                        precision={0}
                        value={Number(form.verifier_params_json.pte_size_bytes ?? 4)}
                        onChange={(v) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              pte_size_bytes: v ?? 4,
                            },
                          })
                        }
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">页表级数</label>
                      <InputNumber
                        className="w-full"
                        min={1}
                        max={4}
                        precision={0}
                        value={Number(form.verifier_params_json.page_table_levels ?? 1)}
                        onChange={(v) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              page_table_levels: v ?? 1,
                            },
                          })
                        }
                      />
                    </div>
                  </div>
                )}

                {form.verifier_plugin === 'isa_addressing' && (
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">指令字长 (bits)</label>
                      <InputNumber
                        className="w-full"
                        min={8}
                        max={64}
                        precision={0}
                        value={Number(form.verifier_params_json.instruction_bits ?? 16)}
                        onChange={(v) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              instruction_bits: v ?? 16,
                            },
                          })
                        }
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">操作码位数</label>
                      <InputNumber
                        className="w-full"
                        min={1}
                        max={32}
                        precision={0}
                        value={Number(form.verifier_params_json.opcode_bits ?? 4)}
                        onChange={(v) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              opcode_bits: v ?? 4,
                            },
                          })
                        }
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">地址码个数</label>
                      <InputNumber
                        className="w-full"
                        min={0}
                        max={3}
                        precision={0}
                        value={Number(form.verifier_params_json.address_count ?? 1)}
                        onChange={(v) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              address_count: v ?? 1,
                            },
                          })
                        }
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">寻址方式</label>
                      <Select
                        className="w-full"
                        value={String(form.verifier_params_json.addressing_mode ?? 'relative')}
                        onChange={(v: string) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              addressing_mode: v,
                            },
                          })
                        }
                        options={[
                          { value: 'immediate', label: '立即寻址 (immediate)' },
                          { value: 'direct', label: '直接寻址 (direct)' },
                          { value: 'indirect', label: '间接寻址 (indirect)' },
                          { value: 'register', label: '寄存器寻址 (register)' },
                          { value: 'register_indirect', label: '寄存器间址 (register_indirect)' },
                          { value: 'relative', label: '相对寻址 (relative)' },
                          { value: 'indexed', label: '变址寻址 (indexed)' },
                          { value: 'base', label: '基址寻址 (base)' },
                        ]}
                      />
                    </div>
                  </div>
                )}

                {(form.verifier_plugin === 'sign_mag_mul' ||
                  form.verifier_plugin === 'booth_mul' ||
                  form.verifier_plugin === 'restoring_div') && (
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">
                        {form.verifier_plugin === 'restoring_div' ? '被除数 X（二进制小数）' : '被乘数 X（二进制小数）'}
                      </label>
                      <Input
                        value={String(form.verifier_params_json.x ?? '')}
                        placeholder="如 -0.1101"
                        onChange={(e) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              x: e.target.value,
                            },
                          })
                        }
                      />
                    </div>
                    <div>
                      <label className="mb-1 block text-xs font-medium text-slate-700">
                        {form.verifier_plugin === 'restoring_div' ? '除数 Y（二进制小数）' : '乘数 Y（二进制小数）'}
                      </label>
                      <Input
                        value={String(form.verifier_params_json.y ?? '')}
                        placeholder="如 0.1011"
                        onChange={(e) =>
                          setForm({
                            ...form,
                            verifier_params_json: {
                              ...form.verifier_params_json,
                              y: e.target.value,
                            },
                          })
                        }
                      />
                    </div>
                    {form.verifier_plugin === 'sign_mag_mul' && (
                      <div>
                        <label className="mb-1 block text-xs font-medium text-slate-700">保护位 / 符号位数</label>
                        <InputNumber
                          className="w-full"
                          min={1}
                          max={2}
                          precision={0}
                          value={Number(form.verifier_params_json.guard_bits ?? 2)}
                          onChange={(v) =>
                            setForm({
                              ...form,
                              verifier_params_json: {
                                ...form.verifier_params_json,
                                guard_bits: v === 1 ? 1 : 2,
                              },
                            })
                          }
                        />
                      </div>
                    )}
                    {form.verifier_plugin === 'restoring_div' && (
                      <div>
                        <label className="mb-1 block text-xs font-medium text-slate-700">除法模式</label>
                        <Select
                          className="w-full"
                          value={String(form.verifier_params_json.mode ?? 'non_restoring')}
                          onChange={(v: string) =>
                            setForm({
                              ...form,
                              verifier_params_json: {
                                ...form.verifier_params_json,
                                mode: v,
                              },
                            })
                          }
                          options={[
                            { value: 'non_restoring', label: '加减交替法 (non_restoring)' },
                            { value: 'restoring', label: '恢复余数法 (restoring)' },
                          ]}
                        />
                      </div>
                    )}
                  </div>
                )}
              </div>
            )}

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

            {/* 标准参考图上传、替换与删除（新建态与编辑态均可用） */}
            <div className="rounded-xl border border-slate-200 bg-slate-50 p-4">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div>
                  <h3 className="text-sm font-semibold text-slate-900">标准参考图</h3>
                  <p className="text-xs text-slate-600">
                    {form.reference_image_url
                      ? '可重新上传替换当前参考图，也可删除；采分核查清单与验算配置保持不变'
                      : '上传/替换参考图不会改动采分核查清单；点「AI 分析采分点」由参考图+题目+标准答案推导'}
                  </p>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <Upload
                    accept="image/*"
                    showUploadList={false}
                    disabled={busy || refUploading}
                    beforeUpload={(file) => {
                      void handleReferenceImageUpload(file as File);
                      return false;
                    }}
                  >
                    <GlassButton
                      size="sm"
                      material="tinted"
                      className="bg-[#3291ff] !text-white"
                      icon={<UploadOutlined />}
                      iconPosition="start"
                      disabled={busy || refUploading}
                    >
                      {form.reference_image_url ? '替换参考图' : '上传标准参考图'}
                    </GlassButton>
                  </Upload>
                  {form.reference_image_url && (
                    <Popconfirm
                      title="删除标准参考图"
                      description="删除后不会自动恢复，采分核查清单会保留。"
                      okText="删除"
                      cancelText="取消"
                      okButtonProps={{ danger: true }}
                      onConfirm={() => void handleReferenceImageClear()}
                    >
                      <Button
                        danger
                        icon={<DeleteOutlined />}
                        disabled={busy || refUploading}
                      >
                        删除标准图
                      </Button>
                    </Popconfirm>
                  )}
                </div>
              </div>
              {refUploadPercent !== null && (
                <div className="mt-3">
                  <Progress
                    percent={refUploadPercent}
                    status={refUploadPercent >= 100 ? 'success' : 'active'}
                  />
                  <p className="mt-1 text-center text-xs text-slate-600">
                    正在上传标准参考图（{refUploadPercent}%）
                  </p>
                </div>
              )}
              {form.reference_image_url && (
                <div className="mt-4 flex justify-center rounded-xl border border-slate-200 bg-white p-3">
                  <img
                    src={form.reference_image_url}
                    alt="本题标准参考图"
                    className="max-h-[420px] w-auto rounded-lg object-contain"
                  />
                </div>
              )}
            </div>

            {/* 采分核查清单 */}
            <div>
              <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <h3 className="text-sm font-semibold text-slate-900">
                      采分核查清单 ({form.checklist_items_json.length})
                    </h3>
                    <Tag color={sumExceedsMax ? 'error' : sumDiffersFromMax ? 'warning' : 'success'}>
                      合计 {checklistSum} / {hasValidMaxScore ? parsedMaxScore : '--'} 分
                    </Tag>
                    {sumDiffersFromMax && (
                      <Button size="small" onClick={handleAlignPointsToMax}>
                        按满分对齐
                      </Button>
                    )}
                  </div>
                  <p className="text-xs text-slate-600">
                    支持增删改各项采分要点及分值；或点「AI 分析采分点」由题目/标准答案/参考图一键推导
                  </p>
                  {analyzeNote && (
                    <p className="mt-1 text-xs font-medium text-indigo-700">{analyzeNote}</p>
                  )}
                </div>
                <div className="flex shrink-0 items-center gap-2.5">
                  <GlassButton
                    size="sm"
                    icon={<ThunderboltOutlined />}
                    iconPosition="start"
                    disabled={busy || analyzing || !aiAvailable}
                    onClick={() => void handleAnalyzeChecklist()}
                    title={
                      !aiAvailable
                        ? aiUnavailableReason
                        : '由题目、标准答案与（已上传）标准参考图一键推导采分核查清单'
                    }
                  >
                    {analyzing ? '分析中…' : 'AI 分析采分点'}
                  </GlassButton>
                  <GlassButton
                    size="sm"
                    icon={<PlusOutlined />}
                    iconPosition="start"
                    onClick={handleAddChecklistItem}
                  >
                    添加采分点
                  </GlassButton>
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
