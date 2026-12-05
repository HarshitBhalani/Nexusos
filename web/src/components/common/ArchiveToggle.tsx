import { useMutation, useQueryClient, type QueryKey } from '@tanstack/react-query';
import { App, Button } from 'antd';
import { describeFormError } from '@/components/forms/formErrors';

/** Archive / restore button for a master record; refreshes the given queries afterwards. */
export function ArchiveToggle({
  name,
  archived,
  archive,
  restore,
  invalidate,
  confirmText,
}: {
  name: string;
  archived: boolean;
  archive: () => Promise<void>;
  restore: () => Promise<void>;
  invalidate: QueryKey;
  confirmText?: string;
}) {
  const { message, modal } = App.useApp();
  const queryClient = useQueryClient();
  const mutation = useMutation({
    mutationFn: (doRestore: boolean) => (doRestore ? restore() : archive()),
    onSuccess: async (_data, doRestore) => {
      void message.success(doRestore ? `${name} restored.` : `${name} archived.`);
      await queryClient.invalidateQueries({ queryKey: invalidate });
    },
    onError: (error) => {
      void message.error(describeFormError(error));
    },
  });
  if (archived) {
    return (
      <Button
        size="small"
        aria-label={`Restore ${name}`}
        loading={mutation.isPending}
        onClick={() => {
          mutation.mutate(true);
        }}
      >
        Restore
      </Button>
    );
  }
  return (
    <Button
      size="small"
      danger
      aria-label={`Archive ${name}`}
      loading={mutation.isPending}
      onClick={() => {
        modal.confirm({
          title: `Archive ${name}?`,
          content:
            confirmText ?? 'It is hidden from choices for new records. You can restore it later.',
          okText: 'Archive',
          okButtonProps: { danger: true },
          onOk: () => mutation.mutateAsync(false),
        });
      }}
    >
      Archive
    </Button>
  );
}
