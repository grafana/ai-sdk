import { catalogBaseURL, gatewayEndpoint } from '../constants';

export const grafanaTokenEnv = 'GRAFANA_SERVICE_ACCOUNT_TOKEN';

const claudeModelAliases = new Set(['default', 'best', 'fable', 'sonnet', 'opus', 'haiku', 'opusplan']);

export function isLiteralClaudeModel(model: string): boolean {
  const selector = model.toLowerCase();
  return (
    Boolean(model.trim()) &&
    !/[\p{Cc}\p{Cf}]/u.test(model) &&
    !claudeModelAliases.has(selector) &&
    !selector.endsWith('[1m]')
  );
}

export function isSafeCatalogURL(catalogURL: string): boolean {
  try {
    const url = new URL(catalogURL);
    const isLoopback = ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname);
    return (
      !/[\p{Cc}\p{Cf}]/u.test(catalogURL) &&
      !url.username &&
      !url.password &&
      !url.search &&
      !url.hash &&
      (url.protocol === 'https:' || (url.protocol === 'http:' && isLoopback))
    );
  } catch {
    return false;
  }
}

type ClaudeSetupSelection = { catalogName: string; catalogURL: string; modelSelector: string | null };

export function getClaudeSetupBlock(
  { catalogName, catalogURL, modelSelector }: ClaudeSetupSelection,
  { appUrl, namespace }: { appUrl: string; namespace: string }
) {
  if (catalogURL !== catalogBaseURL(gatewayEndpoint(appUrl, namespace), catalogName)) {
    return 'catalog-url';
  }
  if (!isSafeCatalogURL(catalogURL)) {
    return 'insecure-url';
  }
  if (/^stacks-\d+$/.test(namespace)) {
    return 'stack-namespace';
  }
  return modelSelector !== null && !isLiteralClaudeModel(modelSelector) ? 'model-selector' : undefined;
}

function shellQuote(value: string): string {
  return `'${value.replaceAll("'", "'\\''")}'`;
}

type ClaudeLaunchMode = 'direct' | 'existingCapture';

export function claudeLaunchCommand(
  catalogURL: string,
  modelSelector: string | null,
  mode: ClaudeLaunchMode = 'direct'
): string {
  const options = mode === 'existingCapture' ? '--setting-sources user' : '--safe-mode';
  const modelOverride =
    modelSelector === null
      ? ''
      : `  export ANTHROPIC_MODEL=${shellQuote(modelSelector)} &&
  export ANTHROPIC_DEFAULT_HAIKU_MODEL="$ANTHROPIC_MODEL" &&
`;
  return `(
  set +x &&
  unset ANTHROPIC_API_KEY ANTHROPIC_CUSTOM_HEADERS \\
    CLAUDE_CODE_USE_BEDROCK CLAUDE_CODE_USE_VERTEX CLAUDE_CODE_USE_FOUNDRY \\
    CLAUDE_CODE_USE_MANTLE CLAUDE_CODE_USE_ANTHROPIC_AWS CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD &&
  export ANTHROPIC_BASE_URL=${shellQuote(catalogURL)} &&
  export ANTHROPIC_AUTH_TOKEN="\${${grafanaTokenEnv}:?Load your approved Grafana token locally first}" &&
  unset ${grafanaTokenEnv} &&
${modelOverride}  export CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 CLAUDE_CODE_ENABLE_TELEMETRY=0 \\
    CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY=0 &&
  command claude ${options}
)`;
}

export function claudeAccessRequest(namespace: string, catalogName: string, catalogURL: string): string {
  return `I need terminal access to use Claude Code with this saved AI Gateway catalog.
Grafana namespace: ${namespace}
Catalog: ${catalogName}
Catalog URL: ${catalogURL}
Please grant my approved terminal identity only the access needed for this catalog and namespace: get on modelcatalogs and modelcatalogs/messages (invoke Messages). For an optional model override, I also need signed-in get access to modelcatalogs/config (model discovery). No catalog writes or provider keys.
Please confirm this deployment supports storing and decrypting provider keys for saved catalogs.
If access cannot be narrowed to this catalog, please disclose the effective scope and use an isolated pilot stack. Please confirm credential expiry and revocation; do not send a token in this request.`;
}
