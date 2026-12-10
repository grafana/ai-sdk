import React, { useCallback, useEffect, useId, useRef, useState } from 'react';
import { Alert, Button, ConfirmModal, Field, Stack, Switch } from '@grafana/ui';
import { CatalogHealth, errorMessage, ProviderModelListing } from '../../api/modelCatalogs';
import { ConnectProviderModal } from './ConnectProviderModal';
import { ModelDrawer } from './ModelDrawer';
import { ProviderCard } from './ProviderCard';
import { ReplaceKeyModal } from './ReplaceKeyModal';
import { EditVertexModal, ReplaceVertexCredentialModal } from './VertexProviderModals';
import {
  bedrockTargetError,
  CatalogChange,
  fallbackUsers,
  keyRemoval,
  modelsOf,
  ProviderType,
  quickAddError,
  quickModel,
  vertexModelIDError,
  withModel,
  withProvider,
  withoutModel,
  withoutProvider,
} from './catalogSpec';
import { Spec } from '../../generated/modelcatalog/v1alpha1/types.spec.gen';

type Dialog =
  | { kind: 'connect' }
  | { kind: 'replaceKey'; provider: string }
  | { kind: 'editVertex'; provider: string }
  | { kind: 'model'; id: string }
  | { kind: 'removeProvider'; provider: string }
  | { kind: 'removeModel'; id: string };

interface Props {
  spec: Spec;
  keys: string[];
  health?: CatalogHealth;
  readOnly: boolean;
  listingRevision?: string;
  listModels?: (provider: string) => Promise<ProviderModelListing>;
  onChange: (change: CatalogChange) => Promise<void>;
}

/**
 * CatalogEditor shows a catalog's providers, each with the models it serves,
 * and applies each change a writer confirms through onChange. A provider
 * can't be removed if it is the last provider or another provider's model falls back to it.
 */
export function CatalogEditor({ spec, keys, health, readOnly, listingRevision, listModels, onChange }: Props) {
  const [dialog, setDialog] = useState<Dialog>();
  const [error, setError] = useState<string>();
  const [savingOptOut, setSavingOptOut] = useState(false);
  const optOutID = useId();
  const canList = listModels !== undefined && !readOnly;
  const pendingListings = useRef(new Map<string, Promise<ProviderModelListing>>());
  useEffect(() => {
    const requests = pendingListings.current;
    return () => requests.clear();
  }, [listingRevision, canList]);
  const listSavedModels = useCallback(
    (provider: string, load: NonNullable<Props['listModels']>) => {
      const requests = pendingListings.current;
      const key = JSON.stringify([listingRevision, provider]);
      const pending = requests.get(key);
      if (pending) {
        return pending;
      }
      const request = load(provider).finally(() => {
        if (requests.get(key) === request) {
          requests.delete(key);
        }
      });
      requests.set(key, request);
      return request;
    },
    [listingRevision]
  );
  const providers = Object.entries(spec.providers);
  const close = () => setDialog(undefined);

  const applyChange = async (change: CatalogChange) => {
    await onChange(change);
    pendingListings.current.clear();
  };

  const save = async (change: CatalogChange) => {
    await applyChange(change);
    setError(undefined);
    close();
  };

  const confirm = async (change?: CatalogChange) => {
    close();
    if (change === undefined) {
      return;
    }
    try {
      await applyChange(change);
      setError(undefined);
    } catch (err) {
      setError(errorMessage(err));
    }
  };

  const saveOptOut = async (allowed: boolean) => {
    if (readOnly || savingOptOut) {
      return;
    }
    setSavingOptOut(true);
    try {
      await applyChange({ spec: { ...spec, allowClientObservabilityOptOut: allowed }, secure: {} });
      setError(undefined);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setSavingOptOut(false);
    }
  };

  const removeBlocked = (provider: string): string | undefined => {
    if (providers.length === 1) {
      return 'Delete the catalog to remove its last provider.';
    }
    const users = fallbackUsers(spec, provider);
    return users.length > 0
      ? `${provider} can't be removed while ${users.join(', ')} ${users.length === 1 ? 'falls' : 'fall'} back to it`
      : undefined;
  };

  const removalText = (provider: string) => {
    const own = modelsOf(spec, provider).map(([id]) => id);
    const ptype = spec.providers[provider].type;
    const credential =
      ptype === ProviderType.Vertex
        ? 'service-account credential'
        : ptype === ProviderType.Bedrock
          ? 'AWS credential'
          : 'API key';
    return `Remove ${provider}? Its saved ${credential} is deleted${own.length > 0 ? `, and its models are removed: ${own.join(', ')}` : ''}.`;
  };

  const removal = (() => {
    switch (dialog?.kind) {
      case 'removeProvider':
        return {
          title: 'Remove provider',
          body: removalText(dialog.provider),
          change: { spec: withoutProvider(spec, dialog.provider), secure: keyRemoval(dialog.provider, keys) },
        };
      case 'removeModel':
        return {
          title: 'Remove model',
          body: `Remove the listed model ${dialog.id}? This does not block access through providers that serve unlisted models.`,
          change: { spec: withoutModel(spec, dialog.id), secure: {} },
        };
      default:
        return undefined;
    }
  })();

  return (
    <Stack direction="column" gap={2}>
      {error && (
        <Alert severity="error" title="The change wasn't saved" onRemove={() => setError(undefined)}>
          {error}
        </Alert>
      )}
      <Field
        label="Allow clients to opt out of Gateway observability"
        htmlFor={optOutID}
        description="Let clients record model usage themselves instead of having the Gateway record it."
      >
        <Switch
          id={optOutID}
          aria-label="Allow clients to opt out of Gateway observability"
          value={spec.allowClientObservabilityOptOut ?? true}
          disabled={readOnly || savingOptOut}
          onChange={(event) => void saveOptOut(event.currentTarget.checked)}
        />
      </Field>
      {providers.map(([name, provider]) => (
        <ProviderCard
          key={name}
          name={name}
          provider={provider}
          models={modelsOf(spec, name)}
          hasKey={keys.includes(name)}
          health={health}
          readOnly={readOnly}
          listingRevision={listingRevision}
          listModels={
            canList && keys.includes(name) && listModels ? () => listSavedModels(name, listModels) : undefined
          }
          removeBlocked={removeBlocked(name)}
          onOpenModel={(id) => setDialog({ kind: 'model', id })}
          onRemoveModel={(id) => setDialog({ kind: 'removeModel', id })}
          onAddModel={(providerModel) =>
            applyChange({
              spec: withModel(spec, providerModel, quickModel(name, providerModel, provider.type)),
              secure: {},
            })
          }
          addError={(providerModel) =>
            quickAddError(spec, providerModel) ??
            (provider.type === ProviderType.Vertex
              ? vertexModelIDError(providerModel)
              : provider.type === ProviderType.Bedrock
                ? bedrockTargetError(providerModel)
                : undefined)
          }
          onSaveServing={(provider) => applyChange({ spec: withProvider(spec, name, provider), secure: {} })}
          onReplaceKey={() => setDialog({ kind: 'replaceKey', provider: name })}
          onEditVertex={() => setDialog({ kind: 'editVertex', provider: name })}
          onRemove={() => setDialog({ kind: 'removeProvider', provider: name })}
        />
      ))}
      {!readOnly && (
        <div>
          <Button variant="secondary" icon="plus" onClick={() => setDialog({ kind: 'connect' })}>
            Connect a provider
          </Button>
        </div>
      )}

      {!readOnly && dialog?.kind === 'connect' && <ConnectProviderModal spec={spec} onSave={save} onDismiss={close} />}
      {!readOnly && dialog?.kind === 'editVertex' && spec.providers[dialog.provider]?.type === ProviderType.Vertex && (
        <EditVertexModal spec={spec} provider={dialog.provider} onSave={save} onDismiss={close} />
      )}
      {!readOnly &&
        dialog?.kind === 'replaceKey' &&
        Object.hasOwn(spec.providers, dialog.provider) &&
        (spec.providers[dialog.provider].type === ProviderType.Vertex ? (
          <ReplaceVertexCredentialModal spec={spec} provider={dialog.provider} onSave={save} onDismiss={close} />
        ) : (
          <ReplaceKeyModal spec={spec} provider={dialog.provider} onSave={save} onDismiss={close} />
        ))}
      {dialog?.kind === 'model' && (
        <ModelDrawer
          spec={spec}
          id={dialog.id}
          fallbackHealth={health?.models[dialog.id]?.fallback}
          readOnly={readOnly}
          onSave={save}
          onClose={close}
        />
      )}
      <ConfirmModal
        isOpen={removal !== undefined}
        title={removal?.title ?? ''}
        body={removal?.body ?? ''}
        confirmText="Remove"
        onConfirm={() => confirm(removal?.change)}
        onDismiss={close}
      />
    </Stack>
  );
}
