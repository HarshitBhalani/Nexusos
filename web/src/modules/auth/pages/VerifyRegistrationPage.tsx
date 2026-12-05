import { useMutation } from '@tanstack/react-query';
import { Button, Flex, Form, Input, Result, Typography } from 'antd';
import { useState } from 'react';
import { Link, useLocation } from 'react-router';
import { describeFormError, formatWait, zodRule } from '@/components/forms/formErrors';
import { useCountdown } from '@/hooks/useCountdown';
import { toApiError } from '@/services/api';
import { authApi } from '@/services/auth/authApi';
import { registrationSchema, type Registration } from '@/services/auth/schemas';
import { otpRule } from '@/services/auth/validation';
import { useAuthStore } from '@/stores/authStore';
import { FormAlert } from '../components/FormAlert';
import { describeOtpError } from '../otpErrors';
import { clearRegistration, loadRegistration, saveRegistration } from '../registrationStorage';

interface VerifyValues {
  code: string;
}

function registrationFromState(state: unknown): Registration | null {
  if (typeof state !== 'object' || state === null || !('registration' in state)) {
    return null;
  }
  const parsed = registrationSchema.safeParse(state.registration);
  return parsed.success ? parsed.data : null;
}

export function VerifyRegistrationPage() {
  const location = useLocation();
  const [registration, setRegistration] = useState<Registration | null>(
    () => registrationFromState(location.state) ?? loadRegistration(),
  );
  const [form] = Form.useForm<VerifyValues>();
  const setSession = useAuthStore((state) => state.setSession);
  const resendIn = useCountdown(registration?.resend_available_at);

  const verify = useMutation({
    mutationFn: (code: string) => {
      if (registration === null) {
        throw new Error('No registration in progress');
      }
      return authApi.verifyRegistration(registration.registration_id, code);
    },
    onSuccess: (session) => {
      clearRegistration();
      // AuthLayout navigates to the new tenant's dashboard once the session is set.
      setSession(session);
    },
    onError: (error) => {
      if (toApiError(error).code === 'OTP_INVALID') {
        form.setFields([{ name: 'code', errors: [describeOtpError(error)] }]);
      }
    },
  });

  const resend = useMutation({
    mutationFn: () => {
      if (registration === null) {
        throw new Error('No registration in progress');
      }
      return authApi.resendRegistration(registration.registration_id);
    },
    onSuccess: (next) => {
      saveRegistration(next);
      setRegistration(next);
      verify.reset();
      form.resetFields();
    },
  });

  if (registration === null) {
    return (
      <Result
        status="info"
        title="No sign-up in progress"
        subTitle="Start by creating your account; we will email you a verification code."
        extra={
          <Link to="/register">
            <Button type="primary">Create an account</Button>
          </Link>
        }
      />
    );
  }

  const verifyCode = verify.isError ? toApiError(verify.error).code : null;
  const startOver = verifyCode === 'REGISTRATION_NOT_FOUND';
  const verifyMessage =
    verify.isError && verifyCode !== 'OTP_INVALID' ? describeOtpError(verify.error) : null;
  const resendMessage = resend.isError ? describeFormError(resend.error) : null;

  return (
    <>
      <Typography.Title level={3}>Check your email</Typography.Title>
      <Typography.Paragraph type="secondary">
        We sent a 6-digit code to <Typography.Text strong>{registration.email}</Typography.Text>.
      </Typography.Paragraph>
      <FormAlert type="success" message={resend.isSuccess ? 'A new code is on its way.' : null} />
      <Form<VerifyValues>
        form={form}
        layout="vertical"
        requiredMark={false}
        disabled={verify.isPending || startOver}
        onFinish={(values) => {
          verify.mutate(values.code);
        }}
      >
        <Form.Item
          label="Verification code"
          name="code"
          rules={[zodRule(otpRule)]}
          normalize={(value: string) => value.replace(/\D/g, '').slice(0, 6)}
        >
          <Input
            autoComplete="one-time-code"
            inputMode="numeric"
            maxLength={6}
            autoFocus
            className="nx-numeric"
          />
        </Form.Item>
        <FormAlert message={verifyMessage ?? resendMessage} />
        <Button type="primary" htmlType="submit" block loading={verify.isPending}>
          Verify and continue
        </Button>
      </Form>
      <Flex justify="space-between" align="center" wrap gap={8} style={{ marginTop: 16 }}>
        {startOver ? (
          <Link to="/register">Start again</Link>
        ) : (
          <Button
            type="link"
            style={{ paddingInline: 0 }}
            disabled={resendIn > 0 || resend.isPending}
            loading={resend.isPending}
            onClick={() => {
              resend.mutate();
            }}
          >
            {resendIn > 0 ? `Resend code in ${formatWait(resendIn)}` : 'Resend code'}
          </Button>
        )}
        <Link to="/login">Back to sign in</Link>
      </Flex>
    </>
  );
}
