import React, { KeyboardEvent, useCallback, useEffect, useId, useRef, useState } from 'react';
import { css } from '@emotion/css';
import { GrafanaTheme2 } from '@grafana/data';
import { IconButton, Input, Text, useFieldContext, useStyles2 } from '@grafana/ui';
import { providerListingErrorMessage, ProviderModelListing } from '../../api/modelCatalogs';

type Listing =
  { kind: 'loading' } | { kind: 'ready'; result: ProviderModelListing } | { kind: 'failed'; message: string };

const MESSAGES: Record<ProviderModelListing['status'], string> = {
  ok: 'The provider returned no models.',
  partial: 'The provider listing is incomplete. You can still enter any model ID.',
  invalidKey: 'The provider rejected the saved key.',
  unreachable: 'The provider could not be reached.',
  refused: 'The provider did not return a usable model listing.',
  notChecked: 'This provider listing is unavailable.',
};

const BEDROCK_MESSAGES: Record<ProviderModelListing['status'], string> = {
  ok: 'The Bedrock inventory is empty. You can still enter an ID or ARN.',
  partial: 'The Bedrock listing is incomplete. You can still enter an exact ID or ARN.',
  invalidKey: 'Bedrock rejected the saved credential. You can still enter an ID or ARN.',
  unreachable: 'Bedrock could not be reached. You can still enter an ID or ARN.',
  refused: 'Bedrock did not return a usable listing. You can still enter an ID or ARN.',
  notChecked: 'The Bedrock listing was not checked. You can still enter an ID or ARN.',
};

const VERTEX_EMPTY_MESSAGES: Record<ProviderModelListing['status'], string> = {
  ok: 'No models returned. Enter a model ID manually.',
  partial: 'No suggestions from this listing. Enter a model ID manually.',
  invalidKey: 'Saved credential rejected. Replace it or enter a model ID.',
  unreachable: 'Could not reach the provider. Enter a model ID manually.',
  refused: 'Could not list models. Enter a model ID manually.',
  notChecked: 'Model listing unavailable. Enter a model ID manually.',
};

interface Props {
  label: string;
  bedrock?: boolean;
  value: string;
  onChange: (id: string) => void;
  onBlur?: () => void;
  disabled?: boolean;
  listModels: () => Promise<ProviderModelListing>;
  vertex?: boolean;
}

/** ModelPicker accepts an exact provider model ID and suggests matches from the saved account. */
export function ModelPicker({ label, value, onChange, onBlur, disabled, listModels, vertex, bedrock }: Props) {
  const s = useStyles2(getStyles);
  const listId = useId();
  const hintId = useId();
  const fieldDescription = useFieldContext()['aria-describedby'];
  const description = vertex ? [fieldDescription, hintId].filter(Boolean).join(' ') : undefined;
  const input = useRef<HTMLInputElement>(null);
  const activeOption = useRef<HTMLLIElement>(null);
  const generation = useRef(0);
  const [listing, setListing] = useState<Listing>();
  const [highlight, setHighlight] = useState(-1);

  const open = listing !== undefined;
  const result = listing?.kind === 'ready' ? listing.result : undefined;
  const ids = result?.modelIds ?? [];
  const query = value.toLowerCase();
  const matches = ids.filter((id) => id.toLowerCase().includes(query));
  const active = matches[highlight];
  const message =
    listing?.kind === 'loading'
      ? 'Loading provider models…'
      : listing?.kind === 'failed'
        ? listing.message
        : result && (ids.length === 0 || (!vertex && result.status !== 'ok'))
          ? (vertex ? VERTEX_EMPTY_MESSAGES : bedrock ? BEDROCK_MESSAGES : MESSAGES)[result.status]
          : undefined;

  useEffect(() => {
    if (active !== undefined) {
      activeOption.current?.scrollIntoView?.({ block: 'nearest' });
    }
  }, [active]);

  const invalidate = useCallback(() => {
    generation.current++;
  }, []);
  useEffect(() => invalidate, [invalidate]);

  const show = async () => {
    if (open) {
      return;
    }
    const current = ++generation.current;
    setListing({ kind: 'loading' });
    try {
      const result = await listModels();
      if (current === generation.current) {
        setListing({ kind: 'ready', result });
      }
    } catch (error) {
      if (current === generation.current) {
        setListing({ kind: 'failed', message: providerListingErrorMessage(error) });
      }
    }
  };

  const close = () => {
    invalidate();
    setListing(undefined);
    setHighlight(-1);
  };

  const select = (id: string) => {
    onChange(id);
    close();
  };

  const keyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.nativeEvent.isComposing) {
      return;
    }
    switch (event.key) {
      case 'ArrowDown':
      case 'ArrowUp':
        event.preventDefault();
        if (!open) {
          void show();
        }
        if (event.key === 'ArrowDown') {
          setHighlight(open ? Math.min(highlight + 1, matches.length - 1) : 0);
        } else {
          setHighlight(highlight < 0 ? matches.length - 1 : Math.max(0, highlight - 1));
        }
        break;
      case 'Enter':
        if (active !== undefined) {
          event.preventDefault();
          select(active);
        }
        break;
      case 'Escape':
        if (open) {
          event.preventDefault();
          close();
        }
        break;
    }
  };

  const picker = (
    <div className={s.anchor}>
      <Input
        ref={input}
        role="combobox"
        aria-label={label}
        aria-autocomplete="list"
        aria-describedby={description}
        aria-expanded={open}
        aria-controls={open ? listId : undefined}
        aria-activedescendant={active === undefined ? undefined : `${listId}-${highlight}`}
        placeholder={bedrock ? 'Search or enter a Bedrock ID or ARN' : 'Search or enter a model ID'}
        autoComplete="off"
        value={value}
        disabled={disabled}
        onClick={() => void show()}
        onChange={(event) => {
          onChange(event.currentTarget.value);
          setHighlight(-1);
          if (!vertex) {
            void show();
          }
        }}
        onBlur={() => {
          close();
          onBlur?.();
        }}
        onKeyDown={keyDown}
        suffix={
          <IconButton
            type="button"
            name={open ? 'angle-up' : 'angle-down'}
            aria-label={open ? 'Hide model suggestions' : 'Show model suggestions'}
            tabIndex={-1}
            disabled={disabled}
            onMouseDown={(event) => event.preventDefault()}
            onClick={() => {
              input.current?.focus();
              if (open) {
                close();
              } else {
                void show();
              }
            }}
          />
        }
      />
      {open && (
        <div className={s.popup}>
          {message && (
            <div className={s.message} role="status">
              {message}
            </div>
          )}
          {ids.length > 0 && matches.length === 0 && (
            <div className={s.message} role="status">
              No matching models. You can add the ID you typed.
            </div>
          )}
          <ul
            className={s.list}
            id={listId}
            role="listbox"
            aria-label={vertex ? 'Anthropic Claude suggestions' : 'Available provider models'}
            aria-busy={listing.kind === 'loading'}
          >
            {matches.map((id, index) => (
              <li
                className={s.option}
                key={id}
                id={`${listId}-${index}`}
                ref={index === highlight ? activeOption : undefined}
                role="option"
                aria-selected={index === highlight}
                onMouseDown={(event) => event.preventDefault()}
                onClick={() => select(id)}
              >
                {id}
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );

  return vertex ? (
    <div className={s.pickerField}>
      {picker}
      <Text id={hintId} color="secondary" variant="bodySmall">
        Suggestions don’t verify project access.
      </Text>
    </div>
  ) : (
    picker
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  pickerField: css({ display: 'flex', flexDirection: 'column', minWidth: 0 }),
  anchor: css({ position: 'relative' }),
  popup: css({
    position: 'absolute',
    top: '100%',
    left: 0,
    right: 0,
    zIndex: theme.zIndex.dropdown,
    marginTop: theme.spacing(0.5),
    border: `1px solid ${theme.colors.border.medium}`,
    borderRadius: theme.shape.radius.default,
    background: theme.colors.background.primary,
    boxShadow: theme.shadows.z2,
  }),
  list: css({ listStyle: 'none', margin: 0, padding: 0, maxHeight: theme.spacing(30), overflowY: 'auto' }),
  option: css({
    cursor: 'pointer',
    overflowWrap: 'anywhere',
    padding: theme.spacing(0.75, 1.5),
    '&:hover, &[aria-selected=true]': { background: theme.colors.action.hover },
  }),
  message: css({ padding: theme.spacing(1, 1.5), color: theme.colors.text.secondary }),
});
