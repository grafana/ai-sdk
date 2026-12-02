import React, { useState } from 'react';
import { Text } from '@grafana/ui';
import { Spec } from '../../generated/modelcatalog/v1alpha1/types.spec.gen';
import { FormModal } from './FormModal';
import { CatalogChange, fieldErrors, keyChange, withProvider } from './catalogSpec';
import { useFieldErrors } from './useFieldErrors';
import {
  VertexCredentialFields,
  VertexDestinationFields,
  vertexCredentialErrors,
  vertexCredentialKey,
  vertexDestinationErrors,
} from './VertexFields';

interface Props {
  spec: Spec;
  provider: string;
  onSave: (change: CatalogChange) => Promise<void>;
  onDismiss: () => void;
}

export function EditVertexModal({ spec, provider, onSave, onDismiss }: Props) {
  const stored = spec.providers[provider];
  const [value, setValue] = useState({ project: stored.project ?? '', location: stored.location ?? '' });
  const checks = useFieldErrors(fieldErrors(vertexDestinationErrors(value)), value);
  const submit = async () => {
    if (checks.submit()) {
      await onSave({
        spec: withProvider(spec, provider, {
          ...stored,
          project: value.project.trim(),
          location: value.location.trim(),
        }),
        secure: {},
      });
    }
  };
  return (
    <FormModal
      title={`Edit ${provider} connection`}
      submitLabel="Save connection"
      onSubmit={submit}
      onDismiss={onDismiss}
    >
      <Text color="secondary">The saved service-account credential will still be used for the new destination.</Text>
      <VertexDestinationFields value={value} errors={checks.errors} onChange={setValue} onLeave={checks.leave} />
    </FormModal>
  );
}

export function ReplaceVertexCredentialModal({ spec, provider, onSave, onDismiss }: Props) {
  const { project, location } = spec.providers[provider];
  const [value, setValue] = useState({ clientEmail: '', privateKey: '' });
  const checks = useFieldErrors(fieldErrors(vertexCredentialErrors(value)), value);
  const submit = async () => {
    if (checks.submit()) {
      await onSave({ spec, secure: keyChange(provider, vertexCredentialKey(value)) });
    }
  };
  return (
    <FormModal
      title={`Replace the ${provider} credential`}
      submitLabel="Save credential"
      onSubmit={submit}
      onDismiss={onDismiss}
    >
      <Text color="secondary">
        Use a service account for Vertex project {project}, location {location}. It replaces the saved credential.
      </Text>
      <VertexCredentialFields value={value} errors={checks.errors} onChange={setValue} onLeave={checks.leave} />
    </FormModal>
  );
}
