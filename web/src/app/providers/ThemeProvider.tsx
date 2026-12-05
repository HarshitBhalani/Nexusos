import { App as AntdApp, ConfigProvider } from 'antd';
import { useEffect, useMemo, type ReactNode } from 'react';
import { useResolvedTheme } from '@/hooks/useResolvedTheme';
import { getAntdTheme } from '@/styles/antdTheme';

/** Applies the resolved theme to CSS variables (data-theme) and to Ant Design. */
export function ThemeProvider({ children }: { children: ReactNode }) {
  const mode = useResolvedTheme();
  const antdTheme = useMemo(() => getAntdTheme(mode), [mode]);

  useEffect(() => {
    const root = document.documentElement;
    root.dataset.theme = mode;
    root.style.colorScheme = mode;
  }, [mode]);

  return (
    <ConfigProvider theme={antdTheme}>
      <AntdApp>{children}</AntdApp>
    </ConfigProvider>
  );
}
