import React, { ReactNode } from 'react';
import { css } from '@emotion/css';
import { GrafanaTheme2 } from '@grafana/data';
import { Combobox, ComboboxOption, Field, Input, useStyles2 } from '@grafana/ui';
import { FieldErrors, providerTypeLabel, ProviderType, targetForProvider, VERTEX_ANTHROPIC } from './catalogSpec';
import { Provider, Target } from '../../generated/modelcatalog/v1alpha1/types.spec.gen';

interface Props {
  title: string;
  field: string;
  target: Target;
  providers: Record<string, Provider>;
  errors: FieldErrors;
  onChange: (target: Target) => void;
  onLeave?: (field: string) => void;
  disabled?: boolean;
  actions?: ReactNode;
}

/** TargetFields edits one provider and model a model routes calls to. */
export function TargetFields({ title, field, target, providers, errors, onChange, onLeave, disabled, actions }: Props) {
  const s = useStyles2(getStyles);
  const options: Array<ComboboxOption<string>> = Object.entries(providers).map(([name, provider]) => ({
    value: name,
    description: providerTypeLabel(provider.type),
  }));
  if (target.provider !== '' && !Object.hasOwn(providers, target.provider)) {
    options.push({ value: target.provider });
  }
  const providerError = errors[`${field}.provider`];
  const modelError = errors[`${field}.model`];
  const publisherError = errors[`${field}.publisher`];
  const vertex = providers[target.provider]?.type === ProviderType.Vertex;
  const hasPolicies = target.skills != null || target.serverFallbacks != null;

  return (
    <div className={s.row}>
      <Field
        className={s.provider}
        label={`${title} provider`}
        invalid={providerError !== undefined}
        error={providerError}
        noMargin
      >
        <Combobox
          aria-label={`${title} provider`}
          options={options}
          value={target.provider || null}
          placeholder="Choose a provider"
          invalid={providerError !== undefined}
          disabled={disabled || hasPolicies}
          onChange={(option) => {
            const next = targetForProvider(option.value, target.model, providers[option.value]?.type);
            onChange({ ...target, ...next, publisher: next.publisher });
          }}
          onBlur={() => onLeave?.(`${field}.provider`)}
        />
      </Field>
      {vertex && (
        <Field label={`${title} publisher`} invalid={publisherError !== undefined} error={publisherError} noMargin>
          <Combobox<string>
            aria-label={`${title} publisher`}
            options={[{ value: VERTEX_ANTHROPIC, label: 'Anthropic (Claude)' }]}
            value={target.publisher || null}
            placeholder="Choose a publisher"
            disabled={disabled}
            onChange={(option) => onChange({ ...target, publisher: option.value })}
            onBlur={() => onLeave?.(`${field}.publisher`)}
          />
        </Field>
      )}
      <Field
        className={s.model}
        label={`${title} model`}
        description={hasPolicies ? 'Use the ModelCatalog API to change a target with Anthropic policies.' : undefined}
        invalid={modelError !== undefined}
        error={modelError}
        noMargin
      >
        <Input
          aria-label={`${title} model`}
          value={target.model}
          placeholder={
            providers[target.provider]?.type === ProviderType.Bedrock ? 'Bedrock ID or ARN' : "The provider's model ID"
          }
          invalid={modelError !== undefined}
          disabled={disabled || hasPolicies}
          onChange={(event) => onChange({ ...target, model: event.currentTarget.value })}
          onBlur={() => onLeave?.(`${field}.model`)}
        />
      </Field>
      {actions && <div className={s.actions}>{actions}</div>}
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  row: css({
    display: 'flex',
    alignItems: 'flex-start',
    gap: theme.spacing(1),
  }),
  provider: css({
    flex: '0 0 35%',
  }),
  model: css({
    flex: 1,
    minWidth: 0,
  }),
  actions: css({
    display: 'flex',
    paddingTop: theme.spacing(3),
  }),
});
