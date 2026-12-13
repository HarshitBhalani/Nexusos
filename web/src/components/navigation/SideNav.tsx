import { SlidersOutlined } from '@ant-design/icons';
import { Button, Menu, Tooltip, type MenuProps } from 'antd';
import { useMemo, useState } from 'react';
import { useLocation, useNavigate } from 'react-router';
import { NAVIGATION, visibleNavItems, type NavItem } from '@/constants/navigation';
import { WORKSPACE_INFO } from '@/constants/workspaces';
import { hasPermission, useMyPermissions } from '@/hooks/usePermission';
import { useWorkspaceParams } from '@/hooks/useWorkspaceParams';
import { MenuCustomizerModal } from './MenuCustomizerModal';
import { useMenuPreferences } from './useMenuPreferences';

type MenuItem = Required<MenuProps>['items'][number];

function toMenuItems(items: readonly NavItem[]): MenuItem[] {
  return items.map((item) =>
    item.children === undefined
      ? { key: item.key, label: item.label, icon: item.icon }
      : { key: item.key, label: item.label, icon: item.icon, children: toMenuItems(item.children) },
  );
}

function flatten(items: readonly NavItem[]): NavItem[] {
  return items.flatMap((item) => (item.children === undefined ? [item] : flatten(item.children)));
}

function parentKeys(items: readonly NavItem[]): string[] {
  return items.filter((item) => item.children !== undefined).map((item) => item.key);
}

export interface SideNavProps {
  collapsed: boolean;
  onNavigate?: () => void;
}

/**
 * Workspace sidebar menu. Active item follows the URL; collapsed items show tooltips.
 * Items whose permission the user lacks are hidden (visibility only). Order and section
 * visibility can be customised per user and workspace.
 */
export function SideNav({ collapsed, onNavigate }: SideNavProps) {
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const { tenantSlug, workspace } = useWorkspaceParams();
  const { data: permissions } = useMyPermissions();
  const [customizing, setCustomizing] = useState(false);

  const permittedItems = useMemo(
    () => visibleNavItems(NAVIGATION[workspace], (key) => hasPermission(permissions, key)),
    [workspace, permissions],
  );
  const { items, config, isCustomized, saving, saveLayout, resetLayout } = useMenuPreferences(
    workspace,
    permittedItems,
  );
  const base = `/t/${tenantSlug}/${workspace}/`;

  const leaves = useMemo(() => flatten(items), [items]);
  const menuItems = useMemo(() => toMenuItems(items), [items]);
  const relative = pathname.startsWith(base) ? pathname.slice(base.length) : '';
  const active = leaves
    .filter(
      (leaf) =>
        leaf.path !== undefined && (relative === leaf.path || relative.startsWith(`${leaf.path}/`)),
    )
    .map((leaf) => leaf.key);

  return (
    <>
      <Menu
        mode="inline"
        inlineCollapsed={collapsed}
        selectedKeys={active}
        defaultOpenKeys={collapsed ? [] : parentKeys(items)}
        items={menuItems}
        onClick={({ key }) => {
          const target = leaves.find((leaf) => leaf.key === key);
          if (target?.path !== undefined) {
            void navigate(base + target.path);
            onNavigate?.();
          }
        }}
        style={{ borderInlineEnd: 'none' }}
      />
      <div style={{ padding: collapsed ? '8px 12px' : '8px 16px' }}>
        <Tooltip title={collapsed ? 'Customize menu' : undefined} placement="right">
          <Button
            type="text"
            size="small"
            block={!collapsed}
            icon={<SlidersOutlined />}
            aria-label="Customize menu"
            onClick={() => {
              setCustomizing(true);
            }}
            style={{ justifyContent: collapsed ? 'center' : 'flex-start' }}
          >
            {!collapsed && 'Customize menu'}
          </Button>
        </Tooltip>
      </div>
      <MenuCustomizerModal
        open={customizing}
        workspaceLabel={WORKSPACE_INFO[workspace].label}
        config={config}
        isCustomized={isCustomized}
        saving={saving}
        onSave={saveLayout}
        onReset={resetLayout}
        onClose={() => {
          setCustomizing(false);
        }}
      />
    </>
  );
}
