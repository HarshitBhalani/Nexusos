import { useMutation } from '@tanstack/react-query';
import { Button, Flex, Form, Input, Typography } from 'antd';
import { Link, useLocation, useSearchParams } from 'react-router';
import { applyServerFieldErrors, describeFormError, zodRule } from '@/components/forms/formErrors';
import { authApi } from '@/services/auth/authApi';
import { emailRule, loginPasswordRule } from '@/services/auth/validation';
import { useAuthStore } from '@/stores/authStore';
import { FormAlert } from '../components/FormAlert';

interface LoginValues {
  email: string;
  password: string;
}

const FIELDS = ['email', 'password'] as const;

function noticeFrom(state: unknown): string | null {
  if (typeof state === 'object' && state !== null && 'notice' in state) {
    const notice: unknown = state.notice;
    return typeof notice === 'string' ? notice : null;
  }
  return null;
}

export function LoginPage() {
  const [form] = Form.useForm<LoginValues>();
  const [searchParams] = useSearchParams();
  const location = useLocation();
  const setSession = useAuthStore((state) => state.setSession);
  const notice = noticeFrom(location.state);

  const login = useMutation({
    mutationFn: (values: LoginValues) => authApi.login(values.email.trim(), values.password),
    // AuthLayout redirects to `next` or home once the session is set.
    onSuccess: setSession,
    onError: (error) => applyServerFieldErrors(form, error, FIELDS),
  });

  const next = searchParams.get('next');
  const registerLink = next === null ? '/register' : `/register?next=${encodeURIComponent(next)}`;

  return (
    <>
      <Typography.Title level={3}>Sign in</Typography.Title>
      <Typography.Paragraph type="secondary">Welcome back to NexusOS.</Typography.Paragraph>
      <FormAlert type="success" message={login.isIdle ? notice : null} />
      <Form<LoginValues>
        form={form}
        layout="vertical"
        requiredMark={false}
        disabled={login.isPending}
        onFinish={(values) => {
          login.mutate(values);
        }}
      >
        <Form.Item label="Email" name="email" rules={[zodRule(emailRule)]}>
          <Input type="email" autoComplete="username" autoFocus inputMode="email" />
        </Form.Item>
        <Form.Item label="Password" name="password" rules={[zodRule(loginPasswordRule)]}>
          <Input.Password autoComplete="current-password" />
        </Form.Item>
        <FormAlert message={login.isError ? describeFormError(login.error) : null} />
        <Button type="primary" htmlType="submit" block loading={login.isPending}>
          Sign in
        </Button>
      </Form>
      <Flex justify="space-between" wrap gap={8} style={{ marginTop: 16 }}>
        <Link to="/forgot-password">Forgot password?</Link>
        <Link to={registerLink}>Create an account</Link>
      </Flex>
    </>
  );
}
