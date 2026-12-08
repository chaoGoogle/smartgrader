/**
 * 学生名单文本解析：每行「学号,姓名」，支持英文逗号 / 中文逗号 / Tab 分隔；
 * 姓名缺省时以学号兜底。任务总览与收图页共用，保证名单导入行为一致。
 */
export function parseRosterText(
  text: string,
): Array<{ student_no: string; student_name: string }> {
  return text
    .split(/\n/)
    .map((line) => line.trim())
    .filter(Boolean)
    .map((line) => {
      const [no, name] = line.split(/[,，\t]/).map((x) => x.trim());
      return { student_no: no, student_name: name || no };
    })
    .filter((r) => r.student_no);
}