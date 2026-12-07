import React from 'react';
import { config, getBackendSrv } from '@grafana/runtime';
import { fireEvent, render, screen } from '@testing-library/react';
import { ClaudeObservabilityHandoff } from './ClaudeObservabilityHandoff';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  config: { appSubUrl: '', appUrl: 'https://irrelevant.example/', namespace: 'unused-namespace' },
  getBackendSrv: jest.fn(),
}));

const setupLinkName = 'Open Agent Observability setup';
const disclosureName = 'See tool calls and timing in Agent Observability';
const selection = { catalogURL: 'https://grafana.example/apis/catalogs/team', modelSelector: 'team-model' };
const launchCommand = /command claude --setting-sources user/;

describe('Claude Agent Observability handoff', () => {
  beforeEach(() => {
    config.appSubUrl = '';
    jest.clearAllMocks();
  });

  test.each([
    ['', '/a/grafana-agento11y-app/setup-coding-agent'],
    ['/parent/grafana', '/parent/grafana/a/grafana-agento11y-app/setup-coding-agent'],
    ['/grafana/', '/grafana/a/grafana-agento11y-app/setup-coding-agent'],
    ['/café/grafana', '/café/grafana/a/grafana-agento11y-app/setup-coding-agent'],
    ['/caf%C3%A9/grafana', '/café/grafana/a/grafana-agento11y-app/setup-coding-agent'],
    ['/teams/ops;west/grafana', '/teams/ops;west/grafana/a/grafana-agento11y-app/setup-coding-agent'],
  ])('uses a fixed same-stack setup destination under %j', (subpath, expected) => {
    config.appSubUrl = subpath;
    render(<ClaudeObservabilityHandoff {...selection} />);
    fireEvent.click(screen.getByRole('button', { name: disclosureName }));

    const link = screen.getByRole('link', { name: setupLinkName });
    expect(link).toHaveAttribute('href', expected);
    expect(link).toHaveAttribute('target', '_blank');
    expect(link).toHaveAttribute('rel', 'noopener noreferrer');
    expect(getBackendSrv).not.toHaveBeenCalled();
  });

  test.each([
    '//elsewhere.example',
    '/\\elsewhere.example',
    '/grafana?data=example',
    '/grafana#example',
    '/grafana/%2e%2e/other',
    '/grafana/%2e%2e%2fother',
    '/grafana/%5cother',
    '/grafana/%252fother',
    '/grafana/%ZZ',
    '/grafana/%0aother',
    '/teams/ops%3Bwest/grafana',
    '/grafana/./other',
    '/grafana/.%2E/other',
    '/grafana/\tother',
    '/\u200b/elsewhere.example',
    '/&NewLine;/elsewhere.example',
  ])('does not offer setup for an ambiguous Grafana subpath %j', (subpath) => {
    config.appSubUrl = subpath;
    render(<ClaudeObservabilityHandoff {...selection} />);
    fireEvent.click(screen.getByRole('button', { name: disclosureName }));
    expect(screen.queryByRole('link', { name: setupLinkName })).not.toBeInTheDocument();
    expect(screen.getByText(/check the Gateway connection without Agent Observability/)).toBeVisible();
    expect(getBackendSrv).not.toHaveBeenCalled();
  });

  test('presents only a preview disclosure until optional capture is selected', () => {
    render(<ClaudeObservabilityHandoff {...selection} />);

    const disclosure = screen.getByRole('button', { name: disclosureName });
    expect(disclosure).toHaveAttribute('aria-expanded', 'false');
    expect(screen.getByText('Preview')).toBeVisible();
    expect(screen.queryByRole('link', { name: setupLinkName })).not.toBeInTheDocument();
    expect(screen.queryByText('Already configured')).not.toBeInTheDocument();
    expect(screen.queryByText(launchCommand)).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Skip' })).not.toBeInTheDocument();
    expect(getBackendSrv).not.toHaveBeenCalled();
  });

  test('presents a preview and a metadata-only recommendation, not a capture guarantee', () => {
    const { container } = render(<ClaudeObservabilityHandoff {...selection} />);

    expect(screen.getByRole('region', { name: 'Agent Observability (optional)' })).toBeVisible();
    expect(screen.getByText('Preview')).toBeVisible();
    expect(container).not.toHaveTextContent(/verified|codex|opencode/i);
    fireEvent.click(screen.getByRole('button', { name: disclosureName }));
    const privacy = screen.getByText(/recommend metadata-only: model and token usage, tool names, and timing/i);
    expect(privacy).toHaveTextContent('without prompt, response, or tool payloads in session exports');
    expect(privacy).toHaveTextContent('Enabled guards can send content separately');
    expect(
      privacy.compareDocumentPosition(screen.getByRole('link', { name: setupLinkName })) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy();
    expect(screen.getByText(/check the Gateway connection without Agent Observability/)).toBeVisible();
    expect(screen.getByRole('link', { name: 'Setup and capture settings' })).toHaveAttribute(
      'href',
      'https://grafana.com/docs/grafana-cloud/observe-and-act/agent-observability/get-started/instrument-coding-agents/'
    );
    expect(screen.getByRole('link', { name: 'Disable the Claude capture plugin' })).toHaveAttribute(
      'href',
      'https://code.claude.com/docs/en/plugins/cli-reference#plugin-disable'
    );
  });

  test('uses local disclosure and skip controls without changing capture settings', () => {
    render(<ClaudeObservabilityHandoff {...selection} />);

    const disclosure = screen.getByRole('button', { name: disclosureName });
    fireEvent.click(disclosure);
    const snippet = screen.getByText(launchCommand);
    expect(snippet).not.toBeVisible();
    const existingSetup = screen.getByText('Already configured');
    expect(existingSetup.closest('details')).not.toHaveAttribute('open');
    fireEvent.click(existingSetup);
    expect(existingSetup.closest('details')).toHaveAttribute('open');
    expect(snippet).toBeVisible();
    expect(screen.getByText(/already enabled in your Claude user settings/)).toHaveTextContent(
      'No need to sign in again'
    );
    expect(screen.getByText(/if it sends elsewhere/i)).toHaveTextContent('keep that destination');
    const trust = screen.getByText(/this launch is not safe mode/i);
    expect(trust).toHaveTextContent(
      "only if you trust the directory, all enabled hooks, and Claude's user and managed settings"
    );
    expect(trust).toHaveTextContent('Hooks can run at startup and read the Grafana token before you can check /status');
    expect(trust.compareDocumentPosition(snippet) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const check = screen.getByText(/before prompting/i);
    expect(check).toHaveTextContent('use /status to check the Gateway URL');
    expect(check).toHaveTextContent('It applies your model override only if you chose one.');
    expect(snippet).toHaveAttribute('tabindex', '0');

    const skip = screen.getByRole('button', { name: 'Skip' });
    expect(screen.getByText(/skipping doesn't disable any existing hooks/i)).toBeVisible();
    skip.focus();
    fireEvent.click(skip);
    expect(screen.queryByRole('link', { name: setupLinkName })).not.toBeInTheDocument();
    expect(snippet).not.toBeInTheDocument();
    expect(disclosure).toHaveFocus();
    expect(disclosure).toHaveAttribute('aria-expanded', 'false');

    fireEvent.click(disclosure);
    const setupLink = screen.getByRole('link', { name: setupLinkName });
    expect(setupLink).toBeVisible();
    expect(disclosure).toHaveAttribute('aria-expanded', 'true');
    expect(disclosure.compareDocumentPosition(setupLink) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.getByText(launchCommand)).not.toBeVisible();
    expect(getBackendSrv).not.toHaveBeenCalled();
  });

  test('reports copy failure and leaves the launch text available to select', async () => {
    const original = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    const writeText = jest.fn().mockRejectedValue(new Error('Clipboard denied'));
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
    try {
      render(<ClaudeObservabilityHandoff {...selection} />);
      fireEvent.click(screen.getByRole('button', { name: disclosureName }));
      fireEvent.click(screen.getByText('Already configured'));
      fireEvent.click(screen.getByRole('button', { name: 'Copy Claude launch with existing capture' }));
      expect(await screen.findByText('Could not copy. Select and copy the text manually.')).toBeVisible();
      const snippet = screen.getByText(launchCommand);
      expect(snippet).toBeVisible();
      expect(writeText).toHaveBeenCalledWith(snippet.textContent);
    } finally {
      if (original) {
        Object.defineProperty(navigator, 'clipboard', original);
      } else {
        Reflect.deleteProperty(navigator, 'clipboard');
      }
    }
  });
});
