import React, { useEffect, useState } from 'react';
import { config, hasPermission, isFetchError, PluginPage } from '@grafana/runtime';
import { Alert, Button, Checkbox, Combobox, Field, FieldSet, LoadingPlaceholder, Stack, Text } from '@grafana/ui';
import { css } from '@emotion/css';
import { discoverCatalogModels, DiscoveredCatalogModel, listModelCatalogs } from '../api/modelCatalogs';
import { CatalogURL } from '../components/Catalog/CatalogURL';
import { NoCatalogAccess } from '../components/NoCatalogAccess/NoCatalogAccess';
import { catalogBaseURL, gatewayEndpoint } from '../constants';
import { CatalogActions, CatalogConnectionActions } from '../permissions';

const profiles = [
  { name: 'Claude Code', protocol: 'Messages', action: CatalogConnectionActions.Messages },
  { name: 'OpenCode', protocol: 'Chat Completions', action: CatalogConnectionActions.ChatCompletions },
  { name: 'Pi', protocol: 'Chat Completions', action: CatalogConnectionActions.ChatCompletions },
] as const;

const page = css({ maxWidth: 760 });

type Result<T> = { data: T } | { error: string };

function loadError(error: unknown, resource: 'catalogs' | 'models'): string {
  const status = isFetchError(error) ? error.status : undefined;
  if (status === 403) {
    return resource === 'catalogs'
      ? 'Grafana did not allow you to list model catalogs.'
      : 'Grafana did not allow you to discover models in this catalog.';
  }
  if (status === 404 && resource === 'models') {
    return 'Grafana could not find this catalog or its discovery route. Refresh catalogs to check whether the catalog still exists.';
  }
  if (status === 404 || status === 405 || status === 501) {
    return 'The saved catalog API needed here is unavailable on this Grafana deployment.';
  }
  if (status === 424 && resource === 'models') {
    return 'Grafana could not use this saved catalog configuration. Ask a catalog administrator to check it.';
  }
  return resource === 'catalogs' ? 'Could not load saved catalogs.' : 'Could not discover models in this catalog.';
}

function AgentPicker() {
  const [selected, setSelected] = useState<string[]>([]);

  return (
    <FieldSet label="Coding agents">
      <Stack direction="column" gap={1}>
        {profiles.map(({ name, protocol, action }, index) => {
          const checked = selected.includes(name);
          const statusId = `coding-agent-status-${index}`;
          return (
            <div key={name}>
              <Checkbox
                label={name}
                checked={checked}
                aria-describedby={checked ? statusId : undefined}
                onChange={(event) => {
                  const next = event.currentTarget.checked;
                  setSelected((previous) => (next ? [...previous, name] : previous.filter((agent) => agent !== name)));
                }}
              />
              {checked && (
                <Text element="p" color="secondary" id={statusId}>
                  {protocol} setup is not available here yet; it needs verification with a saved catalog.{' '}
                  {!hasPermission(action) && `Your Grafana permissions do not include the catalog ${protocol} action.`}
                </Text>
              )}
            </div>
          );
        })}
        <div>
          <Checkbox label="Codex" checked={false} disabled aria-describedby="coding-agent-status-codex" />
          <Text element="p" color="secondary" id="coding-agent-status-codex">
            Codex is unavailable: it requires a Responses endpoint on saved catalogs.
          </Text>
        </div>
      </Stack>
    </FieldSet>
  );
}

function CatalogDiscovery({ catalog }: { catalog: string }) {
  const [result, setResult] = useState<Result<DiscoveredCatalogModel[]>>();
  const [model, setModel] = useState<string | null>(null);

  useEffect(() => {
    let current = true;
    discoverCatalogModels(catalog).then(
      (data) => current && setResult({ data }),
      (error) => current && setResult({ error: loadError(error, 'models') })
    );
    return () => {
      current = false;
    };
  }, [catalog]);

  if (!result) {
    return <LoadingPlaceholder text="Discovering catalog models…" />;
  }
  if ('error' in result) {
    return (
      <Alert severity="warning" title="Model discovery unavailable">
        {result.error}
      </Alert>
    );
  }

  const options = result.data.flatMap(({ id, gateway }) => [
    { value: id, label: `${id} (model ID)` },
    ...(gateway?.aliases ?? []).map((alias) => ({ value: alias, label: `${alias} (alias for ${id})` })),
  ]);
  const url = catalogBaseURL(gatewayEndpoint(config.appUrl, config.namespace), catalog);

  return (
    <>
      <div>
        <Text element="p" color="secondary">
          Saved catalog URL
        </Text>
        <CatalogURL name={catalog} url={url} />
      </div>
      {options.length === 0 ? (
        <Text element="p">No models were returned for this catalog.</Text>
      ) : (
        <Field label="Model ID or alias" noMargin>
          <Combobox
            id="coding-agent-model"
            options={options}
            placeholder="Choose a model ID or alias"
            value={model}
            isClearable
            onChange={(option) => setModel(option?.value ?? null)}
          />
        </Field>
      )}
    </>
  );
}

function CatalogPicker() {
  const [result, setResult] = useState<Result<string[]>>();
  const [catalog, setCatalog] = useState<string | null>(null);
  const canDiscover = hasPermission(CatalogConnectionActions.Discover);

  useEffect(() => {
    let current = true;
    listModelCatalogs().then(
      (items) => current && setResult({ data: items.map(({ metadata }) => metadata.name) }),
      (error) => current && setResult({ error: loadError(error, 'catalogs') })
    );
    return () => {
      current = false;
    };
  }, []);

  if (!result) {
    return <LoadingPlaceholder text="Loading saved catalogs…" />;
  }
  if ('error' in result) {
    return (
      <Alert severity="warning" title="Saved catalogs unavailable">
        {result.error}
      </Alert>
    );
  }
  if (result.data.length === 0) {
    return <Text element="p">No saved model catalogs in this namespace.</Text>;
  }

  return (
    <>
      <Field label="Saved model catalog" noMargin>
        <Combobox
          id="coding-agent-catalog"
          options={result.data.map((name) => ({ value: name, label: name }))}
          placeholder="Choose a saved catalog"
          value={catalog}
          isClearable
          onChange={(option) => setCatalog(option?.value ?? null)}
        />
      </Field>
      {!canDiscover && (
        <Alert severity="info" title="You can read catalogs but not discover their models">
          Model discovery needs separate permission to read the catalog config.
        </Alert>
      )}
      {catalog && canDiscover && <CatalogDiscovery key={catalog} catalog={catalog} />}
    </>
  );
}

function ConnectionOptions() {
  return (
    <section aria-labelledby="coding-agents-connection-options">
      <Stack direction="column" gap={1}>
        <Text element="h2" variant="h3" id="coding-agents-connection-options">
          Connection options
        </Text>
        <Text element="h3" variant="h5">
          Gateway only — no local tooling required
        </Text>
        <div>
          <Text element="h3" variant="h5">
            Gateway + Agent Observability — recommended for richer session insights
          </Text>
          <Text element="p">Sigil’s optional agent-side tooling can capture local tool activity.</Text>
        </div>
        <div>
          <Text element="p">Both use the same saved catalog, model settings, and Grafana permissions.</Text>
          <Text element="p">This page does not enable or configure either option.</Text>
        </div>
      </Stack>
    </section>
  );
}

function ConnectCodingAgents() {
  const [revision, setRevision] = useState(0);
  const canRead = hasPermission(CatalogActions.Read);

  return (
    <PluginPage
      pageNav={{ text: 'Connect coding agents' }}
      subTitle="Choose coding agents, a saved catalog and a model."
    >
      {canRead ? (
        <div className={page}>
          <Stack direction="column" gap={2}>
            <Text element="p">
              Catalog discovery does not verify provider or key health, or what a terminal credential can invoke.
            </Text>
            <AgentPicker />
            <Stack>
              <Button variant="secondary" onClick={() => setRevision((previous) => previous + 1)}>
                Refresh catalogs
              </Button>
            </Stack>
            <CatalogPicker key={revision} />
            <ConnectionOptions />
          </Stack>
        </div>
      ) : (
        <NoCatalogAccess />
      )}
    </PluginPage>
  );
}

export default ConnectCodingAgents;
