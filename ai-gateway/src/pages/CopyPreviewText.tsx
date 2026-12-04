import React, { useState } from 'react';
import { Button, Stack } from '@grafana/ui';

export function CopyPreviewText({ label, text }: { label: string; text: string }) {
  const [status, setStatus] = useState<'copying' | 'copied' | 'failed'>();

  async function copy() {
    setStatus('copying');
    try {
      if (!window.isSecureContext || !navigator.clipboard?.writeText) {
        setStatus('failed');
        return;
      }
      await navigator.clipboard.writeText(text);
      setStatus('copied');
    } catch {
      setStatus('failed');
    }
  }

  return (
    <Stack alignItems="center" gap={1} wrap="wrap">
      <Button icon="copy" variant="secondary" size="sm" onClick={copy} disabled={status === 'copying'}>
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
