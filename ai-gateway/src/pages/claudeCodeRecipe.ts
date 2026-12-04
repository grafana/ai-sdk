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

function shellQuote(value: string): string {
  return `'${value.replaceAll("'", "'\\''")}'`;
}

type ClaudeLaunchMode = 'direct' | 'existingCapture';

export function claudeLaunchCommand(
  catalogURL: string,
  modelSelector: string,
  mode: ClaudeLaunchMode = 'direct'
): string {
  const model = shellQuote(modelSelector);
  const options = mode === 'existingCapture' ? '--setting-sources user' : '--safe-mode';
  return `(
  set +x &&
  unset ANTHROPIC_API_KEY ANTHROPIC_CUSTOM_HEADERS &&
  unset CLAUDE_CODE_USE_BEDROCK CLAUDE_CODE_USE_VERTEX CLAUDE_CODE_USE_FOUNDRY &&
  unset CLAUDE_CODE_USE_MANTLE CLAUDE_CODE_USE_ANTHROPIC_AWS CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD &&
  export ANTHROPIC_BASE_URL=${shellQuote(catalogURL)} &&
  export ANTHROPIC_AUTH_TOKEN="\${${grafanaTokenEnv}:?Load your approved Grafana token locally first}" &&
  unset ${grafanaTokenEnv} &&
  export ANTHROPIC_MODEL=${model} &&
  export ANTHROPIC_DEFAULT_HAIKU_MODEL=${model} &&
  export CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 &&
  export CLAUDE_CODE_ENABLE_TELEMETRY=0 &&
  export CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY=0 &&
  command claude ${options}
)`;
}

export function claudeAccessRequest(namespace: string, catalogName: string, catalogURL: string): string {
  return `I need terminal access to use Claude Code with this saved AI Gateway catalog.
Grafana namespace: ${namespace}
Catalog: ${catalogName}
Catalog URL: ${catalogURL}
Please grant my approved terminal identity only the access needed for this catalog and namespace: get on modelcatalogs, modelcatalogs/config (model discovery), and modelcatalogs/messages (invoke Messages). No catalog writes or provider keys.
Please confirm this deployment supports storing and decrypting provider keys for saved catalogs.
If access cannot be narrowed to this catalog, please disclose the effective scope and use an isolated pilot stack. Please confirm credential expiry and revocation; do not send a token in this request.`;
}
