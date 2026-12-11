import { shellQuote } from './shell';
import { CAPTURE_HEADER, CaptureMode } from './captureMode';

export function claudeCodeSnippets(catalogURL: string, token: string, captureMode: CaptureMode | undefined) {
  const env = {
    ANTHROPIC_BASE_URL: catalogURL,
    ANTHROPIC_AUTH_TOKEN: token,
    ANTHROPIC_API_KEY: '',
    CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY: '1',
    ...(captureMode && { ANTHROPIC_CUSTOM_HEADERS: `${CAPTURE_HEADER}: ${captureMode}` }),
  };
  const exports = Object.entries(env).map(([name, value]) => `export ${name}=${shellQuote(value)}`);
  return { shell: exports.join('\n'), settings: JSON.stringify({ env }, null, 2) };
}
