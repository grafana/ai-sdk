import React, { useState } from 'react';
import { dateTimeFormat } from '@grafana/data';
import { Alert, Button, ConfirmModal, LoadingPlaceholder, Stack, Text } from '@grafana/ui';
import { KeyState } from './useCodingAgentKey';

interface Props {
  state: KeyState;
  disabled: boolean;
  revokeFailed: boolean;
  onRevoke: () => void;
  onRetry: () => void;
}

export function YourKey({ state, disabled, revokeFailed, onRevoke, onRetry }: Props) {
  const [confirmOpen, setConfirmOpen] = useState(false);

  return (
    <section aria-labelledby="your-coding-agent-key">
      <Stack direction="column" gap={1} alignItems="flex-start">
        <Text element="h2" variant="h4" id="your-coding-agent-key">
          Your key
        </Text>
        {revokeFailed && (
          <Alert title="Could not revoke your key. Try again." severity="error" topSpacing={0} bottomSpacing={0} />
        )}
        {state.kind === 'ready' ? (
          state.key ? (
            <>
              <Text element="p">
                Created: <KeyTime timestamp={state.key.createdAt} />
              </Text>
              <Text element="p">
                Last used: {state.key.lastUsedAt ? <KeyTime timestamp={state.key.lastUsedAt} /> : 'Never'}
              </Text>
              <Button
                variant="destructive"
                fill="outline"
                size="sm"
                disabled={disabled}
                onClick={() => setConfirmOpen(true)}
              >
                Revoke
              </Button>
              <ConfirmModal
                isOpen={confirmOpen}
                title="Revoke your key?"
                body="Agents using this key will stop working with the Gateway."
                confirmText="Revoke key"
                onDismiss={() => setConfirmOpen(false)}
                onConfirm={() => {
                  setConfirmOpen(false);
                  onRevoke();
                }}
              />
            </>
          ) : (
            <Text element="p" color="secondary">
              You have no key.
            </Text>
          )
        ) : (
          <KeyStatus kind={state.kind} onRetry={onRetry} />
        )}
      </Stack>
    </section>
  );
}

function KeyTime({ timestamp }: { timestamp: string }) {
  return <time dateTime={timestamp}>{dateTimeFormat(timestamp, { format: 'MMM D, YYYY HH:mm' })}</time>;
}

function KeyStatus({ kind, onRetry }: { kind: Exclude<KeyState['kind'], 'ready'>; onRetry: () => void }) {
  switch (kind) {
    case 'loading':
      return <LoadingPlaceholder text="Loading key status..." />;
    case 'unsupported':
      return (
        <Text element="p" color="secondary">
          Key management isn&apos;t available here.
        </Text>
      );
    case 'account_unusable':
      return (
        <Alert
          title="Ask a Grafana administrator to fix the unexpected roles on the coding-agent-<uid> service account."
          severity="error"
          topSpacing={0}
          bottomSpacing={0}
        />
      );
    case 'unavailable':
      return (
        <Alert title="Could not load key status" severity="error" topSpacing={0} bottomSpacing={0}>
          <Button variant="secondary" size="sm" onClick={onRetry}>
            Try again
          </Button>
        </Alert>
      );
    case 'denied':
      return null;
  }
}
