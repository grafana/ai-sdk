import React, { useState } from 'react';
import { Field, Input, Stack, Text } from '@grafana/ui';
import { fieldErrors } from './catalogSpec';
import { useFieldErrors } from './useFieldErrors';

const MAX_SECURE_BYTES = 24 * 1024;

function credentialError(value: string, optional: boolean): string | undefined {
  if (optional && value === '') {
    return undefined;
  }
  if (value.trim() === '') {
    return 'Enter the credential value.';
  }
  if (Array.from(value).some((char) => char.charCodeAt(0) < 32 || char.charCodeAt(0) === 127)) {
    return 'Credentials cannot contain control characters.';
  }
  return undefined;
}

export function useBedrockCredentialFields() {
  const [accessKeyId, setAccessKeyId] = useState('');
  const [secretAccessKey, setSecretAccessKey] = useState('');
  const [sessionToken, setSessionToken] = useState('');
  const credential = () => JSON.stringify({ accessKeyId, secretAccessKey, ...(sessionToken ? { sessionToken } : {}) });
  const sizeError = new Blob([credential()]).size > MAX_SECURE_BYTES;
  const checks = useFieldErrors(
    fieldErrors({
      accessKeyId: credentialError(accessKeyId, false),
      secretAccessKey: credentialError(secretAccessKey, false),
      sessionToken: credentialError(sessionToken, true),
      size: sizeError ? 'The whole AWS credential must fit in 24 KiB.' : undefined,
    }),
    { accessKeyId, secretAccessKey, sessionToken }
  );
  const reset = () => {
    setAccessKeyId('');
    setSecretAccessKey('');
    setSessionToken('');
    checks.reset();
  };
  const fields = (
    <Stack direction="column" gap={0}>
      {[
        { id: 'accessKeyId', label: 'AWS access key ID', value: accessKeyId, set: setAccessKeyId },
        { id: 'secretAccessKey', label: 'AWS secret access key', value: secretAccessKey, set: setSecretAccessKey },
        { id: 'sessionToken', label: 'AWS session token (optional)', value: sessionToken, set: setSessionToken },
      ].map(({ id, label, value, set }) => (
        <Field key={id} label={label} invalid={checks.errors[id] !== undefined} error={checks.errors[id]}>
          <Input
            id={`bedrock-${id}`}
            type="password"
            autoComplete="off"
            value={value}
            onChange={(event) => set(event.currentTarget.value)}
            onBlur={() => checks.leave(id)}
          />
        </Field>
      ))}
      {checks.errors.size && <Text color="error">{checks.errors.size}</Text>}
    </Stack>
  );
  return { fields, reset, submit: () => (checks.submit() ? credential() : undefined) };
}
