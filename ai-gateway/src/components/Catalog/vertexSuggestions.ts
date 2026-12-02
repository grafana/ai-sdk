export function vertexSuggestions(location?: string): string[] {
  const sonnet = 'claude-sonnet-4-6';
  const haiku = 'claude-haiku-4-5@20251001';
  const opus = 'claude-opus-4-7';
  switch (location) {
    case 'global':
      return [haiku, opus, sonnet];
    case 'us':
    case 'eu':
      return [opus];
    case 'us-east5':
    case 'europe-west1':
      return [haiku, sonnet];
    case 'asia-southeast1':
      return [sonnet];
    default:
      return [];
  }
}
