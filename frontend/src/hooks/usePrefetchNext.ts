import { useEffect } from 'react';

/** 记录已静默预取的图片地址（带上限防长时间复核内存膨胀）。 */
const MAX_PREFETCH_CACHE = 200;
const prefetchedUrls = new Set<string>();

/** 退出登录或切换教师账号时清空图片预取缓存记录。 */
export function clearPrefetchCache(): void {
  prefetchedUrls.clear();
}

/**
 * 复核队列静默预取 Hook（Prefetch N+2）。
 * 教师正在复核第 currentIndex 份作业时，利用浏览器空闲帧提前加载后 2 份的 preview.webp。
 */
export function usePrefetchNext(urls: ReadonlyArray<string | undefined>, currentIndex: number, lookahead = 2): void {
  useEffect(() => {
    if (currentIndex < 0 || urls.length === 0) return;
    const targets: string[] = [];
    for (let step = 1; step <= lookahead; step += 1) {
      const candidate = urls[currentIndex + step];
      if (candidate && !prefetchedUrls.has(candidate)) {
        targets.push(candidate);
      }
    }
    if (targets.length === 0) return;

    const run = () => {
      for (const u of targets) {
        if (prefetchedUrls.size >= MAX_PREFETCH_CACHE) {
          const oldest = prefetchedUrls.values().next().value;
          if (oldest) prefetchedUrls.delete(oldest);
        }
        prefetchedUrls.add(u);
        const img = new Image();
        img.decoding = 'async';
        img.src = u;
        if (typeof img.decode === 'function') {
          img.decode().catch(() => prefetchedUrls.delete(u));
        }
      }
    };

    const timer = window.setTimeout(run, 100);
    return () => window.clearTimeout(timer);
  }, [urls, currentIndex, lookahead]);
}
