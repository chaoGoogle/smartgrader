import '@testing-library/jest-dom/vitest';

/**
 * Vitest 全局测试初始化：
 * - jest-dom 断言扩展（toBeInTheDocument / toHaveValue 等）；
 * - jsdom 无 canvas 2d 上下文：提供空实现桩，避免 getContext 返回 null 直接抛错
 *   （具体绘制行为由各测试用 vi.spyOn 按需覆写）。
 */
HTMLCanvasElement.prototype.getContext = ((contextId: string) =>
  contextId === '2d'
    ? {
        scale: () => undefined,
        transform: () => undefined,
        drawImage: () => undefined,
        clearRect: () => undefined,
        fillRect: () => undefined,
        beginPath: () => undefined,
        arc: () => undefined,
        fill: () => undefined,
        stroke: () => undefined,
        closePath: () => undefined,
        moveTo: () => undefined,
        lineTo: () => undefined,
        save: () => undefined,
        restore: () => undefined,
        translate: () => undefined,
        rotate: () => undefined,
        setTransform: () => undefined,
        createLinearGradient: () => ({ addColorStop: () => undefined }),
        measureText: () => ({ width: 0 }),
        fillText: () => undefined,
      }
    : null) as unknown as typeof HTMLCanvasElement.prototype.getContext;