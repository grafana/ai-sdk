export function shellQuote(value: string): string {
  return value === '' ? '""' : `'${value.replace(/'/g, "'\\''")}'`;
}
