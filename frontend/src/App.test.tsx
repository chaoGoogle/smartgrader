/**
 * App.tsx 组件级测试（不贪深）：vi.mock('./api/client') 整模块桩。
 * 冒烟：authChecked 前占位 → 未登录渲染登录/注册表单（可切换 tab）→
 *       登录失败错误提示 → 登录成功总览页渲染。
 * 行为 3 个：
 * 1) 分数输入草稿态——清空显空不显 0、再输入不拼「012」，终审提交取 clamp 后新值；
 * 2) safeQuestionIdx clamp——题目数收缩（终审刷新）后选中索引回退末题；
 * 3) 复核台渲染与确认终审调用（confirmSubmission 载荷）。
 * 仅驱动 App 首屏渲染路径与少量 user-event 交互，不为测而重构 App。
 */
import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import App from './App';
import * as client from './api/client';
import type {
  AssignmentDetail,
  AssignmentSummary,
  RuntimeSettings,
  SubmissionDetail,
  TeacherProfile,
} from './api/client';

vi.mock('./api/client', () => ({
  confirmSubmission: vi.fn(),
  createSubmission: vi.fn(),
  fetchAnalytics: vi.fn(),
  fetchAssignmentDetail: vi.fn(),
  fetchAssignments: vi.fn(),
  fetchCurrentUser: vi.fn(),
  fetchReviewQueue: vi.fn(),
  fetchSettings: vi.fn(),
  loginTeacher: vi.fn(),
  logoutTeacher: vi.fn(),
  registerTeacher: vi.fn(),
  reverseRubricImage: vi.fn(),
  saveSettings: vi.fn(),
  setUnauthorizedHandler: vi.fn(),
  seed408Demo: vi.fn(),
  testOcrConnection: vi.fn(),
  triggerGrading: vi.fn(),
  updateQuestion: vi.fn(),
  uploadHomeworkImage: vi.fn(),
}));

// ---------- 固定数据工厂 ----------

const teacher: TeacherProfile = {
  id: 1,
  username: 'teacher_li',
  display_name: '李老师',
  role: 'admin',
};

const summary: AssignmentSummary = {
  id: 7,
  title: '408 第 8 轮作业',
  course_name: '计算机组成原理',
  total_score: 100,
  question_count: 3,
  roster_count: 10,
  submitted_count: 2,
  graded_count: 2,
  confirmed_count: 0,
  pending_review_count: 2,
  can_publish_official: false,
};

function makeQuestion(id: number, no: string, title: string) {
  return {
    id,
    assignment_id: 7,
    order_index: id,
    question_no: no,
    title,
    capability_tier: 'L1_SHORT_ANSWER',
    max_score: 10,
    reference_image_id: null,
    reference_image_url: null,
    diagram_as_scoring_point: false,
    verifier_plugin: null,
    verifier_params_json: {},
    checklist_items_json: [],
    custom_prompt: '',
  };
}

const q1 = makeQuestion(1, '第1题', 'CISC 与 RISC 对比');
const q2 = makeQuestion(2, '第2题', 'Cache 直接映射');
const q3 = makeQuestion(3, '第3题', 'Booth 乘法');

function makeDetail(questions: ReturnType<typeof makeQuestion>[]): AssignmentDetail {
  return { ...summary, questions, missing_students: [] };
}

function makeGrade(questionId: number, final: number) {
  return {
    id: questionId * 10,
    question_id: questionId,
    question_no: '第1题',
    question_title: 'CISC 与 RISC 对比',
    capability_tier: 'L1_SHORT_ANSWER',
    max_score: 10,
    reference_image_url: null,
    extracted_content_json: { ocr_text: '学生作答原文' },
    verifier_diff_json: {},
    checklist_state_json: [],
    cropped_diagram_url: null,
    ai_draft_score: final,
    final_score: final,
    needs_attention: false,
    attention_reason: '',
    feedback: 'AI 初评反馈',
    teacher_adjusted: false,
  };
}

function makeSubmission(id: number, name: string): SubmissionDetail {
  return {
    id,
    assignment_id: 7,
    student_no: '202614',
    student_name: name,
    review_status: 'ai_draft',
    priority_score: 1,
    priority_tags: ['疑难置顶'],
    ai_draft_total: 7,
    final_total: null,
    teacher_comment: '',
    pages: [{ asset_id: id, preview_url: `blob:preview-${id}`, archive_url: '', thumb_url: '' }],
    question_grades: [makeGrade(11, 7)],
  };
}

const settings: RuntimeSettings = {
  paddleocr_vl_base_url: 'http://localhost:8080',
  paddleocr_vl_token: '',
  paddleocr_vl_mock_mode: true,
  paddleocr_vl_use_orientation: true,
  paddleocr_vl_use_unwarping: false,
  llm_api_base_url: '',
  llm_api_key: '',
  llm_model_name: '',
  llm_mock_mode: true,
  image_lossless_slim_enabled: true,
  mandatory_human_review_locked: true,
  verifier_plugins: [],
};

const analytics = {
  summary,
  confirmed_avg_score: 7,
  question_stats: [],
  student_rows: [],
};

// vitest 未开 globals 时 RTL 自动 cleanup 不生效：显式卸载，防 DOM 跨用例残留
afterEach(cleanup);

// ---------- 用例 ----------

describe('App 冒烟', () => {
  beforeEach(() => {
    vi.resetAllMocks();
    vi.mocked(client.fetchCurrentUser).mockResolvedValue(teacher);
    vi.mocked(client.fetchAssignments).mockResolvedValue([summary]);
    vi.mocked(client.fetchSettings).mockResolvedValue(settings);
    vi.mocked(client.fetchAssignmentDetail).mockResolvedValue(makeDetail([q1, q2, q3]));
    vi.mocked(client.fetchReviewQueue).mockResolvedValue({
      summary,
      items: [makeSubmission(101, '王小明'), makeSubmission(102, '赵红')],
    });
    vi.mocked(client.fetchAnalytics).mockResolvedValue(analytics);
  });

  it('authChecked 前显示校验占位；未登录渲染登录/注册表单并可切换 tab', async () => {
    let resolveMe!: (value: TeacherProfile | null) => void;
    vi.mocked(client.fetchCurrentUser)
      .mockImplementationOnce(() => new Promise((r) => { resolveMe = r; }))
      .mockResolvedValue(null);
    const user = userEvent.setup();

    render(<App />);
    expect(screen.getByText('正在校验教师登录状态…')).toBeInTheDocument();

    resolveMe(null); // 会话校验完成 → 未登录
    expect(await screen.findByRole('button', { name: '登录工作台' })).toBeInTheDocument();
    expect(screen.getByText(/用户名（字母/)).toBeInTheDocument();

    // 切到注册 tab：出现教师姓名输入
    await user.click(screen.getByRole('button', { name: /注册账号/ }));
    expect(screen.getByText('教师姓名')).toBeInTheDocument();

    // 切回登录 tab：教师姓名输入消失
    await user.click(screen.getByRole('button', { name: '教师登录' }));
    expect(screen.queryByText('教师姓名')).not.toBeInTheDocument();
  });

  it('登录失败：渲染表单错误提示', async () => {
    vi.mocked(client.fetchCurrentUser).mockResolvedValue(null);
    vi.mocked(client.loginTeacher).mockRejectedValue(new Error('用户名或密码错误'));
    const user = userEvent.setup();

    render(<App />);
    await screen.findByRole('button', { name: '登录工作台' });
    await user.type(screen.getByPlaceholderText('例如：teacher_li'), 'teacher_li');
    await user.type(document.querySelector('input[type="password"]') as HTMLInputElement, 'password123');
    await user.click(screen.getByRole('button', { name: '登录工作台' }));

    expect(await screen.findByText('用户名或密码错误')).toBeInTheDocument();
  });

  it('登录成功 → 总览页渲染（任务列表 + 侧栏教师信息）', async () => {
    vi.mocked(client.fetchCurrentUser)
      .mockResolvedValueOnce(null) // 挂载时未登录
      .mockResolvedValue(teacher); // 登录后 bootstrap 复查
    vi.mocked(client.loginTeacher).mockResolvedValue({ user: teacher });
    const user = userEvent.setup();

    render(<App />);
    await screen.findByRole('button', { name: '登录工作台' });
    await user.type(screen.getByPlaceholderText('例如：teacher_li'), 'teacher_li');
    await user.type(document.querySelector('input[type="password"]') as HTMLInputElement, 'password123');
    await user.click(screen.getByRole('button', { name: '登录工作台' }));

    expect(await screen.findByText('408 第 8 轮作业')).toBeInTheDocument(); // 任务列表行
    expect(screen.getByText('李老师')).toBeInTheDocument(); // 侧栏当前教师
  });
});

describe('App 行为：复核台分数草稿与终审提交', () => {
  beforeEach(() => {
    vi.resetAllMocks();
    vi.mocked(client.fetchCurrentUser).mockResolvedValue(teacher);
    vi.mocked(client.fetchAssignments).mockResolvedValue([summary]);
    vi.mocked(client.fetchSettings).mockResolvedValue(settings);
    vi.mocked(client.fetchAssignmentDetail).mockResolvedValue(makeDetail([q1, q2, q3]));
    vi.mocked(client.fetchReviewQueue).mockResolvedValue({
      summary,
      items: [makeSubmission(101, '王小明'), makeSubmission(102, '赵红')],
    });
    vi.mocked(client.fetchAnalytics).mockResolvedValue(analytics);
    vi.mocked(client.confirmSubmission).mockResolvedValue(makeSubmission(101, '王小明'));
  });

  it('分数输入草稿态：清空显空不显 0、再输入不拼「012」；终审提交取 clamp 后新值', async () => {
    const user = userEvent.setup();
    render(<App />);
    await screen.findByText('408 第 8 轮作业'); // 已登录总览

    await user.click(screen.getByRole('button', { name: /进入全量人工复核台/ }));
    const scoreInput = (await screen.findByRole('spinbutton')) as HTMLInputElement; // 单题分数输入框
    expect(scoreInput.value).toBe('7'); // 初始 = AI 草案 final_score

    await user.clear(scoreInput);
    expect(scoreInput.value).toBe(''); // 草稿承载空串，不回显 0

    await user.type(scoreInput, '12');
    expect(scoreInput.value).toBe('12'); // 直接覆盖，而非「012」拼接

    // 终审提交：12 被 clamp 至 max 10 → final_score 10
    await user.click(screen.getByRole('button', { name: /确认终审并下一份/ }));
    await waitFor(() =>
      expect(client.confirmSubmission).toHaveBeenCalledWith(
        101,
        [expect.objectContaining({ question_id: 11, final_score: 10 })],
        '',
      ),
    );
  });
});

describe('App 行为：safeQuestionIdx clamp', () => {
  beforeEach(() => {
    vi.resetAllMocks();
    vi.mocked(client.fetchCurrentUser).mockResolvedValue(teacher);
    vi.mocked(client.fetchAssignments).mockResolvedValue([summary]);
    vi.mocked(client.fetchSettings).mockResolvedValue(settings);
    vi.mocked(client.fetchAssignmentDetail)
      .mockResolvedValueOnce(makeDetail([q1, q2, q3])) // 初次 bootstrap
      .mockResolvedValue(makeDetail([q1])); // 终审后刷新：题目收缩为 1 题
    vi.mocked(client.fetchReviewQueue).mockResolvedValue({
      summary,
      items: [makeSubmission(101, '王小明'), makeSubmission(102, '赵红')],
    });
    vi.mocked(client.fetchAnalytics).mockResolvedValue(analytics);
    vi.mocked(client.confirmSubmission).mockResolvedValue(makeSubmission(101, '王小明'));
  });

  it('题目数收缩后选中索引回退末题，高亮与 activeQuestion 对齐', async () => {
    const user = userEvent.setup();
    render(<App />);
    await screen.findByText('408 第 8 轮作业');

    // 切到逐题标准页，选中第 2 题（selectedQuestionIdx = 1）
    await user.click(screen.getByRole('button', { name: /逐题评价标准/ }));
    expect(screen.getByText('逐题标准目录 (3)')).toBeInTheDocument();
    await user.click(screen.getByText('Cache 直接映射'));
    const q2Btn = screen.getByText('Cache 直接映射').closest('button') as HTMLButtonElement;
    expect(q2Btn.className).toContain('border-blue-600'); // 第 2 题高亮

    // 进复核台确认终审 → 刷新后 detail 收缩为 1 题（不重置 selectedQuestionIdx）
    await user.click(screen.getByRole('button', { name: /进入全量人工复核台/ }));
    await user.click(screen.getByRole('button', { name: /确认终审并下一份/ }));
    await waitFor(() => expect(client.confirmSubmission).toHaveBeenCalled());

    // 回逐题标准页：selectedQuestionIdx=1 被 clamp 到 0，仅第 1 题高亮
    await user.click(screen.getByRole('button', { name: /逐题评价标准/ }));
    expect(await screen.findByText('逐题标准目录 (1)')).toBeInTheDocument();
    const q1Btn = screen.getByText('CISC 与 RISC 对比').closest('button') as HTMLButtonElement;
    expect(q1Btn.className).toContain('border-blue-600'); // 回退末题高亮
    expect(
      screen.getByRole('heading', { name: /CISC 与 RISC 对比/ }),
    ).toBeInTheDocument(); // activeQuestion 面板对齐第 1 题
  });
});
