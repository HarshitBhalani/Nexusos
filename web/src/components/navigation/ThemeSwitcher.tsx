import { DesktopOutlined, MoonOutlined, SunOutlined } from '@ant-design/icons';
import { Segmented, Tooltip } from 'antd';
import type { ReactNode } from 'react';
import { useSaveThemePreference } from '@/hooks/useThemePreference';
import { useThemeStore, type ThemePreference } from '@/stores/themeStore';

const OPTIONS: { value: ThemePreference; label: string; icon: ReactNode }[] = [
  { value: 'light', label: 'Light theme', icon: <SunOutlined /> },
  { value: 'dark', label: 'Dark theme', icon: <MoonOutlined /> },
  { value: 'system', label: 'Use system theme', icon: <DesktopOutlined /> },
];

export function ThemeSwitcher() {
  const preference = useThemeStore((state) => state.preference);
  const setPreference = useSaveThemePreference();

  return (
    <Segmented<ThemePreference>
      aria-label="Theme"
      size="small"
      value={preference}
      onChange={setPreference}
      options={OPTIONS.map((option) => ({
        value: option.value,
        label: (
          <Tooltip title={option.label}>
            <span aria-label={option.label}>{option.icon}</span>
          </Tooltip>
        ),
      }))}
    />
  );
}
