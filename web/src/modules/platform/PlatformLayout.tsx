import {
  AuditOutlined,
  DashboardOutlined,
  HeartOutlined,
  SafetyCertificateOutlined,
  TeamOutlined,
} from '@ant-design/icons';
import { Button, Flex, Layout, Menu, Typography } from 'antd';
import { Link, Navigate, Outlet, useLocation, useNavigate } from 'react-router';
import { ErrorState } from '@/components/feedback/ErrorState';
import { ThemeSwitcher } from '@/components/navigation/ThemeSwitcher';
import { UserMenu } from '@/components/navigation/UserMenu';
import { useAuthStore } from '@/stores/authStore';

const PLATFORM_NAV = [
  { key: '/platform/tenants', icon: <TeamOutlined />, label: 'Tenants' },
  { key: '/platform/onboarding', icon: <DashboardOutlined />, label: 'Onboarding' },
  { key: '/platform/support-access', icon: <SafetyCertificateOutlined />, label: 'Support access' },
  { key: '/platform/audit-logs', icon: <AuditOutlined />, label: 'Audit logs' },
  { key: '/platform/health', icon: <HeartOutlined />, label: 'System health' },
];

export function RequirePlatformAdmin() {
  const user = useAuthStore((s) => s.user);
  if (user === null) {
    return <Navigate to="/login" replace />;
  }
  if (!user.is_platform_admin) {
    return (
      <main style={{ padding: 24 }}>
        <ErrorState kind="forbidden" />
      </main>
    );
  }
  return <Outlet />;
}

export function PlatformLayout() {
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const tenant = useAuthStore((s) => s.tenant);

  const selected =
    PLATFORM_NAV.find((n) => pathname === n.key || pathname.startsWith(`${n.key}/`))?.key ??
    '/platform/tenants';

  return (
    <Layout style={{ minHeight: '100vh' }}>
      <a href="#platform-main-content" className="nx-skip-link">
        Skip to content
      </a>
      <Layout.Sider
        width={220}
        theme="light"
        style={{ borderInlineEnd: '1px solid var(--ant-color-border-secondary)' }}
      >
        <div style={{ padding: '16px 20px' }}>
          <Link to="/platform/tenants" style={{ fontWeight: 700, fontSize: 16 }}>
            NexusOS Platform
          </Link>
        </div>
        <nav aria-label="Platform navigation">
          <Menu
            mode="inline"
            selectedKeys={[selected]}
            items={PLATFORM_NAV}
            onClick={({ key }) => {
              void navigate(key);
            }}
            style={{ borderInlineEnd: 'none' }}
          />
        </nav>
      </Layout.Sider>
      <Layout>
        <Layout.Header
          style={{
            background: 'var(--ant-color-bg-container)',
            borderBottom: '1px solid var(--ant-color-border-secondary)',
            padding: '0 24px',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
          }}
        >
          <Typography.Text strong>Platform administration</Typography.Text>
          <Flex align="center" gap={12}>
            {tenant !== null && (
              <Button
                onClick={() => {
                  void navigate(`/t/${tenant.slug}/management/dashboard`);
                }}
              >
                Back to workspace
              </Button>
            )}
            <ThemeSwitcher />
            <UserMenu />
          </Flex>
        </Layout.Header>
        <Layout.Content
          id="platform-main-content"
          tabIndex={-1}
          style={{ padding: 24, maxWidth: 1320, width: '100%', margin: '0 auto' }}
        >
          <Outlet />
        </Layout.Content>
      </Layout>
    </Layout>
  );
}
