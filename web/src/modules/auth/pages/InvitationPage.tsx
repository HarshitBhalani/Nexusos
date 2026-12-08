import { MailOutlined } from '@ant-design/icons';
import { useMutation, useQuery } from '@tanstack/react-query';
import { Button, Card, Flex, Form, Input, Result, Skeleton, Tag, Typography } from 'antd';
import { useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { z } from 'zod';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { applyServerFieldErrors, describeFormError, zodRule } from '@/components/forms/formErrors';
import { ThemeSwitcher } from '@/components/navigation/ThemeSwitcher';
import { toApiError } from '@/services/api';
import { invitationApi } from '@/services/auth/authApi';
import type { AuthSession, InvitationPreview } from '@/services/auth/schemas';
import { homePathFor, signOut } from '@/services/auth/session';
import { newPasswordRule } from '@/services/auth/validation';
import { useAuthStore } from '@/stores/authStore';
import { FormAlert } from '../components/FormAlert';
import styles from '../layouts/AuthLayout.module.css';

const nameRule = z
  .string({ error: 'Enter your name.' })
  .trim()
  .min(1, 'Enter your name.')
  .max(120, 'Use at most 120 characters.');

interface AcceptValues {
  name: string;
  password: string;
}

/** Where to go once the invitee is signed in to the business. */
function useEnter() {
  const navigate = useNavigate();
  const setSession = useAuthStore((state) => state.setSession);
  return (session: AuthSession) => {
    setSession(session);
    void navigate(homePathFor(session), { replace: true });
  };
}

function Summary({ preview }: { preview: InvitationPreview }) {
  return (
    <>
      <Typography.Title level={3} style={{ marginTop: 0 }}>
        Join {preview.business}
      </Typography.Title>
      <Typography.Paragraph>
        <strong>{preview.invited_by}</strong> invited <strong>{preview.email_hint}</strong> to join{' '}
        <strong>{preview.business}</strong> on NexusOS.
      </Typography.Paragraph>
      {preview.roles.length > 0 && (
        <Typography.Paragraph>
          Your role{preview.roles.length > 1 ? 's' : ''}:{' '}
          {preview.roles.map((role) => (
            <Tag key={role}>{role}</Tag>
          ))}
        </Typography.Paragraph>
      )}
    </>
  );
}

/** No NexusOS account yet: create one from the invitation and go straight in. */
function CreateAccount({ token, preview }: { token: string; preview: InvitationPreview }) {
  const [form] = Form.useForm<AcceptValues>();
  const enter = useEnter();
  const [accountExists, setAccountExists] = useState(false);
  const accept = useMutation({
    mutationFn: (values: AcceptValues) =>
      invitationApi.accept(token, values.name.trim(), values.password),
    onSuccess: enter,
    onError: (error) => {
      if (toApiError(error).code === 'ACCOUNT_EXISTS') {
        setAccountExists(true);
        return;
      }
      applyServerFieldErrors(form, error, ['name', 'password']);
    },
  });

  if (accountExists) {
    return <SignInToJoin token={token} preview={preview} />;
  }
  const failure =
    accept.isError && toApiError(accept.error).code !== 'VALIDATION_FAILED'
      ? describeFormError(accept.error)
      : null;

  return (
    <>
      <Summary preview={preview} />
      <Typography.Paragraph type="secondary">
        Create your account to accept. You&apos;ll sign in with the invited email address.
      </Typography.Paragraph>
      <Form<AcceptValues>
        form={form}
        layout="vertical"
        requiredMark={false}
        disabled={accept.isPending}
        onFinish={(values) => {
          accept.mutate(values);
        }}
      >
        <Form.Item label="Your name" name="name" rules={[zodRule(nameRule)]}>
          <Input autoComplete="name" autoFocus />
        </Form.Item>
        <Form.Item
          label="Password"
          name="password"
          extra="At least 10 characters. Avoid your name or email."
          rules={[zodRule(newPasswordRule)]}
        >
          <Input.Password autoComplete="new-password" />
        </Form.Item>
        <FormAlert message={failure} />
        <Button type="primary" htmlType="submit" block loading={accept.isPending}>
          Accept and create account
        </Button>
      </Form>
      <Typography.Paragraph type="secondary" style={{ marginTop: 16, marginBottom: 0 }}>
        Already use NexusOS with this email?{' '}
        <Link to={`/login?next=${encodeURIComponent(`/invite/${token}`)}`}>Sign in to accept</Link>
      </Typography.Paragraph>
    </>
  );
}

function SignInToJoin({ token, preview }: { token: string; preview: InvitationPreview }) {
  const navigate = useNavigate();
  return (
    <>
      <Summary preview={preview} />
      <Typography.Paragraph type="secondary">
        This email already has a NexusOS account. Sign in with it to accept.
      </Typography.Paragraph>
      <Button
        type="primary"
        block
        onClick={() => {
          void navigate(`/login?next=${encodeURIComponent(`/invite/${token}`)}`);
        }}
      >
        Sign in to accept
      </Button>
    </>
  );
}

/** Signed in already: join with this account (the invitation must be for its email). */
function JoinAsCurrentUser({ token, preview }: { token: string; preview: InvitationPreview }) {
  const email = useAuthStore((state) => state.user?.email);
  const enter = useEnter();
  const join = useMutation({ mutationFn: () => invitationApi.join(token), onSuccess: enter });
  const mismatch = join.isError && toApiError(join.error).code === 'INVITATION_EMAIL_MISMATCH';

  return (
    <>
      <Summary preview={preview} />
      {mismatch ? (
        <>
          <FormAlert
            message={`You're signed in as ${email ?? 'another account'}, but this invitation is for ${preview.email_hint}. Sign out, then open the invitation link again and sign in with that email.`}
          />
          <Button
            block
            onClick={() => {
              signOut().catch(() => undefined);
            }}
          >
            Sign out
          </Button>
        </>
      ) : (
        <>
          <Typography.Paragraph type="secondary">
            You&apos;re signed in as <strong>{email}</strong>.
          </Typography.Paragraph>
          <FormAlert message={join.isError ? describeFormError(join.error) : null} />
          <Button
            type="primary"
            block
            loading={join.isPending}
            onClick={() => {
              join.mutate();
            }}
          >
            Join {preview.business}
          </Button>
        </>
      )}
    </>
  );
}

/**
 * /invite/:token, from the invitation email. Works signed in or out (so it is outside the
 * auth-page layout, which would redirect a signed-in user away).
 */
export function InvitationPage() {
  const { token = '' } = useParams();
  const signedIn = useAuthStore((state) => state.status === 'authenticated');
  const preview = useQuery({
    queryKey: ['invitation', token],
    queryFn: () => invitationApi.preview(token),
    retry: false,
    staleTime: Infinity,
  });

  let body;
  if (preview.isPending) {
    body = <Skeleton active />;
  } else if (preview.isError) {
    body =
      toApiError(preview.error).code === 'INVITATION_INVALID' ? (
        <Result
          icon={<MailOutlined />}
          title="This invitation can't be used"
          subTitle="It may have expired, been cancelled, or already been accepted. Ask the person who invited you to send a new one."
          extra={<Link to="/login">Go to sign in</Link>}
        />
      ) : (
        <ApiErrorState
          error={preview.error}
          compact
          showNavigation={false}
          onRetry={() => {
            void preview.refetch();
          }}
        />
      );
  } else if (signedIn) {
    body = <JoinAsCurrentUser token={token} preview={preview.data} />;
  } else if (preview.data.account_exists) {
    body = <SignInToJoin token={token} preview={preview.data} />;
  } else {
    body = <CreateAccount token={token} preview={preview.data} />;
  }

  return (
    <main className={styles.page}>
      <Flex justify="flex-end" className={styles.toolbar}>
        <ThemeSwitcher />
      </Flex>
      <div className={styles.column}>
        <Flex align="center" gap={10} className={styles.brand}>
          <img src="/favicon.svg" alt="" width={32} height={32} />
          <Typography.Text strong className={styles.brandName}>
            NexusOS
          </Typography.Text>
        </Flex>
        <Card className={styles.card}>{body}</Card>
      </div>
    </main>
  );
}
