import React, { useEffect, useState } from 'react';
import { config, hasPermission, isFetchError, PluginPage } from '@grafana/runtime';
import { Alert, Button, Combobox, Field, LinkButton, LoadingPlaceholder, Stack, Text, useStyles2 } from '@grafana/ui';
import { discoverCatalogModels, DiscoveredCatalogModel, listModelCatalogs } from '../api/modelCatalogs';
import { catalogBaseURL, catalogPageURL, gatewayEndpoint, prefixRoute, ROUTES } from '../constants';
import { CatalogActions, CatalogConnectionActions } from '../permissions';
import { CodingAgent, CodingAgentSetup } from './CodingAgentSetup';
import { getStyles } from './ConnectCodingAgents.styles';

const profiles = {
  'claude-code': { name: 'Claude Code', action: CatalogConnectionActions.Messages },
  opencode: { name: 'OpenCode', action: CatalogConnectionActions.ChatCompletions },
  pi: { name: 'Pi', action: CatalogConnectionActions.ChatCompletions },
  codex: { name: 'Codex', action: undefined },
} satisfies Record<CodingAgent, { name: string; action: string | undefined }>;

const agents = (Object.keys(profiles) as CodingAgent[]).map((value) => ({ value, label: profiles[value].name }));
const catalogPickerID = 'coding-agent-catalog';

type Result<T> = { data: T } | { status: number | undefined };

function requestStatus(error: unknown) {
  return isFetchError(error) ? error.status : undefined;
}

function manageURL(catalog?: string) {
  return `${config.appSubUrl ?? ''}${catalog ? catalogPageURL(catalog) : prefixRoute(ROUTES.Catalogs)}`;
}

function CatalogHelp({ catalog, another, manage }: { catalog?: string; another?: () => void; manage?: string }) {
  return (
    <Stack alignItems="center" wrap="wrap" gap={1}>
      {another && (
        <Button variant="secondary" size="sm" onClick={another}>
          Choose another catalog
        </Button>
      )}
      {manage && (
        <LinkButton variant="secondary" size="sm" href={manageURL(catalog)}>
          {manage}
        </LinkButton>
      )}
    </Stack>
  );
}

function SetupNotice({ title, children }: { title: string; children: React.ReactNode }) {
  const s = useStyles2(getStyles);
  return (
    <div className={s.fullRow}>
      <Alert severity="info" title={title}>
        {children}
      </Alert>
    </div>
  );
}

function CatalogModelNotice({
  catalog,
  status,
  another,
}: {
  catalog: string;
  status: number | undefined;
  another?: () => void;
}) {
  const missing = status === 404;
  const unavailable = status === 405 || status === 501;
  const permission = status === 403;
  const unusable = status === 424;
  return (
    <SetupNotice
      title={
        missing
          ? 'Catalog no longer available'
          : permission
            ? 'Model discovery access needed'
            : 'Model discovery unavailable'
      }
    >
      <Stack direction="column" gap={1}>
        {permission ? (
          <Text>
            Ask a Grafana administrator for permission to read the config for <strong>{catalog}</strong>.
          </Text>
        ) : missing ? (
          <Text>
            Grafana could not find <strong>{catalog}</strong> or its discovery route. Refresh catalogs to check whether
            it still exists.
          </Text>
        ) : unavailable ? (
          <Text>The saved catalog API needed here is unavailable on this Grafana deployment.</Text>
        ) : unusable ? (
          <Text>
            Grafana could not use the saved configuration for <strong>{catalog}</strong>. Ask a catalog administrator to
            check it.
          </Text>
        ) : (
          <Text>
            Could not discover models in <strong>{catalog}</strong>. Refresh catalogs to try again.
          </Text>
        )}
        <CatalogHelp
          catalog={catalog}
          another={another}
          manage={unusable && hasPermission(CatalogActions.Update) ? 'Manage catalog' : undefined}
        />
      </Stack>
    </SetupNotice>
  );
}

function CaptureOptions() {
  return (
    <details>
      <summary>After you verify the connection: session insights</summary>
      <Stack direction="column" gap={1}>
        <Text>
          <strong>Gateway only:</strong> No local tooling required.
        </Text>
        <Text>
          <strong>Gateway + Agent Observability:</strong> Recommended for richer session insights. Sigil’s optional
          agent-side tooling can capture local tool activity.
        </Text>
        <Text color="secondary">
          Both use the same saved catalog, model settings, and Grafana permissions. This page does not configure session
          capture.
        </Text>
      </Stack>
    </details>
  );
}

function CatalogModels({
  agent,
  catalog,
  another,
  selected,
  setSelected,
}: {
  agent: CodingAgent;
  catalog: string;
  another?: () => void;
  selected: string | null;
  setSelected: React.Dispatch<React.SetStateAction<string | null>>;
}) {
  const s = useStyles2(getStyles);
  const [result, setResult] = useState<Result<DiscoveredCatalogModel[]>>();

  useEffect(() => {
    let current = true;
    discoverCatalogModels(catalog).then(
      (data) => {
        if (current) {
          setResult({ data });
          setSelected((previous) => {
            if (previous && data.some(({ id, gateway }) => id === previous || gateway?.aliases.includes(previous))) {
              return previous;
            }
            return data.length === 1 ? data[0].id : null;
          });
        }
      },
      (error) => current && setResult({ status: requestStatus(error) })
    );
    return () => {
      current = false;
    };
  }, [catalog, setSelected]);

  if (!result) {
    return <LoadingPlaceholder className={s.fullRow} text="Loading catalog models…" />;
  }
  if ('status' in result) {
    return <CatalogModelNotice catalog={catalog} status={result.status} another={another} />;
  }
  if (result.data.length === 0) {
    const canUpdate = hasPermission(CatalogActions.Update);
    return (
      <SetupNotice title="No models were returned for this catalog.">
        <Stack direction="column" gap={1}>
          <Text>
            {canUpdate
              ? `Add a model to ${catalog}, then refresh catalogs.`
              : `Ask an administrator to add a model to ${catalog}.`}
          </Text>
          <CatalogHelp catalog={catalog} another={another} manage={canUpdate ? 'Manage catalog' : undefined} />
        </Stack>
      </SetupNotice>
    );
  }

  const options = result.data.flatMap(({ id, gateway }) => [
    { value: id, label: `${id} (model ID)` },
    ...(gateway?.aliases ?? []).map((alias) => ({ value: alias, label: `${alias} (alias for ${id})` })),
  ]);
  const action = profiles[agent].action;
  const hasInvokeAction = action !== undefined && hasPermission(action);
  return (
    <>
      <Field label="Model ID or alias" noMargin>
        <Combobox
          id="coding-agent-model"
          options={options}
          placeholder="Choose a model ID or alias"
          value={selected}
          onChange={(option) => setSelected(option.value)}
        />
      </Field>
      {!selected ? (
        <div className={s.fullRow}>
          <Text color="secondary">Choose a model to continue.</Text>
        </div>
      ) : (
        <div className={s.result} data-testid="coding-agent-setup-result">
          <div className={s.modelSummary}>
            <Text weight="medium" variant="bodySmall">
              Selected model
            </Text>
            <code className={s.modelID}>{selected}</code>
          </div>
          <CodingAgentSetup
            key={`${agent}:${selected}`}
            agent={agent}
            catalogName={catalog}
            modelSelector={selected}
            catalogURL={catalogBaseURL(gatewayEndpoint(config.appUrl, config.namespace), catalog)}
            hasInvokeAction={hasInvokeAction}
            afterInstructions={agent === 'claude-code' && hasInvokeAction ? <CaptureOptions /> : undefined}
          />
        </div>
      )}
    </>
  );
}

function CatalogPicker({ agent, revision }: { agent: CodingAgent; revision: number }) {
  const s = useStyles2(getStyles);
  const [loaded, setLoaded] = useState<{ revision: number; result: Result<string[]> }>();
  const [catalog, setCatalog] = useState<string | null>();
  const [model, setModel] = useState<string | null>(null);
  const canDiscover = hasPermission(CatalogConnectionActions.Discover);

  useEffect(() => {
    let current = true;
    listModelCatalogs().then(
      (items) => {
        if (current) {
          const names = items.map(({ metadata }) => metadata.name);
          setCatalog((previous) => {
            if (previous === undefined) {
              return names.length === 1 ? names[0] : undefined;
            }
            return previous && names.includes(previous) ? previous : null;
          });
          setLoaded({ revision, result: { data: names } });
        }
      },
      (error) => current && setLoaded({ revision, result: { status: requestStatus(error) } })
    );
    return () => {
      current = false;
    };
  }, [revision]);

  if (!loaded || loaded.revision !== revision) {
    return <LoadingPlaceholder text="Loading saved catalogs…" />;
  }
  const { result } = loaded;
  if ('status' in result) {
    const unavailable = result.status === 404 || result.status === 405 || result.status === 501;
    return (
      <SetupNotice title="Saved catalogs unavailable">
        {result.status === 403
          ? 'Grafana did not allow you to list model catalogs. Ask an administrator for catalog read access.'
          : unavailable
            ? 'The saved catalog API needed here is unavailable on this Grafana deployment.'
            : 'Could not load saved catalogs. Refresh catalogs to try again.'}
      </SetupNotice>
    );
  }
  if (result.data.length === 0) {
    const canCreate = hasPermission(CatalogActions.Create);
    return (
      <SetupNotice title="No saved model catalogs in this namespace.">
        <Stack direction="column" gap={1}>
          <Text>
            {canCreate
              ? 'Create a model catalog, then refresh catalogs to use it here.'
              : 'Ask a Grafana administrator to create a model catalog and grant you access.'}
          </Text>
          <CatalogHelp manage={canCreate ? 'Manage catalogs' : undefined} />
        </Stack>
      </SetupNotice>
    );
  }

  const another =
    result.data.length > 1
      ? () => {
          setCatalog(null);
          setModel(null);
          document.getElementById(catalogPickerID)?.focus();
        }
      : undefined;

  return (
    <div className={s.fields}>
      <Field label="Saved model catalog" noMargin>
        <Combobox
          id={catalogPickerID}
          options={result.data.map((name) => ({ value: name, label: name }))}
          placeholder="Choose a saved catalog"
          value={catalog ?? null}
          onChange={(option) => {
            if (option.value !== catalog) {
              setCatalog(option.value);
              setModel(null);
            }
          }}
        />
      </Field>
      {catalog && !canDiscover && (
        <SetupNotice title="You can read catalogs but not discover their models">
          <Text>
            Ask a Grafana administrator for permission to read the config for <strong>{catalog}</strong>.
          </Text>
        </SetupNotice>
      )}
      {catalog && canDiscover && (
        <CatalogModels
          key={catalog}
          agent={agent}
          catalog={catalog}
          another={another}
          selected={model}
          setSelected={setModel}
        />
      )}
      {!catalog && <Text color="secondary">Choose a saved catalog to continue.</Text>}
    </div>
  );
}

function ConnectCodingAgents() {
  const s = useStyles2(getStyles);
  const [agent, setAgent] = useState<CodingAgent>('claude-code');
  const [revision, setRevision] = useState(0);
  const canRead = hasPermission(CatalogActions.Read);

  return (
    <PluginPage
      pageNav={{ text: 'Connect coding agents' }}
      subTitle="Set up a coding agent to use models from a saved Grafana catalog."
    >
      <div className={s.page} data-testid="connect-coding-agents">
        <section className={s.guide} aria-labelledby="active-agent-guide">
          <div className={s.header}>
            <Text element="h2" variant="h3" id="active-agent-guide">
              {profiles[agent].name} setup
            </Text>
            <Field label="Coding agent" noMargin>
              <select
                id="coding-agent-profile"
                className={s.agentSelect}
                value={agent}
                onChange={(event) => {
                  const selected = agents.find(({ value }) => value === event.currentTarget.value);
                  if (selected) {
                    setAgent(selected.value);
                  }
                }}
              >
                {agents.map(({ value, label }) => (
                  <option key={value} value={value}>
                    {label}
                  </option>
                ))}
              </select>
            </Field>
          </div>
          {agent !== 'claude-code' && (
            <Alert severity="info" title={`${profiles[agent].name} setup is not available here yet`}>
              {agent === 'codex'
                ? 'Codex requires a Responses endpoint on saved catalogs.'
                : 'Setup for this agent needs verification with a saved catalog.'}
            </Alert>
          )}
          {canRead ? (
            <>
              <div className={s.catalogHeader}>
                <Text element="h3" variant="h5">
                  Catalog and model
                </Text>
                <Button
                  icon="sync"
                  variant="secondary"
                  size="sm"
                  onClick={() => setRevision((previous) => previous + 1)}
                >
                  Refresh catalogs
                </Button>
              </div>
              <CatalogPicker revision={revision} agent={agent} />
            </>
          ) : (
            <Alert severity="info" title="You can't view model catalogs">
              Ask a Grafana administrator for read access to model catalogs before continuing.
            </Alert>
          )}
        </section>
      </div>
    </PluginPage>
  );
}

export default ConnectCodingAgents;
