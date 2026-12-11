import { config, getBackendSrv, isFetchError } from '@grafana/runtime';
import { gatewayEndpoint } from '../constants';

export interface CodingAgentKey {
  createdAt: string;
  lastUsedAt: string | null;
}

export type KeyError = 'denied' | 'unsupported' | 'account_unusable' | 'unavailable';

const REQUEST_OPTIONS = { showErrorAlert: false, showSuccessAlert: false, hideFromInspector: true, retry: 0 };

function keyURL(): string {
  return `${gatewayEndpoint(config.appSubUrl, config.namespace)}/coding-agent-keys`;
}

export async function getCodingAgentKey(): Promise<CodingAgentKey | null> {
  const { key } = await getBackendSrv().get<{ key: CodingAgentKey | null }>(
    keyURL(),
    undefined,
    undefined,
    REQUEST_OPTIONS
  );
  return key;
}

export async function createCodingAgentKey(): Promise<string> {
  const { token } = await getBackendSrv().post<{ token: string }>(keyURL(), undefined, REQUEST_OPTIONS);
  return token;
}

export async function revokeCodingAgentKey(): Promise<void> {
  await getBackendSrv().delete(keyURL(), undefined, REQUEST_OPTIONS);
}

export function classifyKeyError(error: unknown): KeyError {
  if (isFetchError<{ code?: string }>(error)) {
    if (error.status === 403) {
      return 'denied';
    }
    if (error.status === 501 && error.data?.code === 'unsupported') {
      return 'unsupported';
    }
    if (error.status === 409 && error.data?.code === 'account_unusable') {
      return 'account_unusable';
    }
  }
  return 'unavailable';
}
