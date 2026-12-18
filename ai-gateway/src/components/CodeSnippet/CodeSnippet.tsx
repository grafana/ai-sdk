import React from 'react';
import { css, cx } from '@emotion/css';
import { GrafanaTheme2 } from '@grafana/data';
import { ClipboardButton, useStyles2 } from '@grafana/ui';

interface Props {
  code: string;
  label?: string;
  wrap?: boolean;
}

export function CodeSnippet({ code, label, wrap = false }: Props) {
  const s = useStyles2(getStyles);

  return (
    <div className={cx(s.container, wrap && s.wrap)}>
      <pre className={s.code}>{code}</pre>
      <div className={s.copy}>
        <ClipboardButton
          icon="copy"
          variant="secondary"
          size="sm"
          fill="text"
          aria-label={label ? `Copy ${label}` : undefined}
          getText={() => code}
        >
          Copy
        </ClipboardButton>
      </div>
    </div>
  );
}

const getStyles = (theme: GrafanaTheme2) => ({
  container: css({
    position: 'relative',
  }),
  code: css({
    margin: 0,
    padding: theme.spacing(2),
    paddingRight: theme.spacing(10),
    overflowX: 'auto',
    fontFamily: theme.typography.fontFamilyMonospace,
    fontSize: theme.typography.sm.fontSize,
    background: theme.colors.background.secondary,
    border: `1px solid ${theme.colors.border.weak}`,
    borderRadius: theme.shape.radius.default,
  }),
  copy: css({
    position: 'absolute',
    top: theme.spacing(1),
    right: theme.spacing(1),
  }),
  wrap: css({
    '& > pre': {
      whiteSpace: 'pre-wrap',
      overflowWrap: 'anywhere',
    },
    [theme.breakpoints.down('sm')]: {
      '& > pre': {
        padding: theme.spacing(5, 2, 2),
      },
    },
  }),
});
