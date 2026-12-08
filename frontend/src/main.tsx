import React from 'react';
import ReactDOM from 'react-dom/client';
import { App as AntdApp, ConfigProvider } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import App from './App';
import './index.css';

// 全局主题：统一圆角（圆角边框）+ 与现有设计一致的靛蓝主色
const theme = {
  token: {
    borderRadius: 10,
    colorPrimary: '#4f46e5',
    colorLink: '#4f46e5',
  },
  components: {
    Card: { borderRadiusLG: 14 },
    Button: { borderRadius: 10 },
    Input: { borderRadius: 10 },
    Select: { borderRadius: 10 },
    Modal: { borderRadiusLG: 14 },
  },
};

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <ConfigProvider locale={zhCN} theme={theme}>
      <AntdApp>
        <App />
      </AntdApp>
    </ConfigProvider>
  </React.StrictMode>,
);
