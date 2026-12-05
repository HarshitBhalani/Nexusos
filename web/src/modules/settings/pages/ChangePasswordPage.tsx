import { useMutation } from '@tanstack/react-query';
import { Button, Card, Form, Input } from 'antd';
import { z } from 'zod';
import {
  applyServerFieldErrors,
  describeFormError,
  matchesFieldRule,
  zodRule,
} from '@/components/forms/formErrors';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { toApiError } from '@/services/api';
import { meApi } from '@/services/auth/authApi';
import { newPasswordRule } from '@/services/auth/validation';
import { SettingsPageHeader } from '../components/SettingsPageHeader';

interface PasswordValues {
  current_password: string;
  new_password: string;
  confirm_password: string;
}

const FIELDS = ['current_password', 'new_password'] as const;

const currentPasswordRule = z
  .string({ error: 'Enter your current password.' })
  .min(1, 'Enter your current password.')
  .max(128, 'Password is too long.');

export function ChangePasswordPage() {
  const [form] = Form.useForm<PasswordValues>();

  const change = useMutation({
    mutationFn: (values: PasswordValues) =>
      meApi.changePassword(values.current_password, values.new_password),
    onSuccess: () => {
      form.resetFields();
    },
    onError: (error) => {
      // The contract doesn't name the wrong-current-password code; INVALID_CREDENTIALS is assumed.
      if (toApiError(error).code === 'INVALID_CREDENTIALS') {
        form.setFields([
          { name: 'current_password', errors: ['Your current password is not correct.'] },
        ]);
        return;
      }
      applyServerFieldErrors(form, error, FIELDS);
    },
  });

  return (
    <>
      <SettingsPageHeader
        title="Change password"
        description="Changing your password signs out all your other sessions."
      />
      <Card style={{ maxWidth: 520 }}>
        <FormAlert
          type="success"
          message={
            change.isSuccess ? 'Password changed. Your other sessions were signed out.' : null
          }
        />
        <Form<PasswordValues>
          form={form}
          layout="vertical"
          requiredMark={false}
          disabled={change.isPending}
          onFinish={(values) => {
            change.mutate(values);
          }}
        >
          <Form.Item
            label="Current password"
            name="current_password"
            rules={[zodRule(currentPasswordRule)]}
          >
            <Input.Password autoComplete="current-password" />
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
          <FormAlert
            message={
              change.isError && toApiError(change.error).code !== 'INVALID_CREDENTIALS'
                ? describeFormError(change.error)
                : null
            }
          />
          <Button type="primary" htmlType="submit" loading={change.isPending}>
            Change password
          </Button>
        </Form>
      </Card>
    </>
  );
}
