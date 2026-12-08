/**
 * api/client 单元测试：vi.stubGlobal('fetch') 桩化全局 fetch。
 * 覆盖 requestJson（2xx JSON 透传 / 非 2xx 抛错带 detail / 纯文本与空响应 /
 * JSON 解析失败）、credentials 与 headers/body 注入、signal 透传、
 * fetchCurrentUser（401 → null / 200 → 档案 / 其他非 2xx 抛错）、
 * setUnauthorizedHandler 的 401 回调（/api/auth/* 豁免）与置空兜底。
 */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  createAssignment,
  createQuestion,
  createSubmission,
  deleteAssignment,
  deleteQuestion,
  deleteSubmission,
  fetchAssignmentDetail,
  fetchAssignments,
  fetchCurrentUser,
  guestTeacher,
  setUnauthorizedHandler,
  testLlmConnection,
  updateAssignment,
} from './client';

/** 构造 fetch 桩响应：requestJson 读取 ok/status/text()/json()。 */
function mockFetchResponse(init: {
  ok?: boolean;
  status?: number;
  json?: unknown;
  text?: string;
}) {
  const fn = vi.fn().mockResolvedValue({
    ok: init.ok ?? true,
    status: init.status ?? 200,
    // init.json 传函数时按需调用（用于模拟 JSON 解析抛错）
    json: async () =>
      typeof init.json === 'function' ? (init.json as () => unknown)() : init.json,
    text: async () => init.text ?? '',
  });
  vi.stubGlobal('fetch', fn);
  return fn;
}

describe('api/client requestJson 与端点封装', () => {
  beforeEach(() => {
    setUnauthorizedHandler(null); // 复位模块级回调，避免用例串扰
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('2xx：解析 JSON 透传，且默认注入 credentials: same-origin', async () => {
    const fetchMock = mockFetchResponse({ json: [{ id: 7, title: '408 作业' }] });

    const result = await fetchAssignments();

    expect(result).toEqual([{ id: 7, title: '408 作业' }]);
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/assignments',
      expect.objectContaining({ credentials: 'same-origin' }),
    );
  });

  it('非 2xx：解析 FastAPI detail 并抛出', async () => {
    mockFetchResponse({ ok: false, status: 422, text: '{"detail":"花名册为空"}' });

    await expect(fetchAssignments()).rejects.toThrow('花名册为空');
  });

  it('非 2xx 纯文本响应：保持原文本作为错误消息', async () => {
    mockFetchResponse({ ok: false, status: 502, text: '网关异常' });

    await expect(fetchAssignments()).rejects.toThrow('网关异常');
  });

  it('非 2xx 空响应体：回退 HTTP <status> 消息', async () => {
    mockFetchResponse({ ok: false, status: 500, text: '' });

    await expect(fetchAssignments()).rejects.toThrow('HTTP 500');
  });

  it('2xx 但 JSON 解析失败：Promise 拒绝（SyntaxError）', async () => {
    mockFetchResponse({
      json: () => {
        throw new SyntaxError('Unexpected token < in JSON');
      },
    });

    await expect(fetchAssignments()).rejects.toThrow(/Unexpected token/);
  });

  it('POST 端点注入 method/headers/body（createSubmission）', async () => {
    const fetchMock = mockFetchResponse({ json: { id: 1 } });

    await createSubmission(3, '202614', '李思远', [11, 12]);

    expect(fetchMock).toHaveBeenCalledWith(
      '/api/assignments/3/submissions',
      expect.objectContaining({
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          student_no: '202614',
          student_name: '李思远',
          page_image_ids: [11, 12],
        }),
      }),
    );
  });

  it('signal 透传：fetchAssignmentDetail 将 AbortSignal 传入 fetch init', async () => {
    const fetchMock = mockFetchResponse({ json: {} });
    const controller = new AbortController();

    await fetchAssignmentDetail(9, controller.signal);

    expect(fetchMock).toHaveBeenCalledWith(
      '/api/assignments/9',
      expect.objectContaining({ signal: controller.signal }),
    );
  });

  it('新增 CRUD 与 testLlmConnection 端点请求方法与路径正确', async () => {
    const fetchMock = mockFetchResponse({ json: { id: 1 } });
    await createAssignment({ title: '新作业', course_name: '计组', total_score: 100 });
    expect(fetchMock).toHaveBeenLastCalledWith(
      '/api/assignments',
      expect.objectContaining({ method: 'POST' }),
    );

    await updateAssignment(1, { title: '改名' });
    expect(fetchMock).toHaveBeenLastCalledWith(
      '/api/assignments/1',
      expect.objectContaining({ method: 'PATCH' }),
    );

    mockFetchResponse({ status: 204 });
    await expect(deleteAssignment(1)).resolves.toBeUndefined();

    const qMock = mockFetchResponse({ json: { id: 2 } });
    await createQuestion(1, {
      order_index: 1,
      question_no: '第1题',
      title: '简答',
      capability_tier: 'L1_TEXT',
      max_score: 20,
      reference_image_id: null,
      diagram_as_scoring_point: false,
      verifier_plugin: null,
      verifier_params_json: {},
      checklist_items_json: [],
      custom_prompt: '',
      standard_answer: '',
    });
    expect(qMock).toHaveBeenLastCalledWith(
      '/api/assignments/1/questions',
      expect.objectContaining({ method: 'POST' }),
    );

    mockFetchResponse({ status: 204 });
    await expect(deleteQuestion(2)).resolves.toBeUndefined();
    await expect(deleteSubmission(3)).resolves.toBeUndefined();

    const llmMock = mockFetchResponse({ json: { ok: true, endpoint: '/v1', detail: 'ok' } });
    await testLlmConnection();
    expect(llmMock).toHaveBeenLastCalledWith(
      '/api/settings/test-llm',
      expect.objectContaining({ method: 'POST' }),
    );
  });
});

describe('api/client fetchCurrentUser', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('401 未登录 → 返回 null，且请求 /api/auth/me 带 same-origin 凭据', async () => {
    const fetchMock = mockFetchResponse({ ok: false, status: 401, text: '' });

    await expect(fetchCurrentUser()).resolves.toBeNull();
    expect(fetchMock).toHaveBeenCalledWith('/api/auth/me', { credentials: 'same-origin' });
  });

  it('200 → 返回教师档案', async () => {
    const profile = { id: 1, username: 'teacher_li', display_name: '李老师', role: 'admin' };
    mockFetchResponse({ json: profile });

    await expect(fetchCurrentUser()).resolves.toEqual(profile);
  });

  it('其他非 2xx（500）→ 抛 HTTP 500', async () => {
    mockFetchResponse({ ok: false, status: 500, text: '' });

    await expect(fetchCurrentUser()).rejects.toThrow('HTTP 500');
  });
});

describe('api/client 401 全局回调 setUnauthorizedHandler', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('非 /api/auth/* 端点 401 → 触发回调并抛错', async () => {
    const cb = vi.fn();
    setUnauthorizedHandler(cb);
    mockFetchResponse({ ok: false, status: 401, text: '{"detail":"会话过期"}' });

    await expect(fetchAssignmentDetail(1)).rejects.toThrow('会话过期');
    expect(cb).toHaveBeenCalledTimes(1);
  });

  it('/api/auth/* 端点 401 → 不触发回调（登录接口豁免）', async () => {
    const cb = vi.fn();
    setUnauthorizedHandler(cb);
    mockFetchResponse({ ok: false, status: 401, text: '{"detail":"用户名或密码错误"}' });

    await expect(guestTeacher()).rejects.toThrow('用户名或密码错误');
    expect(cb).not.toHaveBeenCalled();
  });

  it('回调置空后 401 不抛 TypeError（可选链兜底）', async () => {
    setUnauthorizedHandler(null);
    mockFetchResponse({ ok: false, status: 401, text: '' });

    await expect(fetchAssignments()).rejects.toThrow('HTTP 401');
  });
});
