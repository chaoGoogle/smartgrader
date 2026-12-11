import React from 'react';
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { AnalyticsResponse, AssignmentDetail, SubmissionDetail } from '../api/client';
import { Sidebar } from '../components/Sidebar';
import { ToastViewport } from '../components/Toast';
import { AnalyticsPage } from '../pages/AnalyticsPage';
import { ReviewPage } from '../pages/ReviewPage';
import {
  classifyScoreLevel,
  findIndexIgnoreSpaces,
  getScoreRateTone,
  SCORE_LEVEL_STYLE,
  SCORE_POINT_STYLE,
} from './scoreColors';

afterEach(cleanup);

describe('scoreColors 工具函数', () => {
  it('classifyScoreLevel 准确区分 high / partial / zero 边界与异常输入', () => {
    expect(classifyScoreLevel(10, 10)).toBe('high');
    expect(classifyScoreLevel(8.5, 10)).toBe('high');
    expect(classifyScoreLevel(17, 20)).toBe('high');

    expect(classifyScoreLevel(8.4, 10)).toBe('partial');
    expect(classifyScoreLevel(0.5, 10)).toBe('partial');
    expect(classifyScoreLevel(10, 20)).toBe('partial');

    expect(classifyScoreLevel(0, 10)).toBe('zero');
    expect(classifyScoreLevel(-2, 10)).toBe('zero');
    expect(classifyScoreLevel(5, 0)).toBe('zero');
    expect(classifyScoreLevel(Number.NaN, 10)).toBe('zero');
    expect(classifyScoreLevel(5, Number.NaN)).toBe('zero');

    expect(SCORE_LEVEL_STYLE.high.boxClass).toContain('text-emerald-800');
    expect(SCORE_LEVEL_STYLE.partial.boxClass).toContain('text-amber-900');
    expect(SCORE_LEVEL_STYLE.zero.boxClass).toContain('text-rose-800');
  });

  it('getScoreRateTone 返回符合 WCAG AA 的高/中/低得分率样式', () => {
    const high = getScoreRateTone(85);
    expect(high.level).toBe('high');
    expect(high.textClass).toBe('text-emerald-800');

    const med = getScoreRateTone(72.5);
    expect(med.level).toBe('medium');
    expect(med.textClass).toBe('text-amber-800');

    const low = getScoreRateTone(45);
    expect(low.level).toBe('low');
    expect(low.textClass).toBe('text-rose-800');

    expect(getScoreRateTone(0).level).toBe('low');
    expect(getScoreRateTone(Number.NaN).level).toBe('low');
  });

  it('SCORE_POINT_STYLE 完整覆盖 hit / partial / manual / miss 四种状态', () => {
    expect(SCORE_POINT_STYLE.hit).toMatchObject({
      tagColor: 'green',
      border: 'border-emerald-500',
      markClass: 'bg-emerald-200 text-emerald-950',
    });
    expect(SCORE_POINT_STYLE.partial).toMatchObject({
      tagColor: 'blue',
      border: 'border-sky-500',
      markClass: 'bg-sky-200 text-sky-950',
    });
    expect(SCORE_POINT_STYLE.manual).toMatchObject({
      tagColor: 'gold',
      border: 'border-amber-500',
      markClass: 'bg-amber-200 text-amber-950',
    });
    expect(SCORE_POINT_STYLE.miss).toMatchObject({
      tagColor: 'red',
      border: 'border-rose-500',
      markClass: 'bg-rose-200 text-rose-950',
    });
  });

  it('findIndexIgnoreSpaces 在空白字符不一致时准确返回原文本起止区间', () => {
    const hay = '第1轮:  0.1101 + 0.0000 =  0.1101  -> 0.0110\n第2轮: 1.0010';
    const needle = '0.1101 + 0.0000 = 0.1101 -> 0.0110';
    const match = findIndexIgnoreSpaces(hay, needle);
    expect(match).not.toBeNull();
    expect(hay.slice(match!.start, match!.end)).toBe('0.1101 + 0.0000 =  0.1101  -> 0.0110');

    const direct = findIndexIgnoreSpaces(hay, '第2轮: 1.0010');
    expect(direct).toEqual({
      start: hay.indexOf('第2轮: 1.0010'),
      end: hay.indexOf('第2轮: 1.0010') + '第2轮: 1.0010'.length,
    });

    expect(findIndexIgnoreSpaces(hay, '不存在的片段')).toBeNull();
    expect(findIndexIgnoreSpaces(hay, '   ')).toBeNull();
    expect(findIndexIgnoreSpaces(hay, '')).toBeNull();
  });
});

function buildAssignmentDetail(): AssignmentDetail {
  return {
    id: 1,
    title: '计组期中测试',
    course_name: '计算机组成原理',
    total_score: 50,
    question_count: 3,
    roster_count: 2,
    roster_json: [],
    submitted_count: 2,
    graded_count: 2,
    confirmed_count: 1,
    pending_review_count: 1,
    can_publish_official: false,
    missing_students: [],
    questions: [
      {
        id: 101,
        assignment_id: 1,
        order_index: 1,
        question_no: '第1题',
        title: '文字简答（纯文字标准答案）',
        capability_tier: 'L1_TEXT',
        max_score: 20,
        reference_image_id: null,
        reference_image_url: null,
        diagram_as_scoring_point: false,
        verifier_plugin: null,
        verifier_params_json: {},
        checklist_items_json: [],
        custom_prompt: '',
        standard_answer: 'RISC 采用定长指令与硬布线控制，通用寄存器较多。',
      },
      {
        id: 102,
        assignment_id: 1,
        order_index: 2,
        question_no: '第2题',
        title: '原码一位乘竖式',
        capability_tier: 'L2_BINARY_VERTICAL',
        max_score: 20,
        reference_image_id: null,
        reference_image_url: null,
        diagram_as_scoring_point: false,
        verifier_plugin: 'sign_mag_mul',
        verifier_params_json: {},
        checklist_items_json: [],
        custom_prompt: '',
        standard_answer: '',
      },
      {
        id: 103,
        assignment_id: 1,
        order_index: 3,
        question_no: '第3题',
        title: '漏答题',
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
      },
    ],
  };
}

function buildReviewQueue(): SubmissionDetail[] {
  return [
    {
      id: 11,
      assignment_id: 1,
      student_no: '202601',
      student_name: '张小明',
      review_status: 'ai_draft',
      priority_score: 2,
      priority_tags: ['待复核'],
      ai_draft_total: 29,
      final_total: null,
      teacher_comment: '',
      pages: [{ asset_id: 1, preview_url: '/p1.png', archive_url: '', thumb_url: '' }],
      question_grades: [
        {
          id: 201,
          question_id: 101,
          question_no: '第1题',
          question_title: '文字简答（纯文字标准答案）',
          capability_tier: 'L1_TEXT',
          max_score: 20,
          reference_image_url: null,
          extracted_content_json: {
            ocr_text:
              'RISC 定长指令字长  与硬布线；通用寄存器较少；访存仅Load/Store；待确认步骤 X',
          },
          verifier_diff_json: {
            score_points: [
              {
                label: '指令格式与控制',
                points: 10,
                earned_points: 10,
                status: 'hit',
                evidence: 'RISC 定长指令字长 与硬布线',
              },
              {
                label: '访存方式',
                points: 5,
                earned_points: 3,
                status: 'partial',
                evidence: '访存仅Load/Store',
              },
              {
                label: '附加核查项',
                points: 3,
                earned_points: 0,
                status: 'manual',
                evidence: '待确认步骤 X',
              },
              {
                label: '寄存器数量',
                points: 2,
                earned_points: 0,
                status: 'miss',
                evidence: '通用寄存器较少',
              },
            ],
          },
          checklist_state_json: [],
          cropped_diagram_url: null,
          ai_draft_score: 18,
          final_score: 18,
          needs_attention: false,
          attention_reason: '',
          feedback: '部分命中',
          teacher_adjusted: false,
        },
        {
          id: 202,
          question_id: 102,
          question_no: '第2题',
          question_title: '原码一位乘竖式',
          capability_tier: 'L2_BINARY_VERTICAL',
          max_score: 20,
          reference_image_url: null,
          extracted_content_json: { ocr_text: '0.1101 + 0.0000' },
          verifier_diff_json: {},
          checklist_state_json: [],
          cropped_diagram_url: null,
          ai_draft_score: 11,
          final_score: 11,
          needs_attention: false,
          attention_reason: '',
          feedback: '',
          teacher_adjusted: false,
        },
        {
          id: 203,
          question_id: 103,
          question_no: '第3题',
          question_title: '漏答题',
          capability_tier: 'L1_TEXT',
          max_score: 10,
          reference_image_url: null,
          extracted_content_json: { ocr_text: '' },
          verifier_diff_json: {},
          checklist_state_json: [],
          cropped_diagram_url: null,
          ai_draft_score: 0,
          final_score: 0,
          needs_attention: true,
          attention_reason: '未作答',
          feedback: '',
          teacher_adjusted: false,
        },
      ],
    },
    {
      id: 12,
      assignment_id: 1,
      student_no: '202602',
      student_name: '王雨桐',
      review_status: 'teacher_confirmed',
      priority_score: 0,
      priority_tags: [],
      ai_draft_total: 46,
      final_total: 46,
      teacher_comment: '',
      pages: [{ asset_id: 2, preview_url: '/p2.png', archive_url: '', thumb_url: '' }],
      question_grades: [],
    },
  ];
}

describe('ReviewPage 颜色对比、高亮映射、搜索与参考答案回归', () => {
  it('覆盖得分点 4 状态证据边框/OCR 高亮、高/中/零分等级、纯文本参考答案、搜索跨 tab 与当前总分隔离', async () => {
    const user = userEvent.setup();
    const detail = buildAssignmentDetail();
    const queue = buildReviewQueue();

    const { container } = render(
      React.createElement(ReviewPage, {
        detail,
        reviewQueue: queue,
        reviewIdx: 0,
        onSelectReviewIdx: vi.fn(),
        reviewMode: 'paper',
        onChangeReviewMode: vi.fn(),
        // 故意混入上一位学生的残留 question_id=999 分值 100，验证 currentTotal 不受污染
        scoreEdits: { 101: 18, 102: 11, 103: 0, 999: 100 },
        scoreDrafts: { 101: '18', 102: '11', 103: '0' },
        onScoreDraftChange: vi.fn(),
        onScoreDraftBlur: vi.fn(),
        checklistEdits: {},
        onToggleL3Check: vi.fn(),
        teacherComment: '',
        onTeacherCommentChange: vi.fn(),
        onConfirmCurrent: vi.fn(async () => {}),
        onRegradeGrade: vi.fn(async () => true),
        onRegradeAll: vi.fn(async () => {}),
        onRegradeCurrent: vi.fn(async () => {}),
        busy: false,
        onGoOverview: vi.fn(),
        onGoUpload: vi.fn(),
      }),
    );

    // 1. currentTotal 只汇总当前学生 question_grades (18 + 11 + 0 = 29)，不受 999:100 污染
    expect(screen.getByText(/终审总分/)).toHaveTextContent('29');
    expect(screen.getByText(/终审总分/)).not.toHaveTextContent('129');

    // 1b. 确认终审按钮在 canConfirm=true 时使用 WCAG AA >= 4.5:1 的 #047857（而非 #059669）
    const confirmBtn = screen.getByRole('button', { name: /确认终审并切换下一份/ });
    expect(confirmBtn.style.background).not.toContain('rgb(5, 150, 105)');
    expect(confirmBtn.style.background).not.toContain('#059669');
    expect(
      confirmBtn.style.background.includes('rgb(4, 120, 87)') ||
        confirmBtn.style.background.toLowerCase().includes('#047857'),
    ).toBe(true);

    // 2. 分值框等级：第1题 18/20=90% -> high；第2题 11/20=55% -> partial；第3题 0/10 -> zero
    const scoreLevels = Array.from(container.querySelectorAll('[data-score-level]')).map((el) =>
      el.getAttribute('data-score-level'),
    );
    expect(scoreLevels).toContain('high');
    expect(scoreLevels).toContain('partial');
    expect(scoreLevels).toContain('zero');

    // 3. 右侧得分点明细左边框按 status 区分（而非全部 border-emerald-400），且展示 +earned / -missed
    expect(container.querySelector('.border-emerald-500')).not.toBeNull();
    expect(container.querySelector('.border-sky-500')).not.toBeNull();
    expect(container.querySelector('.border-amber-500')).not.toBeNull();
    expect(container.querySelector('.border-rose-500')).not.toBeNull();
    expect(container.querySelector('.border-emerald-400')).toBeNull();
    expect(screen.getByText('+10')).toBeInTheDocument();
    expect(screen.getByText('+3 / -2')).toBeInTheDocument();
    expect(screen.getByText('-2')).toBeInTheDocument();

    // 4. 右上角「参考答案」在无参考图时展示纯文本 standard_answer
    expect(screen.getByText('RISC 采用定长指令与硬布线控制，通用寄存器较多。')).toBeInTheDocument();

    // 5. 切到 OCR 原文视图：4 种状态 <mark> 均被渲染，且空白差异不截断原文
    await user.click(screen.getByText('OCR 原文'));
    const hitMark = container.querySelector('mark[data-status="hit"]');
    const partialMark = container.querySelector('mark[data-status="partial"]');
    const manualMark = container.querySelector('mark[data-status="manual"]');
    const missMark = container.querySelector('mark[data-status="miss"]');
    expect(hitMark).not.toBeNull();
    expect(hitMark?.textContent).toBe('RISC 定长指令字长  与硬布线');
    expect(partialMark?.className).toContain('bg-sky-200');
    expect(manualMark?.className).toContain('bg-amber-200');
    expect(missMark?.className).toContain('bg-rose-200');

    // 6. 搜索框在「已确认」「待复核」tab 下同样生效
    const searchInput = screen.getByLabelText('搜索学生');
    const confirmedTab = screen.getByRole('radio', { name: '已确认' });
    const pendingTab = screen.getByRole('radio', { name: '待复核' });
    await user.click(confirmedTab);
    expect(screen.getByText('王雨桐')).toBeInTheDocument();
    await user.type(searchInput, '张小明');
    expect(screen.queryByText('王雨桐')).not.toBeInTheDocument();
    expect(screen.getByText('暂无匹配学生')).toBeInTheDocument();

    await user.click(pendingTab);
    expect(screen.getByText('张小明')).toBeInTheDocument();
  });
});

describe('Sidebar / Toast / AnalyticsPage WCAG AA 对比度修复', () => {
  it('Sidebar 激活项角标使用高对比度实体背景而非低对比度半透明琥珀', () => {
    const detail = buildAssignmentDetail();
    const { container } = render(
      React.createElement(Sidebar, {
        page: 'review',
        onNavigate: vi.fn(),
        collapsed: false,
        onToggleCollapse: vi.fn(),
        detail,
        currentUser: { id: 1, username: 't', display_name: '张老师', role: 'admin' },
      }),
    );
    const badges = Array.from(container.querySelectorAll('.ant-badge-count')) as HTMLElement[];
    const reviewBadge = badges.find((el) => el.textContent?.includes('1 待审'));
    expect(reviewBadge).toBeDefined();
    expect(reviewBadge?.style.backgroundColor).not.toContain('rgba(245');
  });

  it('Toast info 图标不再使用低对比度 #909399', () => {
    const { baseElement } = render(
      React.createElement(ToastViewport, {
        toasts: [{ id: 1, kind: 'info', message: '提示信息' }],
      }),
    );
    const svg = baseElement.querySelector('svg');
    expect(svg).not.toBeNull();
    expect(svg?.getAttribute('class')).not.toContain('#909399');
    expect(svg?.getAttribute('class')).toContain('text-slate-600');
  });

  it('AnalyticsPage 得分率按等级着色', () => {
    const detail = buildAssignmentDetail();
    const analytics: AnalyticsResponse = {
      summary: detail,
      confirmed_avg_score: 46,
      question_stats: [
        {
          question_id: 101,
          question_no: '第1题',
          title: '高分题',
          capability_tier: 'L1_TEXT',
          max_score: 20,
          avg_score: 18,
          score_rate_pct: 90,
          advice: '掌握良好',
        },
        {
          question_id: 102,
          question_no: '第2题',
          title: '中等题',
          capability_tier: 'L2_BINARY_VERTICAL',
          max_score: 20,
          avg_score: 15,
          score_rate_pct: 75,
          advice: '需讲评',
        },
        {
          question_id: 103,
          question_no: '第3题',
          title: '薄弱题',
          capability_tier: 'L1_TEXT',
          max_score: 10,
          avg_score: 3,
          score_rate_pct: 30,
          advice: '重点讲解',
        },
      ],
      student_rows: [],
    };
    const { container } = render(
      React.createElement(AnalyticsPage, {
        detail,
        analytics,
        onGoOverview: vi.fn(),
        onGoReview: vi.fn(),
      }),
    );
    const levels = Array.from(container.querySelectorAll('[data-score-rate-level]')).map((el) =>
      el.getAttribute('data-score-rate-level'),
    );
    expect(levels).toEqual(['high', 'medium', 'low']);
  });
});
