import React, { useEffect, useState } from 'react';
import { config, hasPermission, isFetchError, PluginPage } from '@grafana/runtime';
import { Alert, Button, Combobox, Field, Icon, LoadingPlaceholder, Text, useStyles2 } from '@grafana/ui';
import { discoverCatalogModels, DiscoveredCatalogModel, listModelCatalogs } from '../api/modelCatalogs';
import { CatalogURL } from '../components/Catalog/CatalogURL';
import { NoCatalogAccess } from '../components/NoCatalogAccess/NoCatalogAccess';
import { catalogBaseURL, gatewayEndpoint } from '../constants';
import { CatalogActions, CatalogConnectionActions } from '../permissions';
import { getStyles } from './ConnectCodingAgents.styles';

const profiles = [
  { name: 'Claude Code', protocol: 'Messages', action: CatalogConnectionActions.Messages },
  { name: 'OpenCode', protocol: 'Chat Completions', action: CatalogConnectionActions.ChatCompletions },
  { name: 'Pi', protocol: 'Chat Completions', action: CatalogConnectionActions.ChatCompletions },
] as const;

function SectionHeader({
  id,
  number,
  title,
  action,
}: {
  id: string;
  number: string;
  title: string;
  action?: React.ReactNode;
}) {
  const s = useStyles2(getStyles);
  return (
    <div className={s.sectionHeader}>
      <div className={s.sectionTitle}>
        <span className={s.number} aria-hidden="true">
          {number}
        </span>
        <Text element="h2" variant="h4" id={id}>
          {title}
        </Text>
      </div>
      {action}
    </div>
  );
}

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
  const s = useStyles2(getStyles);
  const [selected, setSelected] = useState<string[]>([]);

  return (
    <section className={s.section} aria-labelledby="coding-agents-heading">
      <SectionHeader id="coding-agents-heading" number="01" title="Agents" />
      <Text color="secondary">Select one or more agents to see their setup status.</Text>
      <div className={s.agentGrid} role="group" aria-label="Coding agents">
        {profiles.map(({ name, protocol, action }, index) => {
          const checked = selected.includes(name);
          const labelId = `coding-agent-name-${index}`;
          const protocolId = `coding-agent-protocol-${index}`;
          const statusId = `coding-agent-status-${index}`;
          return (
            <div key={name} className={s.agentTile} data-selected={checked}>
              <label className={s.agentLabel}>
                <input
                  type="checkbox"
                  className={s.agentCheckbox}
                  checked={checked}
                  aria-labelledby={labelId}
                  aria-describedby={checked ? `${protocolId} ${statusId}` : protocolId}
                  onChange={(event) => {
                    const next = event.currentTarget.checked;
                    setSelected((previous) =>
                      next ? [...previous, name] : previous.filter((agent) => agent !== name)
                    );
                  }}
                />
                <span className={s.agentDetails}>
                  <Text id={labelId} weight="medium">
                    {name}
                  </Text>
                  <Text variant="bodySmall" color="secondary" id={protocolId}>
                    {protocol}
                  </Text>
                </span>
              </label>
              {checked && (
                <div className={s.agentNote} id={statusId}>
                  <Text variant="bodySmall" color="secondary">
                    {protocol} setup is not available here yet; it needs verification with a saved catalog.{' '}
                    {!hasPermission(action) &&
                      `Your Grafana permissions do not include the catalog ${protocol} action.`}
                  </Text>
                </div>
              )}
            </div>
          );
        })}
        <div className={s.agentTile} data-disabled="true">
          <label className={s.agentLabel}>
            <input
              type="checkbox"
              className={s.agentCheckbox}
              disabled
              aria-labelledby="coding-agent-name-codex"
              aria-describedby="coding-agent-status-codex"
            />
            <span className={s.agentDetails}>
              <Text id="coding-agent-name-codex" weight="medium">
                Codex
              </Text>
              <Text variant="bodySmall" color="secondary">
                Unavailable
              </Text>
            </span>
          </label>
          <div className={s.agentNote} id="coding-agent-status-codex">
            <Text variant="bodySmall" color="secondary">
              Codex requires a Responses endpoint on saved catalogs.
            </Text>
          </div>
        </div>
      </div>
    </section>
  );
}

function CatalogDiscovery({ catalog }: { catalog: string }) {
  const s = useStyles2(getStyles);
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
    return <LoadingPlaceholder className={s.fullRow} text="Discovering catalog models…" />;
  }
  if ('error' in result) {
    return (
      <div className={s.fullRow}>
        <Alert severity="warning" title="Model discovery unavailable">
          {result.error}
        </Alert>
      </div>
    );
  }

  const options = result.data.flatMap(({ id, gateway }) => [
    { value: id, label: `${id} (model ID)` },
    ...(gateway?.aliases ?? []).map((alias) => ({ value: alias, label: `${alias} (alias for ${id})` })),
  ]);
  const url = catalogBaseURL(gatewayEndpoint(config.appUrl, config.namespace), catalog);

  return (
    <>
      {options.length === 0 ? (
        <div className={s.fullRow}>
          <Text>No models were returned for this catalog.</Text>
        </div>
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
      <div className={s.catalogSummary}>
        {model && (
          <div className={s.summaryRow}>
            <Text variant="bodySmall" weight="medium">
              Selected model
            </Text>
            <code className={s.modelID}>{model}</code>
          </div>
        )}
        <div className={s.summaryRow}>
          <Text variant="bodySmall" weight="medium">
            Saved catalog URL
          </Text>
          <CatalogURL name={catalog} url={url} wrap />
        </div>
      </div>
    </>
  );
}

function CatalogPicker() {
  const s = useStyles2(getStyles);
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
    <div className={s.catalogFields}>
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
        <div className={s.fullRow}>
          <Alert severity="info" title="You can read catalogs but not discover their models">
            Model discovery needs separate permission to read the catalog config.
          </Alert>
        </div>
      )}
      {catalog && canDiscover && <CatalogDiscovery key={catalog} catalog={catalog} />}
    </div>
  );
}

function ConnectionOptions() {
  const s = useStyles2(getStyles);
  return (
    <section className={s.section} aria-labelledby="coding-agents-connection-options">
      <SectionHeader id="coding-agents-connection-options" number="03" title="Connection options" />
      <div className={s.optionGrid}>
        <div className={s.optionPanel}>
          <div className={s.optionHeading}>
            <Icon name="link" />
            <Text element="h3" variant="h5">
              Gateway only
            </Text>
          </div>
          <Text color="secondary">No local tooling required.</Text>
        </div>
        <div className={s.optionPanel}>
          <div className={s.optionHeading}>
            <Icon name="chart-line" />
            <Text element="h3" variant="h5">
              Gateway + Agent Observability
            </Text>
            <span className={s.recommended}>Recommended for richer session insights</span>
          </div>
          <Text color="secondary">Sigil’s optional agent-side tooling can capture local tool activity.</Text>
        </div>
      </div>
      <p className={s.comparisonNote}>
        <Text color="secondary">Both use the same saved catalog, model settings, and Grafana permissions.</Text>{' '}
        <Text color="secondary">This page does not enable or configure either option.</Text>
      </p>
    </section>
  );
}

function ConnectCodingAgents() {
  const s = useStyles2(getStyles);
  const [revision, setRevision] = useState(0);
  const canRead = hasPermission(CatalogActions.Read);

  return (
    <PluginPage
      pageNav={{ text: 'Connect coding agents' }}
      subTitle="Choose agents and find the model IDs and aliases in a saved catalog."
    >
      {canRead ? (
        <div className={s.page} data-testid="connect-coding-agents">
          <AgentPicker />
          <section className={s.section} aria-labelledby="coding-agents-catalog-heading">
            <SectionHeader
              id="coding-agents-catalog-heading"
              number="02"
              title="Saved catalog"
              action={
                <Button
                  icon="sync"
                  variant="secondary"
                  size="sm"
                  onClick={() => setRevision((previous) => previous + 1)}
                >
                  Refresh catalogs
                </Button>
              }
            />
            <div className={s.catalogPanel}>
              <CatalogPicker key={revision} />
              <Text variant="bodySmall" color="secondary">
                Catalog discovery does not verify provider or key health, or what a terminal credential can invoke.
              </Text>
            </div>
          </section>
          <ConnectionOptions />
        </div>
      ) : (
        <NoCatalogAccess />
      )}
    </PluginPage>
  );
}

export default ConnectCodingAgents;
