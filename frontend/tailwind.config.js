/** @type {import('tailwindcss').Config} */
export default {
  content: ['./index.html', './src/**/*.{ts,tsx}'],
  theme: {
    extend: {
      // 与 index.css body 字体栈保持一致：font-sans 工具类同栈
      fontFamily: {
        sans: ["-apple-system", "BlinkMacSystemFont", ""Segoe UI"", "Roboto", ""Helvetica Neue"", "Arial", ""Noto Sans"", ""PingFang SC"", ""Microsoft YaHei"", ""Hiragino Sans GB"", ""Source Han Sans SC"", ""Noto Sans CJK SC"", ""WenQuanYi Micro Hei"", "sans-serif", ""Apple Color Emoji"", ""Segoe UI Emoji"", ""Noto Color Emoji""],
      },
    },
  },
  plugins: [],
};
