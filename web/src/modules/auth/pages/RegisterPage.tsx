import { useMutation } from '@tanstack/react-query';
import { Button, Checkbox, Col, Form, Input, Row, Typography } from 'antd';
import { useRef } from 'react';
import { Link, useNavigate } from 'react-router';
import { applyServerFieldErrors, describeFormError, zodRule } from '@/components/forms/formErrors';
import { authApi, type RegisterInput } from '@/services/auth/authApi';
import { registerSchema } from '@/services/auth/validation';
import { FormAlert } from '../components/FormAlert';
import { saveRegistration } from '../registrationStorage';

interface RegisterValues {
  owner_name: string;
  email: string;
  phone?: string;
  password: string;
  business_name: string;
  country?: string;
  state?: string;
  city?: string;
  accept_terms?: boolean;
}

const FIELDS = [
  'owner_name',
  'email',
  'phone',
  'password',
  'business_name',
  'country',
  'state',
  'city',
  'accept_terms',
] as const;

const shape = registerSchema.shape;

function emptyToUndefined(value: string | undefined): string | undefined {
  const trimmed = value?.trim();
  return trimmed === undefined || trimmed === '' ? undefined : trimmed;
}

function toInput(values: RegisterValues): RegisterInput {
  return {
    owner_name: values.owner_name.trim(),
    email: values.email.trim(),
    phone: emptyToUndefined(values.phone),
    password: values.password,
    business_name: values.business_name.trim(),
    country: emptyToUndefined(values.country)?.toUpperCase(),
    state: emptyToUndefined(values.state),
    city: emptyToUndefined(values.city),
    accept_terms: true,
  };
}

export function RegisterPage() {
  const [form] = Form.useForm<RegisterValues>();
  const navigate = useNavigate();
  // One Idempotency-Key per submission: re-submitting the same body (e.g. after a network
  // failure) reuses it so the server replays the first result; a changed body gets a new key.
  const attempt = useRef<{ key: string; body: string } | null>(null);

  const register = useMutation({
    mutationFn: (input: RegisterInput) => {
      const body = JSON.stringify(input);
      if (attempt.current?.body !== body) {
        attempt.current = { key: crypto.randomUUID(), body };
      }
      return authApi.register(input, attempt.current.key);
    },
    onSuccess: (registration) => {
      saveRegistration(registration);
      void navigate('/register/verify', { state: { registration } });
    },
    onError: (error) => applyServerFieldErrors(form, error, FIELDS),
  });

  return (
    <>
      <Typography.Title level={3}>Create your account</Typography.Title>
      <Typography.Paragraph type="secondary">
        We&apos;ll email you a code to confirm your address.
      </Typography.Paragraph>
      <Form<RegisterValues>
        form={form}
        layout="vertical"
        requiredMark="optional"
        disabled={register.isPending}
        initialValues={{ country: 'IN' }}
        onFinish={(values) => {
          register.mutate(toInput(values));
        }}
      >
        <Form.Item label="Your name" name="owner_name" required rules={[zodRule(shape.owner_name)]}>
          <Input autoComplete="name" autoFocus />
        </Form.Item>
        <Form.Item label="Email" name="email" required rules={[zodRule(shape.email)]}>
          <Input type="email" autoComplete="email" inputMode="email" />
        </Form.Item>
        <Form.Item label="Phone" name="phone" rules={[zodRule(shape.phone)]}>
          <Input type="tel" autoComplete="tel" inputMode="tel" />
        </Form.Item>
        <Form.Item
          label="Password"
          name="password"
          required
          extra="At least 10 characters. Avoid your name, email or business name."
          rules={[zodRule(shape.password)]}
        >
          <Input.Password autoComplete="new-password" />
        </Form.Item>
        <Form.Item
          label="Business name"
          name="business_name"
          required
          rules={[zodRule(shape.business_name)]}
        >
          <Input autoComplete="organization" />
        </Form.Item>
        <Row gutter={12}>
          <Col xs={24} sm={6}>
            <Form.Item
              label="Country"
              name="country"
              rules={[zodRule(shape.country)]}
              normalize={(value: string) => value.toUpperCase()}
            >
              <Input maxLength={2} autoComplete="country" />
            </Form.Item>
          </Col>
          <Col xs={24} sm={9}>
            <Form.Item label="State" name="state" rules={[zodRule(shape.state)]}>
              <Input autoComplete="address-level1" />
            </Form.Item>
          </Col>
          <Col xs={24} sm={9}>
            <Form.Item label="City" name="city" rules={[zodRule(shape.city)]}>
              <Input autoComplete="address-level2" />
            </Form.Item>
          </Col>
        </Row>
        <Form.Item
          name="accept_terms"
          valuePropName="checked"
          rules={[zodRule(shape.accept_terms)]}
        >
          <Checkbox>I accept the terms of service and privacy policy.</Checkbox>
        </Form.Item>
        <FormAlert message={register.isError ? describeFormError(register.error) : null} />
        <Button type="primary" htmlType="submit" block loading={register.isPending}>
          Create account
        </Button>
      </Form>
      <Typography.Paragraph style={{ marginTop: 16, marginBottom: 0 }}>
        Already have an account? <Link to="/login">Sign in</Link>
      </Typography.Paragraph>
    </>
  );
}
