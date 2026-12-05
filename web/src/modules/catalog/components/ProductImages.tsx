import {
  ArrowLeftOutlined,
  ArrowRightOutlined,
  DeleteOutlined,
  UploadOutlined,
} from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Alert, App, Button, Empty, Flex, Progress, Skeleton, Tag, Typography } from 'antd';
import { useRef, useState } from 'react';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { describeFormError } from '@/components/forms/formErrors';
import { apiUrl } from '@/services/api';
import { UPLOAD_LIMITS, uploadFile, uploadProblem } from '@/services/files/filesApi';
import { catalogApi, catalogKeys, type ProductImage } from '../api/catalogApi';

const MAX_IMAGES = 10;
/** Signed image links last 5 minutes; refresh them before they expire. */
const LINK_REFRESH_MS = 4 * 60_000;

export function ProductImages({ productId, editable }: { productId: string; editable: boolean }) {
  const { message, modal } = App.useApp();
  const queryClient = useQueryClient();
  const input = useRef<HTMLInputElement>(null);
  const [progress, setProgress] = useState<number | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const key = catalogKeys.images(productId);

  const images = useQuery({
    queryKey: key,
    queryFn: () => catalogApi.images(productId),
    staleTime: LINK_REFRESH_MS,
    refetchInterval: LINK_REFRESH_MS,
  });

  const apply = async (next: ProductImage[]) => {
    queryClient.setQueryData(key, next);
    // The primary image shows in product lists.
    await queryClient.invalidateQueries({ queryKey: catalogKeys.productLists });
  };

  const upload = useMutation({
    mutationFn: async (file: File) => {
      setProgress(0);
      const stored = await uploadFile('product_image', file, setProgress);
      return catalogApi.addImage(productId, stored.id);
    },
    onSuccess: async (next) => {
      void message.success('Image added.');
      await apply(next);
    },
    onError: (error) => {
      setProblem(describeFormError(error));
    },
    onSettled: () => {
      setProgress(null);
    },
  });

  const change = useMutation({
    mutationFn: (
      action: { kind: 'remove'; imageId: string } | { kind: 'order'; imageIds: string[] },
    ) =>
      action.kind === 'remove'
        ? catalogApi.removeImage(productId, action.imageId)
        : catalogApi.reorderImages(productId, action.imageIds),
    onSuccess: apply,
    onError: async (error) => {
      void message.error(describeFormError(error));
      await queryClient.invalidateQueries({ queryKey: key });
    },
  });

  if (images.isPending) {
    return <Skeleton.Image active />;
  }
  if (images.isError) {
    return (
      <ApiErrorState
        error={images.error}
        compact
        showNavigation={false}
        onRetry={() => {
          void images.refetch();
        }}
      />
    );
  }

  const list = images.data;
  const busy = upload.isPending || change.isPending;
  const move = (index: number, delta: -1 | 1) => {
    const ids = list.map((image) => image.id);
    const [moved] = ids.splice(index, 1);
    if (moved !== undefined) {
      ids.splice(index + delta, 0, moved);
      change.mutate({ kind: 'order', imageIds: ids });
    }
  };

  return (
    <Flex vertical gap={12}>
      {editable && (
        <Flex align="center" gap={12} wrap>
          <input
            ref={input}
            type="file"
            accept={UPLOAD_LIMITS.product_image.accept}
            hidden
            aria-label="Image file"
            onChange={(event) => {
              const file = event.target.files?.[0];
              event.target.value = '';
              if (file === undefined) {
                return;
              }
              const issue = uploadProblem('product_image', file);
              setProblem(issue);
              if (issue === null) {
                upload.mutate(file);
              }
            }}
          />
          <Button
            icon={<UploadOutlined />}
            disabled={busy || list.length >= MAX_IMAGES}
            onClick={() => input.current?.click()}
          >
            Upload image
          </Button>
          <Typography.Text type="secondary">
            JPEG or PNG, up to 5 MB. {list.length}/{MAX_IMAGES} used. Location data in photos is
            removed.
          </Typography.Text>
          {progress !== null && (
            <Progress percent={Math.round(progress * 100)} size="small" style={{ width: 160 }} />
          )}
        </Flex>
      )}
      {problem !== null && (
        <Alert
          type="error"
          showIcon
          title={problem}
          closable={{
            onClose: () => {
              setProblem(null);
            },
          }}
        />
      )}
      {list.length === 0 ? (
        <Empty description="No images yet." />
      ) : (
        <Flex wrap gap={12} role="list" aria-label="Product images">
          {list.map((image, index) => (
            <Flex
              key={image.id}
              vertical
              gap={4}
              role="listitem"
              style={{ width: 148 }}
              aria-label={`Image ${String(index + 1)}`}
            >
              <div style={{ position: 'relative' }}>
                {image.url === null ? (
                  <div className="nx-thumb" style={{ width: 148, height: 148 }} />
                ) : (
                  <img
                    className="nx-thumb"
                    style={{ width: 148, height: 148 }}
                    src={apiUrl(image.url)}
                    alt={`Product image ${String(index + 1)}`}
                  />
                )}
                {index === 0 && (
                  <Tag color="blue" style={{ position: 'absolute', top: 6, left: 6 }}>
                    Primary
                  </Tag>
                )}
              </div>
              {editable && (
                <Flex justify="space-between">
                  <Button
                    size="small"
                    type="text"
                    aria-label={`Move image ${String(index + 1)} earlier`}
                    icon={<ArrowLeftOutlined />}
                    disabled={busy || index === 0}
                    onClick={() => {
                      move(index, -1);
                    }}
                  />
                  <Button
                    size="small"
                    type="text"
                    danger
                    aria-label={`Remove image ${String(index + 1)}`}
                    icon={<DeleteOutlined />}
                    disabled={busy}
                    onClick={() => {
                      modal.confirm({
                        title: 'Remove this image?',
                        okText: 'Remove',
                        okButtonProps: { danger: true },
                        onOk: () => change.mutateAsync({ kind: 'remove', imageId: image.id }),
                      });
                    }}
                  />
                  <Button
                    size="small"
                    type="text"
                    aria-label={`Move image ${String(index + 1)} later`}
                    icon={<ArrowRightOutlined />}
                    disabled={busy || index === list.length - 1}
                    onClick={() => {
                      move(index, 1);
                    }}
                  />
                </Flex>
              )}
            </Flex>
          ))}
        </Flex>
      )}
    </Flex>
  );
}
