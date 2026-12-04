import React from 'react';
import { config } from '@grafana/runtime';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { ClaudeCodeSetup } from './ClaudeCodeSetup';

const routePrefix = 'https://grafana.example/nested/grafana/apis/aigateway.ext.grafana.app/v1alpha1/namespaces/default';
const selection = {
  catalogName: 'team',
  catalogURL: `${routePrefix}/modelcatalogs/team`,
  modelSelector: 'provider/model@v1+preview',
  hasInvokeAction: true,
};

const expectedLaunch = `(
  set +x &&
  unset ANTHROPIC_API_KEY ANTHROPIC_CUSTOM_HEADERS &&
  unset CLAUDE_CODE_USE_BEDROCK CLAUDE_CODE_USE_VERTEX CLAUDE_CODE_USE_FOUNDRY &&
  unset CLAUDE_CODE_USE_MANTLE CLAUDE_CODE_USE_ANTHROPIC_AWS CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD &&
  export ANTHROPIC_BASE_URL='${routePrefix}/modelcatalogs/team' &&
  export ANTHROPIC_AUTH_TOKEN="\${GRAFANA_SERVICE_ACCOUNT_TOKEN:?Load your approved Grafana token locally first}" &&
  unset GRAFANA_SERVICE_ACCOUNT_TOKEN &&
  export ANTHROPIC_MODEL='provider/model@v1+preview' &&
  export ANTHROPIC_DEFAULT_HAIKU_MODEL='provider/model@v1+preview' &&
  export CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 &&
  export CLAUDE_CODE_ENABLE_TELEMETRY=0 &&
  export CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY=0 &&
  command claude --safe-mode
)`;

const expectedAccess = `I need terminal access to use Claude Code with this saved AI Gateway catalog.
Grafana namespace: default
Catalog: team
Catalog URL: ${routePrefix}/modelcatalogs/team
Please grant my approved terminal identity only the access needed for this catalog and namespace: get on modelcatalogs, modelcatalogs/config (model discovery), and modelcatalogs/messages (invoke Messages). No catalog writes or provider keys.
Please confirm this deployment supports storing and decrypting provider keys for saved catalogs.
If access cannot be narrowed to this catalog, please disclose the effective scope and use an isolated pilot stack. Please confirm credential expiry and revocation; do not send a token in this request.`;

const launchButton = { name: 'Copy Claude Code launch' };
const accessButton = { name: 'Copy access request for your admin' };

async function copy(button: { name: string }) {
  await act(async () => fireEvent.click(screen.getByRole('button', button)));
}

describe('Claude Code setup preview', () => {
  const writeText = jest.fn().mockResolvedValue(undefined);
  const originalClipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
  const originalSecureContext = Object.getOwnPropertyDescriptor(window, 'isSecureContext');
  const originalNamespace = config.namespace;
  const originalAppURL = config.appUrl;

  beforeEach(() => {
    config.namespace = 'default';
    config.appUrl = 'https://grafana.example/nested/grafana/';
    writeText.mockReset().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
    Object.defineProperty(window, 'isSecureContext', { configurable: true, value: true });
  });

  afterEach(() => {
    config.namespace = originalNamespace;
    config.appUrl = originalAppURL;
    if (originalClipboard) {
      Object.defineProperty(navigator, 'clipboard', originalClipboard);
    } else {
      Reflect.deleteProperty(navigator, 'clipboard');
    }
    if (originalSecureContext) {
      Object.defineProperty(window, 'isSecureContext', originalSecureContext);
    } else {
      Reflect.deleteProperty(window, 'isSecureContext');
    }
  });

  test('copies the exact setup and minimal access request without accepting credentials', async () => {
    const { container } = render(<ClaudeCodeSetup {...selection} afterInstructions={<p>Optional handoff</p>} />);
    expect(screen.getByText(/Preview: stock Claude Code/)).toBeVisible();
    expect(screen.getByText(/may incur charges/)).toBeVisible();
    expect(screen.getByText('Optional handoff')).toBeVisible();
    expect(container.querySelector('input, textarea')).not.toBeInTheDocument();
    await copy(launchButton);
    await copy(accessButton);
    expect(writeText.mock.calls).toEqual([[expectedLaunch], [expectedAccess]]);
  });

  test('copies the current catalog and exact model even without the signed-in Messages action', async () => {
    const { rerender } = render(<ClaudeCodeSetup {...selection} />);
    await copy(launchButton);
    rerender(
      <ClaudeCodeSetup
        {...selection}
        catalogName="other"
        catalogURL={`${routePrefix}/modelcatalogs/other`}
        modelSelector="other team's $(model)!"
        hasInvokeAction={false}
      />
    );
    expect(screen.getByText(/Your terminal token is checked separately/)).toBeVisible();
    await copy(launchButton);
    await copy(accessButton);
    const replacement = "'other team'\\''s $(model)!'";
    expect(writeText.mock.calls).toEqual([
      [expectedLaunch],
      [
        expectedLaunch
          .replace('/modelcatalogs/team', '/modelcatalogs/other')
          .replaceAll("'provider/model@v1+preview'", replacement),
      ],
      [
        expectedAccess
          .replace('Catalog: team', 'Catalog: other')
          .replace('/modelcatalogs/team', '/modelcatalogs/other'),
      ],
    ]);
  });

  test('holds back launch on a Cloud-style self-hosted namespace without labeling the deployment Cloud', async () => {
    config.namespace = 'stacks-12345';
    const catalogURL = selection.catalogURL.replace('/namespaces/default/', '/namespaces/stacks-12345/');
    render(<ClaudeCodeSetup {...selection} catalogURL={catalogURL} afterInstructions={<p>Optional handoff</p>} />);
    expect(screen.getByText('Launch instructions are not available for this stack namespace')).toBeVisible();
    expect(screen.getByText(/Discovery does not tell us if this deployment/)).toBeVisible();
    expect(screen.queryByRole('button', launchButton)).not.toBeInTheDocument();
    expect(screen.queryByText('Optional handoff')).not.toBeInTheDocument();
    await copy(accessButton);
    expect(writeText).toHaveBeenCalledWith(
      expectedAccess.replace('namespace: default', 'namespace: stacks-12345').replace(selection.catalogURL, catalogURL)
    );
  });

  test('shows the same admin request as selectable text when clipboard access is denied', async () => {
    writeText.mockRejectedValueOnce(new DOMException('Permission denied', 'NotAllowedError'));
    const { container } = render(<ClaudeCodeSetup {...selection} />);
    await copy(accessButton);
    expect(writeText).toHaveBeenCalledWith(expectedAccess);
    expect(screen.getByText(/Could not copy/)).toBeVisible();
    expect(screen.queryByText('Copied to clipboard.')).not.toBeInTheDocument();
    const disclosure = screen.getByText('View access request').closest('details');
    expect(disclosure).not.toHaveAttribute('open');
    fireEvent.click(screen.getByText('View access request'));
    expect(disclosure).toHaveAttribute('open');
    expect(container.querySelector('details p')?.textContent).toBe(expectedAccess);
  });

  test('clears success and prevents duplicate attempts while retrying a clipboard write', async () => {
    render(<ClaudeCodeSetup {...selection} />);
    await copy(launchButton);
    expect(screen.getByText('Copied to clipboard.')).toBeVisible();
    let rejectWrite!: (error: Error) => void;
    writeText.mockReturnValueOnce(
      new Promise<void>((_, reject) => {
        rejectWrite = reject;
      })
    );
    const button = screen.getByRole('button', launchButton);
    fireEvent.click(button);
    expect(button).toBeDisabled();
    expect(screen.queryByText('Copied to clipboard.')).not.toBeInTheDocument();
    fireEvent.click(button);
    expect(writeText).toHaveBeenCalledTimes(2);
    await act(async () => rejectWrite(new Error('Clipboard denied')));
    expect(button).toBeEnabled();
    expect(screen.getByText(/Could not copy/)).toBeVisible();
  });

  test('reports that launch copy failed if clipboard access is unavailable', async () => {
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: undefined });
    render(<ClaudeCodeSetup {...selection} />);
    await copy(launchButton);
    expect(screen.getByText(/Could not copy/)).toBeVisible();
    expect(screen.queryByText('Copied to clipboard.')).not.toBeInTheDocument();
    expect(screen.getByTestId('claude-code-launch-command').textContent).toBe(expectedLaunch);
  });

  test('withholds output when Grafana is not on a secure destination', () => {
    config.appUrl = 'http://grafana.example/nested/grafana/';
    render(
      <ClaudeCodeSetup
        {...selection}
        catalogURL={selection.catalogURL.replace('https:', 'http:')}
        afterInstructions={<p>Optional handoff</p>}
      />
    );
    expect(screen.getByText('Use a secure Grafana URL')).toBeVisible();
    expect(screen.queryByRole('button', launchButton)).not.toBeInTheDocument();
    expect(screen.queryByRole('button', accessButton)).not.toBeInTheDocument();
    expect(screen.queryByText('Optional handoff')).not.toBeInTheDocument();
  });

  test.each([routePrefix, `${routePrefix}/modelcatalogs/other`, `${selection.catalogURL}/v1`])(
    'withholds all output when the supplied URL mismatches the Grafana selection: %s',
    (catalogURL) => {
      render(<ClaudeCodeSetup {...selection} catalogURL={catalogURL} afterInstructions={<p>Optional handoff</p>} />);
      expect(screen.getByText('The catalog URL does not match this Grafana selection')).toBeVisible();
      expect(screen.queryByRole('button', launchButton)).not.toBeInTheDocument();
      expect(screen.queryByRole('button', accessButton)).not.toBeInTheDocument();
      expect(screen.queryByText('Optional handoff')).not.toBeInTheDocument();
    }
  );

  test('explains a Claude-reserved selector without copying the wrong model', () => {
    render(<ClaudeCodeSetup {...selection} modelSelector="sonnet" />);
    expect(screen.getByText('Choose a different model ID or alias')).toBeVisible();
    expect(screen.queryByRole('button', launchButton)).not.toBeInTheDocument();
    expect(screen.getByRole('button', accessButton)).toBeVisible();
  });
});
