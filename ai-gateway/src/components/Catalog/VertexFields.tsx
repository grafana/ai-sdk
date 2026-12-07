import React from 'react';
import { Field, Input, TextArea } from '@grafana/ui';
import { FieldErrors } from './catalogSpec';

export interface VertexDestination {
  project: string;
  location: string;
}

export interface VertexCredential {
  clientEmail: string;
  privateKey: string;
}

export function vertexDestinationErrors({ project, location }: VertexDestination) {
  return {
    project:
      project.trim() === ''
        ? 'Enter the Google Cloud project.'
        : /^[A-Za-z0-9][A-Za-z0-9._-]{0,255}$/.test(project.trim())
          ? undefined
          : 'Enter a valid Google Cloud project ID or number.',
    location:
      location.trim() === ''
        ? 'Enter the Vertex location.'
        : /^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$/.test(location.trim())
          ? undefined
          : 'Enter a valid location such as global or us-east5.',
  };
}

export function vertexCredentialErrors({ clientEmail, privateKey }: VertexCredential) {
  return {
    clientEmail: clientEmail.trim() === '' ? 'Enter the service-account email.' : undefined,
    privateKey: privateKey.trim() === '' ? 'Enter the service-account private key.' : undefined,
  };
}

export function vertexCredentialKey({ clientEmail, privateKey }: VertexCredential): string {
  return JSON.stringify({ clientEmail: clientEmail.trim(), privateKey });
}

interface Props<T> {
  value: T;
  errors: FieldErrors;
  onChange: (value: T) => void;
  onLeave: (field: keyof T) => void;
}

export function VertexDestinationFields({ value, errors, onChange, onLeave }: Props<VertexDestination>) {
  return (
    <>
      <Field label="Google Cloud project" invalid={!!errors.project} error={errors.project}>
        <Input
          value={value.project}
          onChange={(event) => onChange({ ...value, project: event.currentTarget.value })}
          onBlur={() => onLeave('project')}
        />
      </Field>
      <Field
        label="Vertex location"
        description="Use a location that supports your Claude model, such as global or us-east5."
        invalid={!!errors.location}
        error={errors.location}
      >
        <Input
          aria-label="Vertex location"
          value={value.location}
          onChange={(event) => onChange({ ...value, location: event.currentTarget.value })}
          onBlur={() => onLeave('location')}
        />
      </Field>
    </>
  );
}

export function VertexCredentialFields({ value, errors, onChange, onLeave }: Props<VertexCredential>) {
  return (
    <>
      <Field label="Service-account email" invalid={!!errors.clientEmail} error={errors.clientEmail}>
        <Input
          autoComplete="off"
          value={value.clientEmail}
          onChange={(event) => onChange({ ...value, clientEmail: event.currentTarget.value })}
          onBlur={() => onLeave('clientEmail')}
        />
      </Field>
      <Field
        label="Service-account private key"
        description="Paste the PEM key, including its line breaks. Grafana stores it as a secret and doesn't show it after saving."
        invalid={!!errors.privateKey}
        error={errors.privateKey}
      >
        <TextArea
          rows={3}
          aria-label="Service-account private key"
          autoComplete="new-password"
          spellCheck={false}
          value={value.privateKey}
          onChange={(event) => onChange({ ...value, privateKey: event.currentTarget.value })}
          onBlur={() => onLeave('privateKey')}
        />
      </Field>
    </>
  );
}
