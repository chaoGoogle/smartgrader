export interface TeacherProfile {
  id: number;
  username: string;
  display_name: string;
  role: 'admin' | 'teacher';
}

/**
 * SmartGrader v2.3 前端 REST API 客户端封装。
 * 与 FastAPI 后端 /api/* 生产路由一一对应。
 */

export interface AssignmentSummary {
  id: number;
  title: string;
  course_name: string;
  total_score: number;
  question_count: number;
  roster_count: number;
  submitted_count: number;
  graded_count: number;
  confirmed_count: number;
  pending_review_count: number;
  can_publish_official: boolean;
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
  checklist_items_json: Array<{ id: string; label: string; desc: string; points: number; mode: string }>;
  custom_prompt: string;
}

export interface AssignmentDetail extends AssignmentSummary {
  questions: QuestionItem[];
  missing_students: Array<{ student_no: string; student_name: string; note?: string }>;
}

export interface L2StepDiff {
  step: number;
  multiplier_bit: string;
  operation: string;
  expected_shifted_p: string;
  expected_shifted_q: string;
  student_shifted_p: string;
  student_shifted_q: string;
  status: 'exact_match' | 'carry_over_exempt' | 'independent_error' | 'missing';
  mismatch_indices: number[];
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

export interface SubmissionQuestionGrade {
  id: number;
  question_id: number;
  question_no: string;
  question_title: string;
  capability_tier: string;
  max_score: number;
  reference_image_url: string | null;
  extracted_content_json: { ocr_text?: string };
  verifier_diff_json: { step_diffs?: L2StepDiff[]; summary?: string };
  checklist_state_json: L3CheckItem[];
  cropped_diagram_url: string | null;
  ai_draft_score: number;
  final_score: number;
  needs_attention: boolean;
  attention_reason: string;
  feedback: string;
  teacher_adjusted: boolean;
}

export interface SubmissionDetail {
  id: number;
  assignment_id: number;
  student_no: string;
  student_name: string;
  review_status: 'pending_ocr' | 'ai_draft' | 'teacher_confirmed';
  priority_score: number;
  priority_tags: string[];
  ai_draft_total: number;
  final_total: number | null;
  teacher_comment: string;
  pages: Array<{ asset_id: number; preview_url: string; archive_url: string; thumb_url: string }>;
  question_grades: SubmissionQuestionGrade[];
}

export interface RuntimeSettings {
  paddleocr_vl_base_url: string;
  paddleocr_vl_token: string;
  paddleocr_vl_mock_mode: boolean;
  paddleocr_vl_use_orientation: boolean;
  paddleocr_vl_use_unwarping: boolean;
  llm_api_base_url: string;
  llm_api_key: string;
  llm_model_name: string;
  llm_mock_mode: boolean;
  image_lossless_slim_enabled: boolean;
  mandatory_human_review_locked: boolean;
  verifier_plugins: Array<{ plugin_id: string; name: string; enabled: boolean }>;
}

let onUnauthorizedCb: (() => void) | null = null;

/** 注册会话过期（401）全局回调，用于自动切回登录页。 */
export function setUnauthorizedHandler(cb: (() => void) | null): void {
  onUnauthorizedCb = cb;
}

/** 统一 JSON 请求辅助函数（自动解析 FastAPI 错误明细并处理会话过期 401）。 */
async function requestJson<T>(url: string, init?: RequestInit): Promise<T> {
  const resp = await fetch(url, { credentials: 'same-origin', ...init });
  if (!resp.ok) {
    if (resp.status === 401 && !url.startsWith('/api/auth/')) {
      onUnauthorizedCb?.();
    }
    const text = await resp.text();
    let message = text || `HTTP ${resp.status}`;
    try {
      const parsed = JSON.parse(text) as { detail?: unknown };
      if (typeof parsed.detail === 'string' && parsed.detail) {
        message = parsed.detail;
      } else if (Array.isArray(parsed.detail)) {
        // 422 校验错误数组：逐条拼「字段: msg」，不再把整坨 JSON 甩给用户
        const joined = parsed.detail
          .map((item) => {
            const rec = item as { loc?: unknown[]; msg?: unknown };
            const field = Array.isArray(rec.loc)
              ? rec.loc.filter((x) => x !== "body").join(".")
              : "";
            const msg = String(rec.msg ?? "");
            return field ? `${field}: ${msg}` : msg;
          })
          .filter(Boolean)
          .join("；");
        if (joined) message = joined;
      }
    } catch {
      // 非 JSON 响应保持原文本
    }
    throw new Error(message);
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

/** 一键创建《计算机组成原理》(408) 示例任务并完成 L1/L2/L3 初评。 */
export function seed408Demo(): Promise<AssignmentSummary> {
  return requestJson('/api/assignments/seed-408-demo', { method: 'POST' });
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
export async function uploadHomeworkImage(file: File): Promise<{
  asset_id: number;
  deduplicated: boolean;
  saved_ratio: number;
  width: number;
  height: number;
  preview_url: string;
}> {
  const fd = new FormData();
  fd.append('file', file);
  return requestJson('/api/images/upload', { method: 'POST', body: fd });
}

/** 为学生创建提交并绑定图片资产。 */
export function createSubmission(
  assignmentId: number,
  studentNo: string,
  studentName: string,
  pageImageIds: number[],
): Promise<SubmissionDetail> {
  return requestJson(`/api/assignments/${assignmentId}/submissions`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      student_no: studentNo,
      student_name: studentName,
      page_image_ids: pageImageIds,
    }),
  });
}

/** 触发整班作业的飞桨 PaddleOCR-VL 路由初评。 */
export function triggerGrading(assignmentId: number): Promise<{ processed_count: number; summary: AssignmentSummary }> {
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

/** 上传标准参考图自动反推核查清单草案。 */
export async function reverseRubricImage(
  capabilityTier: string,
  file: File,
): Promise<{
  reference_image_id: number;
  reference_image_url: string;
  verifier_plugin: string | null;
  verifier_params: Record<string, unknown>;
  suggested_title: string;
  note: string;
  checklist_items: Array<{ id: string; label: string; desc: string; points: number; mode: string }>;
}> {
  const fd = new FormData();
  fd.append('capability_tier', capabilityTier);
  fd.append('file', file);
  return requestJson('/api/questions/reverse-rubric', { method: 'POST', body: fd });
}

/** 持久化更新单题标准参考图、能力分级与核查清单。 */
export function updateQuestion(
  questionId: number,
  payload: {
    order_index: number;
    question_no: string;
    title: string;
    capability_tier: string;
    max_score: number;
    reference_image_id: number | null;
    diagram_as_scoring_point: boolean;
    verifier_plugin: string | null;
    verifier_params_json: Record<string, unknown>;
    checklist_items_json: Array<{ id: string; label: string; desc: string; points: number; mode: string }>;
    custom_prompt: string;
  },
): Promise<QuestionItem> {
  return requestJson(`/api/questions/${questionId}`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
}

/** 获取学情诊断数据与签发门禁状态。 */
export function fetchAnalytics(assignmentId: number, signal?: AbortSignal): Promise<{
  summary: AssignmentSummary;
  confirmed_avg_score: number;
  question_stats: Array<{
    question_id: number;
    question_no: string;
    title: string;
    capability_tier: string;
    max_score: number;
    avg_score: number;
    score_rate_pct: number;
    advice: string;
  }>;
  student_rows: Array<{
    submission_id: number;
    student_no: string;
    student_name: string;
    ai_draft_total: number;
    final_total: number | null;
    review_status: string;
  }>;
}> {
  return requestJson(`/api/assignments/${assignmentId}/analytics`, { signal });
}

/** 读取与更新飞桨 PaddleOCR-VL 产线及大模型设置。 */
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

/** 测试飞桨 PaddleOCR-VL 官方接口连通性。 */
export function testOcrConnection(): Promise<{ ok: boolean; endpoint: string; detail: string }> {
  return requestJson('/api/settings/test-ocr', { method: 'POST' });
}

/** 查询当前登录教师身份（未登录时返回 null）。 */
export async function fetchCurrentUser(): Promise<TeacherProfile | null> {
  const resp = await fetch('/api/auth/me', { credentials: 'same-origin' });
  if (resp.status === 401) return null;
  if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
  return (await resp.json()) as TeacherProfile;
}

/** 注册教师账号（首位注册自动成为系统管理员）。 */
export function registerTeacher(
  username: string,
  displayName: string,
  password: string,
): Promise<{ user: TeacherProfile }> {
  return requestJson('/api/auth/register', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username, display_name: displayName, password }),
  });
}

/** 教师账号登录。 */
export function loginTeacher(username: string, password: string): Promise<{ user: TeacherProfile }> {
  return requestJson('/api/auth/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username, password }),
  });
}

/** 退出教师登录态。 */
export function logoutTeacher(): Promise<{ status: string }> {
  return requestJson('/api/auth/logout', { method: 'POST' });
}
