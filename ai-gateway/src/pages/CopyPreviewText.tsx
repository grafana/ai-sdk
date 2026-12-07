import React, { useState } from 'react';
import { Button, Stack } from '@grafana/ui';

export function CopyPreviewText({
  label,
  text,
  primary = false,
  onFailure,
}: {
  label: string;
  text: string;
  primary?: boolean;
  onFailure?: () => void;
}) {
  const [status, setStatus] = useState<'copying' | 'copied' | 'failed'>();

  async function copy() {
    setStatus('copying');
    try {
      await navigator.clipboard.writeText(text);
      setStatus('copied');
    } catch {
      setStatus('failed');
      onFailure?.();
    }
  }

  return (
    <Stack alignItems="center" gap={1} wrap="wrap">
      <Button
        icon="copy"
        variant={primary ? 'primary' : 'secondary'}
        size="sm"
        onClick={copy}
        disabled={status === 'copying'}
      >
        {label}
      </Button>
      <span role="status">
        {status === 'copying' && 'Copying…'}
        {status === 'copied' && 'Copied to clipboard.'}
        {status === 'failed' && 'Could not copy. Select and copy the text manually.'}
      </span>
    </Stack>
  );
}
