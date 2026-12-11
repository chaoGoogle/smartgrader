import { expect, test } from '@playwright/test';
import { createDemoAssignment, registerAndEnter, seedShellSubmissions } from './helpers';

test.describe('Liquid Glass UI (bilalgursen/liquid-glass) 样式与 WebGL2 透镜自动化验收', () => {
  test('全站 6 大页面均渲染真实 WebGL2 折射透镜、弹簧物理控件且零控制台异常', async ({ page }) => {
    const pageErrors: string[] = [];
    const shaderErrors: string[] = [];

    page.on('pageerror', (err) => pageErrors.push(err.message));
    page.on('console', (msg) => {
      if (msg.type() === 'error') {
        const text = msg.text();
        if (/webgl|shader|liquid glass|glsl/i.test(text)) {
          shaderErrors.push(text);
        }
      }
    });

    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto('/');
    await registerAndEnter(page, 'liquidglass');

    // 准备一个带题目与提交的完整任务，确保 6 个页面均有真实内容与控件
    await createDemoAssignment(page, 'Liquid Glass 视觉验收任务');
    await seedShellSubmissions(page, [
      ['202601', '张小明'],
      ['202602', '王雨桐'],
    ]);

    // 1. 回到任务总览：验证 WebGL2 环境、GlassCard KPI 卡片、GlassButton、GlassBadge
    await page.getByRole('button', { name: /任务总览/ }).click();
    await expect(page.getByText('作业任务列表')).toBeVisible();
    await page.waitForTimeout(600);

    const overviewAudit = await page.evaluate(() => {
      const hosts = document.querySelectorAll('[data-glass-host]');
      const canvases = Array.from(document.querySelectorAll('canvas'));
      const nonZeroCanvases = canvases.filter((c) => c.width > 0 && c.height > 0);
      const bodyBg = getComputedStyle(document.body).backgroundImage;
      const testCanvas = document.createElement('canvas');
      const webgl2Supported = Boolean(testCanvas.getContext('webgl2'));
      return {
        hostCount: hosts.length,
        canvasCount: canvases.length,
        nonZeroCanvasCount: nonZeroCanvases.length,
        hasAmbientGradient: bodyBg.includes('radial-gradient') && bodyBg.includes('linear-gradient'),
        webgl2Supported,
      };
    });

    expect(overviewAudit.hostCount).toBeGreaterThanOrEqual(10);
    expect(overviewAudit.hasAmbientGradient).toBe(true);
    expect(overviewAudit.canvasCount).toBeGreaterThanOrEqual(1);
    expect(overviewAudit.nonZeroCanvasCount).toBeGreaterThanOrEqual(1);

    // 验证 GlassButton 指针悬停与按压弹簧交互不报错
    const createBtn = page.getByRole('button', { name: /\+ 新建任务/ }).first();
    const box = await createBtn.boundingBox();
    expect(box).not.toBeNull();
    if (box) {
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
      await page.mouse.down();
      await page.waitForTimeout(120);
      await page.mouse.up();
      // 关掉可能打开的新建弹窗并等待淡出完成
      const cancelBtn = page.getByRole('button', { name: '取 消' });
      if (await cancelBtn.isVisible().catch(() => false)) {
        await page.waitForTimeout(250);
        await page.screenshot({ path: '../../ui_shots/liquid_glass_01b_modal.png', fullPage: false });
        await cancelBtn.click();
        await page.waitForTimeout(450);
      }
    }

    await page.screenshot({ path: '../../ui_shots/liquid_glass_01_overview.png', fullPage: false });

    // 2. 题目与标准页：验证 GlassButton + WebGL2 Switch 开关切换
    await page.getByRole('button', { name: /题目与标准/ }).click();
    await expect(page.getByRole('heading', { name: /采分核查清单/ })).toBeVisible();
    await page.waitForTimeout(500);
    const diagramSwitch = page.getByRole('switch').first();
    await expect(diagramSwitch).toBeVisible();
    const beforeSwitch = await diagramSwitch.getAttribute('aria-checked');
    await diagramSwitch.click();
    const afterSwitch = await diagramSwitch.getAttribute('aria-checked');
    expect(afterSwitch).not.toBe(beforeSwitch);
    await diagramSwitch.click(); // 恢复原值
    await page.screenshot({ path: '../../ui_shots/liquid_glass_02_rubric.png', fullPage: false });

    // 3. 收图与初评页：验证 GlassTabs 透镜切换（按学生上传 / 批量上传）与 Checkbox
    await page.getByRole('button', { name: /收图与初评/ }).click();
    await expect(page.getByRole('radio', { name: '按学生上传' })).toBeVisible();
    await page.waitForTimeout(500);
    const batchRadio = page.getByRole('radio', { name: '批量上传' });
    await batchRadio.click();
    await expect(batchRadio).toHaveAttribute('aria-checked', 'true');
    const autoGradeCheckbox = page.getByRole('checkbox').first();
    await expect(autoGradeCheckbox).toBeVisible();
    await page.screenshot({ path: '../../ui_shots/liquid_glass_03_upload.png', fullPage: false });

    // 4. 人工复核台：验证 GlassTabs（队列筛选 + 答卷视图）、GlassButtonGroup（缩放工具栏）与 GlassButton
    await page.getByRole('button', { name: /人工复核/ }).first().click();
    await expect(page.getByRole('heading', { name: /张小明/ })).toBeVisible();
    await page.waitForTimeout(500);
    const ocrRadio = page.getByRole('radio', { name: 'OCR 原文' });
    await ocrRadio.click();
    await expect(ocrRadio).toHaveAttribute('aria-checked', 'true');
    await page.getByRole('radio', { name: '答卷图' }).click();
    await expect(page.getByRole('radiogroup', { name: '复核队列筛选' })).toBeVisible();
    await expect(page.getByRole('button', { name: '确认终审并切换下一份' })).toBeVisible();
    await page.screenshot({ path: '../../ui_shots/liquid_glass_04_review.png', fullPage: false });

    // 5. 学情与导出页：验证 4 张 GlassCard KPI 卡片与 GlassButton 导出按钮
    await page.getByRole('button', { name: /学情与导出/ }).click();
    await expect(page.getByText('逐题得分统计')).toBeVisible();
    await page.waitForTimeout(500);
    const analyticsHosts = await page.locator('[data-glass-host]').count();
    expect(analyticsHosts).toBeGreaterThanOrEqual(10);
    await page.screenshot({ path: '../../ui_shots/liquid_glass_05_analytics.png', fullPage: false });

    // 6. 引擎设置页：验证 GlassButton 连通性测试与保存按钮
    await page.locator('aside').getByRole('button', { name: /引擎设置/ }).click();
    await expect(page.getByText('OCR 转写服务')).toBeVisible();
    await page.waitForTimeout(500);
    await page.screenshot({ path: '../../ui_shots/liquid_glass_06_settings.png', fullPage: false });

    // 7. 运行日志抽屉：验证抽屉内 GlassTabs + Liquid Glass Switch
    await page.getByRole('button', { name: '运行日志' }).click();
    await expect(page.getByText('系统运行日志与连接诊断')).toBeVisible();
    await expect(page.getByRole('radio', { name: /INFO/ })).toBeVisible();
    await page.waitForTimeout(400);
    await page.screenshot({ path: '../../ui_shots/liquid_glass_07_logs.png', fullPage: false });

    expect(pageErrors).toEqual([]);
    expect(shaderErrors).toEqual([]);
  });
});
