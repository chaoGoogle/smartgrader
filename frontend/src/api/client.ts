export interface TeacherProfile {
  id: number;
  username: string;
  display_name: string;
  role: 'admin' | 'teacher';
}

/**
 * 计算机组成与结构作业批改系统（SmartGrader）v2.3 前端 REST API 客户端封装。
 * 与 Go 后端 /api/* 生产路由一一对应。
 */

export interface RosterEntry {
  student_no: string;
  student_name: string;
  grade?: string;
  class_name?: string;
  note?: string;
}

export interface AssignmentSummary {
  id: number;
  title: string;
  course_name: string;
  total_score: number;
  question_count: number;
  roster_count: number;
  roster_json: RosterEntry[];
  submitted_count: number;
  graded_count: number;
  confirmed_count: number;
  pending_review_count: number;
  can_publish_official: boolean;
}

export interface ChecklistItemDraft {
  id: string;
  label: string;
  desc: string;
  points: number;
  mode: string;
}

export interface QuestionPayload {
  order_index: number;
  question_no: string;
  title: string;
  capability_tier: string;
  max_score: number;
  reference_image_id: number | null;
  diagram_as_scoring_point: boolean;
  verifier_plugin: string | null;
  verifier_params_json: Record<string, unknown>;
  checklist_items_json: ChecklistItemDraft[];
  rubric_flags_json?: Record<string, unknown>;
  custom_prompt: string;
  standard_answer: string;
}

export interface QuestionItem {
  id: number;
  assignment_id: number;
  order_index: number;
  question_no: string;
  title: string;
  capability_tier: string;
  max_score: number;
  reference_image_id: number | null;
  reference_image_url: string | null;
  diagram_as_scoring_point: boolean;
  verifier_plugin: string | null;
  verifier_params_json: Record<string, unknown>;
  checklist_items_json: ChecklistItemDraft[];
  rubric_flags_json?: Record<string, unknown>;
  custom_prompt: string;
  standard_answer: string;
}

/** 单题高频失分采分点统计。 */
export interface AnalyticsMissedPoint {
  label: string;
  miss_count: number;
  total_count: number;
  miss_rate_pct: number;
}

/** 按计组题型能力分级聚合的学情统计。 */
export interface AnalyticsTierStat {
  capability_tier: string;
  question_count: number;
  graded_question_count?: number;
  avg_score_rate_pct: number;
  weak_count: number;
}

/** 带频次与占比的高频错因标签统计。 */
export interface ErrorTagStat {
  tag: string;
  count: number;
  rate_pct: number;
}

/** 批改流水线降级原因统计项。 */
export interface AnalyticsPipelineFallbackReason {
  reason: string;
  count: number;
}

/** 批改流水线健康度与三阶段分布统计。 */
export interface AnalyticsPipelineStats {
  total_graded_count: number;
  verifier_hit_count: number;
  verifier_hit_rate_pct: number;
  fallback_count: number;
  fallback_rate_pct: number;
  stage_counts: Record<string, number>;
  top_fallback_reasons: AnalyticsPipelineFallbackReason[];
}

/** 按 14 类计组细分题型聚合的学情分布与高频错因统计。 */
export interface AnalyticsCOTypeStat {
  co_question_type: string;
  question_count: number;
  graded_question_count: number;
  avg_score_rate_pct: number;
  weak_question_count: number;
  top_error_tags: string[];
  error_tag_stats?: ErrorTagStat[];
}

/** 逐题学情统计行。 */
export interface AnalyticsQuestionRow {
  question_id: number;
  question_no: string;
  title: string;
  capability_tier: string;
  co_question_type?: string;
  verifier_plugin?: string | null;
  max_score: number;
  graded_count?: number;
  avg_score: number;
  score_rate_pct: number;
  needs_attention_count?: number;
  teacher_adjusted_count?: number;
  top_missed_points?: AnalyticsMissedPoint[];
  top_error_tags?: string[];
  error_tag_stats?: ErrorTagStat[];
  advice: string;
}

export interface AnalyticsResponse {
  summary: AssignmentSummary;
  confirmed_avg_score: number;
  avg_score_rate_pct?: number;
  stats_scope?: 'all' | 'confirmed';
  question_stats: AnalyticsQuestionRow[];
  co_tier_stats?: AnalyticsTierStat[];
  co_type_stats?: AnalyticsCOTypeStat[];
  pipeline_stats?: AnalyticsPipelineStats;
  student_rows: Array<{
    submission_id: number;
    student_no: string;
    student_name: string;
    ai_draft_total: number;
    final_total: number | null;
    review_status: string;
  }>;
}

export interface AssignmentDetail extends AssignmentSummary {
  questions: QuestionItem[];
  missing_students: RosterEntry[];
}

export interface L2StepDiff {
  step: number;
  multiplier_bit?: string;
  judge_pair?: string;
  operation?: string;
  expected_shifted_p?: string;
  expected_shifted_q?: string;
  student_shifted_p?: string;
  student_shifted_q?: string;
  expected_p?: string;
  expected_q?: string;
  student_p?: string;
  student_q?: string;
  expected_q_bit?: string;
  student_q_bit?: string;
  expected_remainder?: string;
  student_remainder?: string;
  status: 'exact_match' | 'carry_over_exempt' | 'independent_error' | 'missing' | 'ocr_uncertain';
  mismatch_indices?: number[];
  deducted_points: number;
  note: string;
}

export interface L3CheckItem {
  id: string;
  label: string;
  desc: string;
  points: number;
  mode: string;
  checked: boolean;
  ai_suggested: boolean;
  reason: string;
}

export type ScorePointStatus = 'hit' | 'miss' | 'partial' | 'manual';

/**
 * 得分点明细：AI 判分依据、对应分值与 OCR 原文证据摘录。
 * 复核台据此在 OCR 原文中颜色加重「得分的地方」，供教师人工核对得分是否正确。
 */
export interface ScorePoint {
  label: string;
  points: number;
  earned_points?: number;
  status: ScorePointStatus;
  evidence?: string;
  note?: string;
}

export interface UploadProgressState {
  currentFile: number;
  total: number;
  percent: number;
}

/** 后端分类器与策略分析管线元信息（对应 analyzer_registry.attachAnalysisProfile）。 */
export interface AnalysisProfile {
  strategy_id?: string;
  mode?: string;
  pipeline_stage?: string;
  classification_source?: string;
  confidence?: number;
  classification_confidence?: number;
  grading_confidence?: number;
  matched_rules?: string[];
  prompt_profile?: string;
  verifier_fallback_reason?: string;
}

/** 确定性验算器单项字段核查结果（对齐后端 WeightedFieldCheck，同时保留历史旧字段兼容）。 */
export interface VerifierCheckItem {
  // 后端规范输出字段
  field_name?: string;
  expected_standard?: string | number | null;
  expected_carry_over?: string | number | null;
  actual?: unknown;
  earned_points?: number;
  weight_points?: number;
  status?: string;
  message?: string;
  deducted?: boolean;
  // 历史旧字段兼容
  field?: string;
  label?: string;
  expected?: unknown;
  note?: string;
}

/** 确定性验算器与智能判分器输出的统一诊断差异结构（保留旧字段兼容历史数据）。 */
export interface VerifierDiff {
  co_question_type?: string;
  analysis_profile?: AnalysisProfile;
  plugin_id?: string;
  plugin_name?: string;
  pipeline_stage?: string;
  checks?: VerifierCheckItem[];
  // Cache 直接映射 / 组相联映射
  expected_tag_bits?: number;
  expected_index_bits?: number;
  expected_set_index_bits?: number;
  expected_offset_bits?: number;
  expected_tag_entry_bits?: number;
  expected_total_bits?: number;
  expected_total_capacity_bits?: number;
  expected_total_kbits_label?: string;
  expected_hits?: number;
  expected_hit_rate?: number;
  // IEEE 754 浮点数（含旧字段兼容）
  expected_sign_bit?: string;
  expected_exponent_bits?: string;
  expected_mantissa_bits?: string;
  expected_sign?: string;
  expected_exponent?: string;
  expected_mantissa?: string;
  expected_hex?: string;
  expected_decimal?: string;
  expected_binary?: string;
  // 流水线性能（含旧字段兼容）
  expected_clock_cycle_ns?: number;
  expected_total_time_ns?: number;
  expected_total_cycles?: number;
  expected_cpi?: number;
  expected_speedup?: number;
  expected_throughput?: number;
  expected_efficiency?: number;
  // 主存扩展计算
  expected_word_groups?: number;
  expected_bit_chips_per_group?: number;
  expected_total_chips?: number;
  expected_chip_addr_lines?: number;
  expected_total_addr_lines?: number;
  expected_decoder_inputs?: number;
  expected_group_ranges?: string[];
  // 虚存分页地址变换（virtual_mem_paging）
  expected_vpn_bits?: number;
  expected_ppn_bits?: number;
  expected_page_offset_bits?: number;
  expected_page_table_entries?: number;
  expected_page_table_size_bytes?: number;
  expected_page_table_size_label?: string;
  expected_physical_addr?: string;
  // 指令系统与寻址方式（isa_addressing）
  expected_opcode_bits?: number;
  expected_addr_bits?: number;
  expected_effective_addr?: string;
  expected_operand_value?: string;
  expected_max_instructions?: number;
  // L2 二进制竖式乘除
  x_twos?: string;
  neg_x_twos?: string;
  y_twos?: string;
  expected_product_twos?: string;
  expected_product?: string;
  expected_product_sign_mag?: string;
  expected_product_bits?: string;
  overflow?: boolean;
  expected_quotient?: string;
  expected_remainder?: string;
  expected_quotient_sign?: string;
  total_independent_errors?: number;
  total_carry_over_exemptions?: number;
  total_ocr_uncertain?: number;
  step_diffs?: L2StepDiff[];
  // 诊断摘要、错因标签与降级原因
  summary?: string;
  error_tags?: string[];
  verifier_fallback_reason?: string;
  matched_dimensions?: string[];
  missed_dimensions?: string[];
  relevance_passed?: boolean;
  score_points?: ScorePoint[];
  [key: string]: unknown;
}

export interface SubmissionQuestionGrade {
  id: number;
  question_id: number;
  question_no: string;
  question_title: string;
  capability_tier: string;
  max_score: number;
  reference_image_url: string | null;
  extracted_content_json: { ocr_text?: string };
  verifier_diff_json: VerifierDiff;
  checklist_state_json: L3CheckItem[];
  cropped_diagram_url: string | null;
  ai_draft_score: number;
  final_score: number;
  needs_attention: boolean;
  attention_reason: string;
  feedback: string;
  teacher_adjusted: boolean;
  question_page_index?: number | null;
}

export interface SubmissionDetail {
  id: number;
  assignment_id: number;
  student_no: string;
  student_name: string;
  review_status: 'pending_ocr' | 'ocr_failed' | 'ai_draft' | 'teacher_confirmed';
  priority_score: number;
  priority_tags: string[];
  ai_draft_total: number;
  final_total: number | null;
  teacher_comment: string;
  pages: Array<{ asset_id: number; preview_url: string; archive_url: string; thumb_url: string }>;
  question_grades: SubmissionQuestionGrade[];
}

export interface RuntimeSettings {
  ocr_prompt: string;
  analyze_rubric_prompt: string;
  llm_api_base_url: string;
  llm_api_key: string;
  llm_model_name: string;
  llm_timeout_seconds?: number;
  llm_max_tokens?: number;
  image_lossless_slim_enabled: boolean;
  mandatory_human_review_locked: boolean;
  verifier_plugins: Array<{ plugin_id: string; name: string; enabled: boolean }>;
}

let onUnauthorizedCb: (() => void) | null = null;

/** 注册会话过期（401）全局回调，用于自动切回登录页。 */
export function setUnauthorizedHandler(cb: (() => void) | null): void {
  onUnauthorizedCb = cb;
}

/** 从非 2xx 响应体中提取可读错误文案（支持 JSON detail / 422 数组 / HTML 网关错误页清洗）。 */
function parseHttpErrorMessage(text: string, fallback: string): string {
  if (!text) return fallback;
  try {
    const raw: unknown = JSON.parse(text);
    if (raw && typeof raw === 'object' && !Array.isArray(raw)) {
      const parsed = raw as { detail?: unknown; error?: unknown; message?: unknown };
      if (typeof parsed.detail === 'string' && parsed.detail.trim()) {
        return parsed.detail.trim();
      }
      if (Array.isArray(parsed.detail)) {
        const joined = parsed.detail
          .map((item) => {
            if (typeof item === 'string') return item.trim();
            if (!item || typeof item !== 'object') return '';
            const rec = item as { loc?: unknown[]; msg?: unknown };
            const field = Array.isArray(rec.loc)
              ? rec.loc.filter((x) => x !== 'body').join('.')
              : '';
            const msg = typeof rec.msg === 'string' ? rec.msg.trim() : '';
            return field && msg ? `${field}: ${msg}` : msg;
          })
          .filter(Boolean)
          .join('；');
        if (joined) return joined;
      }
      if (typeof parsed.error === 'string' && parsed.error.trim()) {
        return parsed.error.trim();
      }
      if (typeof parsed.message === 'string' && parsed.message.trim()) {
        return parsed.message.trim();
      }
    }
  } catch {
    const plain = text
      .replace(/<style[\s\S]*?<\/style>/gi, ' ')
      .replace(/<script[\s\S]*?<\/script>/gi, ' ')
      .replace(/<[^>]+>/g, ' ')
      .replace(/\s+/g, ' ')
      .trim();
    if (plain) {
      return plain.length > 180 ? `${plain.slice(0, 180)}…` : plain;
    }
  }
  return fallback;
}

/** 统一 JSON 请求辅助函数（自动解析后端错误明细并处理会话过期 401）。 */
async function requestJson<T>(url: string, init?: RequestInit): Promise<T> {
  let resp: Response;
  try {
    resp = await fetch(url, { credentials: 'same-origin', ...init });
  } catch (err) {
    if (err instanceof Error && err.name === 'AbortError') {
      throw err;
    }
    throw new Error('网络连接失败或后端服务未响应，请确认 SmartGrader 服务已启动后重试');
  }
  if (!resp.ok) {
    if (resp.status === 401 && !url.startsWith('/api/auth/')) {
      onUnauthorizedCb?.();
    }
    const text = await resp.text();
    throw new Error(parseHttpErrorMessage(text, `HTTP ${resp.status}`));
  }
  if (resp.status === 204) {
    return undefined as T;
  }
  return resp.json() as Promise<T>;
}

/**
 * AbortController 取舍说明（逐端点评估）：
 * - 仅刷新批量的 4 个 GET（任务列表/详情/复核队列/学情）接受 signal：App 内 refreshActiveAssignment
 *   与终审刷新共享一个控制器，新请求发起时 abort 旧在途，节省带宽（正确性仍由 seq 守卫兜底）。
 * - POST/变更端点不加：busy 标志已禁用重复提交，seq 守卫已防过期覆盖，abort 无收益。
 * - fetchCurrentUser 启动单次、fetchSettings 单飞，无并发在途场景。
 */

/** 获取全部作业任务摘要列表。 */
export function fetchAssignments(signal?: AbortSignal): Promise<AssignmentSummary[]> {
  return requestJson('/api/assignments', { signal });
}

/** 新建作业任务。 */
export function createAssignment(payload: {
  title: string;
  course_name?: string;
  total_score?: number;
  roster_json?: RosterEntry[];
}): Promise<AssignmentSummary> {
  return requestJson('/api/assignments', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
}

/** 更新作业任务基础信息（可选同步学生名单 roster_json）。 */
export function updateAssignment(
  assignmentId: number,
  payload: {
    title?: string;
    course_name?: string;
    total_score?: number;
    roster_json?: RosterEntry[];
  },
): Promise<AssignmentSummary> {
  return requestJson(`/api/assignments/${assignmentId}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
}

/** 删除指定作业任务。 */
export function deleteAssignment(assignmentId: number): Promise<void> {
  return requestJson(`/api/assignments/${assignmentId}`, { method: 'DELETE' });
}

/** 获取作业详情与逐题标准。 */
export function fetchAssignmentDetail(id: number, signal?: AbortSignal): Promise<AssignmentDetail> {
  return requestJson(`/api/assignments/${id}`, { signal });
}

/** 获取按疑难优先级排序的全量人工复核队列。 */
export function fetchReviewQueue(
  id: number,
  signal?: AbortSignal,
): Promise<{ summary: AssignmentSummary; items: SubmissionDetail[] }> {
  return requestJson(`/api/assignments/${id}/review-queue`, { signal });
}

/** 上传已瘦身的学生手写照片（服务端执行 SHA-256 去重与 pyvips 三档派生）。 */
/**
 * 上传学生答卷图片。
 * 用 XMLHttpRequest 而非 fetch：只有 XHR 能拿到 upload.onprogress，用于上传进度条。
 */
export function uploadHomeworkImage(
  file: File,
  onProgress?: (percent: number) => void,
): Promise<{
  asset_id: number;
  deduplicated: boolean;
  saved_ratio: number;
  width: number;
  height: number;
  preview_url: string;
}> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', '/api/images/upload');
    xhr.withCredentials = true;
    xhr.timeout = 120_000;
    let interim = 0;
    xhr.upload.onprogress = (ev) => {
      if (!onProgress) return;
      if (ev.lengthComputable && ev.total > 0) {
        onProgress(Math.min(100, Math.max(0, Math.round((ev.loaded / ev.total) * 100))));
      } else {
        interim = Math.min(90, interim + 20);
        onProgress(interim);
      }
    };
    xhr.onload = () => {
      const text = xhr.responseText || '';
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          const parsed = JSON.parse(text);
          onProgress?.(100);
          resolve(parsed);
        } catch {
          reject(new Error('解析上传响应失败'));
        }
        return;
      }
      if (xhr.status === 401) {
        onUnauthorizedCb?.();
      }
      reject(new Error(parseHttpErrorMessage(text, `HTTP ${xhr.status}`)));
    };
    xhr.onerror = () => reject(new Error('上传请求失败，请检查网络'));
    xhr.ontimeout = () => reject(new Error('上传超时，请重试'));
    xhr.onabort = () => reject(new Error('上传已取消'));
    const fd = new FormData();
    fd.append('file', file);
    xhr.send(fd);
  });
}

/** 批量初评实时进度（前端进度条轮询）。 */
export interface GradeProgress {
  assignment_id: number;
  running: boolean;
  total: number;
  processed: number;
  succeeded?: number;
  failed: number;
  current_student: string;
  current_question: string;
  last_error?: string;
}

export function fetchGradeProgress(
  assignmentId: number,
  signal?: AbortSignal,
): Promise<GradeProgress> {
  return requestJson(`/api/assignments/${assignmentId}/grade-progress`, { signal });
}

/** 为学生创建提交并绑定图片资产（支持 replace 覆盖或 append 追加页）。 */
export function createSubmission(
  assignmentId: number,
  studentNo: string,
  studentName: string,
  pageImageIds: number[],
  mode: 'replace' | 'append' = 'replace',
): Promise<SubmissionDetail> {
  return requestJson(`/api/assignments/${assignmentId}/submissions`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      student_no: studentNo,
      student_name: studentName,
      page_image_ids: pageImageIds,
      mode,
    }),
  });
}

/** 删除学生提交记录。 */
export function deleteSubmission(submissionId: number): Promise<void> {
  return requestJson(`/api/submissions/${submissionId}`, { method: 'DELETE' });
}

/** 触发整班作业初评（后台异步执行，返回 202 Accepted 与初始进度）。 */
export function triggerGrading(
  assignmentId: number,
): Promise<{ accepted?: boolean; processed_count?: number; progress?: GradeProgress; summary?: AssignmentSummary }> {
  return requestJson(`/api/assignments/${assignmentId}/grade`, { method: 'POST' });
}

/** 提交单份人工终审确认（状态流转至 teacher_confirmed）。 */
export function confirmSubmission(
  submissionId: number,
  questionScores: Array<{
    question_id: number;
    final_score: number;
    checklist_state_json?: L3CheckItem[];
  }>,
  teacherComment: string,
): Promise<SubmissionDetail> {
  return requestJson(`/api/submissions/${submissionId}/confirm`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ question_scores: questionScores, teacher_comment: teacherComment }),
  });
}

/** 上传标准参考图（兼容接口，使用 XHR 支持上传进度回调）。 */
export function reverseRubricImage(
  capabilityTier: string,
  file: File,
  onProgress?: (percent: number) => void,
): Promise<{
  reference_image_id: number;
  reference_image_url: string;
  verifier_plugin: string | null;
  verifier_params: Record<string, unknown>;
  suggested_title: string;
  note: string;
  checklist_items: Array<{ id: string; label: string; desc: string; points: number; mode: string }>;
}> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', '/api/questions/reverse-rubric');
    xhr.withCredentials = true;
    xhr.timeout = 120_000;
    let interim = 0;
    xhr.upload.onprogress = (ev) => {
      if (!onProgress) return;
      if (ev.lengthComputable && ev.total > 0) {
        onProgress(Math.min(100, Math.max(0, Math.round((ev.loaded / ev.total) * 100))));
      } else {
        interim = Math.min(90, interim + 20);
        onProgress(interim);
      }
    };
    xhr.onload = () => {
      const text = xhr.responseText || '';
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          const parsed = JSON.parse(text);
          onProgress?.(100);
          resolve(parsed);
        } catch {
          reject(new Error('解析上传响应失败'));
        }
        return;
      }
      if (xhr.status === 401) {
        onUnauthorizedCb?.();
      }
      reject(new Error(parseHttpErrorMessage(text, `HTTP ${xhr.status}`)));
    };
    xhr.onerror = () => reject(new Error('上传请求失败，请检查网络'));
    xhr.ontimeout = () => reject(new Error('上传超时，请重试'));
    xhr.onabort = () => reject(new Error('上传已取消'));
    const fd = new FormData();
    fd.append('capability_tier', capabilityTier);
    fd.append('file', file);
    xhr.send(fd);
  });
}

/** 新增单题评价标准。 */
export function createQuestion(assignmentId: number, payload: QuestionPayload): Promise<QuestionItem> {
  return requestJson(`/api/assignments/${assignmentId}/questions`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
}

/** 持久化更新单题标准参考图、能力分级与核查清单。 */
export function updateQuestion(questionId: number, payload: QuestionPayload): Promise<QuestionItem> {
  return requestJson(`/api/questions/${questionId}`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
}

/** 删除指定题目。 */
export function deleteQuestion(questionId: number): Promise<void> {
  return requestJson(`/api/questions/${questionId}`, { method: 'DELETE' });
}

/** 获取学情统计数据与导出状态（支持 scope=all|confirmed 口径切换）。 */
export function fetchAnalytics(
  assignmentId: number,
  signal?: AbortSignal,
  scope?: 'all' | 'confirmed',
): Promise<AnalyticsResponse> {
  const qs = scope ? `?scope=${encodeURIComponent(scope)}` : '';
  return requestJson(`/api/assignments/${assignmentId}/analytics${qs}`, { signal });
}

/** 通过 fetch 下载成绩单 Excel（非 2xx 留在当前页抛出具体错误，避免 401/409/500 跳离 SPA 展示裸 JSON）。 */
export async function downloadAssignmentExcel(assignmentId: number, official: boolean): Promise<void> {
  const url = `/api/assignments/${assignmentId}/export?official=${official ? 'true' : 'false'}`;
  let resp: Response;
  try {
    resp = await fetch(url, { credentials: 'same-origin' });
  } catch {
    throw new Error('网络连接失败或后端服务未响应，无法导出成绩单');
  }
  if (!resp.ok) {
    if (resp.status === 401) {
      onUnauthorizedCb?.();
    }
    const text = await resp.text().catch(() => '');
    throw new Error(parseHttpErrorMessage(text, `导出失败 (HTTP ${resp.status})`));
  }
  const blob = await resp.blob();
  const cd = resp.headers.get('Content-Disposition') || '';
  let filename = `smartgrader_assignment_${assignmentId}_${official ? 'official' : 'draft'}.xlsx`;
  const utf8Match = cd.match(/filename\*=UTF-8''([^;]+)/i);
  const asciiMatch = cd.match(/filename="([^"]+)"/i);
  if (utf8Match?.[1]) {
    try {
      filename = decodeURIComponent(utf8Match[1]);
    } catch {
      filename = utf8Match[1];
    }
  } else if (asciiMatch?.[1]) {
    filename = asciiMatch[1];
  }
  const objUrl = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = objUrl;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  // 延迟释放 Blob URL，避免部分浏览器在触发下载前即失效
  window.setTimeout(() => URL.revokeObjectURL(objUrl), 1000);
}

/** 读取与更新OCR 转写服务 产线及大模型设置。 */
export function fetchSettings(): Promise<RuntimeSettings> {
  return requestJson('/api/settings');
}

export function saveSettings(payload: Partial<RuntimeSettings>): Promise<RuntimeSettings> {
  return requestJson('/api/settings', {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
}

/** 连通性探测结果：后端按模式返回 mode / status_code，OpenAI 兼容端点还会带 models 列表与诊断信息。 */
export interface ConnectionProbe {
  ok: boolean;
  endpoint: string;
  detail: string;
  mode?: string;
  status_code?: number;
  latency_ms?: number;
  models?: string[];
  configured_model?: string;
  model_matched?: boolean;
}

export interface ProbeOverridePayload {
  llm_api_base_url?: string;
  llm_api_key?: string;
  llm_model_name?: string;
  llm_timeout_seconds?: number;
}

export interface SystemLogEntry {
  id: number;
  timestamp: string;
  level: 'INFO' | 'WARN' | 'ERROR';
  source: string;
  message: string;
  detail?: string;
}

export interface SystemLogsResponse {
  entries: SystemLogEntry[];
  last_id: number;
}

/** 测试 OCR 服务接口连通性。 */
/** 逐题作答页绑定改判：用指定页图重判单题分数（默认复用 OCR 缓存，传 force_ocr 可强制重跑 OCR）。 */
export function regradeGrade(
  submissionId: number,
  gradeId: number,
  pageIndex: number,
  forceOcr = false,
): Promise<SubmissionDetail> {
  return requestJson(`/api/submissions/${submissionId}/grades/${gradeId}/regrade`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ page_index: pageIndex, force_ocr: forceOcr }),
  });
}

/** 一键 AI 复测（全班）：默认仅重判未终审提交并复用 OCR 缓存，后台异步返回 202 Accepted。 */
export function regradeAllAssignment(
  assignmentId: number,
  opts?: { include_confirmed?: boolean; force_ocr?: boolean },
): Promise<{ accepted?: boolean; regraded_count?: number; progress?: GradeProgress; summary?: AssignmentSummary }> {
  return requestJson(`/api/assignments/${assignmentId}/regrade`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      include_confirmed: opts?.include_confirmed ?? false,
      force_ocr: opts?.force_ocr ?? false,
    }),
  });
}

/** 一键 AI 复测（单份）：按最新题目要求重判该份全部题目（支持 force_ocr 强制重跑 OCR）。 */
export function regradeSubmission(
  submissionId: number,
  opts?: { force_ocr?: boolean },
): Promise<SubmissionDetail> {
  return requestJson(`/api/submissions/${submissionId}/regrade`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ force_ocr: opts?.force_ocr ?? false }),
  });
}

/**
 * 上传 Excel / CSV 学生名单并解析为草案（不落库）。
 * 收图页回填名单弹窗，教师确认后经 updateAssignment 保存。
 */
export function importRoster(
  assignmentId: number,
  file: File,
): Promise<{ roster_json: RosterEntry[]; count: number }> {
  const fd = new FormData();
  fd.append('file', file);
  return requestJson(`/api/assignments/${assignmentId}/import-roster`, {
    method: 'POST',
    body: fd,
  });
}

export interface RubricAnalyzePayload {
  question_no: string;
  title: string;
  capability_tier: string;
  max_score: number;
  custom_prompt: string;
  standard_answer: string;
  reference_image_id: number | null;
  checklist_items_json: ChecklistItemDraft[];
}

export interface RubricAnalyzeResult {
  checklist_items: ChecklistItemDraft[];
  note: string;
  degraded: boolean;
}

/**
 * 一键 AI 分析采分点：由题目/标准答案/（可选）标准参考图推导采分核查清单。
 * 不落库：题目与标准页回填清单编辑器，教师复核确认后随「保存修改」落库。
 */
export function analyzeRubric(payload: RubricAnalyzePayload): Promise<RubricAnalyzeResult> {
  return requestJson('/api/questions/analyze-rubric', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
}

/** 启动或刷新时探测当前已保存的 AI（LLM/OCR）服务连通性，所有已登录角色均可调用。 */
export function fetchAiStatus(signal?: AbortSignal): Promise<ConnectionProbe> {
  return requestJson('/api/settings/ai-status', { signal });
}

export function testOcrConnection(override?: ProbeOverridePayload): Promise<ConnectionProbe> {
  return requestJson('/api/settings/test-ocr', {
    method: 'POST',
    headers: override ? { 'Content-Type': 'application/json' } : undefined,
    body: override ? JSON.stringify(override) : undefined,
  });
}

/** 测试语义大模型（LLM）接口连通性（支持直接探测当前表单未保存的地址与模型）。 */
export function testLlmConnection(override?: ProbeOverridePayload): Promise<ConnectionProbe> {
  return requestJson('/api/settings/test-llm', {
    method: 'POST',
    headers: override ? { 'Content-Type': 'application/json' } : undefined,
    body: override ? JSON.stringify(override) : undefined,
  });
}

/** 读取后端运行日志与连接诊断记录。 */
export function fetchSystemLogs(
  sinceId = 0,
  level = '',
  limit = 300,
): Promise<SystemLogsResponse> {
  const params = new URLSearchParams();
  if (sinceId > 0) params.set('since_id', String(sinceId));
  if (level) params.set('level', level);
  if (limit > 0) params.set('limit', String(limit));
  const qs = params.toString();
  return requestJson(`/api/logs${qs ? `?${qs}` : ''}`);
}

/** 管理员清空后端运行日志缓冲区。 */
export function clearSystemLogs(): Promise<SystemLogsResponse> {
  return requestJson('/api/logs', { method: 'DELETE' });
}

/** 查询当前登录教师身份（未登录时返回 null）。 */
export async function fetchCurrentUser(): Promise<TeacherProfile | null> {
  let resp: Response;
  try {
    resp = await fetch('/api/auth/me', { credentials: 'same-origin' });
  } catch (err) {
    if (err instanceof Error && err.name === 'AbortError') {
      throw err;
    }
    throw new Error('网络连接失败或后端服务未响应，请确认 SmartGrader 服务已启动后重试');
  }
  if (resp.status === 401) return null;
  if (!resp.ok) {
    const text = await resp.text().catch(() => '');
    throw new Error(parseHttpErrorMessage(text, `HTTP ${resp.status}`));
  }
  try {
    return (await resp.json()) as TeacherProfile;
  } catch {
    throw new Error('后端返回了无法解析的响应数据');
  }
}

/** 幂等访客会话：前端免登录/注册直进工作台（首进创建默认教师账号）。 */
export function guestTeacher(): Promise<{ user: TeacherProfile }> {
  return requestJson('/api/auth/guest', { method: 'POST' });
}
