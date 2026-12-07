import React from 'react';
import { Badge } from '@grafana/ui';
import { ProviderHealthStatus } from '../../api/modelCatalogs';

const labels: Record<Exclude<ProviderHealthStatus, 'ok'>, { text: string; color: 'orange' | 'red' }> = {
  invalidKey: { text: 'Key rejected', color: 'red' },
  unknownModel: { text: 'Model not listed', color: 'orange' },
  unreachable: { text: 'Provider unreachable', color: 'orange' },
  refused: { text: 'Listing refused', color: 'orange' },
  notChecked: { text: 'Not checked', color: 'orange' },
  partial: { text: 'Listing incomplete', color: 'orange' },
};

/** CatalogHealthBadge shows a listing outcome that needs attention. */
export function CatalogHealthBadge({
  status,
  bedrock,
  vertex,
}: {
  status?: ProviderHealthStatus;
  vertex?: 'provider' | 'target';
  bedrock?: 'provider' | 'target';
}) {
  if (!status) {
    return null;
  }
  if (status === 'ok') {
    return vertex === 'provider' ? (
      <Badge text="Publisher listing read · Project access not checked" color="darkgrey" />
    ) : bedrock ? (
      <Badge text={bedrock === 'provider' ? 'Listing complete' : 'Listed'} color="darkgrey" />
    ) : null;
  }
  if (vertex && status === 'notChecked') {
    return <Badge text={vertex === 'target' ? 'Model access not checked' : 'Listing not checked'} color="darkgrey" />;
  }
  if (bedrock && status === 'unknownModel') {
    return <Badge text="Not listed in this inventory" color="orange" />;
  }
  const { text, color } = labels[status];
  return <Badge text={text} color={color} />;
}
