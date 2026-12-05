import { theme, type ThemeConfig } from 'antd';
import type { ResolvedTheme } from '@/stores/themeStore';

/**
 * Ant Design theme mirroring src/styles/tokens.css.
 * Keep values in sync with the CSS variables.
 */
const shared = {
  fontFamily:
    "'Inter Variable', Inter, ui-sans-serif, system-ui, -apple-system, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif",
  fontSize: 14,
  borderRadius: 10,
  borderRadiusSM: 6,
  borderRadiusLG: 14,
  controlHeight: 36,
  sizeUnit: 4,
  sizeStep: 4,
} as const;

const light = {
  colorPrimary: '#3730a3',
  colorInfo: '#2563eb',
  colorSuccess: '#16a34a',
  colorWarning: '#d97706',
  colorError: '#dc2626',
  colorBgLayout: '#faf8f5',
  colorBgContainer: '#ffffff',
  colorBorder: '#e7e2da',
  colorBorderSecondary: '#efebe5',
  colorText: '#1f1b16',
  colorTextSecondary: '#6b635a',
} as const;

const dark = {
  colorPrimary: '#8b87f0',
  colorInfo: '#60a5fa',
  colorSuccess: '#4ade80',
  colorWarning: '#fbbf24',
  colorError: '#f87171',
  colorBgLayout: '#15130f',
  colorBgContainer: '#1e1b17',
  colorBorder: '#34302a',
  colorBorderSecondary: '#2b2722',
  colorText: '#f3efe8',
  colorTextSecondary: '#a59d92',
} as const;

export function getAntdTheme(mode: ResolvedTheme): ThemeConfig {
  const isDark = mode === 'dark';
  return {
    algorithm: isDark ? theme.darkAlgorithm : theme.defaultAlgorithm,
    token: { ...shared, ...(isDark ? dark : light) },
    components: {
      Layout: {
        headerBg: isDark ? dark.colorBgContainer : light.colorBgContainer,
        siderBg: isDark ? dark.colorBgContainer : light.colorBgContainer,
        bodyBg: isDark ? dark.colorBgLayout : light.colorBgLayout,
        headerHeight: 56,
        headerPadding: '0 16px',
      },
      Menu: {
        itemBg: 'transparent',
        itemBorderRadius: 8,
      },
    },
  };
}
