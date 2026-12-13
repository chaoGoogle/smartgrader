/**
 * App 组件级测试：vi.mock('./api/client') 整模块桩。
 * 覆盖：
 * 1) 冒烟：authChecked 前占位 → 无会话自动建访客会话直进工作台 → 失败提示；
 * 2) 复核台分数草稿态（清空显空不显 0、不拼「012」、blur 归一化、终审提交取 clamp 后值）；
 * 3) safeQuestionIdx clamp：题目数收缩后选中索引回退末题，高亮与编辑器对齐；
 * 4) 新建任务与无任务空状态渲染。
 */
import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import App from './App';
import * as client from './api/client';
import * as imageSlimmer from './utils/imageSlimmer';
// 预热懒加载 chunk：React.lazy 的 import() 命中模块缓存，避免 jsdom 高负载下 transform 停滞
import './pages/AnalyticsPage';
import './pages/ReviewPage';
import './pages/RubricPage';
import './pages/SettingsPage';
import './pages/UploadPage';
import type {
  AssignmentDetail,
  AssignmentSummary,
  ChecklistItemDraft,
  QuestionItem,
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
  fetchAiStatus: vi.fn(),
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
  regradeAllAssignment: vi.fn(),
  regradeGrade: vi.fn(),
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

function makeQuestion(id: number, no: string, title: string): QuestionItem {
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
    checklist_items_json: [] as ChecklistItemDraft[],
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
  analyze_rubric_prompt: '',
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
    vi.mocked(client.fetchAiStatus).mockResolvedValue({
      ok: true,
      endpoint: 'http://127.0.0.1:1234/v1',
      detail: '已连通',
    });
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
      await screen.findByText(/再配置题目与评分标准/, {}, { timeout: 10000 }),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '收图与初评' }));
    expect(
      await screen.findByText(/再上传学生答卷/, {}, { timeout: 10000 }),
    ).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '学情与导出' }));
    expect(
      await screen.findByText(/再查看学情统计与导出成绩/, {}, { timeout: 10000 }),
    ).toBeInTheDocument();
  });
});

describe('App 行为：复核台分数草稿与终审提交', () => {
  beforeEach(() => {
    vi.resetAllMocks();
    vi.mocked(client.fetchCurrentUser).mockResolvedValue(teacher);
    vi.mocked(client.fetchAssignments).mockResolvedValue([summary]);
    vi.mocked(client.fetchSettings).mockResolvedValue(settings);
    vi.mocked(client.fetchAiStatus).mockResolvedValue({
      ok: true,
      endpoint: 'http://127.0.0.1:1234/v1',
      detail: '已连通',
    });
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
    vi.mocked(client.fetchAiStatus).mockResolvedValue({
      ok: true,
      endpoint: 'http://127.0.0.1:1234/v1',
      detail: '已连通',
    });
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
    const q2Btn = screen.getByRole('button', { name: /第2题.*Cache 直接映射/ }) as HTMLButtonElement;
    await user.click(q2Btn);
    expect(q2Btn.parentElement?.className).toContain('border-[#3291ff]');

    await user.click(screen.getByRole('button', { name: /进入人工复核/ }));
    await user.click(await screen.findByRole('button', { name: /确认终审并切换下一份/ }));
    await waitFor(() => expect(client.confirmSubmission).toHaveBeenCalled());

    await user.click(screen.getByRole('button', { name: '题目与标准' }));
    expect(await screen.findByText('题目列表 (1)')).toBeInTheDocument();
    const q1Btn = screen.getByText('CISC 与 RISC 对比').closest('button') as HTMLButtonElement;
    expect(q1Btn.parentElement?.className).toContain('border-[#3291ff]');
    expect(
      screen.getByRole('heading', { name: /CISC 与 RISC 对比/ }),
    ).toBeInTheDocument();
  });
});

describe('App Milestone 3：提示词保存、参考图进度与采分点隔离、整数上传计数', () => {
  beforeEach(() => {
    vi.resetAllMocks();
    vi.spyOn(imageSlimmer, 'slimImageBeforeUpload').mockImplementation(async (f) => ({
      file: f,
      mimeType: 'image/webp',
      width: 100,
      height: 100,
      resized: false,
      sha256: 'abc',
      originalSize: 1024,
      slimmedSize: 512,
      savedPercent: '50%',
    }));
    vi.mocked(client.fetchCurrentUser).mockResolvedValue(teacher);
    vi.mocked(client.fetchAssignments).mockResolvedValue([summary]);
    vi.mocked(client.fetchSettings).mockResolvedValue(settings);
    vi.mocked(client.fetchAiStatus).mockResolvedValue({
      ok: true,
      endpoint: 'http://127.0.0.1:1234/v1',
      detail: '已连通',
    });
    vi.mocked(client.fetchAssignmentDetail).mockResolvedValue(
      makeDetail([
        {
          ...q1,
          checklist_items_json: [
            { id: 'c1', label: '原有采分点', desc: '说明', points: 10, mode: 'l1_semantic' },
          ],
        },
        {
          ...q2,
          capability_tier: 'L1_DIAGRAM_CALC',
          max_score: 25,
          verifier_plugin: 'cache_direct_map',
          verifier_params_json: { main_mem_addr_bits: 32 },
          checklist_items_json: [
            { id: 'd1', label: '框图', desc: '', points: 10, mode: 'code_verify' },
            { id: 'd2', label: '推导', desc: '', points: 10, mode: 'code_verify' },
          ],
        },
      ]),
    );
    vi.mocked(client.fetchReviewQueue).mockResolvedValue({
      summary,
      items: [makeSubmission(101, '王小明')],
    });
    vi.mocked(client.fetchAnalytics).mockResolvedValue(analytics);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('系统设置：保存 analyze_rubric_prompt 并持久化透传', async () => {
    vi.mocked(client.saveSettings).mockResolvedValue({
      ...settings,
      analyze_rubric_prompt: '自定义采分分析规则',
    });
    const user = userEvent.setup();
    render(<App />);
    await screen.findByRole('cell', { name: /408 第 8 轮作业/ });

    await user.click(screen.getByRole('button', { name: '引擎设置' }));
    const promptInput = await screen.findByLabelText(/AI 分析采分点提示词/);
    await user.type(promptInput, '自定义采分分析规则');
    await user.click(screen.getByRole('button', { name: '保存配置' }));

    await waitFor(() =>
      expect(client.saveSettings).toHaveBeenCalledWith(
        expect.objectContaining({ analyze_rubric_prompt: '自定义采分分析规则' }),
      ),
    );
    expect(await screen.findByRole('status')).toHaveTextContent('成功');
  });

  it('题目与标准：上传与删除参考图展示进度且完整保留未保存采分点编辑，不触发 reverse-rubric', async () => {
    let resolveUpload!: (res: {
      asset_id: number;
      deduplicated: boolean;
      saved_ratio: number;
      width: number;
      height: number;
      preview_url: string;
    }) => void;
    vi.mocked(client.uploadHomeworkImage).mockImplementation(
      (_file, onProgress) =>
        new Promise((resolve) => {
          onProgress?.(42);
          resolveUpload = resolve;
        }),
    );
    vi.mocked(client.updateQuestion).mockImplementation(async (_id, payload) => ({
      ...q1,
      ...payload,
      reference_image_url: payload.reference_image_id ? `/api/images/${payload.reference_image_id}` : null,
    }));

    const user = userEvent.setup();
    render(<App />);
    await screen.findByRole('cell', { name: /408 第 8 轮作业/ });

    await user.click(screen.getByRole('button', { name: '题目与标准' }));
    expect(await screen.findByDisplayValue('原有采分点')).toBeInTheDocument();

    // 用户先手动添加一条未保存采分点
    await user.click(screen.getByRole('button', { name: /添加采分点/ }));
    expect(screen.getByDisplayValue('采分点 2')).toBeInTheDocument();

    // 上传参考图（模拟中间进度 42%）
    const refInput = document.querySelector('input[type="file"][accept="image/*"]') as HTMLInputElement;
    const file = new File(['png-bytes'], 'ref.png', { type: 'image/png' });
    await user.upload(refInput, file);

    expect(await screen.findByText(/正在上传标准参考图（42%）/)).toBeInTheDocument();
    expect(client.reverseRubricImage).not.toHaveBeenCalled();

    resolveUpload({
      asset_id: 88,
      deduplicated: false,
      saved_ratio: 0.2,
      width: 600,
      height: 400,
      preview_url: '/api/images/88',
    });

    await waitFor(() => expect(client.updateQuestion).toHaveBeenCalledTimes(1));
    // 未保存的新采分点依然保留在表单中
    expect(screen.getByDisplayValue('原有采分点')).toBeInTheDocument();
    expect(screen.getByDisplayValue('采分点 2')).toBeInTheDocument();
    expect(screen.getByAltText('本题标准参考图')).toHaveAttribute('src', '/api/images/88');

    // 删除参考图后，未保存的新采分点依然保留
    await user.click(screen.getByRole('button', { name: /删除标准图/ }));
    const popconfirm = await waitFor(() => {
      const el = document.querySelector('.ant-popover:not(.ant-popover-hidden) .ant-popconfirm-buttons');
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    await user.click(within(popconfirm).getByRole('button', { name: /删\s*除/ }));
    await waitFor(() => expect(client.updateQuestion).toHaveBeenCalledTimes(2));
    expect(screen.getByDisplayValue('原有采分点')).toBeInTheDocument();
    expect(screen.getByDisplayValue('采分点 2')).toBeInTheDocument();
  });

  it('题目与标准新建态：上传参考图仅更新本地表单，不触碰 activeQuestion', async () => {
    vi.mocked(client.uploadHomeworkImage).mockImplementation(async (_file, onProgress) => {
      onProgress?.(60);
      return {
        asset_id: 91,
        deduplicated: false,
        saved_ratio: 0.1,
        width: 500,
        height: 400,
        preview_url: '/api/images/91',
      };
    });

    const user = userEvent.setup();
    render(<App />);
    await screen.findByRole('cell', { name: /408 第 8 轮作业/ });

    await user.click(screen.getByRole('button', { name: '题目与标准' }));
    await user.click(await screen.findByRole('button', { name: /新增题目/ }));

    const refInput = document.querySelector('input[type="file"][accept="image/*"]') as HTMLInputElement;
    await user.upload(refInput, new File(['png'], 'new-ref.png', { type: 'image/png' }));

    await waitFor(() => expect(screen.getByAltText('本题标准参考图')).toHaveAttribute('src', '/api/images/91'));
    expect(client.updateQuestion).not.toHaveBeenCalled();
  });

  it('收图与初评：上传进度显示整数文件序号（非 0.42）', async () => {
    const resolvers: Array<
      (res: {
        asset_id: number;
        deduplicated: boolean;
        saved_ratio: number;
        width: number;
        height: number;
        preview_url: string;
      }) => void
    > = [];
    vi.mocked(client.uploadHomeworkImage).mockImplementation(
      (_file, onProgress) =>
        new Promise((resolve) => {
          onProgress?.(42);
          resolvers.push(resolve);
        }),
    );
    vi.mocked(client.createSubmission).mockResolvedValue(makeSubmission(101, '王小明'));

    const user = userEvent.setup();
    render(<App />);
    await screen.findByRole('cell', { name: /408 第 8 轮作业/ });

    await user.click(screen.getByRole('button', { name: /收图与初评/ }));
    await user.type(await screen.findByLabelText('学号'), '202601');
    await user.type(screen.getByLabelText('姓名'), '张小明');

    const fileInput = document.querySelector('input[type="file"][multiple]') as HTMLInputElement;
    const f1 = new File(['a'], 'p1.png', { type: 'image/png' });
    const f2 = new File(['b'], 'p2.png', { type: 'image/png' });
    await user.upload(fileInput, [f1, f2]);

    expect(await screen.findByText(/正在上传第 1 \/ 2 张/)).toBeInTheDocument();
    expect(screen.queryByText(/0\.42/)).not.toBeInTheDocument();

    resolvers[0]({
      asset_id: 1,
      deduplicated: false,
      saved_ratio: 0.5,
      width: 100,
      height: 100,
      preview_url: '/api/images/1',
    });
    await waitFor(() => expect(screen.getByText(/正在上传第 2 \/ 2 张/)).toBeInTheDocument());
    resolvers[1]({
      asset_id: 2,
      deduplicated: false,
      saved_ratio: 0.5,
      width: 100,
      height: 100,
      preview_url: '/api/images/2',
    });
    await waitFor(() => expect(client.createSubmission).toHaveBeenCalled());
  });

  it('复核台单份复测：刷新 analytics 与 assignments', async () => {
    vi.mocked(client.regradeSubmission).mockResolvedValue(makeSubmission(101, '王小明'));
    const user = userEvent.setup();
    render(<App />);
    await screen.findByRole('cell', { name: /408 第 8 轮作业/ });

    await user.click(screen.getByRole('button', { name: /进入人工复核/ }));
    const regradeBtn = await screen.findByRole('button', { name: /AI 复测本份/ });
    const initialAnalyticsCalls = vi.mocked(client.fetchAnalytics).mock.calls.length;
    const initialAssignmentsCalls = vi.mocked(client.fetchAssignments).mock.calls.length;

    await user.click(regradeBtn);
    await waitFor(() => {
      expect(vi.mocked(client.fetchAnalytics).mock.calls.length).toBeGreaterThan(initialAnalyticsCalls);
      expect(vi.mocked(client.fetchAssignments).mock.calls.length).toBeGreaterThan(initialAssignmentsCalls);
    });
  });

  it('题目与标准：各题满分合计展示、按满分对齐及切换题型清理不兼容验算器', async () => {
    vi.mocked(client.updateQuestion).mockImplementation(async (_id, payload) => ({
      ...q2,
      ...payload,
      reference_image_url: null,
    }));
    const user = userEvent.setup();
    render(<App />);
    await screen.findByRole('cell', { name: /408 第 8 轮作业/ });

    await user.click(screen.getByRole('button', { name: '题目与标准' }));
    expect(await screen.findByText('35 / 100 分')).toBeInTheDocument();

    // 切换到第 2 题（L1_DIAGRAM_CALC, 满分 25, 清单合计 20）
    await user.click(screen.getByRole('button', { name: /第2题.*Cache 直接映射/ }));
    expect(await screen.findByText('合计 20 / 25 分')).toBeInTheDocument();

    // 一键按满分对齐 -> 合计 25 / 25 分
    await user.click(screen.getByRole('button', { name: /按满分对齐/ }));
    expect(screen.getByText('合计 25 / 25 分')).toBeInTheDocument();

    // 切换题型为 L1_TEXT 后保存 -> 不兼容的 cache_direct_map 应被清理为 null / {}
    const selects = screen.getAllByRole('combobox');
    // selects[0]=顶部任务切换, selects[1]=题号, selects[2]=满分, selects[3]=题型分级
    await user.click(selects[3]);
    const option = await waitFor(() => {
      const el = document.querySelector('.ant-select-dropdown:not(.ant-select-dropdown-hidden) .ant-select-item-option[title="L1 · 文字简答"]');
      expect(el).not.toBeNull();
      return el as HTMLElement;
    });
    await user.click(option);
    await user.click(screen.getByRole('button', { name: '保存修改' }));

    await waitFor(() =>
      expect(client.updateQuestion).toHaveBeenCalledWith(
        2,
        expect.objectContaining({
          capability_tier: 'L1_TEXT',
          verifier_plugin: null,
          verifier_params_json: {},
        }),
      ),
    );
  });

  it('题目与标准：参考图上传期间禁用切题与新增，防止结果串入第 2 题表单', async () => {
    let resolveUpload!: (res: {
      asset_id: number;
      deduplicated: boolean;
      saved_ratio: number;
      width: number;
      height: number;
      preview_url: string;
    }) => void;
    vi.mocked(client.uploadHomeworkImage).mockImplementation(
      (_file, onProgress) =>
        new Promise((resolve) => {
          onProgress?.(35);
          resolveUpload = resolve;
        }),
    );
    vi.mocked(client.updateQuestion).mockImplementation(async (id, payload) => ({
      ...q1,
      id,
      ...payload,
      reference_image_url: payload.reference_image_id ? `/api/images/${payload.reference_image_id}` : null,
    }));

    const user = userEvent.setup();
    render(<App />);
    await screen.findByRole('cell', { name: /408 第 8 轮作业/ });

    await user.click(screen.getByRole('button', { name: '题目与标准' }));
    expect(await screen.findByDisplayValue('原有采分点')).toBeInTheDocument();

    const refInput = document.querySelector('input[type="file"][accept="image/*"]') as HTMLInputElement;
    await user.upload(refInput, new File(['png'], 'q1-ref.png', { type: 'image/png' }));

    expect(await screen.findByText(/正在上传标准参考图（35%）/)).toBeInTheDocument();

    // 上传进行中：左侧切题按钮与「新增题目」均被禁用，点击第 2 题不会切走
    const q2SwitchBtn = screen.getByRole('button', { name: /第2题.*Cache 直接映射/ }) as HTMLButtonElement;
    const addQuestionBtn = screen.getByRole('button', { name: /新增题目/ });
    expect(q2SwitchBtn).toBeDisabled();
    expect(addQuestionBtn).toBeDisabled();

    // 完成第 1 题上传后，第 1 题绑定该图；再切到第 2 题验证无参考图串题
    resolveUpload({
      asset_id: 77,
      deduplicated: false,
      saved_ratio: 0.2,
      width: 600,
      height: 400,
      preview_url: '/api/images/77',
    });

    await waitFor(() => expect(screen.getByAltText('本题标准参考图')).toHaveAttribute('src', '/api/images/77'));
    await waitFor(() => expect(q2SwitchBtn).not.toBeDisabled());

    await user.click(q2SwitchBtn);
    expect(await screen.findByDisplayValue('框图')).toBeInTheDocument();
    expect(screen.queryByAltText('本题标准参考图')).not.toBeInTheDocument();
  });

  it('启动检测 AI 连通性失败时：展示提示横幅并禁用所有 AI 操作，重新检测连通后立即恢复', async () => {
    const user = userEvent.setup();
    vi.mocked(client.fetchAiStatus).mockResolvedValue({
      ok: false,
      endpoint: 'http://127.0.0.1:65535/v1',
      detail: '连接被拒绝',
    });

    render(<App />);

    // 1. 启动自动探测失败 -> 顶部展示 AI 未连通警告横幅
    const banner = await screen.findByTestId('ai-connectivity-banner');
    expect(banner).toHaveTextContent(/AI 服务连通性检测失败/);
    expect(banner).toHaveTextContent(/连接被拒绝/);

    // 2. 题目与标准页：「AI 分析采分点」被禁用
    await user.click(screen.getByRole('button', { name: /题目与标准/ }));
    const analyzeBtn = await screen.findByRole('button', { name: /AI 分析采分点/ });
    expect(analyzeBtn).toBeDisabled();

    // 3. 收图与初评页：「一键判分（批量初评）」与「上传后立即执行初评」均被禁用
    await user.click(screen.getByRole('button', { name: /收图与初评/ }));
    const gradeBtn = await screen.findByRole('button', { name: /一键判分/ });
    expect(gradeBtn).toBeDisabled();
    const autoGradeCheckbox = screen.getByRole('checkbox');
    expect(autoGradeCheckbox).toHaveAttribute('aria-disabled', 'true');

    // 4. 人工复核页：「一键 AI 复测（全班）」与「AI 复测本份」均被禁用
    await user.click(screen.getAllByRole('button', { name: /人工复核/ })[0]);
    const regradeAllBtn = await screen.findByRole('button', { name: /一键 AI 复测/ });
    const regradeCurrentBtn = await screen.findByRole('button', { name: /AI 复测本份/ });
    expect(regradeAllBtn).toBeDisabled();
    expect(regradeCurrentBtn).toBeDisabled();

    // 5. 点击「重新检测」且后端返回连通成功 -> 横幅消失，AI 按钮恢复可用
    vi.mocked(client.fetchAiStatus).mockResolvedValueOnce({
      ok: true,
      endpoint: 'http://127.0.0.1:1234/v1',
      detail: '已连通',
    });
    await user.click(within(banner).getByRole('button', { name: /重新检测/ }));
    await waitFor(() => expect(screen.queryByTestId('ai-connectivity-banner')).not.toBeInTheDocument());
    expect(regradeAllBtn).not.toBeDisabled();
    expect(regradeCurrentBtn).not.toBeDisabled();
  }, 15_000);
});
