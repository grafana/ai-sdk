export const GATEWAY_TOKEN_ENV = 'GRAFANA_AI_GATEWAY_TOKEN';

export function gatewayTokenExport(token: string): string {
  return `export ${GATEWAY_TOKEN_ENV}=${shellQuote(token)}`;
}

export function shellQuote(value: string): string {
  return value === '' ? '""' : `'${value.replace(/'/g, "'\\''")}'`;
}
