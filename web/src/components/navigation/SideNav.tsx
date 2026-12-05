import { Menu, type MenuProps } from 'antd';
import { useMemo } from 'react';
import { useLocation, useNavigate } from 'react-router';
import { NAVIGATION, visibleNavItems, type NavItem } from '@/constants/navigation';
import { hasPermission, useMyPermissions } from '@/hooks/usePermission';
import { useWorkspaceParams } from '@/hooks/useWorkspaceParams';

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
 * Items whose permission the user lacks are hidden (visibility only).
 */
export function SideNav({ collapsed, onNavigate }: SideNavProps) {
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const { tenantSlug, workspace } = useWorkspaceParams();
  const { data: permissions } = useMyPermissions();
  const items = useMemo(
    () => visibleNavItems(NAVIGATION[workspace], (key) => hasPermission(permissions, key)),
    [workspace, permissions],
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
  );
}
