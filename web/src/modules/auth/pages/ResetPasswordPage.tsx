import { useMutation } from '@tanstack/react-query';
import { Button, Form, Input, Typography } from 'antd';
import { Link, useNavigate, useSearchParams } from 'react-router';
import { applyServerFieldErrors, matchesFieldRule, zodRule } from '@/components/forms/formErrors';
import { authApi } from '@/services/auth/authApi';
import { emailRule, newPasswordRule, otpRule } from '@/services/auth/validation';
import { FormAlert } from '../components/FormAlert';
import { describeOtpError } from '../otpErrors';

interface ResetValues {
  email: string;
  code: string;
  new_password: string;
  confirm_password: string;
}

const FIELDS = ['email', 'code', 'new_password'] as const;

export function ResetPasswordPage() {
  const [form] = Form.useForm<ResetValues>();
  const [searchParams] = useSearchParams();
  const navigate = useNavigate();

  const reset = useMutation({
    mutationFn: (values: ResetValues) =>
      authApi.resetPassword(values.email.trim(), values.code, values.new_password),
    onSuccess: () => {
      void navigate('/login', {
        replace: true,
        state: { notice: 'Password changed. Sign in with your new password.' },
      });
    },
    onError: (error) => applyServerFieldErrors(form, error, FIELDS),
  });

  return (
    <>
      <Typography.Title level={3}>Choose a new password</Typography.Title>
      <Typography.Paragraph type="secondary">
        Enter the code from the email and your new password. This signs you out on every device.
      </Typography.Paragraph>
      <Form<ResetValues>
        form={form}
        layout="vertical"
        requiredMark={false}
        disabled={reset.isPending}
        initialValues={{ email: searchParams.get('email') ?? '' }}
        onFinish={(values) => {
          reset.mutate(values);
        }}
      >
        <Form.Item label="Email" name="email" rules={[zodRule(emailRule)]}>
          <Input type="email" autoComplete="email" inputMode="email" />
        </Form.Item>
        <Form.Item
          label="Code"
          name="code"
          rules={[zodRule(otpRule)]}
          normalize={(value: string) => value.replace(/\D/g, '').slice(0, 6)}
        >
          <Input autoComplete="one-time-code" inputMode="numeric" maxLength={6} />
        </Form.Item>
        <Form.Item
          label="New password"
          name="new_password"
          extra="At least 10 characters."
          rules={[zodRule(newPasswordRule)]}
        >
          <Input.Password autoComplete="new-password" />
        </Form.Item>
        <Form.Item
          label="Confirm new password"
          name="confirm_password"
          dependencies={['new_password']}
          rules={[matchesFieldRule('new_password', 'Passwords do not match.')]}
        >
          <Input.Password autoComplete="new-password" />
        </Form.Item>
        <FormAlert message={reset.isError ? describeOtpError(reset.error) : null} />
        <Button type="primary" htmlType="submit" block loading={reset.isPending}>
          Change password
        </Button>
      </Form>
      <Typography.Paragraph style={{ marginTop: 16, marginBottom: 0 }}>
        <Link to="/forgot-password">Send a new code</Link> ·{' '}
        <Link to="/login">Back to sign in</Link>
      </Typography.Paragraph>
    </>
  );
}
