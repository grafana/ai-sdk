import React, { useEffect, useState } from 'react';
import { config, isFetchError } from '@grafana/runtime';
import { Alert, Box, Button, Combobox, LinkButton, LoadingPlaceholder, Stack, Text } from '@grafana/ui';
import { listModelCatalogs } from '../../api/modelCatalogs';
import { prefixRoute, ROUTES } from '../../constants';
import { Spec } from '../../generated/modelcatalog/v1alpha1/types.spec.gen';
import { NoCatalogAccess } from '../NoCatalogAccess/NoCatalogAccess';

export interface CatalogSelection {
  name: string;
  models: Array<{ id: string; name: string }>;
  allowsClientObservabilityOptOut: boolean;
}

function allowsClientObservabilityOptOut(spec: Spec) {
  return (spec as Spec & { allowClientObservabilityOptOut?: boolean }).allowClientObservabilityOptOut ?? true;
}

type CatalogState = { kind: 'loading' | 'denied' | 'error' } | { kind: 'ready'; catalogs: CatalogSelection[] };

interface Props {
  canRead: boolean;
  canCreate: boolean;
  selected?: string;
  onChange: (catalog: CatalogSelection) => void;
}

export function CatalogPicker({ canRead, canCreate, selected, onChange }: Props) {
  const [state, setState] = useState<CatalogState>({ kind: 'loading' });
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    if (!canRead) {
      return;
    }
    let current = true;
    listModelCatalogs().then(
      (catalogs) => {
        if (current) {
          setState({
            kind: 'ready',
            catalogs: catalogs.map(({ metadata, spec }) => ({
              name: metadata.name,
              allowsClientObservabilityOptOut: allowsClientObservabilityOptOut(spec),
              models: Object.entries(spec.models).map(([id, model]) => ({ id, name: model.name })),
            })),
          });
        }
      },
      (error) => {
        if (current) {
          setState({ kind: isFetchError(error) && error.status === 403 ? 'denied' : 'error' });
        }
      }
    );
    return () => {
      current = false;
    };
  }, [canRead, attempt]);

  if (!canRead || state.kind === 'denied') {
    return <NoCatalogAccess />;
  }
  if (state.kind === 'loading') {
    return <LoadingPlaceholder text="Loading catalogs..." />;
  }
  if (state.kind !== 'ready') {
    return (
      <Alert severity="error" title="Could not load model catalogs" topSpacing={0} bottomSpacing={0}>
        <Button
          variant="secondary"
          size="sm"
          onClick={() => {
            setState({ kind: 'loading' });
            setAttempt((value) => value + 1);
          }}
        >
          Try again
        </Button>
      </Alert>
    );
  }
  if (state.catalogs.length === 0) {
    return (
      <Stack direction="column" gap={1} alignItems="flex-start">
        <Text element="p" color="secondary">
          {canCreate ? 'Create a catalog to continue.' : 'Ask a Grafana administrator to create a model catalog.'}
        </Text>
        {canCreate && (
          <LinkButton variant="secondary" icon="plus" href={`${config.appSubUrl}${prefixRoute(ROUTES.NewCatalog)}`}>
            New catalog
          </LinkButton>
        )}
      </Stack>
    );
  }
  return (
    <Box maxWidth={40}>
      <Combobox
        aria-label="Catalog"
        options={state.catalogs.map(({ name }) => ({ value: name }))}
        value={selected ?? null}
        placeholder="Choose a catalog"
        onChange={({ value }) => {
          const catalog = state.catalogs.find(({ name }) => name === value);
          if (catalog) {
            onChange(catalog);
          }
        }}
      />
    </Box>
  );
}
