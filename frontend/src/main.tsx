import React from 'react';
import ReactDOM from 'react-dom/client';
import { App as AntdApp, ConfigProvider } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import App from './App';
import './index.css';

// 全局主题：Liquid Glass 圆角体系 + Apple Brand Blue (#3291ff)
const theme = {
  token: {
    borderRadius: 14,
    borderRadiusLG: 22,
    borderRadiusSM: 10,
    borderRadiusXS: 8,
    colorPrimary: '#3291ff',
    colorLink: '#2581f5',
    colorBgContainer: 'rgba(255, 255, 255, 0.82)',
    colorBorderSecondary: 'rgba(15, 23, 42, 0.08)',
  },
  components: {
    Card: { borderRadiusLG: 22 },
    Button: { borderRadius: 9999, borderRadiusLG: 9999, borderRadiusSM: 9999 },
    Input: { borderRadius: 14, borderRadiusLG: 16, borderRadiusSM: 10 },
    InputNumber: { borderRadius: 14, borderRadiusLG: 16, borderRadiusSM: 10 },
    Select: { borderRadius: 14, borderRadiusLG: 16, borderRadiusSM: 10 },
    Modal: { borderRadiusLG: 22 },
    Drawer: { borderRadiusLG: 22 },
    Table: { borderRadius: 16, borderRadiusLG: 18 },
    Alert: { borderRadiusLG: 18 },
    Tag: { borderRadiusSM: 9999 },
    Tabs: { borderRadius: 14 },
    Segmented: { borderRadius: 9999, borderRadiusSM: 9999 },
    Tooltip: { borderRadius: 12 },
    Popover: { borderRadiusLG: 18 },
    Dropdown: { borderRadiusLG: 16 },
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
