import '@testing-library/jest-dom/vitest';

/**
 * antd 依赖 matchMedia / ResizeObserver，jsdom 未实现，这里补最小可用桩。
 */
if (!window.matchMedia) {
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: (query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: () => undefined,
      removeListener: () => undefined,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
      dispatchEvent: () => false,
    }),
  });
}

if (!window.ResizeObserver) {
  class ResizeObserverStub {
    observe(): void {}
    unobserve(): void {}
    disconnect(): void {}
  }
  Object.defineProperty(window, 'ResizeObserver', {
    writable: true,
    value: ResizeObserverStub,
  });
}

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