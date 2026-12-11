/**
 * 学生名单文本解析：每行「学号,姓名」，支持英文逗号 / 中文逗号 / Tab 分隔；
 * 按学号去重（后者覆盖前者），姓名缺省时以学号兜底。任务总览与收图页共用。
 */
export function parseRosterText(
  text: string,
): Array<{ student_no: string; student_name: string }> {
  const map = new Map<string, { student_no: string; student_name: string }>();
  for (const rawLine of text.split(/\n/)) {
    const line = rawLine.trim();
    if (!line) continue;
    const [no, name] = line.split(/[,，\t]/).map((x) => x.trim());
    if (!no) continue;
    map.set(no, { student_no: no, student_name: name || no });
  }
  return [...map.values()];
}

/**
 * 从文件名中匹配已知学号：依次扫描所有 3 位及以上数字段，
 * 跳过时间戳前缀（如 IMG_20261208_202601.jpg 中的 20261208），命中名单学号即返回。
 */
export function matchStudentNoFromFilename(
  filename: string,
  knownStudentNos: { has(no: string): boolean },
): string {
  const matches = filename.match(/\d{3,}/g);
  if (!matches) return '';
  for (const candidate of matches) {
    if (knownStudentNos.has(candidate)) {
      return candidate;
    }
  }
  return '';
}