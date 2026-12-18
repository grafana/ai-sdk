import React, { useState } from 'react';
import { css } from '@emotion/css';
import { GrafanaTheme2 } from '@grafana/data';
import { config, hasPermission, PluginPage } from '@grafana/runtime';
import {
  Alert,
  Badge,
  Button,
  Field,
  Input,
  LinkButton,
  LoadingPlaceholder,
  RadioButtonGroup,
  Stack,
  Text,
  TextLink,
  useStyles2,
} from '@grafana/ui';
import { CodeSnippet } from '../components/CodeSnippet/CodeSnippet';
import { CaptureMode, CLI_SUPPORTED_AGENTS } from '../components/ConnectAgent/captureMode';
import { CatalogPicker, CatalogSelection } from '../components/ConnectAgent/CatalogPicker';
import { ClaudeCodeSetup, StartClaudeCode } from '../components/ConnectAgent/ClaudeCodeSetup';
import { CodexSetup, CodexTokenExport, StartCodex } from '../components/ConnectAgent/CodexSetup';
import { OpenCodeSetup } from '../components/ConnectAgent/OpenCodeSetup';
import { PiSetup, PiTokenExport, StartPi } from '../components/ConnectAgent/PiSetup';
import {
  CLIRecordingSetup,
  UsageTracking,
  useUsageTrackingAvailability,
} from '../components/ConnectAgent/UsageTracking';
import { useCatalogModels } from '../components/ConnectAgent/useCatalogModels';
import { useCodingAgentKey } from '../components/ConnectAgent/useCodingAgentKey';
import { AccountUnusableAlert, YourKey } from '../components/ConnectAgent/YourKey';
import { SetupStep } from '../components/SetupStep/SetupStep';
import { catalogBaseURL, gatewayEndpoint } from '../constants';
import { CatalogPermissions, catalogPermissions } from '../permissions';
import { LINKS } from './overview/content';

const AGENTS = [
  { value: 'claude', label: 'Claude Code' },
  { value: 'opencode', label: 'OpenCode' },
  { value: 'pi', label: 'Pi' },
  { value: 'codex', label: 'Codex' },
];

export default function ConnectCodingAgent() {
  const permissions = catalogPermissions();

  return (
    <PluginPage
      subTitle="Send model requests from your coding agent through an AI Gateway catalog."
      renderTitle={(title) => (
        <Stack gap={1.5} alignItems="center">
          <Text element="h1">{title}</Text>
          <Badge text="Preview" color="blue" />
        </Stack>
      )}
      actions={
        <LinkButton href={LINKS.codingAgents} target="_blank" rel="noopener noreferrer" icon="book" variant="secondary">
          Documentation
        </LinkButton>
      }
    >
      {permissions.invoke ? <Setup permissions={permissions} /> : <NoInvokeAccess />}
    </PluginPage>
  );
}

function NoInvokeAccess() {
  return (
    <Alert severity="info" title="You can't connect a coding agent">
      Ask a Grafana administrator for the Editor role or, where available, the Model invoker role.
    </Alert>
  );
}

function Setup({ permissions }: { permissions: CatalogPermissions }) {
  const styles = useStyles2(getStyles);
  const [agent, setAgent] = useState('claude');
  const [catalog, setCatalog] = useState<CatalogSelection>();
  const [selectedMode, setSelectedMode] = useState<CaptureMode>('gateway');
  const trackingAvailable = useUsageTrackingAvailability();
  const { state, initialLoading, credential, setCredential, pending, failure, retry, change } = useCodingAgentKey();
  const isOpenCode = agent === 'opencode';
  const isPi = agent === 'pi';
  const isCodex = agent === 'codex';
  const needsModelList = isOpenCode || isPi || isCodex;
  const { result: modelList, retry: retryModels } = useCatalogModels(
    catalog?.name,
    needsModelList && state.kind !== 'denied'
  );

  if (state.kind === 'denied') {
    return <NoInvokeAccess />;
  }

  const key = state.kind === 'ready' ? state.key : null;
  const showKeyActions = credential?.kind !== 'issued' || (!credential.justIssued && state.kind === 'ready');
  const unsupported = state.kind === 'unsupported';
  const usingExisting = unsupported || credential?.kind === 'existing';
  const token = credential?.kind === 'existing' ? credential.token.trim() : credential?.token;
  const credentialLabel = unsupported ? 'token' : 'key';
  const catalogURL = catalog && catalogBaseURL(gatewayEndpoint(config.appUrl, config.namespace), catalog.name);
  const agentName = AGENTS.find(({ value }) => value === agent)?.label;
  const models = modelList?.kind === 'ready' ? modelList.models : [];
  const canConfigure = Boolean(catalog && (!needsModelList || models.length > 0));
  const checkingTracking = canConfigure && trackingAvailable === undefined;
  const catalogAllowsCLI = catalog?.allowsClientObservabilityOptOut === true;
  const canUseCLI = catalogAllowsCLI && CLI_SUPPORTED_AGENTS.has(agent);
  const captureMode = trackingAvailable && canConfigure ? (canUseCLI ? selectedMode : 'gateway') : undefined;
  const launchCommand = captureMode === 'cli' ? `agento11y ${agent}` : agent;

  return (
    <div className={styles.page}>
      <ol className={styles.steps} aria-label="Set up a coding agent">
        <SetupStep index={1} title="Choose your agent" headingElement="h2">
          <RadioButtonGroup
            aria-label="Coding agent"
            options={AGENTS}
            value={agent}
            onChange={(value) => {
              setAgent(value);
              setSelectedMode('gateway');
            }}
          />
        </SetupStep>
        <SetupStep index={2} title="Choose a catalog" headingElement="h2">
          <CatalogPicker
            canRead={permissions.read}
            canCreate={permissions.create}
            selected={catalog?.name}
            onChange={(value) => {
              setCatalog(value);
              setSelectedMode('gateway');
            }}
          />
        </SetupStep>
        <SetupStep index={3} title={unsupported ? 'Add a service account token' : 'Add a key'} headingElement="h2">
          {initialLoading ? (
            <LoadingPlaceholder text="Loading key status…" />
          ) : !catalog && !unsupported ? (
            <Text color="secondary">Choose a catalog first.</Text>
          ) : (
            <>
              {failure === 'create_account_unusable' && <AccountUnusableAlert />}
              {!unsupported && failure === 'create' && (
                <Alert title="Could not create a key. Try again." severity="error" topSpacing={0} bottomSpacing={0} />
              )}
              {usingExisting ? (
                <Stack direction="column" gap={1} alignItems="flex-start">
                  <Field label="Service account token" noMargin>
                    <Input
                      id="coding-agent-token"
                      type="password"
                      autoComplete="off"
                      value={credential?.kind === 'existing' ? credential.token : ''}
                      onChange={(event) => setCredential({ kind: 'existing', token: event.currentTarget.value })}
                      disabled={pending !== undefined}
                    />
                  </Field>
                  {unsupported ? (
                    <ServiceAccountTokenHelp />
                  ) : (
                    <Button variant="secondary" fill="text" size="sm" onClick={() => setCredential(undefined)}>
                      Use a Gateway-issued key instead
                    </Button>
                  )}
                </Stack>
              ) : (
                <>
                  {credential?.kind === 'issued' && (
                    <>
                      <Text element="p">Copy your key now. Grafana won&apos;t show it again.</Text>
                      <CodeSnippet code={credential.token} label="key" wrap />
                    </>
                  )}
                  <Text element="p" color="secondary">
                    This key works with every catalog you can invoke.
                  </Text>
                  {showKeyActions && (
                    <>
                      {key && (
                        <Text element="p">
                          Replacing your key stops the old one from working immediately. If replacement fails, you may
                          be left without a key; try again.
                        </Text>
                      )}
                      <Stack gap={1} wrap="wrap">
                        <Button
                          disabled={state.kind !== 'ready' || pending !== undefined}
                          onClick={() => change('create')}
                        >
                          {pending === 'create' ? 'Creating key…' : key ? 'Replace key' : 'Create key'}
                        </Button>
                        {credential?.kind !== 'issued' && (
                          <Button
                            variant="secondary"
                            disabled={state.kind === 'loading' || pending !== undefined}
                            onClick={() => setCredential({ kind: 'existing', token: '' })}
                          >
                            Use an existing token
                          </Button>
                        )}
                      </Stack>
                    </>
                  )}
                </>
              )}
            </>
          )}
        </SetupStep>
        <SetupStep index={4} title={`Configure ${agentName}`} headingElement="h2">
          {captureMode && (
            <UsageTracking
              mode={captureMode}
              onChange={setSelectedMode}
              canUseCLI={canUseCLI}
              catalogAllowsCLI={catalogAllowsCLI}
            />
          )}
          {needsModelList && catalog && !modelList ? (
            <LoadingPlaceholder text="Loading catalog models…" />
          ) : needsModelList && modelList?.kind === 'error' ? (
            <Alert severity="error" title="Could not load catalog models" topSpacing={0} bottomSpacing={0}>
              <Button variant="secondary" size="sm" onClick={retryModels}>
                Try again
              </Button>
            </Alert>
          ) : needsModelList && modelList?.kind === 'ready' && models.length === 0 ? (
            <>
              <Text color="secondary">
                This catalog has no configured model to copy;{' '}
                <TextLink
                  href={isCodex ? LINKS.codexManualModel : isPi ? LINKS.piManualModel : LINKS.openCodeManualModel}
                  external
                >
                  add a served model ID manually
                </TextLink>
                .
              </Text>
              {isPi && token && <PiTokenExport token={token} />}
              {isCodex && token && <CodexTokenExport token={token} />}
            </>
          ) : checkingTracking ? (
            <LoadingPlaceholder text="Checking usage tracking…" />
          ) : catalog && catalogURL && token ? (
            isOpenCode ? (
              <OpenCodeSetup catalogURL={catalogURL} models={models} token={token} captureMode={captureMode} />
            ) : isPi ? (
              <PiSetup catalogURL={catalogURL} models={models} token={token} captureMode={captureMode} />
            ) : isCodex ? (
              <CodexSetup
                key={catalog.name}
                catalogURL={catalogURL}
                models={models}
                token={token}
                captureMode={captureMode}
              />
            ) : (
              <ClaudeCodeSetup
                catalog={catalog.name}
                catalogURL={catalogURL}
                token={token}
                credentialLabel={credentialLabel}
                captureMode={captureMode}
              />
            )
          ) : unsupported && token ? (
            <Text color="secondary">Choose a catalog to see your configuration.</Text>
          ) : (
            <Text color="secondary">Your configuration appears here once you add a {credentialLabel}.</Text>
          )}
        </SetupStep>
        <SetupStep index={5} title={`Start ${agentName}`} headingElement="h2">
          {canConfigure && token && !checkingTracking ? (
            <>
              {captureMode === 'cli' && <CLIRecordingSetup />}
              {isOpenCode ? (
                <Text element="p">
                  Run <code>{launchCommand}</code>, then choose the model with <code>/models</code>.
                </Text>
              ) : isPi ? (
                <StartPi command={launchCommand} />
              ) : isCodex ? (
                <StartCodex command={launchCommand} trustHooks={captureMode === 'cli'} />
              ) : (
                <StartClaudeCode command={launchCommand} />
              )}
            </>
          ) : (
            <Text color="secondary">Configure {agentName} first.</Text>
          )}
        </SetupStep>
      </ol>
      {!unsupported && (
        <YourKey
          state={state}
          disabled={pending !== undefined}
          revokeFailed={failure === 'revoke'}
          onRevoke={() => change('revoke')}
          onRetry={retry}
        />
      )}
    </div>
  );
}

function ServiceAccountTokenHelp() {
  return (
    <>
      <Text element="p" color="secondary">
        Use a Grafana service account token that can{' '}
        <TextLink href={LINKS.codingAgentToken} external>
          invoke model catalogs
        </TextLink>
        .
      </Text>
      {hasPermission('serviceaccounts:create') ? (
        <TextLink href={`${config.appSubUrl}/org/serviceaccounts/create`} external>
          Create a service account
        </TextLink>
      ) : (
        <Text element="p" color="secondary">
          Ask a Grafana administrator for a token.
        </Text>
      )}
    </>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  page: css({
    maxWidth: theme.spacing(96),
    display: 'grid',
    gap: theme.spacing(4),
  }),
  steps: css({
    listStyle: 'none',
    margin: 0,
    padding: 0,
    display: 'grid',
    gap: theme.spacing(3),
  }),
});
