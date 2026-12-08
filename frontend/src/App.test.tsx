/**
 * App 组件级测试：vi.mock('./api/client') 整模块桩。
 * 覆盖：
 * 1) 冒烟：authChecked 前占位 → 无会话自动建访客会话直进工作台 → 失败提示；
 * 2) 复核台分数草稿态（清空显空不显 0、不拼「012」、blur 归一化、终审提交取 clamp 后值）；
 * 3) safeQuestionIdx clamp：题目数收缩后选中索引回退末题，高亮与编辑器对齐；
 * 4) 新建任务与无任务空状态渲染。
 */
import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import App from './App';
import * as client from './api/client';
// 预热懒加载 chunk：React.lazy 的 import() 命中模块缓存，避免 jsdom 高负载下 transform 停滞
import './pages/AnalyticsPage';
import './pages/ReviewPage';
import './pages/RubricPage';
import './pages/SettingsPage';
import './pages/UploadPage';
import type {
  AssignmentDetail,
  AssignmentSummary,
  RuntimeSettings,
  SubmissionDetail,
  TeacherProfile,
} from './api/client';

vi.mock('./api/client', () => ({
  confirmSubmission: vi.fn(),
  createAssignment: vi.fn(),
  createQuestion: vi.fn(),
  createSubmission: vi.fn(),
  deleteAssignment: vi.fn(),
  deleteQuestion: vi.fn(),
  deleteSubmission: vi.fn(),
  fetchAnalytics: vi.fn(),
  fetchAssignmentDetail: vi.fn(),
  fetchAssignments: vi.fn(),
  fetchCurrentUser: vi.fn(),
  fetchGradeProgress: vi.fn(),
  fetchReviewQueue: vi.fn(),
  fetchSettings: vi.fn(),
  guestTeacher: vi.fn(),
  analyzeRubric: vi.fn(),
  importRoster: vi.fn(),
  reverseRubricImage: vi.fn(),
  regradeSubmission: vi.fn(),
  saveSettings: vi.fn(),
  setUnauthorizedHandler: vi.fn(),
  testLlmConnection: vi.fn(),
  testOcrConnection: vi.fn(),
  triggerGrading: vi.fn(),
  updateAssignment: vi.fn(),
  updateQuestion: vi.fn(),
  uploadHomeworkImage: vi.fn(),
}));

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
  roster_json: [],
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
    capability_tier: 'L1_TEXT',
    max_score: 10,
    reference_image_id: null,
    reference_image_url: null,
    diagram_as_scoring_point: false,
    verifier_plugin: null,
    verifier_params_json: {},
    checklist_items_json: [],
    custom_prompt: '',
    standard_answer: '',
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
    capability_tier: 'L1_TEXT',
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
    priority_tags: ['待复核'],
    ai_draft_total: 7,
    final_total: null,
    teacher_comment: '',
    pages: [{ asset_id: id, preview_url: `blob:preview-${id}`, archive_url: '', thumb_url: '' }],
    question_grades: [makeGrade(11, 7)],
  };
}

const settings: RuntimeSettings = {
  ocr_prompt: '',
  llm_api_base_url: '',
  llm_api_key: '',
  llm_model_name: '',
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

afterEach(cleanup);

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

  it('authChecked 前显示校验占位；无会话自动建访客会话直进工作台', async () => {
    let resolveMe!: (value: TeacherProfile | null) => void;
    vi.mocked(client.fetchCurrentUser)
      .mockImplementationOnce(() => new Promise((r) => { resolveMe = r; }))
      .mockResolvedValue(null);
    vi.mocked(client.guestTeacher).mockResolvedValue({ user: teacher });

    render(<App />);
    expect(screen.getByText('正在校验教师登录状态…')).toBeInTheDocument();

    resolveMe(null);
    expect(await screen.findByRole('cell', { name: /408 第 8 轮作业/ })).toBeInTheDocument();
    expect(screen.getByText('李老师')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '登录工作台' })).not.toBeInTheDocument();
  });

  it('访客会话建立失败：弹出失败提示', async () => {
    vi.mocked(client.fetchCurrentUser).mockResolvedValue(null);
    vi.mocked(client.guestTeacher).mockRejectedValue(new Error('访客接口不可用'));

    render(<App />);
    expect(await screen.findByRole('alert')).toHaveTextContent('失败');
  });

  it('无任务时切换子页面显示清晰空状态提示而非白屏', async () => {
    vi.mocked(client.fetchAssignments).mockResolvedValue([]);
    const user = userEvent.setup();
    render(<App />);
    expect(await screen.findByText(/暂无作业任务/, undefined, { timeout: 10000 })).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '题目与标准' }));
    expect(
      await screen.findByText('尚未选择作业任务', {}, { timeout: 10000 }),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '收图与初评' }));
    expect(
      await screen.findByText('尚未选择作业任务', {}, { timeout: 10000 }),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '学情与导出' }));
    expect(
      await screen.findByText('尚未选择作业任务', {}, { timeout: 10000 }),
    ).toBeInTheDocument();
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
    await screen.findByRole('cell', { name: /408 第 8 轮作业/ });

    await user.click(screen.getByRole('button', { name: /进入人工复核/ }));
    const scoreInput = (await screen.findByRole('spinbutton')) as HTMLInputElement;
    expect(scoreInput.value).toBe('7');

    await user.clear(scoreInput);
    expect(scoreInput.value).toBe('');

    await user.type(scoreInput, '12');
    expect(scoreInput.value).toBe('12');

    await user.click(await screen.findByRole('button', { name: /确认终审并切换下一份/ }));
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
      .mockResolvedValueOnce(makeDetail([q1, q2, q3]))
      .mockResolvedValue(makeDetail([q1]));
    vi.mocked(client.fetchReviewQueue).mockResolvedValue({
      summary,
      items: [makeSubmission(101, '王小明'), makeSubmission(102, '赵红')],
    });
    vi.mocked(client.fetchAnalytics).mockResolvedValue(analytics);
    vi.mocked(client.confirmSubmission).mockResolvedValue(makeSubmission(101, '王小明'));
  });

  it('题目数收缩后选中索引回退末题，高亮与编辑器对齐', async () => {
    const user = userEvent.setup();
    render(<App />);
    await screen.findByRole('cell', { name: /408 第 8 轮作业/ });

    await user.click(screen.getByRole('button', { name: '题目与标准' }));
    expect(await screen.findByText('题目列表 (3)')).toBeInTheDocument();
    await user.click(screen.getByText('Cache 直接映射'));
    const q2Btn = screen.getByText('Cache 直接映射').closest('button') as HTMLButtonElement;
    expect(q2Btn.className).toContain('border-indigo-600');

    await user.click(screen.getByRole('button', { name: /进入人工复核/ }));
    await user.click(await screen.findByRole('button', { name: /确认终审并切换下一份/ }));
    await waitFor(() => expect(client.confirmSubmission).toHaveBeenCalled());

    await user.click(screen.getByRole('button', { name: '题目与标准' }));
    expect(await screen.findByText('题目列表 (1)')).toBeInTheDocument();
    const q1Btn = screen.getByText('CISC 与 RISC 对比').closest('button') as HTMLButtonElement;
    expect(q1Btn.className).toContain('border-indigo-600');
    expect(
      screen.getByRole('heading', { name: /CISC 与 RISC 对比/ }),
    ).toBeInTheDocument();
  });
});
