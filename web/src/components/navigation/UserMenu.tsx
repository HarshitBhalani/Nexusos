import {
  CompassOutlined,
  KeyOutlined,
  LaptopOutlined,
  LogoutOutlined,
  UserOutlined,
} from '@ant-design/icons';
import { Avatar, Button, Dropdown, Grid, type MenuProps } from 'antd';
import { useNavigate } from 'react-router';
import { useWorkspaceParams } from '@/hooks/useWorkspaceParams';
import { tourKeyFor, useTourStore } from '@/modules/tours';
import { signOut } from '@/services/auth/session';
import { useAuthStore } from '@/stores/authStore';

function initials(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  const letters = parts.length > 1 ? [parts[0], parts[parts.length - 1]] : parts;
  return letters
    .map((part) => part?.charAt(0).toUpperCase() ?? '')
    .join('')
    .slice(0, 2);
}

/** Account menu: guided tour, sessions, change password, sign out. */
export function UserMenu() {
  const navigate = useNavigate();
  const screens = Grid.useBreakpoint();
  const { tenantSlug, workspace } = useWorkspaceParams();
  const user = useAuthStore((state) => state.user);
  if (user === null) {
    return null;
  }
  const settings = `/t/${tenantSlug}/management/settings`;

  const items: MenuProps['items'] = [
    {
      key: 'identity',
      type: 'group',
      label: user.email,
    },
    { key: 'tour', icon: <CompassOutlined />, label: 'Take a tour' },
    { key: 'sessions', icon: <LaptopOutlined />, label: 'Sessions' },
    { key: 'password', icon: <KeyOutlined />, label: 'Change password' },
    { type: 'divider' },
    { key: 'sign-out', icon: <LogoutOutlined />, label: 'Sign out', danger: true },
  ];

  const onClick: MenuProps['onClick'] = ({ key }) => {
    if (key === 'tour') {
      useTourStore.getState().start(tourKeyFor(workspace));
    } else if (key === 'sessions' || key === 'password') {
      void navigate(`${settings}/${key}`);
    } else if (key === 'sign-out') {
      // POST /auth/logout, then clear state; RequireAuth sends the user to /login.
      signOut().catch(() => undefined);
    }
  };

  return (
    <Dropdown menu={{ items, onClick }} trigger={['click']} placement="bottomRight">
      <Button type="text" aria-label={`Account menu for ${user.name}`}>
        <Avatar size="small" icon={user.name === '' ? <UserOutlined /> : undefined}>
          {initials(user.name)}
        </Avatar>
        {screens.md === true && <span>{user.name}</span>}
      </Button>
    </Dropdown>
  );
}
