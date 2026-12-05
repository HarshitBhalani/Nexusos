import { useMutation } from '@tanstack/react-query';
import { Button, Form, Input, Typography } from 'antd';
import { Link, useNavigate } from 'react-router';
import { applyServerFieldErrors, describeFormError, zodRule } from '@/components/forms/formErrors';
import { authApi } from '@/services/auth/authApi';
import { emailRule } from '@/services/auth/validation';
import { FormAlert } from '../components/FormAlert';

interface ForgotValues {
  email: string;
}

export function ForgotPasswordPage() {
  const [form] = Form.useForm<ForgotValues>();
  const navigate = useNavigate();

  const forgot = useMutation({
    mutationFn: (email: string) => authApi.forgotPassword(email),
    // Always 202, whether or not the account exists, so the next step never reveals it.
    onSuccess: (_data, email) => {
      void navigate(`/reset-password?email=${encodeURIComponent(email)}`);
    },
    onError: (error) => applyServerFieldErrors(form, error, ['email']),
  });

  return (
    <>
      <Typography.Title level={3}>Reset your password</Typography.Title>
      <Typography.Paragraph type="secondary">
        Enter your account email. If it exists, we&apos;ll send a code to reset your password.
      </Typography.Paragraph>
      <Form<ForgotValues>
        form={form}
        layout="vertical"
        requiredMark={false}
        disabled={forgot.isPending}
        onFinish={(values) => {
          forgot.mutate(values.email.trim());
        }}
      >
        <Form.Item label="Email" name="email" rules={[zodRule(emailRule)]}>
          <Input type="email" autoComplete="email" inputMode="email" autoFocus />
        </Form.Item>
        <FormAlert message={forgot.isError ? describeFormError(forgot.error) : null} />
        <Button type="primary" htmlType="submit" block loading={forgot.isPending}>
          Send code
        </Button>
      </Form>
      <Typography.Paragraph style={{ marginTop: 16, marginBottom: 0 }}>
        <Link to="/login">Back to sign in</Link>
      </Typography.Paragraph>
    </>
  );
}
