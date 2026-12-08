import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';

/**
 * Windows 下调用方若传入小写盘符（如 f:\...），Vitest 4 会与 ESM 规范化后的大写盘符（F:/...）
 * 产生双份 vitest 实例，导致 `Cannot read properties of undefined (reading 'config')`。
 * 在启动 vitest 前通过 fs.realpathSync.native 统一工作目录为系统规范盘符，彻底消除该问题。
 */
const canonicalCwd = fs.realpathSync.native(process.cwd());
const vitestEntry = path.join(canonicalCwd, 'node_modules', 'vitest', 'vitest.mjs');
const result = spawnSync(process.execPath, [vitestEntry, ...process.argv.slice(2)], {
  cwd: canonicalCwd,
  stdio: 'inherit',
  env: { ...process.env, INIT_CWD: canonicalCwd },
});

if (result.error) {
  console.error(result.error);
}
process.exit(result.status ?? 1);
