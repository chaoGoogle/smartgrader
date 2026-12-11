import { expect, test } from '@playwright/test';
import { createDemoAssignment, registerAndEnter, seedShellSubmissions } from './helpers';

/**
 * 在浏览器页面上下文中计算前景色与有效背景色（沿祖先节点合成）的 WCAG 2.1 对比度。
 */
async function measureContrast(locator: import('@playwright/test').Locator): Promise<number> {
  return locator.evaluate((el) => {
    const parseColor = (raw: string): [number, number, number, number] => {
      const m = raw.match(/rgba?\(\s*([\d.]+)\s*,\s*([\d.]+)\s*,\s*([\d.]+)(?:\s*,\s*([\d.]+))?\s*\)/i);
      if (!m) return [255, 255, 255, 1];
      return [Number(m[1]), Number(m[2]), Number(m[3]), m[4] === undefined ? 1 : Number(m[4])];
    };
    const composite = (fg: [number, number, number, number], bg: [number, number, number]): [number, number, number] => {
      const a = fg[3];
      return [
        fg[0] * a + bg[0] * (1 - a),
        fg[1] * a + bg[1] * (1 - a),
        fg[2] * a + bg[2] * (1 - a),
      ];
    };
    const luminance = (rgb: [number, number, number]): number => {
      const [r, g, b] = rgb.map((v) => {
        const s = v / 255;
        return s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
      });
      return 0.2126 * r + 0.7152 * g + 0.0722 * b;
    };

    const fgStyle = getComputedStyle(el);
    const fgRgba = parseColor(fgStyle.color);

    // 收集从根到当前元素的非全透明背景并合成
    const ancestors: HTMLElement[] = [];
    let cur: HTMLElement | null = el as HTMLElement;
    while (cur) {
      ancestors.unshift(cur);
      cur = cur.parentElement;
    }
    let bgRgb: [number, number, number] = [255, 255, 255];
    for (const node of ancestors) {
      const bg = parseColor(getComputedStyle(node).backgroundColor);
      if (bg[3] > 0) {
        bgRgb = composite(bg, bgRgb);
      }
    }
    const fgRgb = composite(fgRgba, bgRgb);
    const l1 = luminance(fgRgb);
    const l2 = luminance(bgRgb);
    return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
  });
}

test.describe('R3 & R4 验收: 颜色对比识别、得分点高亮与复核台筛选/参考答案', () => {
  test('复核台真栈: 纯文本标准答案展示 + 分值等级切换着色 + 队列搜索全 tab 生效', async ({ page }) => {
    await page.goto('/');
    await registerAndEnter(page, 'colorreal');

    // 创建任务：含纯文本标准答案（无参考图）的 L1 题
    const asgRes = await page.request.post('/api/assignments', {
      data: { title: '颜色与标准答案回归', course_name: '计算机组成原理', total_score: 20 },
    });
    expect(asgRes.ok()).toBeTruthy();
    const { id: aid } = (await asgRes.json()) as { id: number };
    const qRes = await page.request.post(`/api/assignments/${aid}/questions`, {
      data: {
        order_index: 1,
        question_no: '第 1 题',
        title: '说明中断向量表的作用',
        capability_tier: 'L1_TEXT',
        max_score: 20,
        standard_answer: '纯文本标准答案：存放中断类型号与中断服务程序入口地址的映射表。',
        checklist_items_json: [
          { id: 'c1', label: '入口地址映射', points: 10, mode: 'l1_semantic', desc: '说明存放入口地址' },
          { id: 'c2', label: '快速响应跳转', points: 10, mode: 'l1_semantic', desc: '说明硬件自动寻址跳转' },
        ],
      },
    });
    expect(qRes.ok()).toBeTruthy();

    await page.reload();
    await seedShellSubmissions(page, [
      ['202601', '高分同学'],
      ['202602', '零分同学'],
    ]);

    await page.getByRole('button', { name: /进入人工复核/ }).click();
    await expect(page.getByRole('heading', { name: /高分同学/ })).toBeVisible();

    // 1. 纯文本 standard_answer 在右侧顶部「参考答案」面板可见（即使无参考图）
    await expect(
      page
        .locator('pre.bg-indigo-50\\/60')
        .filter({ hasText: '纯文本标准答案：存放中断类型号与中断服务程序入口地址的映射表。' }),
    ).toBeVisible();

    // 2. 分值输入框调整分值：18 (high >= 85%) / 10 (partial) / 0 (zero) -> data-score-level 与颜色实时更新且对比度 >= 4.5
    const scoreInput = page.getByLabel('第 1 题得分');
    const scoreBox = page.locator('[data-score-level]').filter({ has: scoreInput }).first();

    await scoreInput.fill('18');
    await expect(scoreBox).toHaveAttribute('data-score-level', 'high');
    const highColor = await scoreInput.evaluate((el) => getComputedStyle(el).color);
    expect(await measureContrast(scoreInput)).toBeGreaterThanOrEqual(4.5);

    await scoreInput.fill('10');
    await expect(scoreBox).toHaveAttribute('data-score-level', 'partial');
    const partialColor = await scoreInput.evaluate((el) => getComputedStyle(el).color);
    expect(partialColor).not.toBe(highColor);
    expect(await measureContrast(scoreInput)).toBeGreaterThanOrEqual(4.5);

    await scoreInput.fill('0');
    await expect(scoreBox).toHaveAttribute('data-score-level', 'zero');
    const zeroColor = await scoreInput.evaluate((el) => getComputedStyle(el).color);
    expect(zeroColor).not.toBe(highColor);
    expect(zeroColor).not.toBe(partialColor);
    expect(await measureContrast(scoreInput)).toBeGreaterThanOrEqual(4.5);

    // 3. 确认第 1 份提交，使队列同时存在「已确认」与「待复核」，验证搜索框在全部/待复核/已确认 tab 均生效
    await page.getByRole('button', { name: /确认终审并切换下一份/ }).click();
    await expect(page.getByRole('status').first()).toHaveText('成功');

    const searchInput = page.getByLabel('搜索学生');
    // 「全部」tab 搜索「高分」
    await searchInput.fill('高分');
    await expect(page.getByText('复核队列 (1)')).toBeVisible();
    await expect(page.getByRole('button', { name: /高分同学/ })).toBeVisible();

    // 「待复核」tab 搜索「高分」应为 0；搜索「零分」应为 1
    await page.getByRole('radio', { name: '待复核' }).click();
    await expect(page.getByText('复核队列 (0)')).toBeVisible();
    await searchInput.fill('零分');
    await expect(page.getByText('复核队列 (1)')).toBeVisible();
    await expect(page.getByRole('button', { name: /零分同学/ })).toBeVisible();

    // 「已确认」tab 搜索「高分」应为 1
    await page.getByRole('radio', { name: '已确认' }).click();
    await expect(page.getByText('复核队列 (0)')).toBeVisible();
    await searchInput.fill('高分');
    await expect(page.getByText('复核队列 (1)')).toBeVisible();
    await expect(page.getByRole('button', { name: /高分同学/ })).toBeVisible();
  });

  test('得分点四态高亮映射 + 空白容错区间 + 高/中/零分与 WCAG AA 对比度检查', async ({ page }) => {
    await page.goto('/');
    await registerAndEnter(page, 'colormock');
    const aid = await createDemoAssignment(page);
    await seedShellSubmissions(page);

    // 通过路由注入含高分/部分得分/零分及 hit/partial/manual/miss 四种得分点（含空格差异证据）的复核队列
    await page.route(`**/api/assignments/${aid}/review-queue`, async (route) => {
      const resp = await route.fetch();
      const json = (await resp.json()) as { items: Array<Record<string, unknown>> };
      const template = json.items[0];
      const baseGrades = (template.question_grades as Array<Record<string, unknown>>) || [];
      const q1 = baseGrades[0] || {};

      const makeSub = (
        id: number,
        studentNo: string,
        studentName: string,
        total: number,
      ) => ({
        ...template,
        id,
        student_no: studentNo,
        student_name: studentName,
        review_status: 'ai_draft',
        ai_draft_total: total,
        final_total: null,
        question_grades: [
          {
            ...q1,
            id: id * 100 + 1,
            max_score: 20,
            ai_draft_score: total >= 20 ? 20 : total,
            final_score: total >= 20 ? 20 : total,
            extracted_content_json: {
              ocr_text:
                '作答内容：命中   要点   一；连带  部分  计算；待人工   核对   图示；错误   结论   输出。',
            },
            verifier_diff_json: {
              relevance_passed: total > 0,
              score_points: [
                {
                  label: '命中项',
                  points: 5,
                  earned_points: 5,
                  status: 'hit',
                  evidence: '命中要点一',
                  note: '完全正确',
                },
                {
                  label: '部分项',
                  points: 5,
                  earned_points: 2.5,
                  status: 'partial',
                  evidence: '连带部分计算',
                  note: '连带部分得分',
                },
                {
                  label: '待核项',
                  points: 5,
                  earned_points: 0,
                  status: 'manual',
                  evidence: '待人工核对图示',
                  note: '请人工复核',
                },
                {
                  label: '未中项',
                  points: 5,
                  earned_points: 0,
                  status: 'miss',
                  evidence: '错误结论输出',
                  note: '结果错误',
                },
              ],
            },
          },
        ],
      });

      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          items: [
            makeSub(9001, '2026101', '满分榜样', 90),
            makeSub(9002, '2026102', '部分得分', 60),
            makeSub(9003, '2026103', '零分待查', 0),
          ],
        }),
      });
    });

    await page.reload();
    await page.getByRole('button', { name: /进入人工复核/ }).click();

    // 1. 队列三名学生分值等级标识分别为 high / partial / zero，且颜色互异、对比度 >= 4.5
    const highBadge = page.locator('[data-score-level="high"]').first();
    const partialBadge = page.locator('[data-score-level="partial"]').first();
    const zeroBadge = page.locator('[data-score-level="zero"]').first();
    await expect(highBadge).toBeVisible();
    await expect(partialBadge).toBeVisible();
    await expect(zeroBadge).toBeVisible();

    const highBg = await highBadge.evaluate((el) => getComputedStyle(el).backgroundColor);
    const partialBg = await partialBadge.evaluate((el) => getComputedStyle(el).backgroundColor);
    const zeroBg = await zeroBadge.evaluate((el) => getComputedStyle(el).backgroundColor);
    expect(new Set([highBg, partialBg, zeroBg]).size).toBe(3);

    expect(await measureContrast(highBadge)).toBeGreaterThanOrEqual(4.5);
    expect(await measureContrast(partialBadge)).toBeGreaterThanOrEqual(4.5);
    expect(await measureContrast(zeroBadge)).toBeGreaterThanOrEqual(4.5);

    // 2. 切换中栏至「OCR 原文」，检查 4 种得分点状态 <mark> 精准匹配含多余空格的原文且颜色互异
    await page.getByRole('radio', { name: 'OCR 原文' }).click();

    const hitMark = page.locator('pre mark[data-status="hit"]');
    const partialMark = page.locator('pre mark[data-status="partial"]');
    const manualMark = page.locator('pre mark[data-status="manual"]');
    const missMark = page.locator('pre mark[data-status="miss"]');

    await expect(hitMark).toHaveText('命中   要点   一');
    await expect(partialMark).toHaveText('连带  部分  计算');
    await expect(manualMark).toHaveText('待人工   核对   图示');
    await expect(missMark).toHaveText('错误   结论   输出');

    const markColors = await Promise.all([
      hitMark.evaluate((el) => getComputedStyle(el).backgroundColor),
      partialMark.evaluate((el) => getComputedStyle(el).backgroundColor),
      manualMark.evaluate((el) => getComputedStyle(el).backgroundColor),
      missMark.evaluate((el) => getComputedStyle(el).backgroundColor),
    ]);
    expect(new Set(markColors).size).toBe(4);

    for (const m of [hitMark, partialMark, manualMark, missMark]) {
      expect(await measureContrast(m)).toBeGreaterThanOrEqual(4.5);
    }

    // 3. 检查右侧「得分点明细」证据左边框颜色区分四态
    const hitEvidence = page.getByText('OCR 证据：命中要点一');
    const partialEvidence = page.getByText('OCR 证据：连带部分计算');
    const manualEvidence = page.getByText('OCR 证据：待人工核对图示');
    const missEvidence = page.getByText('OCR 证据：错误结论输出');

    const borderColors = await Promise.all([
      hitEvidence.evaluate((el) => getComputedStyle(el).borderLeftColor),
      partialEvidence.evaluate((el) => getComputedStyle(el).borderLeftColor),
      manualEvidence.evaluate((el) => getComputedStyle(el).borderLeftColor),
      missEvidence.evaluate((el) => getComputedStyle(el).borderLeftColor),
    ]);
    expect(new Set(borderColors).size).toBe(4);
    for (const ev of [hitEvidence, partialEvidence, manualEvidence, missEvidence]) {
      expect(await measureContrast(ev)).toBeGreaterThanOrEqual(4.5);
    }

    // 4. 终审总分与页面次要文本（text-slate-600）对比度均 >= 4.5
    const shortcutHint = page.getByText('快捷键：Enter 确认终审并切换下一份');
    expect(await measureContrast(shortcutHint)).toBeGreaterThanOrEqual(4.5);
  });
});
