import { useEffect } from 'react';

/** 记录已静默预取的图片地址（带上限防长时间复核内存膨胀）。 */
const MAX_PREFETCH_CACHE = 200;
const prefetchedUrls = new Set<string>();
let cacheEpoch = 0;

/** 退出登录或切换教师账号时清空图片预取缓存记录。 */
export function clearPrefetchCache(): void {
  cacheEpoch += 1;
  prefetchedUrls.clear();
}

/**
 * 复核队列静默预取 Hook（Prefetch N+2 + 当前多页答卷第 2..N 页）。
 * 教师正在复核第 currentIndex 份作业时，利用浏览器空闲帧提前加载当前答卷后续页与后 2 份首图。
 */
export function usePrefetchNext(
  urls: ReadonlyArray<string | undefined>,
  currentIndex: number,
  lookahead = 2,
  extraUrls?: ReadonlyArray<string | undefined>,
): void {
  useEffect(() => {
    const seen = new Set<string>();
    const targets: string[] = [];
    const enqueue = (candidate: string | undefined) => {
      if (candidate && !seen.has(candidate) && !prefetchedUrls.has(candidate)) {
        seen.add(candidate);
        targets.push(candidate);
      }
    };
    if (extraUrls && extraUrls.length > 0) {
      for (const candidate of extraUrls) {
        enqueue(candidate);
      }
    }
    if (currentIndex >= 0 && urls.length > 0) {
      for (let step = 1; step <= lookahead; step += 1) {
        enqueue(urls[currentIndex + step]);
      }
    }
    if (targets.length === 0) return;

    const epoch = cacheEpoch;
    const run = () => {
      if (epoch !== cacheEpoch) return;
      for (const u of targets) {
        if (prefetchedUrls.has(u)) continue;
        if (prefetchedUrls.size >= MAX_PREFETCH_CACHE) {
          const oldest = prefetchedUrls.values().next().value;
          if (oldest) prefetchedUrls.delete(oldest);
        }
        prefetchedUrls.add(u);
        const rollback = () => {
          if (epoch === cacheEpoch) {
            prefetchedUrls.delete(u);
          }
        };
        const img = new Image();
        img.decoding = 'async';
        img.onerror = rollback;
        img.src = u;
        if (typeof img.decode === 'function') {
          img.decode().catch(rollback);
        }
      }
    };

    const timer = window.setTimeout(run, 100);
    return () => window.clearTimeout(timer);
  }, [urls, currentIndex, lookahead, extraUrls]);
}
