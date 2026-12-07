import React, { useEffect, useRef, useState } from 'react';
import { config, hasPermission, isFetchError, PluginPage } from '@grafana/runtime';
import { Alert, Button, Combobox, Field, LinkButton, LoadingPlaceholder, Stack, Text, useStyles2 } from '@grafana/ui';
import { discoverCatalogModels, DiscoveredCatalogModel, listModelCatalogs } from '../api/modelCatalogs';
import { catalogBaseURL, catalogPageURL, gatewayEndpoint, prefixRoute, ROUTES } from '../constants';
import { CatalogActions, CatalogConnectionActions } from '../permissions';
import { canCheckCodingAgentSetup, CodingAgent, CodingAgentSetup, CodingAgentSetupProps } from './CodingAgentSetup';
import { getStyles } from './ConnectCodingAgents.styles';

const profiles = {
  'claude-code': { name: 'Claude Code', action: CatalogConnectionActions.Messages },
  opencode: { name: 'OpenCode', action: CatalogConnectionActions.ChatCompletions },
  pi: { name: 'Pi', action: CatalogConnectionActions.ChatCompletions },
  codex: { name: 'Codex', action: undefined },
} satisfies Record<CodingAgent, { name: string; action: string | undefined }>;

const agents = (Object.keys(profiles) as CodingAgent[]).map((value) => ({ value, label: profiles[value].name }));
const catalogPickerID = 'coding-agent-catalog';
const steps = ['choose', 'launch', 'check'] as const;
const stepLabels = { choose: 'Choose', launch: 'Launch', check: 'Check' } as const;
type SetupSelection = Omit<CodingAgentSetupProps, 'step'>;
type Journey = { step: CodingAgentSetupProps['step']; selection: SetupSelection };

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

function ModelOverride({
  catalog,
  result,
  selected,
  onSelect,
  another,
}: {
  catalog: string;
  result?: Result<DiscoveredCatalogModel[]>;
  selected: string | null;
  onSelect: (value: string) => void;
  another?: () => void;
}) {
  if (!hasPermission(CatalogConnectionActions.Discover)) {
    return (
      <SetupNotice title="Model override access needed">
        <Text>
          To choose an override, ask a Grafana administrator for permission to read the config for{' '}
          <strong>{catalog}</strong>.
        </Text>
      </SetupNotice>
    );
  }
  if (!result) {
    return <LoadingPlaceholder text="Loading catalog models…" />;
  }
  if ('status' in result) {
    return <CatalogModelNotice catalog={catalog} status={result.status} another={another} />;
  }
  if (result.data.length === 0) {
    const canUpdate = hasPermission(CatalogActions.Update);
    return (
      <SetupNotice title="No model overrides are listed for this catalog">
        <Stack direction="column" gap={1}>
          <Text>
            {canUpdate
              ? `To choose an override, add a model to ${catalog} and refresh catalogs.`
              : `To choose an override, ask an administrator to add a model to ${catalog}.`}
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
  return (
    <Field label="Model ID or alias" noMargin>
      <Combobox
        id="coding-agent-model"
        options={options}
        placeholder="Choose an override"
        value={selected}
        onChange={(option) => onSelect(option.value)}
      />
    </Field>
  );
}

function CatalogPicker({
  agent,
  revision,
  onProceed,
}: {
  agent: CodingAgent;
  revision: number;
  onProceed: (selection: SetupSelection) => void;
}) {
  const s = useStyles2(getStyles);
  const [loaded, setLoaded] = useState<{ revision: number; result: Result<string[]> }>();
  const [catalog, setCatalog] = useState<string | null>();
  const [model, setModel] = useState<string | null>(null);
  const [overrideOpen, setOverrideOpen] = useState(false);
  const overrideButton = useRef<HTMLButtonElement>(null);
  const [discoveries, setDiscoveries] = useState(
    () => new Map<string, { revision: number; result: Result<DiscoveredCatalogModel[]> }>()
  );
  const canDiscover = hasPermission(CatalogConnectionActions.Discover);
  const lastDiscovery = catalog ? discoveries.get(catalog) : undefined;
  const models = lastDiscovery?.revision === revision ? lastDiscovery.result : undefined;
  const lastResult = lastDiscovery?.result;
  const blockedStatus =
    lastResult && 'status' in lastResult && (lastResult.status === 404 || lastResult.status === 424)
      ? lastResult.status
      : undefined;
  const fetchModels = Boolean(
    canDiscover &&
    catalog &&
    loaded?.revision === revision &&
    'data' in loaded.result &&
    (overrideOpen || model || blockedStatus) &&
    !models
  );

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

  useEffect(() => {
    if (!fetchModels || !catalog) {
      return;
    }
    let current = true;
    discoverCatalogModels(catalog).then(
      (data) => {
        if (current) {
          setDiscoveries((previous) => new Map(previous).set(catalog, { revision, result: { data } }));
        }
      },
      (error) => {
        if (current) {
          const status = requestStatus(error);
          setDiscoveries((previous) => {
            const prior = previous.get(catalog)?.result;
            const blocked = prior && 'status' in prior && (prior.status === 404 || prior.status === 424);
            const next = blocked && status !== 404 && status !== 424 ? prior : { status };
            return new Map(previous).set(catalog, { revision, result: next });
          });
        }
      }
    );
    return () => {
      current = false;
    };
  }, [catalog, revision, fetchModels]);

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

  const overrideExpanded = overrideOpen && !blockedStatus;
  const validOverride =
    model !== null &&
    canDiscover &&
    models &&
    'data' in models &&
    models.data.some(({ id, gateway }) => id === model || gateway?.aliases.includes(model));
  const canProceed =
    agent === 'claude-code' && catalog && !blockedStatus && !fetchModels && (model === null || validOverride);
  const another =
    result.data.length > 1
      ? () => {
          setCatalog(null);
          setModel(null);
          setOverrideOpen(false);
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
              setOverrideOpen(false);
            }
          }}
        />
      </Field>
      {catalog && (
        <div className={s.fullRow}>
          <Stack direction="column" alignItems="flex-start" gap={1}>
            <Stack alignItems="center" wrap="wrap" gap={1}>
              <Button
                variant="secondary"
                size="sm"
                ref={overrideButton}
                disabled={Boolean(blockedStatus)}
                aria-expanded={overrideExpanded}
                aria-controls="coding-agent-override"
                icon={overrideExpanded ? 'angle-up' : 'angle-down'}
                onClick={() => setOverrideOpen((open) => !open)}
              >
                Override model
              </Button>
              {model && !blockedStatus && (
                <Button
                  variant="secondary"
                  fill="text"
                  size="sm"
                  onClick={() => {
                    setModel(null);
                    overrideButton.current?.focus();
                  }}
                >
                  Use agent defaults
                </Button>
              )}
            </Stack>
            <div id="coding-agent-override" className={s.override} hidden={!overrideExpanded}>
              {!blockedStatus && (
                <ModelOverride
                  catalog={catalog}
                  result={models}
                  selected={validOverride ? model : null}
                  onSelect={setModel}
                  another={another}
                />
              )}
            </div>
            {blockedStatus &&
              (models || !canDiscover ? (
                <CatalogModelNotice catalog={catalog} status={blockedStatus} another={another} />
              ) : (
                <LoadingPlaceholder text="Checking saved catalog…" />
              ))}
            {model && !validOverride && !blockedStatus && (
              <Text color="secondary">
                This override is not available. Choose a listed model or use agent defaults.
              </Text>
            )}
          </Stack>
        </div>
      )}
      {!catalog && <Text color="secondary">Choose a saved catalog to continue.</Text>}
      <div className={s.actions}>
        <Button
          disabled={!canProceed}
          onClick={() => {
            if (canProceed && catalog) {
              const action = profiles[agent].action;
              onProceed({
                agent,
                catalogName: catalog,
                modelSelector: model,
                catalogURL: catalogBaseURL(gatewayEndpoint(config.appUrl, config.namespace), catalog),
                hasInvokeAction: action !== undefined && hasPermission(action),
              });
            }
          }}
        >
          Continue to setup
        </Button>
      </div>
    </div>
  );
}

function ConnectCodingAgents() {
  const s = useStyles2(getStyles);
  const [agent, setAgent] = useState<CodingAgent>('claude-code');
  const [revision, setRevision] = useState(0);
  const [journey, setJourney] = useState<Journey>();
  const canRead = hasPermission(CatalogActions.Read);
  const step = journey?.step ?? 'choose';
  const previousStep = useRef(step);
  const heading = useRef<HTMLHeadingElement>(null);

  useEffect(() => {
    if (previousStep.current !== step) {
      heading.current?.focus();
      previousStep.current = step;
    }
  }, [step]);

  const title =
    step === 'choose'
      ? 'Choose agent and catalog'
      : step === 'launch' && journey
        ? `Launch ${profiles[journey.selection.agent].name}`
        : 'Check connection';

  return (
    <PluginPage pageNav={{ text: 'Connect coding agents' }}>
      <div className={s.page} data-testid="connect-coding-agents">
        <ol className={s.steps} role="list" aria-label="Setup progress">
          {steps.map((item, index) => (
            <li key={item} aria-current={item === step ? 'step' : undefined}>
              {index + 1}. {stepLabels[item]}
            </li>
          ))}
        </ol>
        <section className={s.guide} aria-labelledby="active-agent-guide">
          <h2 className={s.stepHeading} id="active-agent-guide" tabIndex={-1} ref={heading}>
            {title}
          </h2>
          <div hidden={step !== 'choose'}>
            <div className={s.choose}>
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
                    <Button
                      icon="sync"
                      variant="secondary"
                      size="sm"
                      onClick={() => setRevision((previous) => previous + 1)}
                    >
                      Refresh catalogs
                    </Button>
                  </div>
                  <CatalogPicker
                    revision={revision}
                    agent={agent}
                    onProceed={(selection) => setJourney({ step: 'launch', selection })}
                  />
                </>
              ) : (
                <Alert severity="info" title="You can't view model catalogs">
                  Ask a Grafana administrator for read access to model catalogs before continuing.
                </Alert>
              )}
            </div>
          </div>
          {journey && (
            <>
              <div className={s.selection}>
                <dl className={s.summary}>
                  <dt>Catalog</dt>
                  <dd>{journey.selection.catalogName}</dd>
                  <dt>Model</dt>
                  <dd>
                    {journey.selection.modelSelector === null ? (
                      'Agent defaults'
                    ) : (
                      <code className={s.modelID}>{journey.selection.modelSelector}</code>
                    )}
                  </dd>
                </dl>
                <Button variant="secondary" size="sm" onClick={() => setJourney(undefined)}>
                  Change
                </Button>
              </div>
              <div data-testid="coding-agent-setup-result">
                <CodingAgentSetup key={journey.step} {...journey.selection} step={journey.step} />
              </div>
              <div className={s.actions}>
                <Button
                  variant="secondary"
                  onClick={() => setJourney(journey.step === 'check' ? { ...journey, step: 'launch' } : undefined)}
                >
                  Back
                </Button>
                {journey.step === 'launch' && (
                  <Button
                    disabled={!canCheckCodingAgentSetup(journey.selection)}
                    onClick={() => {
                      if (canCheckCodingAgentSetup(journey.selection)) {
                        setJourney({ ...journey, step: 'check' });
                      }
                    }}
                  >
                    Check connection
                  </Button>
                )}
              </div>
            </>
          )}
        </section>
      </div>
    </PluginPage>
  );
}

export default ConnectCodingAgents;
