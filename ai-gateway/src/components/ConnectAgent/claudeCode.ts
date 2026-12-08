export function claudeCodeSnippets(catalogURL: string, token: string) {
  const env = {
    ANTHROPIC_BASE_URL: catalogURL,
    ANTHROPIC_AUTH_TOKEN: token,
    ANTHROPIC_API_KEY: '',
    CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY: '1',
  };
  const exports = Object.entries(env).map(([name, value]) => `export ${name}=${shellQuote(value)}`);
  return { shell: exports.join('\n'), settings: JSON.stringify({ env }, null, 2) };
}

function shellQuote(value: string): string {
  return value === '' ? '""' : `'${value.replace(/'/g, "'\\''")}'`;
}
