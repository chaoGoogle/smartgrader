const STORAGE_KEY = 'smartgrader:startup_animation_enabled';

/** 读取是否开启「开始判分」浪漫启动动画（默认开启）。 */
export function isStartupAnimationEnabled(): boolean {
  if (typeof window === 'undefined') return false;
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (raw === null) return true;
    return raw === 'true';
  } catch {
    return true;
  }
}

/** 持久化「开始判分」启动动画开关状态。 */
export function setStartupAnimationEnabled(enabled: boolean): void {
  if (typeof window === 'undefined') return;
  try {
    window.localStorage.setItem(STORAGE_KEY, enabled ? 'true' : 'false');
  } catch {
    // 忽略隐私模式或存储受限环境
  }
}
