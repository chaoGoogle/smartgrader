import { describe, expect, it } from 'vitest';
import { matchStudentNoFromFilename } from './roster';
import { findIndexIgnoreSpaces } from './scoreColors';

describe('Round 8 regression tests', () => {
  it('matchStudentNoFromFilename skips prefix collision inside date timestamp and matches later token (#176)', () => {
    const known = new Set(['202604', '202605']);
    expect(matchStudentNoFromFilename('20260412_202604_张三.jpg', known)).toBe('202604');
    expect(matchStudentNoFromFilename('IMG_20260412_202604.png', known)).toBe('202604');
  });

  it('findIndexIgnoreSpaces handles astral Unicode math italic surrogate pairs via NFKC (#177)', () => {
    const hay = '步骤一：设 𝒙 = 1011，得结果';
    const hit = findIndexIgnoreSpaces(hay, 'x=1011');
    expect(hit).not.toBeNull();
    expect(hay.slice(hit!.start, hit!.end)).toBe('𝒙 = 1011');
  });
});
