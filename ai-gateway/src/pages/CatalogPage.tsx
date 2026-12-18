import React, { useCallback, useEffect, useId, useRef, useState } from 'react';
import { NavigationType, useLocation, useNavigate, useNavigationType, useParams } from 'react-router-dom';
import { css } from '@emotion/css';
import { GrafanaTheme2 } from '@grafana/data';
import { config, PluginPage } from '@grafana/runtime';
import {
  Alert,
  Badge,
  Button,
  ConfirmModal,
  Field,
  LoadingPlaceholder,
  Stack,
  Switch,
  Text,
  useStyles2,
} from '@grafana/ui';
import {
  CatalogHealth,
  catalogHealthErrorMessage,
  checkModelCatalogHealth,
  deleteModelCatalog,
  errorMessage,
  getModelCatalog,
  listProviderModels,
  updateModelCatalog,
} from '../api/modelCatalogs';
import { CatalogEditor } from '../components/Catalog/CatalogEditor';
import { CatalogURL } from '../components/Catalog/CatalogURL';
import { CatalogChange, ProviderType } from '../components/Catalog/catalogSpec';
import { NoCatalogAccess } from '../components/NoCatalogAccess/NoCatalogAccess';
import { catalogBaseURL, gatewayEndpoint, prefixRoute, ROUTES } from '../constants';
import { ModelCatalog } from '../generated/modelcatalog/v1alpha1/modelcatalog_object_gen';
import { catalogPermissions } from '../permissions';

interface Props {
  name: string;
}

function hasProviders(catalog?: ModelCatalog): boolean {
  return !!catalog && Object.keys(catalog.spec.providers).length > 0;
}

function containsBedrock(catalog?: ModelCatalog): boolean {
  return !!catalog && Object.values(catalog.spec.providers).some((provider) => provider.type === ProviderType.Bedrock);
}

function summarizeHealth(health: CatalogHealth, catalog: ModelCatalog) {
  let problems = 0;
  let unchecked = 0;
  const count = (provider: string | undefined, status: string) => {
    if (status === 'notChecked' && provider && catalog.spec.providers[provider]?.type === ProviderType.Vertex) {
      unchecked++;
    } else if (status !== 'ok') {
      problems++;
    }
  };
  for (const [provider, status] of Object.entries(health.providers)) {
    count(provider, status);
  }
  for (const [id, { primary, fallback }] of Object.entries(health.models)) {
    const model = catalog.spec.models[id];
    count(model?.primary.provider, primary);
    fallback.forEach((status, index) => count(model?.fallback?.[index]?.provider, status));
  }
  return { problems, unchecked };
}

/**
 * CatalogView shows a stored catalog's URL and its providers with their
 * models. Each change a writer confirms is saved at once, as an update of the
 * stored object, and the page continues from the object the update returns.
 */
function CatalogView({ name }: Props) {
  const s = useStyles2(getStyles);
  const permissions = catalogPermissions();
  const navigate = useNavigate();
  const location = useLocation();
  const navigationType = useNavigationType();
  const [stored, setStored] = useState<ModelCatalog>();
  const [error, setError] = useState<string>();
  const [deleting, setDeleting] = useState(false);
  const [savingOptOut, setSavingOptOut] = useState(false);
  const [optOutError, setOptOutError] = useState<string>();
  const optOutID = useId();
  const [health, setHealth] = useState<CatalogHealth>();
  const [healthError, setHealthError] = useState<string>();
  const [checking, setChecking] = useState(false);
  const healthGeneration = useRef(0);
  const inFlight = useRef(false);
  const checkOnArrival = useRef(false);
  const invalidateHealth = useCallback(() => {
    healthGeneration.current++;
    inFlight.current = false;
  }, []);
  const canCheckHealth = permissions.read && permissions.checkHealth && hasProviders(stored);
  const summary = canCheckHealth && health && stored ? summarizeHealth(health, stored) : undefined;

  const save = async ({ spec, secure }: CatalogChange) => {
    if (stored) {
      setStored(await updateModelCatalog(stored, spec, secure));
      invalidateHealth();
      setHealth(undefined);
      setHealthError(undefined);
      setChecking(false);
    }
  };

  const saveOptOut = async (allowed: boolean) => {
    if (!stored || !permissions.update || savingOptOut) {
      return;
    }
    setSavingOptOut(true);
    try {
      await save({ spec: { ...stored.spec, allowClientObservabilityOptOut: allowed }, secure: {} });
      setOptOutError(undefined);
    } catch (err) {
      setOptOutError(errorMessage(err));
    } finally {
      setSavingOptOut(false);
    }
  };

  const checkHealth = useCallback(async () => {
    if (inFlight.current) {
      return;
    }
    inFlight.current = true;
    const generation = ++healthGeneration.current;
    setHealth(undefined);
    setHealthError(undefined);
    setChecking(true);
    try {
      const result = await checkModelCatalogHealth(name);
      if (generation === healthGeneration.current) {
        setHealth(result);
      }
    } catch (err) {
      if (generation === healthGeneration.current) {
        setHealthError(catalogHealthErrorMessage(err));
      }
    } finally {
      if (generation === healthGeneration.current) {
        inFlight.current = false;
        setChecking(false);
      }
    }
  }, [name]);

  useEffect(() => {
    if (location.state?.checkHealthAfterCreate !== true) {
      return;
    }
    if (navigationType === NavigationType.Push) {
      checkOnArrival.current = permissions.read && permissions.checkHealth;
    }
    navigate(
      { pathname: location.pathname, search: location.search, hash: location.hash },
      { replace: true, state: null }
    );
  }, [location, navigate, navigationType, permissions.checkHealth, permissions.read]);

  useEffect(() => {
    if (!permissions.read) {
      return;
    }
    let current = true;
    getModelCatalog(name).then(
      (catalog) => {
        if (!current) {
          return;
        }
        const autoCheck = checkOnArrival.current;
        checkOnArrival.current = false;
        setStored(catalog);
        setHealth(undefined);
        setHealthError(undefined);
        setChecking(false);
        if (
          autoCheck &&
          permissions.checkHealth &&
          hasProviders(catalog) &&
          !containsBedrock(catalog) &&
          !Object.values(catalog.spec.providers).some((provider) => provider.type === ProviderType.Vertex)
        ) {
          void checkHealth();
        }
      },
      (err) => current && setError(errorMessage(err))
    );
    return () => {
      current = false;
      invalidateHealth();
    };
  }, [checkHealth, invalidateHealth, name, permissions.checkHealth, permissions.read]);

  const remove = async () => {
    setDeleting(false);
    try {
      await deleteModelCatalog(name);
      navigate(prefixRoute(ROUTES.Catalogs));
    } catch (err) {
      setError(errorMessage(err));
    }
  };

  const bedrock = containsBedrock(stored);
  const canBrowse = permissions.read && permissions.update && permissions.listProviderModels;
  const body = () => {
    if (!permissions.read) {
      return <NoCatalogAccess />;
    }
    if (!stored) {
      return error ? null : <LoadingPlaceholder text="Loading catalog..." />;
    }
    return (
      <section aria-labelledby="catalog-providers-heading">
        <Stack direction="column" gap={2}>
          <Stack alignItems="center" gap={1}>
            <Text element="h2" id="catalog-providers-heading" variant="h3">
              Providers
            </Text>
            {canCheckHealth && (
              <div role="status">
                {summary && (
                  <Stack gap={1}>
                    {(summary.problems > 0 || summary.unchecked === 0) && (
                      <Badge
                        color={summary.problems === 0 ? 'darkgrey' : 'orange'}
                        text={
                          bedrock
                            ? summary.problems === 0
                              ? 'Listing checks complete'
                              : 'See listing results below'
                            : summary.problems === 0
                              ? 'No problems found'
                              : `${summary.problems} ${summary.problems === 1 ? 'problem' : 'problems'}`
                        }
                      />
                    )}
                    {summary.unchecked > 0 && <Badge color="darkgrey" text={`${summary.unchecked} not checked`} />}
                  </Stack>
                )}
              </div>
            )}
          </Stack>
          {bedrock && canCheckHealth && health && (
            <Text color="secondary">
              Listing results do not verify inference access, model capabilities, billing, or quota.
            </Text>
          )}
          <CatalogEditor
            spec={stored.spec}
            keys={Object.keys(stored.secure ?? {})}
            health={canCheckHealth ? health : undefined}
            readOnly={!permissions.update}
            listingRevision={stored.metadata.resourceVersion}
            listModels={canBrowse ? (provider) => listProviderModels(name, provider) : undefined}
            onChange={save}
          />
        </Stack>
      </section>
    );
  };

  return (
    <PluginPage
      pageNav={{ text: name }}
      subTitle={
        stored && (
          <Stack direction="column" gap={0.5}>
            <span>Applications call this catalog&apos;s models with its URL as their base URL.</span>
            <CatalogURL name={name} url={catalogBaseURL(gatewayEndpoint(config.appUrl, config.namespace), name)} />
          </Stack>
        )
      }
      actions={
        stored && (
          <Stack gap={1} alignItems="center">
            {canCheckHealth && (
              <Button
                variant="secondary"
                disabled={checking}
                onClick={checkHealth}
                tooltip="Checks provider model listings without calling a model."
              >
                {checking ? 'Checking health…' : 'Check health'}
              </Button>
            )}
            {permissions.delete && (
              <Button variant="destructive" fill="outline" icon="trash-alt" onClick={() => setDeleting(true)}>
                Delete catalog
              </Button>
            )}
          </Stack>
        )
      }
    >
      <div className={s.page}>
        <Stack direction="column" gap={2}>
          {error && (
            <Alert severity="error" title="Model catalog request failed">
              {error}
            </Alert>
          )}
          {stored && !permissions.update && (
            <Alert severity="info" title="Read-only">
              You can view this catalog. Changing it needs the Model catalog writer role, which Admins have by default.
            </Alert>
          )}
          {canCheckHealth && healthError && (
            <Alert severity="warning" title="Catalog health check failed">
              {healthError}
            </Alert>
          )}
          {permissions.read && stored && (
            <section aria-labelledby="catalog-observability-heading">
              <Stack direction="column" gap={2}>
                <Text element="h2" id="catalog-observability-heading" variant="h3">
                  Observability
                </Text>
                {optOutError && (
                  <Alert severity="error" title="The change wasn't saved" onRemove={() => setOptOutError(undefined)}>
                    {optOutError}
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
                    value={stored.spec.allowClientObservabilityOptOut ?? true}
                    disabled={!permissions.update || savingOptOut}
                    onChange={(event) => void saveOptOut(event.currentTarget.checked)}
                  />
                </Field>
              </Stack>
            </section>
          )}
          {body()}
        </Stack>
      </div>
      <ConfirmModal
        isOpen={deleting}
        title="Delete model catalog"
        body={`Delete the catalog "${name}"? Applications that call its URL stop working, and its saved keys are deleted.`}
        confirmText="Delete"
        onConfirm={remove}
        onDismiss={() => setDeleting(false)}
      />
    </PluginPage>
  );
}

/** CatalogPage is the page of the route's catalog. */
function CatalogPage() {
  const { name = '' } = useParams();
  return <CatalogView key={name} name={name} />;
}

export default CatalogPage;

const getStyles = (theme: GrafanaTheme2) => ({
  page: css({
    maxWidth: theme.breakpoints.values.lg,
  }),
});
