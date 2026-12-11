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
  reverseRubricImage,
  saveSettings,
  setUnauthorizedHandler,
  testLlmConnection,
  updateAssignment,
  uploadHomeworkImage,
} from './client';
import { matchStudentNoFromFilename, parseRosterText } from '../utils/roster';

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
          mode: 'replace',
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

describe('api/client XHR 上传进度与提示词设置', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  function installMockXhr(responseInit: { status?: number; responseText?: string }) {
    const instances: Array<{
      method: string;
      url: string;
      withCredentials: boolean;
      status: number;
      responseText: string;
      upload: { onprogress: ((ev: ProgressEvent) => void) | null };
      onload: (() => void) | null;
      onerror: (() => void) | null;
      ontimeout: (() => void) | null;
      send: (body: unknown) => void;
    }> = [];

    class MockXHR {
      method = '';
      url = '';
      withCredentials = false;
      status = responseInit.status ?? 200;
      responseText = responseInit.responseText ?? '{}';
      upload: { onprogress: ((ev: ProgressEvent) => void) | null } = { onprogress: null };
      onload: (() => void) | null = null;
      onerror: (() => void) | null = null;
      ontimeout: (() => void) | null = null;
      open(method: string, url: string) {
        this.method = method;
        this.url = url;
      }
      send = vi.fn(() => {
        // 测试中手动触发 progress 与 onload
      });
      constructor() {
        instances.push(this);
      }
    }
    vi.stubGlobal('XMLHttpRequest', MockXHR);
    return instances;
  }

  it('uploadHomeworkImage：支持可计算进度、不可计算平滑中间进度及完成 100%', async () => {
    const xhrs = installMockXhr({
      status: 200,
      responseText: JSON.stringify({
        asset_id: 99,
        deduplicated: false,
        saved_ratio: 0.3,
        width: 800,
        height: 600,
        preview_url: '/api/images/99',
      }),
    });
    const events: number[] = [];
    const file = new File(['abc'], 'ref.png', { type: 'image/png' });
    const promise = uploadHomeworkImage(file, (p) => events.push(p));

    expect(xhrs).toHaveLength(1);
    expect(xhrs[0].method).toBe('POST');
    expect(xhrs[0].url).toBe('/api/images/upload');
    expect(xhrs[0].withCredentials).toBe(true);

    // 不可计算总大小时，仍上报平滑中间进度
    xhrs[0].upload.onprogress?.({ lengthComputable: false, loaded: 100, total: 0 } as ProgressEvent);
    // 可计算总大小时，精确按比例计算
    xhrs[0].upload.onprogress?.({ lengthComputable: true, loaded: 45, total: 100 } as ProgressEvent);
    xhrs[0].onload?.();

    const res = await promise;
    expect(res.asset_id).toBe(99);
    expect(events).toEqual([20, 45, 100]);
  });

  it('reverseRubricImage：改用 XHR 并上报上传进度，401 触发未授权回调', async () => {
    const onUnauth = vi.fn();
    setUnauthorizedHandler(onUnauth);
    const xhrs = installMockXhr({
      status: 200,
      responseText: JSON.stringify({
        reference_image_id: 55,
        reference_image_url: '/api/images/55',
        verifier_plugin: null,
        verifier_params: {},
        suggested_title: '',
        note: '',
        checklist_items: [],
      }),
    });
    const events: number[] = [];
    const p1 = reverseRubricImage('L1_TEXT', new File(['x'], 'r.png'), (p) => events.push(p));
    xhrs[0].upload.onprogress?.({ lengthComputable: true, loaded: 50, total: 100 } as ProgressEvent);
    xhrs[0].onload?.();
    const res = await p1;
    expect(res.reference_image_id).toBe(55);
    expect(events).toEqual([50, 100]);

    const xhrs401 = installMockXhr({ status: 401, responseText: '{"detail":"未登录"}' });
    const p2 = reverseRubricImage('L1_TEXT', new File(['x'], 'r.png'));
    xhrs401[0].onload?.();
    await expect(p2).rejects.toThrow('未登录');
    expect(onUnauth).toHaveBeenCalledTimes(1);
  });

  it('saveSettings：透传 analyze_rubric_prompt', async () => {
    const fetchMock = mockFetchResponse({
      json: {
        ocr_prompt: 'ocr',
        analyze_rubric_prompt: '自定义采分点提示词',
        llm_api_base_url: 'http://localhost:8000/v1',
        llm_api_key: '',
        llm_model_name: 'gpt-4o',
        image_lossless_slim_enabled: true,
        mandatory_human_review_locked: true,
        verifier_plugins: [],
      },
    });
    const saved = await saveSettings({ analyze_rubric_prompt: '自定义采分点提示词' });
    expect(saved.analyze_rubric_prompt).toBe('自定义采分点提示词');
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/settings',
      expect.objectContaining({
        method: 'PUT',
        body: JSON.stringify({ analyze_rubric_prompt: '自定义采分点提示词' }),
      }),
    );
  });
});

describe('utils/roster 解析去重与文件名学号匹配', () => {
  it('parseRosterText：按学号去重并保留最新姓名', () => {
    const rows = parseRosterText('202601,张三\n202602,李四\n202601,张三(改)\n202603');
    expect(rows).toEqual([
      { student_no: '202601', student_name: '张三(改)' },
      { student_no: '202602', student_name: '李四' },
      { student_no: '202603', student_name: '202603' },
    ]);
  });

  it('matchStudentNoFromFilename：跳过日期时间戳前缀命中后续学号', () => {
    const known = new Set(['202601', '202614']);
    expect(matchStudentNoFromFilename('IMG_20261208_202601.jpg', known)).toBe('202601');
    expect(matchStudentNoFromFilename('202614_第2页.png', known)).toBe('202614');
    expect(matchStudentNoFromFilename('IMG_20261208_999999.jpg', known)).toBe('');
  });
});
